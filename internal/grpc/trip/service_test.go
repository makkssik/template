package trip

import (
	"context"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	domain "github.com/makkssik/template/internal/domain/trip"
	pb "github.com/makkssik/template/internal/generated/trip/v1"
	transport "github.com/makkssik/template/internal/grpc"
)

func dial(t *testing.T, svc *Service) pb.TripServiceClient {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	srv, err := transport.New(t.Context(), svc, slog.New(slog.DiscardHandler),
		noop.NewMeterProvider().Meter("test"), tracenoop.NewTracerProvider().Tracer("test"))
	require.NoError(t, err)
	go func() { _ = srv.Serve(listener) }()
	t.Cleanup(srv.Stop)
	conn, err := grpc.NewClient("passthrough:///test",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return pb.NewTripServiceClient(conn)
}

func rpcContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func activeTrip() *domain.Trip {
	return &domain.Trip{
		TripID: uuid.New(), UserID: uuid.New(), DriverID: uuid.New(),
		StartPoint: domain.Coordinates{Latitude: 59, Longitude: 30},
		EndPoint:   domain.Coordinates{Latitude: 60, Longitude: 31},
		Status:     domain.StatusActive, Price: 125,
		StartedAt: time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC),
	}
}

// По заданию ЛР4 (§7) каждый метод проверяется со всеми пятью кодами ошибок.
const (
	invalidRequestCase = "ошибка валидации"
	notFoundCase       = "поездка не найдена"
	driverBusyCase     = "водитель занят"
	completedCase      = "поездка уже завершена"
	internalErrorCase  = "внутренняя ошибка скрыта от клиента"
)

func invalidRequest() error {
	return &domain.ValidationError{Field: "request", Detail: "invalid"}
}

func wantCode(code codes.Code) assert.ErrorAssertionFunc {
	return func(t assert.TestingT, err error, args ...any) bool {
		return assert.Equal(t, code, status.Code(err), args...)
	}
}

func wantInternalError(t assert.TestingT, err error, args ...any) bool {
	return assert.Equal(t, codes.Internal, status.Code(err), args...) &&
		assert.Equal(t, "internal error", status.Convert(err).Message())
}

func expectedTrip(trip *domain.Trip) *pb.Trip {
	return &pb.Trip{
		Id:         trip.TripID.String(),
		UserId:     trip.UserID.String(),
		DriverId:   trip.DriverID.String(),
		StartPoint: &pb.Coordinates{Latitude: proto.Float64(59), Longitude: proto.Float64(30)},
		EndPoint:   &pb.Coordinates{Latitude: proto.Float64(60), Longitude: proto.Float64(31)},
		Status:     pb.TripStatus_TRIP_STATUS_ACTIVE,
		Price:      125,
		StartedAt:  timestamppb.New(trip.StartedAt),
	}
}
