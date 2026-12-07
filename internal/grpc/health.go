package grpc

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
)

type healthService struct {
	*health.Server
	lifetime context.Context
}

type healthWatch struct {
	healthpb.Health_WatchServer
	ctx context.Context
}

func (w healthWatch) Context() context.Context { return w.ctx }

func (h *healthService) Watch(req *healthpb.HealthCheckRequest, stream healthpb.Health_WatchServer) error {
	ctx, cancel := context.WithCancel(stream.Context())
	defer cancel()
	stop := context.AfterFunc(h.lifetime, cancel)
	defer stop()
	err := h.Server.Watch(req, healthWatch{Health_WatchServer: stream, ctx: ctx})
	if h.lifetime.Err() != nil && stream.Context().Err() == nil && status.Code(err) == codes.Canceled {
		return stream.Send(&healthpb.HealthCheckResponse{Status: healthpb.HealthCheckResponse_NOT_SERVING})
	}
	return err
}
