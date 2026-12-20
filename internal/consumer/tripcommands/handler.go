package tripcommands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/makkssik/template/internal/domain/trip"
	"github.com/makkssik/template/internal/usecase/trip/create"
)

type (
	coordinate struct {
		Latitude  *float64 `json:"latitude"`
		Longitude *float64 `json:"longitude"`
	}
	command struct {
		ID       uuid.UUID  `json:"command_id"`
		Driver   uuid.UUID  `json:"driver_id"`
		User     uuid.UUID  `json:"user_id"`
		Start    coordinate `json:"start_point"`
		End      coordinate `json:"end_point"`
		Price    *int64     `json:"price"`
		IssuedAt time.Time  `json:"issued_at"`
	}
)

func (c coordinate) missing() bool { return c.Latitude == nil || c.Longitude == nil }

func (c coordinate) point() trip.Coordinates {
	return trip.Coordinates{Latitude: *c.Latitude, Longitude: *c.Longitude}
}

func parse(r *kgo.Record) (uuid.UUID, create.Input, error) {
	var c command
	if err := json.Unmarshal(r.Value, &c); err != nil {
		return uuid.Nil, create.Input{}, err
	}
	switch {
	case c.ID == uuid.Nil || c.Driver == uuid.Nil || c.User == uuid.Nil:
		return uuid.Nil, create.Input{}, errors.New("command_id, driver_id and user_id must be non-zero UUIDs")
	case c.IssuedAt.IsZero():
		return uuid.Nil, create.Input{}, errors.New("issued_at must be a non-zero timestamp")
	case c.Price == nil:
		return uuid.Nil, create.Input{}, errors.New("price is required")
	case c.Start.missing() || c.End.missing():
		return uuid.Nil, create.Input{}, errors.New("start_point and end_point must each include latitude and longitude")
	case !strings.EqualFold(string(r.Key), c.Driver.String()):
		return uuid.Nil, create.Input{}, errors.New("record key must match driver_id")
	}
	return c.ID, create.Input{DriverID: c.Driver, UserID: c.User, Price: *c.Price, StartPoint: c.Start.point(), EndPoint: c.End.point()}, nil
}

type Handler struct {
	create   creator
	writer   writer
	dlq      string
	log      *slog.Logger
	consumed metric.Int64Counter
}

func New(create creator, writer writer, dlq string, log *slog.Logger, meter metric.Meter) (*Handler, error) {
	consumed, err := meter.Int64Counter("tripgo.commands.consumed")
	if err != nil {
		return nil, err
	}
	return &Handler{create: create, writer: writer, dlq: dlq, log: log, consumed: consumed}, nil
}

func (h *Handler) Handle(ctx context.Context, r *kgo.Record) error {
	id, opts, err := parse(r)
	if err != nil {
		return h.sendToDLQ(ctx, r, "invalid_command", err)
	}
	inserted, err := h.create.Apply(ctx, id, opts)
	if err != nil {
		return h.sendToDLQ(ctx, r, "processing_error", err)
	}
	result := "ok"
	if !inserted {
		result = "duplicate"
	}
	h.consumed.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
	return nil
}

func (h *Handler) sendToDLQ(ctx context.Context, r *kgo.Record, reason string, cause error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := h.writer.Write(ctx, deadLetter(r, h.dlq, reason, cause)); err != nil {
		return fmt.Errorf("publish command to DLQ: %w", err)
	}
	h.log.ErrorContext(ctx, "command sent to DLQ", "topic", r.Topic, "partition", r.Partition, "offset", r.Offset, "error", cause)
	h.consumed.Add(ctx, 1, metric.WithAttributes(attribute.String("result", "dlq")))
	return nil
}

func deadLetter(r *kgo.Record, topic, reason string, cause error) *kgo.Record {
	headers := append([]kgo.RecordHeader(nil), r.Headers...)
	headers = append(headers,
		kgo.RecordHeader{Key: "dlq.reason", Value: []byte(reason)},
		kgo.RecordHeader{Key: "dlq.error", Value: []byte(cause.Error())},
		kgo.RecordHeader{Key: "dlq.original_topic", Value: []byte(r.Topic)},
		kgo.RecordHeader{Key: "dlq.original_partition", Value: []byte(strconv.FormatInt(int64(r.Partition), 10))},
		kgo.RecordHeader{Key: "dlq.original_offset", Value: []byte(strconv.FormatInt(r.Offset, 10))},
		kgo.RecordHeader{Key: "dlq.occurred_at", Value: []byte(time.Now().UTC().Format(time.RFC3339Nano))},
	)
	return &kgo.Record{Topic: topic, Key: r.Key, Value: r.Value, Headers: headers}
}
