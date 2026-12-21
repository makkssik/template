package retry

import (
	"context"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/metric/noop"
	"go.uber.org/goleak"

	"github.com/makkssik/template/internal/config"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func TestPolicy_Do(t *testing.T) {
	tests := []struct {
		name    string
		in      []error
		want    []time.Duration
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name:    "успех после двух таймаутов",
			in:      []error{context.DeadlineExceeded, context.DeadlineExceeded, nil},
			want:    []time.Duration{0, 100 * time.Millisecond, 300 * time.Millisecond},
			wantErr: assert.NoError,
		},
		{
			name: "постоянная ошибка не повторяется",
			in:   []error{assert.AnError},
			want: []time.Duration{0},
			wantErr: func(t assert.TestingT, err error, args ...any) bool {
				return assert.ErrorIs(t, err, assert.AnError, args...)
			},
		},
		{
			name: "задержка ограничена потолком, число вызовов ограничено",
			in: []error{
				context.DeadlineExceeded,
				context.DeadlineExceeded,
				context.DeadlineExceeded,
				context.DeadlineExceeded,
			},
			want: []time.Duration{0, 100 * time.Millisecond, 300 * time.Millisecond, 550 * time.Millisecond},
			wantErr: func(t assert.TestingT, err error, args ...any) bool {
				return assert.ErrorIs(t, err, context.DeadlineExceeded, args...)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cfg := config.Retry{
					MaxAttempts: 4,
					Initial:     100 * time.Millisecond,
					Multiplier:  2,
					Max:         250 * time.Millisecond,
				}
				policy, err := New(cfg, noop.NewMeterProvider().Meter("test"), slog.New(slog.DiscardHandler))
				require.NoError(t, err)
				start := time.Now()
				var got []time.Duration
				err = policy.Do(t.Context(), "test", Timeout, func(context.Context) error {
					got = append(got, time.Since(start))
					require.LessOrEqual(t, len(got), len(tt.in))
					return tt.in[len(got)-1]
				})
				tt.wantErr(t, err)
				assert.Equal(t, tt.want, got)
			})
		})
	}
}

func TestPolicy_CancelBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := config.Retry{
			MaxAttempts: 2,
			Initial:     time.Hour,
			Max:         time.Hour,
			Multiplier:  2,
		}
		policy, err := New(cfg, noop.NewMeterProvider().Meter("test"), slog.New(slog.DiscardHandler))
		require.NoError(t, err)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		start := time.Now()
		done := make(chan error, 1)
		calls := 0
		go func() {
			done <- policy.Do(ctx, "test", Timeout, func(context.Context) error {
				calls++
				return context.DeadlineExceeded
			})
		}()
		synctest.Wait()
		cancel()
		assert.ErrorIs(t, <-done, context.Canceled)
		assert.Equal(t, 1, calls)
		assert.Equal(t, start, time.Now())
	})
}

func TestPolicy_Jitter(t *testing.T) {
	policy := Policy{cfg: config.Retry{
		Initial:    time.Second,
		Max:        5 * time.Second,
		Multiplier: 2,
		Jitter:     0.2,
	}}
	assert.Equal(t, 1600*time.Millisecond, policy.delay(1, assert.AnError, 0))
	assert.Equal(t, 2*time.Second, policy.delay(1, assert.AnError, 0.5))
	assert.Equal(t, 2400*time.Millisecond, policy.delay(1, assert.AnError, 1))
	assert.Equal(t, 5*time.Second, policy.delay(10, assert.AnError, 1))
}

func TestPolicy_Deadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := config.Retry{
			MaxAttempts: 3,
			Initial:     time.Second,
			Max:         time.Second,
			Multiplier:  2,
		}
		policy, err := New(cfg, noop.NewMeterProvider().Meter("test"), slog.New(slog.DiscardHandler))
		require.NoError(t, err)
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		start := time.Now()
		calls := 0
		err = policy.Do(ctx, "test", Timeout, func(ctx context.Context) error {
			calls++
			if calls == 1 {
				return context.DeadlineExceeded
			}
			<-ctx.Done()
			return ctx.Err()
		})
		assert.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Equal(t, 2, calls)
		assert.Equal(t, 2*time.Second, time.Since(start))
	})
}
