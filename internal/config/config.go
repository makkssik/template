package config

import (
	"fmt"
	"math"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/ilyakaznacheev/cleanenv"
)

type Retry struct {
	MaxAttempts int           `env:"PUSH_RETRY_MAX_ATTEMPTS" env-default:"3" validate:"gt=0"`
	Initial     time.Duration `env:"PUSH_BACKOFF_INITIAL" env-default:"100ms" validate:"gt=0"`
	Max         time.Duration `env:"PUSH_BACKOFF_MAX" env-default:"2s" validate:"gtefield=Initial"`
	Multiplier  float64       `env:"PUSH_BACKOFF_MULTIPLIER" env-default:"2" validate:"gt=1"`
	Jitter      float64       `env:"PUSH_BACKOFF_JITTER" env-default:"0.2" validate:"gt=0,lte=1"`
}

type PushGuard struct {
	RPS       int           `env:"PUSH_RATE_LIMIT_RPS" env-default:"20" validate:"gt=0"`
	Burst     int           `env:"PUSH_RATE_LIMIT_BURST" env-default:"40" validate:"gt=0"`
	Failures  int           `env:"PUSH_BREAKER_FAILURES" env-default:"5" validate:"gt=0"`
	Cooldown  time.Duration `env:"PUSH_BREAKER_COOLDOWN" env-default:"5s" validate:"gt=0"`
	Successes int           `env:"PUSH_BREAKER_SUCCESSES" env-default:"2" validate:"gt=0"`
}

type Cache struct {
	TTL        time.Duration `env:"CACHE_TTL" env-default:"30s" validate:"gt=0"`
	Shards     int           `env:"CACHE_SHARDS" env-default:"16" validate:"gt=0"`
	MaxEntries int           `env:"CACHE_MAX_ENTRIES" env-default:"10000" validate:"gtefield=Shards"`
}

