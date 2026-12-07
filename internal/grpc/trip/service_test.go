package trip

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/makkssik/template/internal/domain/position"
	domain "github.com/makkssik/template/internal/domain/trip"
	pb "github.com/makkssik/template/internal/generated/trip/v1"
	transport "github.com/makkssik/template/internal/grpc"
	"github.com/makkssik/template/internal/grpc/trip/convert"
	"github.com/makkssik/template/internal/stream/positions"
	add "github.com/makkssik/template/internal/usecase/position/create"
	create "github.com/makkssik/template/internal/usecase/trip/create"
)

func dial(t *testing.T, svc *Service) pb.TripServiceClient {
	t.Helper()
	l := bufconn.Listen(1 << 20)
	srv, err := transport.New(t.Context(), svc, slog.New(slog.DiscardHandler), noop.NewMeterProvider().Meter("test"), tracenoop.NewTracerProvider().Tracer("test"))
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(srv.Stop)
	conn, err := grpc.NewClient("passthrough:///test", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return l.DialContext(ctx) }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return pb.NewTripServiceClient(conn)
}

func TestRPCs(t *testing.T) {
	ctrl := gomock.NewController(t)
	c, g, f := NewMockcreator(ctrl), NewMockgetter(ctrl), NewMockfinisher(ctrl)
	a, l := NewMockpositionCreator(ctrl), NewMockpositionLister(ctrl)
	client := dial(t, New(c, g, f, a, l, positions.New(2), time.Second))
	id, user, driver := uuid.New(), uuid.New(), uuid.New()
	at := time.Now().UTC()
	xy := domain.Coordinates{Latitude: 12.25, Longitude: -8}
	pt := &pb.Coordinates{Latitude: &xy.Latitude, Longitude: &xy.Longitude}
	trip := &domain.Trip{TripID: id, UserID: user, DriverID: driver, Price: 125, StartPoint: xy, EndPoint: xy, Status: domain.StatusActive, StartedAt: at}
	p := position.Position{ID: 5, TripID: id, Coordinates: xy, RecordedAt: at}
	input := &pb.CreateTripRequest{UserId: user.String(), DriverId: driver.String(), StartPoint: pt, EndPoint: pt, Price: &trip.Price}
	get := &pb.GetTripRequest{TripId: id.String()}
	finish := &pb.FinishTripRequest{TripId: id.String()}
	point := &pb.AddPositionRequest{TripId: id.String(), Coordinates: pt, RecordedAt: timestamppb.New(at)}
	list := &pb.ListPositionsRequest{TripId: id.String(), Limit: 1}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for _, tc := range []struct {
		name string
		err  error
		code codes.Code
	}{
		{"success", nil, codes.OK},
		{"invalid", &domain.ValidationError{Field: "price", Detail: "negative"}, codes.InvalidArgument},
		{"missing", domain.ErrTripNotFound, codes.NotFound},
		{"busy", domain.ErrDriverBusy, codes.AlreadyExists},
		{"completed", domain.ErrTripCompleted, codes.FailedPrecondition},
		{"internal", errors.New("private SQL details"), codes.Internal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var source error
			if tc.err != nil {
				source = fmt.Errorf("repository: %w", tc.err)
			}
			c.EXPECT().CreateTrip(gomock.Any(), create.Input{UserID: user, DriverID: driver, StartPoint: xy, EndPoint: xy, Price: 125}).Return(trip, source)
			g.EXPECT().GetTrip(gomock.Any(), id).Return(trip, source)
			f.EXPECT().FinishTrip(gomock.Any(), id).Return(trip, source)
			a.EXPECT().CreatePosition(gomock.Any(), add.Input{TripID: id, Coordinates: xy, RecordedAt: at}).Return(&p, source)
			l.EXPECT().List(gomock.Any(), id).Return([]position.Position{p, p}, source)
			created, e1 := client.CreateTrip(ctx, input)
			got, e2 := client.GetTrip(ctx, get)
			finished, e3 := client.FinishTrip(ctx, finish)
			saved, e4 := client.AddPosition(ctx, point)
			route, e5 := client.ListPositions(ctx, list)
			for _, err := range []error{e1, e2, e3, e4, e5} {
				if status.Code(err) != tc.code {
					t.Fatalf("got %v, want %s", err, tc.code)
				}
				if tc.code == codes.Internal && status.Convert(err).Message() != "internal error" {
					t.Fatalf("leaked details: %v", err)
				}
			}
			if tc.err != nil {
				return
			}
			for _, v := range []*pb.Trip{created, got, finished} {
				if v.GetId() != id.String() || v.GetUserId() != user.String() || v.GetDriverId() != driver.String() || v.GetPrice() != 125 || v.GetStatus() != pb.TripStatus_TRIP_STATUS_ACTIVE || !v.StartedAt.AsTime().Equal(at) || v.GetFinishedAt() != nil || v.StartPoint.GetLatitude() != xy.Latitude {
					t.Fatalf("trip: %v", v)
				}
			}
			if len(route.Positions) != 1 || route.Positions[0].Id != p.ID || saved.GetId() != p.ID || !saved.RecordedAt.AsTime().Equal(at) {
				t.Fatalf("positions: %v %v", route, saved)
			}
		})
	}
	_, err := client.AddPosition(ctx, &pb.AddPositionRequest{TripId: id.String(), Coordinates: pt})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("missing timestamp: %v", err)
	}
	_, err = client.GetTrip(ctx, &pb.GetTripRequest{TripId: "invalid"})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("invalid ID: %v", err)
	}
}

