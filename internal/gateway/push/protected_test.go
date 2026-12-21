package push

import (
	"context"
	"log/slog"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.uber.org/goleak"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/makkssik/template/internal/config"
	"github.com/makkssik/template/internal/infra/retry"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func newProtected(t gomock.TestHelper, gateway client, attempts int) *Protected {
	t.Helper()
	meter := noop.NewMeterProvider().Meter("test")
	logger := slog.New(slog.DiscardHandler)
	policy, err := retry.New(config.Retry{
		MaxAttempts: attempts,
		Initial:     time.Second,
		Max:         time.Second,
		Multiplier:  2,
	}, meter, logger)
	if err != nil {
		t.Fatalf("создание политики повторов: %v", err)
	}
	p, err := Protect(gateway, config.PushGuard{
		RPS:       10,
		Burst:     10,
		Failures:  2,
		Cooldown:  5 * time.Second,
		Successes: 2,
	}, policy, meter)
	if err != nil {
		t.Fatalf("создание клиента Push Service: %v", err)
	}
	return p
}

func TestProtected_RequestPosition(t *testing.T) {
	type request struct {
		driverID uuid.UUID
		tripID   uuid.UUID
	}
	driverID := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	tripID := uuid.MustParse("00000000-0000-4000-8000-000000000002")
	input := request{
		driverID: driverID,
		tripID:   tripID,
	}
	badRequest := &StatusError{Status: http.StatusBadRequest}
	invalidArgument := status.Error(codes.InvalidArgument, "bad request")

	tests := []struct {
		name    string
		setup   func(ctrl *gomock.Controller) *Protected
		in      request
		want    time.Duration
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name: "успех с первой попытки",
			setup: func(ctrl *gomock.Controller) *Protected {
				gateway := NewMockclient(ctrl)
				gateway.EXPECT().
					RequestPosition(gomock.Any(), driverID, tripID).
					Return(nil)

				return newProtected(ctrl.T, gateway, 2)
			},
			in:      input,
			want:    0,
			wantErr: assert.NoError,
		},
		{
			name: "HTTP 503, повтор успешен",
			setup: func(ctrl *gomock.Controller) *Protected {
				gateway := NewMockclient(ctrl)
				first := gateway.EXPECT().
					RequestPosition(gomock.Any(), driverID, tripID).
					Return(&StatusError{Status: http.StatusServiceUnavailable})
				gateway.EXPECT().
					RequestPosition(gomock.Any(), driverID, tripID).
					After(first).
					Return(nil)

				return newProtected(ctrl.T, gateway, 2)
			},
			in:      input,
			want:    time.Second,
			wantErr: assert.NoError,
		},
		{
			name: "HTTP 429 с Retry-After в секундах",
			setup: func(ctrl *gomock.Controller) *Protected {
				gateway := NewMockclient(ctrl)
				first := gateway.EXPECT().
					RequestPosition(gomock.Any(), driverID, tripID).
					Return(&StatusError{
						Status:     http.StatusTooManyRequests,
						retryAfter: "2",
					})
				gateway.EXPECT().
					RequestPosition(gomock.Any(), driverID, tripID).
					After(first).
					Return(nil)

				return newProtected(ctrl.T, gateway, 2)
			},
			in:      input,
			want:    2 * time.Second,
			wantErr: assert.NoError,
		},
		{
			name: "HTTP 429 с датой",
			setup: func(ctrl *gomock.Controller) *Protected {
				gateway := NewMockclient(ctrl)
				first := gateway.EXPECT().
					RequestPosition(gomock.Any(), driverID, tripID).
					Return(&StatusError{
						Status:     http.StatusTooManyRequests,
						retryAfter: "Sat, 01 Jan 2000 00:00:03 GMT",
					})
				gateway.EXPECT().
					RequestPosition(gomock.Any(), driverID, tripID).
					After(first).
					Return(nil)

				return newProtected(ctrl.T, gateway, 2)
			},
			in:      input,
			want:    3 * time.Second,
			wantErr: assert.NoError,
		},
		{
			name: "HTTP 429 с некорректным Retry-After использует backoff",
			setup: func(ctrl *gomock.Controller) *Protected {
				gateway := NewMockclient(ctrl)
				first := gateway.EXPECT().
					RequestPosition(gomock.Any(), driverID, tripID).
					Return(&StatusError{
						Status:     http.StatusTooManyRequests,
						retryAfter: "invalid",
					})
				gateway.EXPECT().
					RequestPosition(gomock.Any(), driverID, tripID).
					After(first).
					Return(nil)

				return newProtected(ctrl.T, gateway, 2)
			},
			in:      input,
			want:    time.Second,
			wantErr: assert.NoError,
		},
		{
			name: "HTTP 400 возвращается без повторов",
			setup: func(ctrl *gomock.Controller) *Protected {
				gateway := NewMockclient(ctrl)
				gateway.EXPECT().
					RequestPosition(gomock.Any(), driverID, tripID).
					Return(badRequest)

				return newProtected(ctrl.T, gateway, 2)
			},
			in:   input,
			want: 0,
			wantErr: func(t assert.TestingT, err error, msgAndArgs ...any) bool {
				return assert.ErrorIs(t, err, badRequest, msgAndArgs...)
			},
		},
		{
			name: "gRPC InvalidArgument возвращается без повторов",
			setup: func(ctrl *gomock.Controller) *Protected {
				gateway := NewMockclient(ctrl)
				gateway.EXPECT().
					RequestPosition(gomock.Any(), driverID, tripID).
					Return(invalidArgument)

				return newProtected(ctrl.T, gateway, 2)
			},
			in:   input,
			want: 0,
			wantErr: func(t assert.TestingT, err error, msgAndArgs ...any) bool {
				return assert.ErrorIs(t, err, invalidArgument, msgAndArgs...)
			},
		},
		{
			name: "gRPC ResourceExhausted, повтор успешен",
			setup: func(ctrl *gomock.Controller) *Protected {
				gateway := NewMockclient(ctrl)
				first := gateway.EXPECT().
					RequestPosition(gomock.Any(), driverID, tripID).
					Return(status.Error(codes.ResourceExhausted, "busy"))
				gateway.EXPECT().
					RequestPosition(gomock.Any(), driverID, tripID).
					After(first).
					Return(nil)

				return newProtected(ctrl.T, gateway, 2)
			},
			in:      input,
			want:    time.Second,
			wantErr: assert.NoError,
		},
		{
			name: "gRPC Unavailable, повтор успешен",
			setup: func(ctrl *gomock.Controller) *Protected {
				gateway := NewMockclient(ctrl)
				first := gateway.EXPECT().
					RequestPosition(gomock.Any(), driverID, tripID).
					Return(status.Error(codes.Unavailable, "unavailable"))
				gateway.EXPECT().
					RequestPosition(gomock.Any(), driverID, tripID).
					After(first).
					Return(nil)

				return newProtected(ctrl.T, gateway, 2)
			},
			in:      input,
			want:    time.Second,
			wantErr: assert.NoError,
		},
		{
			name: "таймаут транспорта, повтор успешен",
			setup: func(ctrl *gomock.Controller) *Protected {
				gateway := NewMockclient(ctrl)
				first := gateway.EXPECT().
					RequestPosition(gomock.Any(), driverID, tripID).
					Return(context.DeadlineExceeded)
				gateway.EXPECT().
					RequestPosition(gomock.Any(), driverID, tripID).
					After(first).
					Return(nil)

				return newProtected(ctrl.T, gateway, 2)
			},
			in:      input,
			want:    time.Second,
			wantErr: assert.NoError,
		},
		{
			name: "отмена вызова не повторяется",
			setup: func(ctrl *gomock.Controller) *Protected {
				gateway := NewMockclient(ctrl)
				gateway.EXPECT().
					RequestPosition(gomock.Any(), driverID, tripID).
					Return(context.Canceled)

				return newProtected(ctrl.T, gateway, 2)
			},
			in:   input,
			want: 0,
			wantErr: func(t assert.TestingT, err error, msgAndArgs ...any) bool {
				return assert.ErrorIs(t, err, context.Canceled, msgAndArgs...)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl := gomock.NewController(t)
				p := tt.setup(ctrl)
				start := time.Now()
				err := p.RequestPosition(t.Context(), tt.in.driverID, tt.in.tripID)

				tt.wantErr(t, err)
				assert.Equal(t, tt.want, time.Since(start))
			})
		})
	}
}