type Config struct {
	Retry     Retry
	PushGuard PushGuard
	Cache     Cache

	StreamBuffer  int           `env:"POSITION_STREAM_BUFFER" env-default:"32" validate:"gt=0"`
	GRPCAddr      string        `env:"GRPC_ADDR" env-default:":9091" validate:"required"`
	PushTransport string        `env:"PUSH_TRANSPORT" env-default:"grpc" validate:"oneof=http grpc"`
	PushGRPCAddr  string        `env:"PUSH_GRPC_ADDR" validate:"required_if=PushTransport grpc"`
	Brokers       []string      `env:"BROKER_BROKERS" env-required:"true" env-separator:"," validate:"required,min=1,dive,required"`
	EventsTopic   string        `env:"TRIP_EVENTS_TOPIC" env-default:"trip.events.v1" validate:"required"`
	CommandsTopic string        `env:"TRIP_COMMANDS_TOPIC" env-default:"trip.commands.v1" validate:"required"`
	DLQTopic      string        `env:"TRIP_COMMANDS_DLQ_TOPIC" env-default:"trip.commands.v1.dlq" validate:"required,nefield=CommandsTopic"`
	Group         string        `env:"CONSUMER_GROUP" env-default:"trip-service" validate:"required"`
	BrokerTimeout time.Duration `env:"BROKER_TIMEOUT" env-default:"3s" validate:"gt=0"`

	PositionCheckInterval time.Duration `env:"POSITION_CHECK_INTERVAL" env-default:"30s" validate:"gt=0"`
	PositionStaleAfter    time.Duration `env:"POSITION_STALE_AFTER" env-default:"60s" validate:"gt=0"`
	PositionWorkers       int           `env:"POSITION_WORKERS" env-default:"4" validate:"gt=0"`
	PositionQueueSize     int           `env:"POSITION_QUEUE_SIZE" env-default:"100" validate:"gt=0"`
	PositionBatchSize     int           `env:"POSITION_SCAN_BATCH_SIZE" env-default:"100" validate:"gt=0"`
	PushHTTPURL           string        `env:"PUSH_HTTP_URL" validate:"required_if=PushTransport http,omitempty,http_url"`
	PushRequestTimeout    time.Duration `env:"PUSH_REQUEST_TIMEOUT" env-default:"1s" validate:"gt=0"`
	PushKeepAlive         time.Duration `env:"PUSH_KEEP_ALIVE" env-default:"30s" validate:"gt=0"`
	PushIdleConnTimeout   time.Duration `env:"PUSH_IDLE_CONN_TIMEOUT" env-default:"90s" validate:"gt=0"`

	OTELServiceName string `env:"OTEL_SERVICE_NAME" env-required:"true" validate:"required"`
	OTELEndpoint    string `env:"OTEL_EXPORTER_OTLP_ENDPOINT" env-required:"true" validate:"required"`
	OTELProtocol    string `env:"OTEL_EXPORTER_OTLP_PROTOCOL" env-required:"true" validate:"oneof=grpc http/protobuf"`
	OTELSampler     string `env:"OTEL_TRACES_SAMPLER" env-required:"true" validate:"oneof=always_on always_off traceidratio parentbased_always_on parentbased_always_off parentbased_traceidratio"`

	HTTPAddr                string        `env:"HTTP_ADDR" env-required:"true" validate:"required"`
	HTTPReadTimeout         time.Duration `env:"HTTP_READ_TIMEOUT" env-required:"true" validate:"gt=0"`
	HTTPReadHeaderTimeout   time.Duration `env:"HTTP_READ_HEADER_TIMEOUT" env-required:"true" validate:"gt=0"`
	HTTPWriteTimeout        time.Duration `env:"HTTP_WRITE_TIMEOUT" env-required:"true" validate:"gt=0"`
	HTTPIdleTimeout         time.Duration `env:"HTTP_IDLE_TIMEOUT" env-required:"true" validate:"gt=0"`
	LogLevel                string        `env:"LOG_LEVEL" env-required:"true" validate:"oneof=debug info warn error"`
	ShutdownTimeout         time.Duration `env:"SHUTDOWN_TIMEOUT" env-required:"true" validate:"gt=0"`
	DatabaseURL             string        `env:"DATABASE_URL" env-required:"true" validate:"required"`
	DatabaseMaxConns        int32         `env:"DATABASE_MAX_CONNS" env-required:"true" validate:"gt=0"`
	DatabaseMinConns        int32         `env:"DATABASE_MIN_CONNS" env-required:"true" validate:"gte=0,ltefield=DatabaseMaxConns"`
	DatabaseMaxConnLifetime time.Duration `env:"DATABASE_MAX_CONN_LIFETIME" env-required:"true" validate:"gt=0"`
	DatabaseConnectTimeout  time.Duration `env:"DATABASE_CONNECT_TIMEOUT" env-required:"true" validate:"gt=0"`
	DatabaseQueryTimeout    time.Duration `env:"DATABASE_QUERY_TIMEOUT" env-required:"true" validate:"gt=0"`
}

func Load() (Config, error) {
	var cfg Config
	if err := cleanenv.ReadEnv(&cfg); err != nil {
		return Config{}, fmt.Errorf("read config: %w", err)
	}
	cfg.LogLevel = strings.ToLower(cfg.LogLevel)
	if err := cfg.Validate(); err != nil {
		return Config{}, fmt.Errorf("validate config: %w", err)
	}
	return cfg, nil
}

func (c Config) Validate() error {
	for _, address := range append([]string{c.HTTPAddr, c.GRPCAddr}, c.Brokers...) {
		if err := validateAddress(address); err != nil {
			return err
		}
	}
	if c.PushTransport == "grpc" {
		if err := validateAddress(c.PushGRPCAddr); err != nil {
			return err
		}
	}
	c.DatabaseURL = strings.TrimSpace(c.DatabaseURL)
	c.LogLevel = strings.ToLower(c.LogLevel)
	if math.IsInf(c.Retry.Multiplier, 0) {
		return fmt.Errorf("PUSH_BACKOFF_MULTIPLIER must be finite")
	}
	validate := validator.New(validator.WithRequiredStructEnabled())
	return validate.Struct(c)
}

func validateAddress(addr string) error {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("address must have host:port format: %w", err)
	}

	portNumber, err := strconv.Atoi(port)
	if err != nil {
		return fmt.Errorf("address port must be a number: %w", err)
	}
	if portNumber < 1 || portNumber > 65535 {
		return fmt.Errorf("address port must be between 1 and 65535")
	}
	return nil
}
