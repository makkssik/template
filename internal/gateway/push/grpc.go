package push

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	otelcodes "go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	pb "github.com/makkssik/template/internal/generated/push/v1"
	"github.com/makkssik/template/internal/infra/tracecontext"
)

type GRPCGateway struct {
	conn     *grpc.ClientConn
	client   pb.PushServiceClient
	timeout  time.Duration
	duration metric.Float64Histogram
	tracer   trace.Tracer
}

func NewGRPC(addr string, timeout time.Duration, meter metric.Meter, tracer trace.Tracer) (*GRPCGateway, error) {
	duration, err := meter.Float64Histogram("rpc.client.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, err
	}

	conn, err := grpc.NewClient(
		"passthrough:///"+addr,
		grpc.WithNoProxy(),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		return nil, err
	}

	return &GRPCGateway{
		conn:     conn,
		client:   pb.NewPushServiceClient(conn),
		timeout:  timeout,
		duration: duration,
		tracer:   tracer,
	}, nil
}

func (g *GRPCGateway) RequestPosition(ctx context.Context, driverID, tripID uuid.UUID) error {
	ctx, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()

	method := pb.PushService_SendPush_FullMethodName
	ctx, span := g.tracer.Start(ctx, method, trace.WithSpanKind(trace.SpanKindClient))
	defer span.End()

	req := &pb.SendPushRequest{
		RequestId:   uuid.NewString(),
		RecipientId: driverID.String(),
		Kind:        pb.PushKind_PUSH_KIND_REQUEST_POSITION,
		Data:        map[string]string{"trip_id": tripID.String()},
	}
	start := time.Now()
	_, err := g.client.SendPush(tracecontext.Outgoing(ctx), req)

	code := status.Code(err)
	attrs := []attribute.KeyValue{attribute.String("rpc.method", method), attribute.Int("rpc.grpc.status_code", int(code))}
	g.duration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(attrs...))
	span.SetAttributes(attrs...)
	if code != codes.OK {
		span.SetStatus(otelcodes.Error, code.String())
		return fmt.Errorf("send push (%s): %w", code, err)
	}
	return nil
}

func (g *GRPCGateway) Close() { _ = g.conn.Close() }