func TestProtected_DeadlineBeforeRetryAfter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gateway := NewMockclient(gomock.NewController(t))
		response := &StatusError{
			Status:     http.StatusTooManyRequests,
			retryAfter: "5",
		}
		gateway.EXPECT().RequestPosition(gomock.Any(), gomock.Any(), gomock.Any()).Return(response)
		p := newProtected(t, gateway, 3)
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		start := time.Now()
		err := p.RequestPosition(ctx, uuid.New(), uuid.New())
		assert.ErrorIs(t, err, response)
		assert.Equal(t, start, time.Now())
	})
}

func TestProtected_TokenBucket(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gateway := NewMockclient(gomock.NewController(t))
		gateway.EXPECT().RequestPosition(gomock.Any(), gomock.Any(), gomock.Any()).Times(20)
		p := newProtected(t, gateway, 3)
		var allowed, throttled atomic.Int32
		for range 100 {
			go func() {
				err := p.RequestPosition(t.Context(), uuid.New(), uuid.New())
				switch err {
				case nil:
					allowed.Add(1)
				case errThrottled:
					throttled.Add(1)
				default:
					t.Errorf("unexpected result: %v", err)
				}
			}()
		}
		synctest.Wait()
		assert.EqualValues(t, 10, allowed.Load())
		assert.EqualValues(t, 90, throttled.Load())
		start := time.Now()
		for range 10 {
			<-time.After(100 * time.Millisecond)
			require.NoError(t, p.RequestPosition(t.Context(), uuid.New(), uuid.New()))
			require.ErrorIs(t, p.RequestPosition(t.Context(), uuid.New(), uuid.New()), errThrottled)
		}
		assert.Equal(t, time.Second, time.Since(start))
	})
}

