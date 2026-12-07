package grpc

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/test/bufconn"

	pb "github.com/makkssik/template/internal/generated/trip/v1"
)

func TestGracefulStopWithHealthWatch(t *testing.T) {
	lifetime, stop := context.WithCancel(t.Context())
	defer stop()
	server, err := New(lifetime, pb.UnimplementedTripServiceServer{}, slog.New(slog.DiscardHandler), noop.NewMeterProvider().Meter("test"), tracenoop.NewTracerProvider().Tracer("test"))
	if err != nil {
		t.Fatal(err)
	}
	listener := bufconn.Listen(1 << 20)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///health", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	client := healthpb.NewHealthClient(conn)
	stream, err := client.Watch(ctx, &healthpb.HealthCheckRequest{})
	if err != nil {
		t.Fatal(err)
	}
	checkStatus := func(want healthpb.HealthCheckResponse_ServingStatus) {
		t.Helper()
		response, err := stream.Recv()
		if err != nil || response.GetStatus() != want {
			t.Fatalf("expected %s, received %v (%v)", want, response, err)
		}
	}
	checkStatus(healthpb.HealthCheckResponse_SERVING)
	stop()
	done := make(chan struct{})
	go func() { server.GracefulStop(); close(done) }()
	checkStatus(healthpb.HealthCheckResponse_NOT_SERVING)
	if _, err := stream.Recv(); !errors.Is(err, io.EOF) {
		t.Fatalf("health stream end: %v", err)
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("GracefulStop did not complete")
	}
}
