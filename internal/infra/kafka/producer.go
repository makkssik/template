package kafka

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"github.com/makkssik/template/internal/domain/trip"
	"github.com/makkssik/template/internal/infra/retry"
)

type Producer struct {
	pending   sync.WaitGroup
	policy    *retry.Policy
	client    sender
	tracer    trace.Tracer
	timeout   time.Duration
	topic     string
	published metric.Int64Counter
	duration  metric.Float64Histogram
	log       *slog.Logger
}

//go:generate go tool mockgen -source producer.go -destination sender_mock_test.go -package kafka
type sender interface {
	TryProduce(context.Context, *kgo.Record, func(*kgo.Record, error))
}

func NewProducer(client sender, topic string, timeout time.Duration, meter metric.Meter, log *slog.Logger, tracer trace.Tracer, policy *retry.Policy) (*Producer, error) {
	published, err := meter.Int64Counter("tripgo.events.published")
	if err != nil {
		return nil, err
	}
	duration, err := meter.Float64Histogram("messaging.publish.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, err
	}
	return &Producer{policy: policy, client: client, timeout: timeout, topic: topic, published: published, duration: duration, log: log, tracer: tracer}, nil
}

func (p *Producer) Write(ctx context.Context, r *kgo.Record) error {
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	return p.policy.Do(ctx, "kafka", retryKafka, func(ctx context.Context) error {
		return p.publish(ctx, r)
	})
}

func retryKafka(err error) bool {
	return kerr.IsRetriable(err) || retry.Timeout(err) ||
		errors.Is(err, kgo.ErrMaxBuffered) || errors.Is(err, kgo.ErrRecordTimeout) || errors.Is(err, kgo.ErrRecordRetries)
}

func (p *Producer) publish(ctx context.Context, r *kgo.Record) error {
	destination := attribute.String("messaging.destination.name", r.Topic)
	ctx, span := p.tracer.Start(ctx, "publish", trace.WithSpanKind(trace.SpanKindProducer), trace.WithAttributes(destination))
	defer span.End()
	inject(ctx, r)
	// Оставляем traceparent вызвавшей стороне, а franz-go передаём отдельную копию для каждой попытки.
	record := *r
	record.Headers = slices.Clone(r.Headers)
	start := time.Now()
	ack := make(chan error, 1)
	p.client.TryProduce(ctx, &record, func(_ *kgo.Record, err error) { ack <- err })
	var err error
	select {
	case err = <-ack:
	case <-ctx.Done():
		err = ctx.Err()
	}
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "publish unconfirmed")
	}
	p.duration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(destination))
	return err
}

func (p *Producer) Wait() {
	p.pending.Wait()
}

const completed = "trip.completed"

type completedEvent struct {
	ID       uuid.UUID `json:"event_id"`
	Type     string    `json:"event_type"`
	Trip     uuid.UUID `json:"trip_id"`
	User     uuid.UUID `json:"user_id"`
	Driver   uuid.UUID `json:"driver_id"`
	Price    int64     `json:"price"`
	Started  time.Time `json:"started_at"`
	Finished time.Time `json:"finished_at"`
	Occurred time.Time `json:"occurred_at"`
}

func completedRecord(t trip.Trip, topic string) (*kgo.Record, error) {
	if t.FinishedAt == nil {
		return nil, fmt.Errorf("missing finish time")
	}
	event := completedEvent{
		ID: uuid.New(), Type: completed, Trip: t.TripID, User: t.UserID, Driver: t.DriverID,
		Price: t.Price, Started: t.StartedAt.UTC(), Finished: t.FinishedAt.UTC(), Occurred: time.Now().UTC(),
	}
	value, err := json.Marshal(event)
	if err != nil {
		return nil, err
	}
	return &kgo.Record{
		Topic: topic, Key: []byte(t.TripID.String()), Value: value,
		Headers: []kgo.RecordHeader{
			{Key: "event_type", Value: []byte(completed)},
			{Key: "event_id", Value: []byte(event.ID.String())},
			{Key: "content-type", Value: []byte("application/json")},
		},
	}, nil
}

func (p *Producer) Completed(ctx context.Context, t trip.Trip) {
	record, err := completedRecord(t, p.topic)
	report := func(err error) {
		result := "ok"
		if err != nil {
			result = "error"
			p.log.ErrorContext(ctx, "publish completed trip", "trip_id", t.TripID, "error", err)
		}
		p.published.Add(ctx, 1, metric.WithAttributes(attribute.String("event_type", completed), attribute.String("result", result)))
	}
	if err != nil {
		report(err)
		return
	}
	p.pending.Go(func() {
		report(p.Write(context.WithoutCancel(ctx), record))
	})
}
