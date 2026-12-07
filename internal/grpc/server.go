package grpc

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	otelcodes "go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/reflection"
	"google.golang.org/grpc/status"

	"github.com/makkssik/template/internal/domain/trip"
	pb "github.com/makkssik/template/internal/generated/trip/v1"
	"github.com/makkssik/template/internal/infra/tracecontext"
)

func New(lifetime context.Context, service pb.TripServiceServer, logger *slog.Logger, meter metric.Meter, tracer trace.Tracer) (*grpc.Server, error) {
	duration, err := meter.Float64Histogram("rpc.server.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, err
	}
	interceptors := serverInterceptors{logger: logger, tracer: tracer, duration: duration}
	server := grpc.NewServer(
		grpc.UnaryInterceptor(interceptors.unary),
		grpc.StreamInterceptor(interceptors.stream),
	)
	pb.RegisterTripServiceServer(server, service)
	h := health.NewServer()
	h.SetServingStatus(pb.TripService_ServiceDesc.ServiceName, healthpb.HealthCheckResponse_SERVING)
	healthpb.RegisterHealthServer(server, &healthService{Server: h, lifetime: lifetime})
	reflection.Register(server)
	return server, nil
}

type serverInterceptors struct {
	logger   *slog.Logger
	tracer   trace.Tracer
	duration metric.Float64Histogram
}

func (i serverInterceptors) unary(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
	return i.observe(ctx, info.FullMethod, func(ctx context.Context) (any, error) {
		return next(ctx, req)
	})
}

func (i serverInterceptors) stream(svc any, stream grpc.ServerStream, info *grpc.StreamServerInfo, next grpc.StreamHandler) error {
	_, err := i.observe(stream.Context(), info.FullMethod, func(ctx context.Context) (any, error) {
		return nil, next(svc, &serverStream{ServerStream: stream, ctx: ctx})
	})
	return err
}

func (i serverInterceptors) observe(ctx context.Context, method string, call func(context.Context) (any, error)) (any, error) {
	start := time.Now()
	ctx, span := i.tracer.Start(tracecontext.Incoming(ctx), method, trace.WithSpanKind(trace.SpanKindServer))
	defer span.End()

	response, err := invoke(ctx, call)
	result := rpcError(method, err)
	code := status.Code(result)
	attrs := []attribute.KeyValue{
		attribute.String("rpc.method", method),
		attribute.Int("rpc.grpc.status_code", int(code)),
	}
	i.duration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(attrs...))
	span.SetAttributes(attrs...)
	if err != nil {
		span.SetStatus(otelcodes.Error, code.String())
		span.RecordError(err)
	}

	level := slog.LevelInfo
	if code == codes.Internal {
		level = slog.LevelError
	}
	i.logger.Log(ctx, level, "gRPC request", "method", method, "code", code.String(), "error", err)
	return response, result
}

func invoke(ctx context.Context, call func(context.Context) (any, error)) (response any, err error) {
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("panic: %v\n%s", v, debug.Stack())
		}
	}()
	return call(ctx)
}

type serverStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (s *serverStream) Context() context.Context { return s.ctx }

func rpcError(method string, err error) error {
	if err == nil {
		return nil
	}
	if st, ok := status.FromError(err); ok {
		if !strings.HasPrefix(method, "/"+pb.TripService_ServiceDesc.ServiceName+"/") {
			return st.Err()
		}
		if method == pb.TripService_WatchTripPositions_FullMethodName {
			switch st.Code() {
			case codes.ResourceExhausted, codes.Canceled, codes.DeadlineExceeded:
				return st.Err()
			}
		}
	}

	var invalid *trip.ValidationError
	switch {
	case errors.As(err, &invalid):
		return status.Error(codes.InvalidArgument, invalid.Error())
	case errors.Is(err, trip.ErrTripNotFound):
		return status.Error(codes.NotFound, trip.ErrTripNotFound.Error())
	case errors.Is(err, trip.ErrTripCompleted):
		return status.Error(codes.FailedPrecondition, trip.ErrTripCompleted.Error())
	case errors.Is(err, trip.ErrDriverBusy):
		return status.Error(codes.AlreadyExists, trip.ErrDriverBusy.Error())
	case errors.Is(err, context.Canceled):
		return status.FromContextError(context.Canceled).Err()
	case errors.Is(err, context.DeadlineExceeded):
		return status.FromContextError(context.DeadlineExceeded).Err()
	default:
		return status.Error(codes.Internal, "internal error")
	}
}
