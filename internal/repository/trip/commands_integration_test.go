//go:build integration

package trip_test

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/makkssik/template/internal/config"
	"github.com/makkssik/template/internal/consumer/tripcommands"
	"github.com/makkssik/template/internal/infra/kafka"
	"github.com/makkssik/template/internal/infra/postgres"
	"github.com/makkssik/template/internal/infra/retry"
	"github.com/makkssik/template/internal/infra/telemetry"
	"github.com/makkssik/template/internal/repository/history"
	"github.com/makkssik/template/internal/repository/trip"
	"github.com/makkssik/template/internal/testconfig"
	"github.com/makkssik/template/internal/usecase/trip/create"
)

type createdCounter struct{ count atomic.Int32 }

func (c *createdCounter) Created(context.Context, uuid.UUID) { c.count.Add(1) }

func TestCommandIdempotency(t *testing.T) {
	pool := database(t, testconfig.DatabaseURL(t), nil)
	repo := trip.NewPostgresqlRepository(pool, time.Second*5)
	events := &createdCounter{}
	app := create.Commands{Trips: create.New(repo, history.NewPostgresqlRepository(pool, 5*time.Second), postgres.NewTxManager(pool, 5*time.Second), events), Inbox: repo}
	id := uuid.New()
	input := create.Input{UserID: uuid.New(), DriverID: uuid.New()}
	results := make(chan error, 8)
	start := make(chan struct{})
	for range 8 {
		go func() { <-start; _, err := app.Apply(t.Context(), id, input); results <- err }()
	}
	close(start)
	for range 8 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if events.count.Load() != 1 {
		t.Fatalf("created %d trips", events.count.Load())
	}
	second := uuid.New()
	if _, err := app.Apply(t.Context(), second, input); err == nil {
		t.Fatal("expected driver conflict")
	}
	input.DriverID = uuid.New()
	if ok, err := app.Apply(t.Context(), second, input); err != nil || !ok {
		t.Fatalf("failed command left inbox row: %t %v", ok, err)
	}
}

func TestBrokerCommands(t *testing.T) {
	cfg := testconfig.LoadCommands(t)
	recorder := tracetest.NewSpanRecorder()
	provider := commandTracer(t, recorder, cfg)
	dbTracer, err := telemetry.NewDatabaseTracer(provider, noop.NewMeterProvider())
	if err != nil {
		t.Fatal(err)
	}
	pool := database(t, cfg.DatabaseURL, dbTracer)
	group := "lab4-test-" + uuid.NewString()
	topic, dlq := group+".commands", group+".dlq"
	client, err := kafka.NewClient(cfg.Brokers, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseAllowingRebalance()
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	admin := kadm.NewClient(client)
	topics, err := admin.CreateTopics(ctx, 1, 1, nil, topic, dlq)
	if err != nil {
		t.Fatal(err)
	}
	if err := topics.Error(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cleanup, done := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer done()
		resp, err := admin.DeleteTopics(cleanup, topic, dlq)
		if err != nil {
			t.Error(err)
		} else if err := resp.Error(); err != nil {
			t.Error(err)
		}
	}()
	logger := slog.New(slog.DiscardHandler)
	meter := noop.NewMeterProvider().Meter("test")
	policy, err := retry.New(config.Retry{MaxAttempts: 1}, meter, logger)
	if err != nil {
		t.Fatal(err)
	}
	writer, err := kafka.NewProducer(client, group+".events", 5*time.Second, meter, logger, provider.Tracer("test"), policy)
	if err != nil {
		t.Fatal(err)
	}
	repo := trip.NewPostgresqlRepository(pool, 5*time.Second)
	saved := &createdCounter{}
	app := create.Commands{Trips: create.New(repo, history.NewPostgresqlRepository(pool, 5*time.Second), postgres.NewTxManager(pool, 5*time.Second), saved), Inbox: repo}
	handler, err := tripcommands.New(app, writer, dlq, logger, meter)
	if err != nil {
		t.Fatal(err)
	}
	consumer, err := kafka.NewConsumer(client, handler, group, topic, 5*time.Second, meter, logger, provider.Tracer("test"))
	if err != nil {
		t.Fatal(err)
	}
	defer consumer.Close()
	poll, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); consumer.Run(poll, ctx) }()
	defer func() { stop(); <-done }()
	id, driver, user := uuid.New(), uuid.New(), uuid.New()
	body := fmt.Sprintf(`{"command_id":%q,"driver_id":%q,"user_id":%q,"price":13,"start_point":{"latitude":1,"longitude":2},"end_point":{"latitude":3,"longitude":4},"issued_at":"2026-01-01T00:00:00Z"}`, id, driver, user)
	traceID := strings.ReplaceAll(uuid.NewString(), "-", "")
	badCtx := propagation.TraceContext{}.Extract(ctx, propagation.MapCarrier{
		"traceparent": "00-" + traceID + "-0000000000000001-01",
		"tracestate":  "demo=lab4",
	})
	bad := &kgo.Record{Topic: topic, Key: []byte(driver.String()), Value: []byte("broken")}
	if err := writer.Write(badCtx, bad); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := writer.Write(ctx, &kgo.Record{Topic: topic, Key: []byte(driver.String()), Value: []byte(body)}); err != nil {
			t.Fatal(err)
		}
	}
	waitForCommit(t, ctx, admin, group, topic, 3)
	stop()
	<-done
	assertCommandTrace(t, recorder.Ended(), topic)
	var tripID uuid.UUID
	if err := pool.QueryRow(ctx, "SELECT t.id FROM processed_commands p JOIN trips t ON t.id=p.trip_id WHERE p.command_id=$1 AND t.driver_id=$2 AND t.price=13", id, driver).Scan(&tripID); err != nil {
		t.Fatal(err)
	}
	if tripID == uuid.Nil || saved.count.Load() != 1 {
		t.Fatalf("unexpected creation count %d", saved.count.Load())
	}
	reader, err := kgo.NewClient(kgo.SeedBrokers(cfg.Brokers...), kgo.ConsumePartitions(map[string]map[int32]kgo.Offset{dlq: {0: kgo.NewOffset().AtStart()}}))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	batch := reader.PollRecords(ctx, 1)
	if err := batch.Err(); err != nil {
		t.Fatal(err)
	}
	records := batch.Records()
	if len(records) != 1 || string(records[0].Value) != "broken" || string(records[0].Key) != driver.String() {
		t.Fatalf("DLQ record: %v", records)
	}
	headers := propagation.MapCarrier{}
	for _, h := range records[0].Headers {
		headers.Set(h.Key, string(h.Value))
	}
	dlqCtx := propagation.TraceContext{}.Extract(ctx, headers)
	sc := trace.SpanContextFromContext(dlqCtx)
	if !sc.IsValid() || sc.TraceID().String() != traceID || sc.TraceState().String() != "demo=lab4" {
		t.Fatalf("DLQ lost W3C context: %v", headers)
	}
	for _, h := range bad.Headers {
		if h.Key == "traceparent" && string(h.Value) == headers.Get("traceparent") {
			t.Fatal("DLQ reused the incoming publish span")
		}
	}
	if len(records[0].Headers) != len(bad.Headers)+6 {
		t.Fatalf("unexpected DLQ headers: %v", headers)
	}
}

