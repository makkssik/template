package kafka

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"github.com/makkssik/template/internal/domain/trip"
)

type Producer struct {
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

func NewProducer(client sender, topic string, timeout time.Duration, meter metric.Meter, log *slog.Logger, tracer trace.Tracer) (*Producer, error) {
	published, err := meter.Int64Counter("tripgo.events.published")
	if err != nil {
		return nil, err
	}
	duration, err := meter.Float64Histogram("messaging.publish.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, err
	}
	return &Producer{client: client, timeout: timeout, topic: topic, published: published, duration: duration, log: log, tracer: tracer}, nil
}

func (p *Producer) Write(ctx context.Context, r *kgo.Record) error {
	ack := make(chan error, 1)
	p.send(ctx, r, func(err error) { ack <- err })
	return <-ack
}

func (p *Producer) send(parent context.Context, r *kgo.Record, done func(error)) {
	ctx, cancel := context.WithTimeout(parent, p.timeout)
	destination := r.Topic
	ctx, span := p.tracer.Start(ctx, "publish", trace.WithSpanKind(trace.SpanKindProducer), trace.WithAttributes(attribute.String("messaging.destination.name", destination)))
	inject(ctx, r)
	start := time.Now()
	var once sync.Once
	finish := func(err error) {
		once.Do(func() {
			if err != nil {
				span.RecordError(err)
				span.SetStatus(codes.Error, "publish unconfirmed")
			}
			p.duration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(attribute.String("messaging.destination.name", destination)))
			done(err)
			span.End()
			cancel()
		})
	}
	stop := context.AfterFunc(ctx, func() { finish(ctx.Err()) })
	p.client.TryProduce(ctx, r, func(_ *kgo.Record, err error) { stop(); finish(err) })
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
	p.send(context.WithoutCancel(ctx), record, report)
}
