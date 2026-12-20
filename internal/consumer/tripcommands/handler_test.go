package tripcommands

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.uber.org/mock/gomock"

	"github.com/makkssik/template/internal/usecase/trip/create"
)

const commandTopic = "commands"

func commandRecord(id, user, driver uuid.UUID) *kgo.Record {
	body := fmt.Sprintf(`{
		"command_id": %q,
		"driver_id": %q,
		"user_id": %q,
		"price": 0,
		"start_point": {"latitude": 0, "longitude": 0},
		"end_point": {"latitude": 0, "longitude": 0},
		"issued_at": "2026-01-01T00:00:00Z",
		"future_field": true
	}`, id, driver, user)
	return &kgo.Record{Topic: commandTopic, Key: []byte(strings.ToUpper(driver.String())), Value: []byte(body)}
}

func TestCommandResultMetric(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	defer func() {
		if err := provider.Shutdown(t.Context()); err != nil {
			t.Error(err)
		}
	}()

	ctrl := gomock.NewController(t)
	apply := NewMockcreator(ctrl)
	handler, err := New(apply, NewMockwriter(ctrl), "dlq", slog.New(slog.DiscardHandler), provider.Meter("test"))
	if err != nil {
		t.Fatal(err)
	}
	id, user := uuid.New(), uuid.New()
	driver := uuid.MustParse("8860b315-ec86-42eb-a17c-7c163d721ff5")
	record := commandRecord(id, user, driver)
	input := create.Input{UserID: user, DriverID: driver}

	apply.EXPECT().Apply(gomock.Any(), id, input).Return(true, nil)
	if err := handler.Handle(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	assertCommandCounts(t, reader, map[string]int64{"ok": 1})

	apply.EXPECT().Apply(gomock.Any(), id, input).Return(false, nil)
	if err := handler.Handle(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	assertCommandCounts(t, reader, map[string]int64{"ok": 1, "duplicate": 1})
}

func assertCommandCounts(t *testing.T, reader *sdkmetric.ManualReader, want map[string]int64) {
	t.Helper()
	var snapshot metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &snapshot); err != nil {
		t.Fatal(err)
	}
	for _, scope := range snapshot.ScopeMetrics {
		for _, m := range scope.Metrics {
			if m.Name != "tripgo.commands.consumed" {
				continue
			}
			sum, ok := m.Data.(metricdata.Sum[int64])
			if !ok || !sum.IsMonotonic {
				t.Fatalf("%s must be an integer counter", m.Name)
			}
			got := make(map[string]int64)
			for _, point := range sum.DataPoints {
				result, _ := point.Attributes.Value("result")
				got[result.AsString()] += point.Value
			}
			if !maps.Equal(got, want) {
				t.Errorf("%s by result = %v, want %v", m.Name, got, want)
			}
			return
		}
	}
	t.Fatal("tripgo.commands.consumed was not recorded")
}

func TestInvalidCommandsGoToDLQ(t *testing.T) {
	ctrl := gomock.NewController(t)
	apply, writer := NewMockcreator(ctrl), NewMockwriter(ctrl)
	h, err := New(apply, writer, "dlq", slog.New(slog.DiscardHandler), noop.NewMeterProvider().Meter("test"))
	if err != nil {
		t.Fatal(err)
	}

	otherDriver := commandRecord(uuid.New(), uuid.New(), uuid.New())
	otherDriver.Key = []byte(uuid.NewString())

	writer.EXPECT().Write(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, dlq *kgo.Record) error {
		if dlq.Topic != "dlq" || string(dlq.Key) != string(otherDriver.Key) {
			t.Fatalf("mismatched driver key: %+v", dlq)
		}
		return nil
	})
	if err := h.Handle(t.Context(), otherDriver); err != nil {
		t.Fatal(err)
	}

	bad := &kgo.Record{
		Topic:     commandTopic,
		Partition: 2,
		Offset:    10,
		Value:     []byte("{"),
		Key:       []byte("original"),
		Headers: []kgo.RecordHeader{
			{
				Key:   "custom",
				Value: []byte("keep"),
			},
		},
	}

	for _, failure := range []error{
		errors.New("broker unavailable"),
		nil,
	} {
		writer.EXPECT().Write(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, r *kgo.Record) error {
			headers := map[string]string{}
			for _, h := range r.Headers {
				headers[h.Key] = string(h.Value)
			}
			if r.Topic != "dlq" ||
				string(r.Value) != "{" ||
				string(r.Key) != "original" ||
				headers["custom"] != "keep" ||
				headers["dlq.original_topic"] != commandTopic ||
				headers["dlq.original_partition"] != "2" ||
				headers["dlq.original_offset"] != "10" ||
				headers["dlq.reason"] == "" ||
				headers["dlq.error"] == "" {
				t.Fatalf("bad DLQ record: %+v", r)
			}
			if _, err := time.Parse(time.RFC3339Nano, headers["dlq.occurred_at"]); err != nil {
				t.Fatal(err)
			}
			return failure
		})
		if err := h.Handle(t.Context(), bad); !errors.Is(err, failure) {
			t.Fatalf("handle: %v", err)
		}
	}
}