func TestTripTimestamps(t *testing.T) {
	zero := time.Time{}
	at := time.Now().UTC()
	trip := convert.TripMessage(&domain.Trip{LastPositionAt: &zero, FinishedAt: &at, Status: domain.StatusCompleted})
	if trip.GetStartedAt() != nil || trip.GetLastPositionAt() != nil || !trip.GetFinishedAt().AsTime().Equal(at) || trip.GetStatus() != pb.TripStatus_TRIP_STATUS_COMPLETED {
		t.Fatalf("timestamp or status conversion: %v", trip)
	}
}

func TestCreatePresence(t *testing.T) {
	c := NewMockcreator(gomock.NewController(t))
	client := dial(t, New(c, nil, nil, nil, nil, positions.New(1), time.Second))
	zero := 0.0
	point := &pb.Coordinates{Latitude: &zero, Longitude: &zero}
	req := &pb.CreateTripRequest{UserId: uuid.NewString(), DriverId: uuid.NewString(), StartPoint: point, EndPoint: point}
	if _, err := client.CreateTrip(t.Context(), req); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("missing price: %v", err)
	}
	price := int64(0)
	req.Price = &price
	req.StartPoint = &pb.Coordinates{Latitude: &zero}
	if _, err := client.CreateTrip(t.Context(), req); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("missing longitude: %v", err)
	}
	req.StartPoint = point
	c.EXPECT().CreateTrip(gomock.Any(), gomock.Any()).Return(&domain.Trip{}, nil)
	if _, err := client.CreateTrip(t.Context(), req); err != nil {
		t.Fatalf("explicit zeros: %v", err)
	}
}

func TestListPositionsTimeRange(t *testing.T) {
	id := uuid.New()
	from := time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)
	to := from.Add(2 * time.Minute)
	points := []position.Position{
		{ID: 1, RecordedAt: from.Add(-time.Second)},
		{ID: 2, RecordedAt: from},
		{ID: 3, RecordedAt: from.Add(time.Minute)},
		{ID: 4, RecordedAt: to},
		{ID: 5, RecordedAt: to.Add(time.Second)},
	}
	start, end := timestamppb.New(from), timestamppb.New(to)

	for _, tc := range []struct {
		name     string
		from, to *timestamppb.Timestamp
		wantIDs  []int64
	}{
		{"both bounds inclusive", start, end, []int64{2, 3, 4}},
		{"only lower bound", start, nil, []int64{2, 3, 4, 5}},
		{"only upper bound", nil, end, []int64{1, 2, 3, 4}},
		{"equal bounds include the matching point", start, start, []int64{2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			list := NewMockpositionLister(gomock.NewController(t))
			list.EXPECT().List(gomock.Any(), id).Return(points, nil)
			client := dial(t, New(nil, nil, nil, nil, list, nil, 0))
			resp, err := client.ListPositions(t.Context(), &pb.ListPositionsRequest{TripId: id.String(), From: tc.from, To: tc.to})
			if err != nil {
				t.Fatal(err)
			}
			ids := make([]int64, 0, len(resp.Positions))
			for _, point := range resp.Positions {
				ids = append(ids, point.GetId())
			}
			if !slices.Equal(ids, tc.wantIDs) {
				t.Errorf("position IDs = %v, want %v", ids, tc.wantIDs)
			}
		})
	}

	t.Run("reversed range", func(t *testing.T) {
		list := NewMockpositionLister(gomock.NewController(t))
		client := dial(t, New(nil, nil, nil, nil, list, nil, 0))
		_, err := client.ListPositions(t.Context(), &pb.ListPositionsRequest{TripId: id.String(), From: end, To: start})
		if status.Code(err) != codes.InvalidArgument {
			t.Fatalf("reversed range: got %v, want InvalidArgument", err)
		}
	})
}
