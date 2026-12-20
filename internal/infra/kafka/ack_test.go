package kafka

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/goleak"
	"go.uber.org/mock/gomock"

	"github.com/makkssik/template/internal/domain/trip"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func TestLateAcknowledgement(t *testing.T) {
	pending := NewMocksender(gomock.NewController(t))
	callbacks := make(chan func(*kgo.Record, error), 2)
	pending.EXPECT().TryProduce(gomock.Any(), gomock.Any(), gomock.Any()).Do(func(_ context.Context, _ *kgo.Record, ack func(*kgo.Record, error)) { callbacks <- ack }).Times(2)
	p, err := NewProducer(pending, "events", time.Hour, noop.NewMeterProvider().Meter("test"), slog.New(slog.DiscardHandler), tracenoop.NewTracerProvider().Tracer("test"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	returned := make(chan struct{})
	go func() { defer close(returned); p.Completed(t.Context(), trip.Trip{FinishedAt: &now}) }()
	select {
	case <-returned:
	case <-time.After(time.Second):
		t.Fatal("finish waits for broker confirmation")
	}
	(<-callbacks)(nil, nil)
	p.timeout = 10 * time.Millisecond
	if err := p.Write(t.Context(), &kgo.Record{Topic: "dlq"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unconfirmed DLQ write: %v", err)
	}
	(<-callbacks)(nil, nil)
}
