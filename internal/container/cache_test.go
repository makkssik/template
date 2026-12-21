package container

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/mock/gomock"

	"github.com/makkssik/template/internal/config"
	"github.com/makkssik/template/internal/domain/position"
	"github.com/makkssik/template/internal/domain/trip"
	"github.com/makkssik/template/internal/infra/cache"
	"github.com/makkssik/template/internal/infra/kafka"
	"github.com/makkssik/template/internal/infra/retry"
	"github.com/makkssik/template/internal/infra/telemetry"
	"github.com/makkssik/template/internal/stream/positions"
)

//go:generate go tool mockgen -source ../infra/cache/contract.go -destination cache_mock_test.go -package container
//go:generate go tool mockgen -source ../infra/kafka/producer.go -destination sender_mock_test.go -package container

func TestTripEvents_InvalidateCache(t *testing.T) {
	id := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	active := trip.Trip{TripID: id, Status: trip.StatusActive}
	created := active
	created.Price = 1450
	updated := active
	updated.LastPositionAt = &at
	completed := active
	completed.Status = trip.StatusCompleted
	completed.FinishedAt = &at

	logger := slog.New(slog.DiscardHandler)
	meter := noop.NewMeterProvider().Meter("test")
	tripMetrics, err := telemetry.NewTripEvents(logger, meter)
	require.NoError(t, err)
	positionMetrics, err := telemetry.NewPositionEvents(meter, logger)
	require.NoError(t, err)

	newCache := func(ctrl *gomock.Controller, repo *Mockrepository) *cache.Cache {
		cached, err := cache.New(repo, config.Cache{
			TTL:        time.Hour,
			Shards:     1,
			MaxEntries: 10,
		}, meter)
		if err != nil {
			ctrl.T.Fatalf("создание кеша: %v", err)
		}
		return cached
	}

	tests := []struct {
		name    string
		setup   func(ctrl *gomock.Controller) *cache.Cache
		in      uuid.UUID
		notify  func(t *testing.T, ctrl *gomock.Controller, cached *cache.Cache)
		want    *trip.Trip
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name: "создание поездки, в том числе по команде Kafka",
			setup: func(ctrl *gomock.Controller) *cache.Cache {
				repo := NewMockrepository(ctrl)
				first := repo.EXPECT().
					GetTripByID(gomock.Any(), id).
					Return(&active, nil)
				repo.EXPECT().
					GetTripByID(gomock.Any(), id).
					After(first).
					Return(&created, nil)

				return newCache(ctrl, repo)
			},
			notify: func(t *testing.T, _ *gomock.Controller, cached *cache.Cache) {
				events := creationEvents{metrics: tripMetrics, cache: cached}
				events.Created(t.Context(), id)
			},
			in:      id,
			want:    &created,
			wantErr: assert.NoError,
		},
		{
			name: "сохранение координаты обновляет время последней позиции",
			setup: func(ctrl *gomock.Controller) *cache.Cache {
				repo := NewMockrepository(ctrl)
				first := repo.EXPECT().
					GetTripByID(gomock.Any(), id).
					Return(&active, nil)
				repo.EXPECT().
					GetTripByID(gomock.Any(), id).
					After(first).
					Return(&updated, nil)

				return newCache(ctrl, repo)
			},
			notify: func(t *testing.T, _ *gomock.Controller, cached *cache.Cache) {
				hub := positions.New(1)
				defer hub.Close()
				events := positionEvents{metrics: positionMetrics, hub: hub, cache: cached}
				events.Saved(t.Context(), position.Position{TripID: id, RecordedAt: at})
			},
			in:      id,
			want:    &updated,
			wantErr: assert.NoError,
		},
		{
			name: "завершение поездки обновляет статус",
			setup: func(ctrl *gomock.Controller) *cache.Cache {
				repo := NewMockrepository(ctrl)
				first := repo.EXPECT().
					GetTripByID(gomock.Any(), id).
					Return(&active, nil)
				repo.EXPECT().
					GetTripByID(gomock.Any(), id).
					After(first).
					Return(&completed, nil)

				return newCache(ctrl, repo)
			},
			notify: func(t *testing.T, ctrl *gomock.Controller, cached *cache.Cache) {
				hub := positions.New(1)
				defer hub.Close()
				sender := NewMocksender(ctrl)
				sender.EXPECT().TryProduce(gomock.Any(), gomock.Any(), gomock.Any()).Do(
					func(_ context.Context, r *kgo.Record, ack func(*kgo.Record, error)) {
						ack(r, nil)
					})
				policy, err := retry.New(config.Retry{MaxAttempts: 1}, meter, logger)
				require.NoError(t, err)
				tracer := tracenoop.NewTracerProvider().Tracer("test")
				producer, err := kafka.NewProducer(sender, "events", time.Second, meter, logger, tracer, policy)
				require.NoError(t, err)
				worker := NewMockpositionCanceler(ctrl)
				worker.EXPECT().Cancel(gomock.Any(), id)

				events := completionEvents{
					worker:   worker,
					metrics:  tripMetrics,
					producer: producer,
					hub:      hub,
					cache:    cached,
				}
				events.Completed(t.Context(), completed)
				producer.Wait()
			},
			in:      id,
			want:    &completed,
			wantErr: assert.NoError,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl, ctx := gomock.WithContext(t.Context(), t)
			cached := tt.setup(ctrl)

			// Первое чтение заполняет кеш, второе проверяет попадание.
			for range 2 {
				got, err := cached.GetTripByID(ctx, tt.in)
				require.NoError(t, err)
				require.Equal(t, &active, got)
			}

			tt.notify(t, ctrl, cached)
			got, err := cached.GetTripByID(ctx, tt.in)

			tt.wantErr(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
