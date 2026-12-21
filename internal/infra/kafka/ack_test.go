package kafka

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.uber.org/goleak"
	"go.uber.org/mock/gomock"

	"github.com/makkssik/template/internal/domain/trip"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func TestProducer_CompletedDoesNotWaitForAck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := NewMocksender(gomock.NewController(t))
		callbacks := make(chan func(*kgo.Record, error), 1)
		client.EXPECT().
			TryProduce(gomock.Any(), gomock.Any(), gomock.Any()).
			Do(func(_ context.Context, _ *kgo.Record, ack func(*kgo.Record, error)) {
				callbacks <- ack
			})

		producer := newTestProducer(t, client)
		now := time.Now()
		returned := make(chan struct{})
		go func() {
			defer close(returned)
			producer.Completed(t.Context(), trip.Trip{FinishedAt: &now})
		}()
		synctest.Wait()

		select {
		case <-returned:
		default:
			t.Fatal("завершение поездки ждёт подтверждения брокера")
		}
		select {
		case ack := <-callbacks:
			ack(nil, nil)
		default:
			t.Fatal("событие завершения не передано брокеру")
		}
		producer.Wait()
		require.Equal(t, now, time.Now())
	})
}

func TestProducer_WriteLateAcknowledgement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := NewMocksender(gomock.NewController(t))
		var acknowledge func(*kgo.Record, error)
		client.EXPECT().
			TryProduce(gomock.Any(), gomock.Any(), gomock.Any()).
			Do(func(_ context.Context, _ *kgo.Record, ack func(*kgo.Record, error)) {
				acknowledge = ack
			})

		producer := newTestProducer(t, client)
		start := time.Now()
		err := producer.Write(t.Context(), &kgo.Record{Topic: "dlq"})
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Equal(t, producer.timeout, time.Since(start))
		require.NotNil(t, acknowledge)

		// Позднее подтверждение не должно блокировать клиента после таймаута.
		acknowledge(nil, nil)
	})
}
