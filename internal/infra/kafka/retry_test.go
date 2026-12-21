package kafka

import (
	"context"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/mock/gomock"

	"github.com/makkssik/template/internal/config"
	"github.com/makkssik/template/internal/infra/retry"
)

func newTestProducer(t gomock.TestHelper, client sender) *Producer {
	t.Helper()
	meter := noop.NewMeterProvider().Meter("test")
	logger := slog.New(slog.DiscardHandler)
	policy, err := retry.New(config.Retry{
		Initial:     time.Second,
		Max:         time.Second,
		Multiplier:  2,
		MaxAttempts: 2,
	}, meter, logger)
	if err != nil {
		t.Fatalf("создание политики повторов: %v", err)
	}
	tracer := tracenoop.NewTracerProvider().Tracer("test")
	producer, err := NewProducer(client, "events", 5*time.Second, meter, logger, tracer, policy)
	if err != nil {
		t.Fatalf("создание продюсера: %v", err)
	}
	return producer
}

func TestProducer_Retry(t *testing.T) {
	const topic = "events"
	const eventHeader = "event_id"
	newRecord := func() kgo.Record {
		return kgo.Record{
			Topic: topic,
			Key:   []byte("trip-id"),
			Headers: []kgo.RecordHeader{
				{
					Key:   eventHeader,
					Value: []byte("event-id"),
				},
			},
		}
	}
	wantHeader := kgo.RecordHeader{
		Key:   eventHeader,
		Value: []byte("event-id"),
	}

	tests := []struct {
		name    string
		setup   func(ctrl *gomock.Controller) *Producer
		in      kgo.Record
		want    time.Duration
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name: "успех после смены лидера партиции",
			setup: func(ctrl *gomock.Controller) *Producer {
				client := NewMocksender(ctrl)
				first := client.EXPECT().
					TryProduce(gomock.Any(), gomock.Any(), gomock.Any()).
					Do(func(_ context.Context, r *kgo.Record, ack func(*kgo.Record, error)) {
						assert.Equal(ctrl.T, topic, r.Topic)
						assert.Equal(ctrl.T, []byte("trip-id"), r.Key)
						assert.Contains(ctrl.T, r.Headers, wantHeader)
						// Изменение заголовка одной попытки не должно влиять на следующую.
						for i := range r.Headers {
							if r.Headers[i].Key == eventHeader {
								r.Headers[i].Value = nil
							}
						}
						ack(r, kerr.NotLeaderForPartition)
					})
				client.EXPECT().
					TryProduce(gomock.Any(), gomock.Any(), gomock.Any()).
					After(first).
					Do(func(_ context.Context, r *kgo.Record, ack func(*kgo.Record, error)) {
						assert.Equal(ctrl.T, topic, r.Topic)
						assert.Equal(ctrl.T, []byte("trip-id"), r.Key)
						assert.Contains(ctrl.T, r.Headers, wantHeader)
						ack(r, nil)
					})

				return newTestProducer(ctrl.T, client)
			},
			in:      newRecord(),
			want:    time.Second,
			wantErr: assert.NoError,
		},
		{
			name: "ошибка прав доступа возвращается без повторов",
			setup: func(ctrl *gomock.Controller) *Producer {
				client := NewMocksender(ctrl)
				client.EXPECT().
					TryProduce(gomock.Any(), gomock.Any(), gomock.Any()).
					Do(func(_ context.Context, r *kgo.Record, ack func(*kgo.Record, error)) {
						assert.Equal(ctrl.T, topic, r.Topic)
						assert.Equal(ctrl.T, []byte("trip-id"), r.Key)
						assert.Contains(ctrl.T, r.Headers, wantHeader)
						ack(r, kerr.TopicAuthorizationFailed)
					})

				return newTestProducer(ctrl.T, client)
			},
			in:   newRecord(),
			want: 0,
			wantErr: func(t assert.TestingT, err error, msgAndArgs ...any) bool {
				return assert.ErrorIs(t, err, kerr.TopicAuthorizationFailed, msgAndArgs...)
			},
		},
		{
			name: "при исчерпании попыток возвращается последняя ошибка",
			setup: func(ctrl *gomock.Controller) *Producer {
				client := NewMocksender(ctrl)
				first := client.EXPECT().
					TryProduce(gomock.Any(), gomock.Any(), gomock.Any()).
					Do(func(_ context.Context, r *kgo.Record, ack func(*kgo.Record, error)) {
						assert.Equal(ctrl.T, topic, r.Topic)
						assert.Equal(ctrl.T, []byte("trip-id"), r.Key)
						assert.Contains(ctrl.T, r.Headers, wantHeader)
						// Изменение заголовка одной попытки не должно влиять на следующую.
						for i := range r.Headers {
							if r.Headers[i].Key == eventHeader {
								r.Headers[i].Value = nil
							}
						}
						ack(r, kerr.NotLeaderForPartition)
					})
				client.EXPECT().
					TryProduce(gomock.Any(), gomock.Any(), gomock.Any()).
					After(first).
					Do(func(_ context.Context, r *kgo.Record, ack func(*kgo.Record, error)) {
						assert.Equal(ctrl.T, topic, r.Topic)
						assert.Equal(ctrl.T, []byte("trip-id"), r.Key)
						assert.Contains(ctrl.T, r.Headers, wantHeader)
						ack(r, kgo.ErrRecordTimeout)
					})

				return newTestProducer(ctrl.T, client)
			},
			in:   newRecord(),
			want: time.Second,
			wantErr: func(t assert.TestingT, err error, msgAndArgs ...any) bool {
				return assert.ErrorIs(t, err, kgo.ErrRecordTimeout, msgAndArgs...)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl := gomock.NewController(t)
				producer := tt.setup(ctrl)
				start := time.Now()
				err := producer.Write(t.Context(), &tt.in)

				tt.wantErr(t, err)
				assert.Equal(t, tt.want, time.Since(start))
			})
		})
	}
}

func TestNewClient_RecordRetries(t *testing.T) {
	client, err := NewClient([]string{"localhost:9092"}, 3*time.Second)
	require.NoError(t, err)
	defer client.Close()

	// Иначе один вызов TryProduce может отправить запись несколько раз.
	assert.Equal(t, int64(0), client.OptValue(kgo.RecordRetries))
}
