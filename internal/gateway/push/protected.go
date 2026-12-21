package push

import (
	"context"
	"errors"
	"math"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/makkssik/template/internal/config"
	"github.com/makkssik/template/internal/infra/retry"
)

var (
	errThrottled = errors.New("push rate limit exceeded")
	errOpen      = errors.New("push circuit open")
)

const (
	closed    = "closed"
	open      = "open"
	halfOpen  = "half-open"
	operation = "push"
)

//go:generate go tool mockgen -source protected.go -destination client_mock_test.go -package push
type client interface {
	RequestPosition(context.Context, uuid.UUID, uuid.UUID) error
	Close()
}

type Protected struct {
	client
	policy                 *retry.Policy
	cfg                    config.PushGuard
	decisions, transitions metric.Int64Counter

	mu                  sync.Mutex
	tokens              float64
	refilled            time.Time
	state               string
	generation          uint64
	opened              chan struct{}
	reopenAt            time.Time
	failures, successes int
	probing             bool
}

func Protect(gateway client, cfg config.PushGuard, policy *retry.Policy, meter metric.Meter) (*Protected, error) {
	decisions, err := meter.Int64Counter("tripgo.ratelimit.decisions")
	if err != nil {
		return nil, err
	}
	transitions, err := meter.Int64Counter("tripgo.breaker.transitions")
	if err != nil {
		return nil, err
	}
	return &Protected{
		client:      gateway,
		cfg:         cfg,
		policy:      policy,
		decisions:   decisions,
		transitions: transitions,
		tokens:      float64(cfg.Burst),
		refilled:    time.Now(),
		state:       closed,
		opened:      make(chan struct{}),
	}, nil
}

func (p *Protected) RequestPosition(ctx context.Context, driverID, tripID uuid.UUID) error {
	p.mu.Lock()
	opened := p.opened
	p.mu.Unlock()

	return p.policy.DoUntil(ctx, operation, opened, p.canRetry, func(ctx context.Context) error {
		generation, err := p.allow(ctx)
		if err != nil {
			return err
		}
		err = p.client.RequestPosition(ctx, driverID, tripID)
		p.observe(ctx, generation, err)
		return err
	})
}

func (p *Protected) canRetry(err error) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state == closed && retryPush(err)
}

func retryPush(err error) bool {
	var response *StatusError
	if errors.As(err, &response) {
		return response.Status == 429 || response.Status >= 500 && response.Status < 600
	}
	switch status.Code(err) {
	case codes.Unavailable, codes.ResourceExhausted, codes.DeadlineExceeded:
		return true
	default:
		return retry.Timeout(err)
	}
}

func (p *Protected) allow(ctx context.Context) (uint64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	if p.state == open && !now.Before(p.reopenAt) {
		p.transition(ctx, halfOpen)
	}
	if p.state == open || p.probing {
		return 0, errOpen
	}

	// Пополняем бак при обращении. Дробная часть токена остаётся до следующего вызова.
	p.tokens = math.Min(float64(p.cfg.Burst), p.tokens+now.Sub(p.refilled).Seconds()*float64(p.cfg.RPS))
	p.refilled = now
	if p.tokens < 1 {
		p.record(ctx, "throttled")
		return 0, errThrottled
	}
	p.tokens--
	p.record(ctx, "allowed")
	p.probing = p.state == halfOpen
	return p.generation, nil
}

func (p *Protected) record(ctx context.Context, result string) {
	p.decisions.Add(ctx, 1, metric.WithAttributes(attribute.String("operation", operation), attribute.String("result", result)))
}

func (p *Protected) observe(ctx context.Context, generation uint64, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	// Поздний ответ от старого состояния не должен закрыть уже открытый breaker.
	if generation != p.generation {
		return
	}
	p.probing = false
	if errors.Is(ctx.Err(), context.Canceled) {
		return
	}
	if err != nil && (p.state == halfOpen || retryPush(err)) {
		p.failures++
		if p.state == halfOpen || p.failures >= p.cfg.Failures {
			p.reopenAt = time.Now().Add(p.cfg.Cooldown)
			p.transition(ctx, open)
		}
		return
	}
	p.failures = 0
	if p.state == halfOpen {
		p.successes++
		if p.successes >= p.cfg.Successes {
			p.transition(ctx, closed)
		}
	}
}

func (p *Protected) transition(ctx context.Context, to string) {
	p.transitions.Add(ctx, 1, metric.WithAttributes(attribute.String("from", p.state), attribute.String("to", to)))
	if to == open {
		// Сразу будим всех, кто уже ждёт повторной попытки.
		close(p.opened)
		p.opened = make(chan struct{})
	}
	p.state = to
	p.failures, p.successes = 0, 0
	p.generation++
}