func waitForCommit(t *testing.T, ctx context.Context, admin *kadm.Client, group, topic string, want int64) {
	t.Helper()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			t.Fatalf("waiting for committed offset %d: %v", want, ctx.Err())
		case <-ticker.C:
			offsets, err := admin.FetchOffsets(ctx, group)
			if err != nil {
				continue
			}
			if p, ok := offsets.Lookup(topic, 0); ok && p.Err == nil && p.At == want {
				return
			}
		}
	}
}

func assertCommandTrace(t *testing.T, spans []sdktrace.ReadOnlySpan, topic string) {
	t.Helper()
	byID := make(map[trace.SpanID]sdktrace.ReadOnlySpan, len(spans))
	for _, span := range spans {
		byID[span.SpanContext().SpanID()] = span
	}
	for _, span := range spans {
		var op, table string
		for _, a := range span.Attributes() {
			switch a.Key {
			case "db.operation.name":
				op = a.Value.AsString()
			case "db.collection.name":
				table = a.Value.AsString()
			}
		}
		if op != "INSERT" || table != "trips" {
			continue
		}
		parent := byID[span.Parent().SpanID()]
		for parent != nil && parent.Name() != "consume" {
			parent = byID[parent.Parent().SpanID()]
		}
		if parent == nil {
			continue
		}
		publish := byID[parent.Parent().SpanID()]
		if publish == nil || publish.Name() != "publish" || publish.SpanContext().TraceID() != span.SpanContext().TraceID() {
			continue
		}
		for _, a := range publish.Attributes() {
			if a.Key == "messaging.destination.name" && a.Value.AsString() == topic {
				t.Logf("publish -> consume -> INSERT trips: trace_id=%s", span.SpanContext().TraceID())
				return
			}
		}
	}
	t.Fatal("no publish -> consume -> INSERT trips in a single trace")
}

func commandTracer(t *testing.T, recorder *tracetest.SpanRecorder, cfg testconfig.CommandConfig) *sdktrace.TracerProvider {
	t.Helper()
	if cfg.DemoTrace {
		signals, err := telemetry.New(t.Context(), cfg.OTELProtocol, "trip-service-lab4-demo", slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 5*time.Second)
			defer cancel()
			if err := signals.Shutdown(ctx); err != nil {
				t.Error(err)
			}
		})
		signals.Tracer.RegisterSpanProcessor(recorder)
		return signals.Tracer
	}
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	t.Cleanup(func() {
		if err := provider.Shutdown(context.WithoutCancel(t.Context())); err != nil {
			t.Error(err)
		}
	})
	return provider
}
