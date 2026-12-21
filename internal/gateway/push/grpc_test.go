package push

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/metric/noop"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "github.com/makkssik/template/internal/generated/push/v1"
	"github.com/makkssik/template/internal/infra/tracecontext"
)

type pushStub struct {
	pb.UnimplementedPushServiceServer
	requests  chan *pb.SendPushRequest
	responses chan codes.Code
	parents   chan trace.SpanContext
}

func (p *pushStub) SendPush(ctx context.Context, r *pb.SendPushRequest) (*pb.SendPushResponse, error) {
	p.parents <- trace.SpanContextFromContext(tracecontext.Incoming(ctx))
	p.requests <- r
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result := <-p.responses:
		if err := status.Error(result, "stub"); err != nil {
			return nil, err
		}
		return &pb.SendPushResponse{}, nil
	}
}

func TestGRPCPositionRequest(t *testing.T) {
	server := grpc.NewServer()
	stub := &pushStub{
		parents:   make(chan trace.SpanContext, 8),
		requests:  make(chan *pb.SendPushRequest, 8),
		responses: make(chan codes.Code, 1),
	}
	pb.RegisterPushServiceServer(server, stub)
	var lc net.ListenConfig
	listener, err := lc.Listen(t.Context(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = server.Serve(listener) }()
	defer server.Stop()
	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	tracer := sdktrace.NewTracerProvider().Tracer("test")
	ctx, parent := tracer.Start(t.Context(), "caller")
	defer parent.End()
	gw, err := NewGRPC(net.JoinHostPort("localhost", port), time.Second, noop.NewMeterProvider().Meter("test"), tracer)
	if err != nil {
		t.Fatal(err)
	}
	defer gw.Close()
	driver, tripID := uuid.New(), uuid.New()
	ids := map[string]bool{}

	for _, want := range []codes.Code{
		codes.OK,
		codes.Unavailable,
		codes.ResourceExhausted,
		codes.DeadlineExceeded,
	} {
		stub.responses <- want
		err := gw.RequestPosition(ctx, driver, tripID)
		if status.Code(err) != want {
			t.Fatalf("expected %v, got %v", want, err)
		}

		sc := <-stub.parents
		if !sc.IsRemote() ||
			sc.TraceID() != parent.SpanContext().TraceID() ||
			sc.SpanID() == parent.SpanContext().SpanID() {
			t.Fatalf("unexpected push trace context %v", sc)
		}

		r := <-stub.requests
		if _, err := uuid.Parse(r.RequestId); err != nil ||
			ids[r.RequestId] ||
			r.RecipientId != driver.String() ||
			r.Data["trip_id"] != tripID.String() ||
			r.Kind != pb.PushKind_PUSH_KIND_REQUEST_POSITION {
			t.Fatalf("unexpected request %v", r)
		}
		ids[r.RequestId] = true
	}

	gw.timeout = 25 * time.Millisecond
	if err := gw.RequestPosition(t.Context(), driver, tripID); status.Code(err) != codes.DeadlineExceeded {
		t.Fatalf("timeout: %v", err)
	}
}