func TestProtected_CircuitBreaker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gateway := NewMockclient(gomock.NewController(t))
		p := newProtected(t, gateway, 1)
		driverID, tripID := uuid.New(), uuid.New()
		failure := status.Error(codes.Unavailable, "down")
		gomock.InOrder(
			gateway.EXPECT().RequestPosition(gomock.Any(), driverID, tripID).Return(failure).Times(3),
			gateway.EXPECT().RequestPosition(gomock.Any(), driverID, tripID).Return(nil).Times(2),
		)
		send := func() error { return p.RequestPosition(t.Context(), driverID, tripID) }
		require.ErrorIs(t, send(), failure)
		require.Equal(t, closed, p.state)
		require.ErrorIs(t, send(), failure)
		require.Equal(t, open, p.state)
		require.ErrorIs(t, send(), errOpen)

		<-time.After(p.cfg.Cooldown)
		require.ErrorIs(t, send(), failure)
		require.Equal(t, open, p.state)
		require.ErrorIs(t, send(), errOpen)

		<-time.After(p.cfg.Cooldown)
		require.NoError(t, send())
		require.Equal(t, halfOpen, p.state)
		require.NoError(t, send())
		require.Equal(t, closed, p.state)
	})
}

func TestProtected_SingleProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newProtected(t, NewMockclient(gomock.NewController(t)), 1)
		ctx := t.Context()
		old, err := p.allow(ctx)
		require.NoError(t, err)
		p.observe(ctx, old, context.DeadlineExceeded)
		p.observe(ctx, old, context.DeadlineExceeded)
		<-time.After(p.cfg.Cooldown)
		probe, err := p.allow(ctx)
		require.NoError(t, err)
		_, err = p.allow(ctx)
		require.ErrorIs(t, err, errOpen)
		p.observe(ctx, old, nil)
		assert.Equal(t, halfOpen, p.state)
		p.observe(ctx, probe, context.DeadlineExceeded)
		assert.Equal(t, open, p.state)
	})
}

