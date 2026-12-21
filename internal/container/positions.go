package container

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jonboulle/clockwork"

	"github.com/makkssik/template/internal/config"
	domainposition "github.com/makkssik/template/internal/domain/position"
	"github.com/makkssik/template/internal/gateway/push"
	"github.com/makkssik/template/internal/infra/cache"
	"github.com/makkssik/template/internal/infra/postgres"
	"github.com/makkssik/template/internal/infra/retry"
	"github.com/makkssik/template/internal/infra/telemetry"
	"github.com/makkssik/template/internal/repository/position"
	"github.com/makkssik/template/internal/repository/trip"
	streams "github.com/makkssik/template/internal/stream/positions"
	"github.com/makkssik/template/internal/usecase/position/create"
	"github.com/makkssik/template/internal/usecase/position/list"
	"github.com/makkssik/template/internal/worker/positions"
)

type pushGateway interface {
	RequestPosition(context.Context, uuid.UUID, uuid.UUID) error
	Close()
}
type positionComponents struct {
	add    *create.Usecase
	list   *list.Usecase
	worker *positions.Worker
	push   pushGateway
}

func buildPositions(cfg config.Config, pool *pgxpool.Pool, signals *telemetry.Telemetry, logger *slog.Logger, hub *streams.Hub, cached *cache.Cache, policy *retry.Policy) (positionComponents, error) {
	meter := signals.Meter.Meter("trip-service/positions")
	metrics, err := positions.NewMetrics(meter)
	if err != nil {
		return positionComponents{}, err
	}
	events, err := telemetry.NewPositionEvents(meter, logger)
	if err != nil {
		return positionComponents{}, err
	}
	transport, err := buildPush(cfg, signals)
	if err != nil {
		return positionComponents{}, err
	}
	gateway, err := push.Protect(transport, cfg.PushGuard, policy, meter)
	if err != nil {
		transport.Close()
		return positionComponents{}, err
	}
	trips := trip.NewPostgresqlRepository(pool, cfg.DatabaseQueryTimeout)
	repo := position.NewPostgresqlRepository(pool, cfg.DatabaseQueryTimeout)
	worker, err := positions.New(positions.Config{Interval: cfg.PositionCheckInterval, StaleAfter: cfg.PositionStaleAfter, Timeout: cfg.PushRequestTimeout, Workers: cfg.PositionWorkers, QueueSize: cfg.PositionQueueSize, BatchSize: cfg.PositionBatchSize}, trips, gateway, clockwork.NewRealClock(), logger, signals.Tracer.Tracer("trip-service/positions"), metrics)
	if err != nil {
		gateway.Close()
		return positionComponents{}, err
	}
	createPosition := create.New(trips, repo, postgres.NewTxManager(pool, cfg.DatabaseQueryTimeout), worker, positionEvents{events, hub, cached})
	return positionComponents{
		add:    createPosition,
		list:   list.New(trips, repo),
		worker: worker,
		push:   gateway,
	}, nil
}

func buildPush(cfg config.Config, signals *telemetry.Telemetry) (pushGateway, error) {
	// Воркер задаёт общий дедлайн. Оставляем время для повтора при таймауте транспорта.
	attemptTimeout := max(time.Nanosecond, cfg.PushRequestTimeout/time.Duration(cfg.Retry.MaxAttempts))
	if cfg.PushTransport == "grpc" {
		return push.NewGRPC(cfg.PushGRPCAddr, attemptTimeout, signals.Meter.Meter("trip-service/push"), signals.Tracer.Tracer("trip-service/push"))
	}
	return push.New(push.Config{
		URL:             cfg.PushHTTPURL,
		RequestTimeout:  attemptTimeout,
		KeepAlive:       cfg.PushKeepAlive,
		IdleConnTimeout: cfg.PushIdleConnTimeout,
	}, signals.Tracer)
}

type positionEvents struct {
	metrics *telemetry.PositionEvents
	hub     *streams.Hub
	cache   *cache.Cache
}

func (e positionEvents) Saved(ctx context.Context, p domainposition.Position) {
	e.cache.Invalidate(p.TripID)
	e.hub.Publish(p)
	e.metrics.Saved(ctx, p.TripID)
}
