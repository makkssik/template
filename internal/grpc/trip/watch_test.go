package trip

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/goleak"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/makkssik/template/internal/domain/position"
	domain "github.com/makkssik/template/internal/domain/trip"
	pb "github.com/makkssik/template/internal/generated/trip/v1"
	streams "github.com/makkssik/template/internal/stream/positions"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func TestWatchLifecycle(t *testing.T) {
	id := uuid.New()
	hub := streams.New(4)
	g := NewMockgetter(gomock.NewController(t))
	g.EXPECT().GetTrip(gomock.Any(), id).Return(&domain.Trip{Status: domain.StatusActive}, nil).AnyTimes()
	client := dial(t, New(nil, g, nil, nil, nil, hub, time.Second))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	subscribe := func(ctx context.Context) pb.TripService_WatchTripPositionsClient {
		t.Helper()
		stream, err := client.WatchTripPositions(ctx, &pb.WatchTripPositionsRequest{TripId: id.String()})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := stream.Header(); err != nil {
			t.Fatal(err)
		}
		return stream
	}
	first, second := subscribe(ctx), subscribe(ctx)
	detached, leave := context.WithCancel(ctx)
	third := subscribe(detached)
	leave()
	if _, err := third.Recv(); status.Code(err) != codes.Canceled {
		t.Fatalf("disconnect: %v", err)
	}
	hub.Publish(position.Position{TripID: id, ID: 1})
	hub.Finish(id)
	for _, s := range []pb.TripService_WatchTripPositionsClient{first, second} {
		p, err := s.Recv()
		if err != nil || p.GetId() != 1 {
			t.Fatalf("position: %v %v", p, err)
		}
		if _, err = s.Recv(); !errors.Is(err, io.EOF) {
			t.Fatalf("finish: %v", err)
		}
	}
	last := subscribe(ctx)
	hub.Close()
	if _, err := last.Recv(); !errors.Is(err, io.EOF) {
		t.Fatalf("shutdown: %v", err)
	}
}

type stalledStream struct {
	pb.TripService_WatchTripPositionsServer
	ctx                      context.Context
	ready, blocked, returned chan struct{}
}

func (s stalledStream) Context() context.Context     { return s.ctx }
func (s stalledStream) SendHeader(metadata.MD) error { close(s.ready); return nil }
func (s stalledStream) Send(*pb.Position) error {
	close(s.blocked)
	<-s.ctx.Done()
	close(s.returned)
	return s.ctx.Err()
}

func TestSlowSubscriber(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	id := uuid.New()
	g := NewMockgetter(gomock.NewController(t))
	g.EXPECT().GetTrip(gomock.Any(), id).Return(&domain.Trip{Status: domain.StatusActive}, nil)
	hub := streams.New(1)
	svc := New(nil, g, nil, nil, nil, hub, time.Second)
	slow := stalledStream{ctx: ctx, ready: make(chan struct{}), blocked: make(chan struct{}), returned: make(chan struct{})}
	result := make(chan error, 1)
	go func() { result <- svc.WatchTripPositions(&pb.WatchTripPositionsRequest{TripId: id.String()}, slow) }()
	wait := func(ch <-chan struct{}) {
		t.Helper()
		select {
		case <-ch:
		case <-ctx.Done():
			t.Fatal("timed out")
		}
	}
	wait(slow.ready)
	fast, leave := hub.Subscribe(id)
	defer leave()
	for i := int64(1); i <= 3; i++ {
		hub.Publish(position.Position{TripID: id, ID: i})
		select {
		case p := <-fast.Points():
			if p.ID != i {
				t.Fatalf("unexpected position %d", p.ID)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		if i == 1 {
			wait(slow.blocked)
		}
	}
	select {
	case err := <-result:
		if status.Code(err) != codes.ResourceExhausted {
			t.Fatalf("slow stream: %v", err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	cancel()
	select {
	case <-slow.returned:
	case <-time.After(time.Second):
		t.Fatal("sender leaked")
	}
}
