package container

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/twmb/franz-go/pkg/kgo"
	"google.golang.org/grpc"

	"github.com/makkssik/template/internal/config"
	"github.com/makkssik/template/internal/consumer/tripcommands"
	domain "github.com/makkssik/template/internal/domain/trip"
	rpc "github.com/makkssik/template/internal/grpc"
	triprpc "github.com/makkssik/template/internal/grpc/trip"
	transport "github.com/makkssik/template/internal/http"
	healthhandler "github.com/makkssik/template/internal/http/health"
	"github.com/makkssik/template/internal/http/middleware"
	positionhandler "github.com/makkssik/template/internal/http/position/create"
	listhandler "github.com/makkssik/template/internal/http/position/list"
	readyhandler "github.com/makkssik/template/internal/http/ready"
	createhandler "github.com/makkssik/template/internal/http/trip/create"
	finishhandler "github.com/makkssik/template/internal/http/trip/finish"
	gethandler "github.com/makkssik/template/internal/http/trip/get"
	"github.com/makkssik/template/internal/infra/cache"
	"github.com/makkssik/template/internal/infra/kafka"
	"github.com/makkssik/template/internal/infra/postgres"
	"github.com/makkssik/template/internal/infra/retry"
	"github.com/makkssik/template/internal/infra/telemetry"
	"github.com/makkssik/template/internal/repository/history"
	"github.com/makkssik/template/internal/repository/trip"
	streams "github.com/makkssik/template/internal/stream/positions"
	"github.com/makkssik/template/internal/usecase/checkup"
	"github.com/makkssik/template/internal/usecase/route"
	"github.com/makkssik/template/internal/usecase/trip/create"
	"github.com/makkssik/template/internal/usecase/trip/finish"
	"github.com/makkssik/template/internal/usecase/trip/get"
	"github.com/makkssik/template/internal/worker/positions"
)

type Application struct {
	Trips        *cache.Cache
	Producer     *kafka.Producer
	Positions    *positions.Worker
	Streams      *streams.Hub
	Push         pushGateway
	GRPC         *grpc.Server
	GRPCListener net.Listener
	Kafka        *kgo.Client
	Consumer     *kafka.Consumer
	Telemetry    *telemetry.Telemetry
	Logger       *slog.Logger
	Pool         *pgxpool.Pool
	Server       *http.Server
}