func TestProtected_OpenInterruptsBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gateway := NewMockclient(gomock.NewController(t))
		p := newProtected(t, gateway, 3)
		failure := status.Error(codes.Unavailable, "down")
		gateway.EXPECT().
			RequestPosition(gomock.Any(), gomock.Any(), gomock.Any()).
			Return(failure).
			Times(2)

		ctx := t.Context()
		done := make(chan error, 1)
		go func() {
			done <- p.RequestPosition(ctx, uuid.New(), uuid.New())
		}()
		synctest.Wait()

		// Первый воркер ждёт повтор. Ошибка второго открывает цепь.
		start := time.Now()
		require.ErrorIs(t, p.RequestPosition(ctx, uuid.New(), uuid.New()), failure)
		require.Equal(t, open, p.state)
		require.ErrorIs(t, p.RequestPosition(ctx, uuid.New(), uuid.New()), errOpen)
		require.ErrorIs(t, <-done, failure)
		assert.Equal(t, start, time.Now(), "воркер ждал окончания backoff после открытия цепи")
	})
}

func TestProtected_CancelDuringBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		driverID, tripID := uuid.New(), uuid.New()
		gateway := NewMockclient(gomock.NewController(t))
		gateway.EXPECT().
			RequestPosition(gomock.Any(), driverID, tripID).
			Return(&StatusError{Status: http.StatusServiceUnavailable})

		p := newProtected(t, gateway, 3)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		start := time.Now()
		done := make(chan error, 1)
		go func() {
			done <- p.RequestPosition(ctx, driverID, tripID)
		}()
		synctest.Wait()
		cancel()

		require.ErrorIs(t, <-done, context.Canceled)
		assert.Equal(t, start, time.Now())
	})
}

func TestProtected_Metrics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		reader := sdkmetric.NewManualReader()
		provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
		defer func() {
			require.NoError(t, provider.Shutdown(ctx))
		}()
		meter := provider.Meter("test")
		policy, err := retry.New(config.Retry{
			MaxAttempts: 2,
			Initial:     100 * time.Millisecond,
			Max:         time.Second,
			Multiplier:  2,
		}, meter, slog.New(slog.DiscardHandler))
		require.NoError(t, err)
		driverID, tripID := uuid.New(), uuid.New()
		gateway := NewMockclient(gomock.NewController(t))
		failure := status.Error(codes.Unavailable, "down")
		failures := gateway.EXPECT().
			RequestPosition(gomock.Any(), driverID, tripID).
			Return(failure).
			Times(3)
		gateway.EXPECT().
			RequestPosition(gomock.Any(), driverID, tripID).
			After(failures).
			Return(nil)
		p, err := Protect(gateway, config.PushGuard{
			RPS:       1,
			Burst:     2,
			Failures:  3,
			Cooldown:  time.Second,
			Successes: 1,
		}, policy, meter)
		require.NoError(t, err)

		// Первый запрос исчерпывает обе попытки и оба токена.
		require.ErrorIs(t, p.RequestPosition(ctx, driverID, tripID), failure)
		require.ErrorIs(t, p.RequestPosition(ctx, driverID, tripID), errThrottled)
		<-time.After(time.Second)
		require.ErrorIs(t, p.RequestPosition(ctx, driverID, tripID), failure)
		require.ErrorIs(t, p.RequestPosition(ctx, driverID, tripID), errOpen)
		<-time.After(p.cfg.Cooldown)
		require.NoError(t, p.RequestPosition(ctx, driverID, tripID))

		var data metricdata.ResourceMetrics
		require.NoError(t, reader.Collect(ctx, &data))
		require.Len(t, data.ScopeMetrics, 1)
		got := make(map[string]int64)
		for _, m := range data.ScopeMetrics[0].Metrics {
			sum, ok := m.Data.(metricdata.Sum[int64])
			require.True(t, ok)
			for _, point := range sum.DataPoints {
				got[m.Name+"{"+point.Attributes.Encoded(attribute.DefaultEncoder())+"}"] = point.Value
			}
		}
		assert.Equal(t, map[string]int64{
			"tripgo.retry.attempts{operation=push,outcome=retry}":         1,
			"tripgo.retry.attempts{operation=push,outcome=exhausted}":     1,
			"tripgo.retry.attempts{operation=push,outcome=success}":       1,
			"tripgo.ratelimit.decisions{operation=push,result=allowed}":   4,
			"tripgo.ratelimit.decisions{operation=push,result=throttled}": 1,
			"tripgo.breaker.transitions{from=closed,to=open}":             1,
			"tripgo.breaker.transitions{from=open,to=half-open}":          1,
			"tripgo.breaker.transitions{from=half-open,to=closed}":        1,
		}, got)
	})
}
