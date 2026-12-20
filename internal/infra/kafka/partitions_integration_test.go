//go:build integration

package kafka

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/makkssik/template/internal/testconfig"
)

type blockedPartition struct {
	started, release, other, next chan struct{}
	failed                        atomic.Bool
}

func (h *blockedPartition) Handle(ctx context.Context, r *kgo.Record) error {
	if r.Partition == 1 {
		if !h.failed.Swap(true) {
			return errors.New("DLQ write not acknowledged")
		}
		close(h.other)
		return nil
	}
	if r.Offset == 1 {
		close(h.next)
		return nil
	}
	close(h.started)
	select {
	case <-h.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestIndependentPartitions(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	brokers := testconfig.Brokers(t)
	writer, err := kgo.NewClient(kgo.SeedBrokers(brokers...), kgo.RecordPartitioner(kgo.ManualPartitioner()))
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	admin := kadm.NewClient(writer)
	topic := "lab4-partitions-" + uuid.NewString()
	res, err := admin.CreateTopics(ctx, 2, 1, nil, topic)
	if err != nil {
		t.Fatal(err)
	}
	if err := res.Error(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer stop()
		r, e := admin.DeleteTopics(cleanup, topic)
		if e != nil {
			t.Error(e)
		} else if e = r.Error(); e != nil {
			t.Error(e)
		}
	}()
	gate := &blockedPartition{
		started: make(chan struct{}), release: make(chan struct{}),
		other: make(chan struct{}), next: make(chan struct{}),
	}
	c, err := NewConsumer(writer, gate, topic, topic, 3*time.Second, noop.NewMeterProvider().Meter("test"), slog.New(slog.DiscardHandler), tracenoop.NewTracerProvider().Tracer("test"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	intake, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); c.Run(intake, ctx) }()
	defer func() { stop(); cancel(); <-done }()
	produce := func(partition int32) {
		t.Helper()
		if err := writer.ProduceSync(ctx, &kgo.Record{Topic: topic, Partition: partition, Value: []byte("test")}).FirstErr(); err != nil {
			t.Fatal(err)
		}
	}
	produce(0)
	select {
	case <-gate.started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	produce(0)
	produce(1)
	select {
	case <-gate.other:
	case <-ctx.Done():
		t.Fatal("partition 1 waited for partition 0")
	}
	select {
	case <-gate.next:
		t.Fatal("second record ran while its predecessor was blocked")
	default:
	}
	close(gate.release)
	select {
	case <-gate.next:
	case <-ctx.Done():
		t.Fatal("partition 0 did not resume")
	}
	stop()
	<-done
	committed, err := admin.FetchOffsets(ctx, topic)
	if err != nil {
		t.Fatal(err)
	}
	for partition, want := range map[int32]int64{0: 2, 1: 1} {
		offset, ok := committed.Lookup(topic, partition)
		if !ok || offset.Err != nil || offset.At != want {
			t.Fatalf("partition %d: committed %+v, want %d", partition, offset, want)
		}
	}
}