func New(ctx context.Context, cfg config.Config) (app *Application, err error) {
	var lc net.ListenConfig
	listener, err := lc.Listen(ctx, "tcp", cfg.GRPCAddr)
	if err != nil {
		return nil, fmt.Errorf("listen gRPC: %w", err)
	}
	defer func() {
		if err != nil {
			_ = listener.Close()
		}
	}()

	var level slog.Level
	if err := level.UnmarshalText([]byte(cfg.LogLevel)); err != nil {
		return nil, err
	}
	logger := telemetry.NewLogger(level, cfg.OTELServiceName)
	signals, err := telemetry.New(ctx, cfg.OTELProtocol, cfg.OTELServiceName, logger)
	if err != nil {
		return nil, err
	}
	var pool *pgxpool.Pool
	defer func() {
		if err == nil {
			return
		}
		err = errors.Join(err, shutdownTelemetry(ctx, cfg, signals))
		if pool != nil {
			pool.Close()
		}
	}()

	tracer, err := telemetry.NewDatabaseTracer(signals.Tracer, signals.Meter)
	if err != nil {
		return nil, err
	}
	poolConfig, err := postgres.NewPoolConfig(cfg, tracer)
	if err != nil {
		return nil, err
	}
	pool, err = pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		return nil, fmt.Errorf("create database pool: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, cfg.DatabaseQueryTimeout)
	err = pool.Ping(pingCtx)
	cancel()
	if err != nil {
		pool.Close()
		pool = nil
		return nil, fmt.Errorf("ping database: %w", err)
	}

	trips := trip.NewPostgresqlRepository(pool, cfg.DatabaseQueryTimeout)
	historyRepo := history.NewPostgresqlRepository(pool, cfg.DatabaseQueryTimeout)
	tx := postgres.NewTxManager(pool, cfg.DatabaseQueryTimeout)

	tripMeter := signals.Meter.Meter("trip-service/trips")
	events, err := telemetry.NewTripEvents(logger, tripMeter)
	if err != nil {
		return nil, err
	}
	if err := telemetry.RegisterActiveTrips(tripMeter, trips.CountActive); err != nil {
		return nil, err
	}
	metrics, err := middleware.NewMetrics(signals.Meter.Meter("trip-service/http"))
	if err != nil {
		return nil, err
	}

	cached, err := cache.New(trips, cfg.Cache, tripMeter)
	if err != nil {
		return nil, err
	}
	policy, err := retry.New(cfg.Retry, signals.Meter.Meter("trip-service/retry"), logger)
	if err != nil {
		return nil, err
	}
	createTrip := create.New(trips, historyRepo, tx, creationEvents{events, cached})
	getTrip := get.New(cached)
	broker, err := kafka.NewClient(cfg.Brokers, cfg.BrokerTimeout)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			broker.CloseAllowingRebalance()
		}
	}()
	messaging := signals.Meter.Meter("trip-service/kafka")
	producer, err := kafka.NewProducer(broker, cfg.EventsTopic, cfg.BrokerTimeout, messaging, logger, signals.Tracer.Tracer("trip-service/kafka"), policy)
	if err != nil {
		return nil, err
	}
	commands, err := tripcommands.New(create.Commands{Trips: createTrip, Inbox: trips}, producer, cfg.DLQTopic, logger, messaging)
	if err != nil {
		return nil, err
	}
	consumer, err := kafka.NewConsumer(broker, commands, cfg.Group, cfg.CommandsTopic, cfg.BrokerTimeout, messaging, logger, signals.Tracer.Tracer("trip-service/kafka"))
	if err != nil {
		return nil, err
	}
	hub := streams.New(cfg.StreamBuffer)
	defer func() {
		if err != nil {
			consumer.Close()
		}
	}()
	checkupService := checkup.NewService(checkup.ServiceCfg{
		Database:     pool,
		QueryTimeout: cfg.DatabaseQueryTimeout,
	})

	createHandler := createhandler.New(createTrip, logger)
	getHandler := gethandler.New(getTrip, logger)

	healthHandler := healthhandler.New(logger)
	readyHandler := readyhandler.New(checkupService, logger)
	positionComponents, err := buildPositions(cfg, pool, signals, logger, hub, cached, policy)
	if err != nil {
		return nil, err
	}
	finishTrip := finish.New(trips, historyRepo, tx, completionEvents{
		metrics:  events,
		producer: producer,
		hub:      hub,
		cache:    cached,
		worker:   positionComponents.worker,
	})
	updates := route.New(positionComponents.add, finishTrip)
	service := triprpc.New(createTrip, getTrip, updates, updates, positionComponents.list, hub, cfg.ShutdownTimeout)
	grpcServer, err := rpc.New(ctx, service, logger, signals.Meter.Meter("trip-service/grpc"), signals.Tracer.Tracer("trip-service/grpc"))
	if err != nil {
		positionComponents.push.Close()
		return nil, err
	}
	implementation := transport.New(transport.ImplementationCfg{
		CreateHandler:  createHandler,
		GetHandler:     getHandler,
		FinishHandler:  finishhandler.New(updates, logger),
		HealthHandler:  healthHandler,
		ReadyHandler:   readyHandler,
		PositionCreate: positionhandler.New(updates, logger),
		PositionList:   listhandler.New(positionComponents.list, logger),
	})
	return &Application{
		Trips:    cached,
		Producer: producer,
		Streams:  hub, GRPC: grpcServer, GRPCListener: listener, Kafka: broker, Consumer: consumer,
		Positions: positionComponents.worker,
		Push:      positionComponents.push,
		Pool:      pool,
		Server:    transport.NewServer(cfg, implementation, logger, signals.Tracer, metrics),
		Telemetry: signals,
		Logger:    logger,
	}, nil
}

func shutdownTelemetry(ctx context.Context, cfg config.Config, signals *telemetry.Telemetry) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cfg.ShutdownTimeout)
	defer cancel()
	return signals.Shutdown(ctx)
}

type creationEvents struct {
	metrics *telemetry.TripEvents
	cache   *cache.Cache
}

func (e creationEvents) Created(ctx context.Context, id uuid.UUID) {
	e.cache.Invalidate(id)
	e.metrics.Created(ctx, id)
}

//go:generate go tool mockgen -source container.go -destination canceler_mock_test.go -package container
type positionCanceler interface {
	Cancel(context.Context, uuid.UUID)
}

type completionEvents struct {
	worker   positionCanceler
	metrics  *telemetry.TripEvents
	producer *kafka.Producer
	hub      *streams.Hub
	cache    *cache.Cache
}

func (e completionEvents) Completed(ctx context.Context, t domain.Trip) {
	e.cache.Invalidate(t.TripID)
	e.worker.Cancel(ctx, t.TripID)
	e.hub.Finish(t.TripID)
	e.metrics.Completed(ctx, t.TripID)
	e.producer.Completed(ctx, t)
}
