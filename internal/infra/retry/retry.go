package retry

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"math/rand/v2"
	"net"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/makkssik/template/internal/config"
)

type Policy struct {
	cfg      config.Retry
	attempts metric.Int64Counter
	log      *slog.Logger
}

func New(cfg config.Retry, meter metric.Meter, logger *slog.Logger) (*Policy, error) {
	attempts, err := meter.Int64Counter("tripgo.retry.attempts")
	if err != nil {
		return nil, err
	}
	return &Policy{cfg: cfg, attempts: attempts, log: logger}, nil
}

func Timeout(err error) bool {
	var networkError net.Error
	return errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &networkError) && networkError.Timeout())
}

func (p *Policy) delay(attempt int, err error, sample float64) time.Duration {
	var server interface{ RetryAfter() (time.Duration, bool) }
	if errors.As(err, &server) {
		if delay, ok := server.RetryAfter(); ok {
			return delay
		}
	}
	base := math.Min(float64(p.cfg.Max), float64(p.cfg.Initial)*math.Pow(p.cfg.Multiplier, float64(attempt)))
	factor := 1 + p.cfg.Jitter*(2*sample-1)
	if base*factor >= float64(p.cfg.Max) {
		return p.cfg.Max
	}
	return time.Duration(base * factor)
}

func (p *Policy) record(ctx context.Context, operation, outcome string) {
	p.attempts.Add(ctx, 1, metric.WithAttributes(attribute.String("operation", operation), attribute.String("outcome", outcome)))
}

// Do shares the caller's deadline across all attempts, including backoff.
func (p *Policy) Do(ctx context.Context, operation string, retryable func(error) bool, call func(context.Context) error) error {
	return p.DoUntil(ctx, operation, nil, retryable, call)
}

// DoUntil returns the last failure if stop interrupts the backoff.
func (p *Policy) DoUntil(ctx context.Context, operation string, stop <-chan struct{}, retryable func(error) bool, call func(context.Context) error) error {
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := call(ctx)
		if err == nil {
			p.record(ctx, operation, "success")
			return nil
		}
		if ctx.Err() != nil {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				p.record(ctx, operation, "exhausted")
			}
			return ctx.Err()
		}
		if !retryable(err) {
			return err
		}
		if attempt+1 >= p.cfg.MaxAttempts {
			p.record(ctx, operation, "exhausted")
			return err
		}
		delay := p.delay(attempt, err, rand.Float64()) // #nosec G404 -- jitter only, no security decision.
		if deadline, ok := ctx.Deadline(); ok && delay >= time.Until(deadline) {
			p.record(ctx, operation, "exhausted")
			return err
		}
		p.log.WarnContext(ctx, "retry outbound call", "operation", operation, "attempt", attempt+2, "delay", delay)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-stop:
			return err
		case <-time.After(delay):
			p.record(ctx, operation, "retry")
		}
	}
}
