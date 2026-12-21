package kafka

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

type Handler interface {
	Handle(context.Context, *kgo.Record) error
}

type partitionTask struct {
	cancel context.CancelFunc
	done   chan struct{}
}

type Consumer struct {
	client  *kgo.Client
	handler Handler
	log     *slog.Logger
	tracer  trace.Tracer
	timeout time.Duration

	tasksMu   sync.Mutex
	tasks     map[int32]*partitionTask
	offsetsMu sync.Mutex
}

func NewClient(brokers []string, timeout time.Duration) (*kgo.Client, error) {
	// Обычные повторы публикации выполняет Producer.Write в рамках общего дедлайна.
	return kgo.NewClient(
		kgo.SeedBrokers(brokers...),
		kgo.RecordRetries(0),
		kgo.RecordDeliveryTimeout(timeout),
		kgo.ProduceRequestTimeout(timeout),
	)
}

func NewConsumer(client *kgo.Client, handler Handler, group, topic string, timeout time.Duration, meter metric.Meter, logger *slog.Logger, tracer trace.Tracer) (*Consumer, error) {
	if err := registerLag(client, group, topic, timeout, meter, logger); err != nil {
		return nil, err
	}
	c := &Consumer{
		handler: handler, log: logger, timeout: timeout, tracer: tracer,
		tasks: make(map[int32]*partitionTask),
	}
	opts := append(client.Opts(),
		kgo.ConsumerGroup(group), kgo.ConsumeTopics(topic), kgo.DisableAutoCommit(),
		kgo.BlockRebalanceOnPoll(), kgo.OnPartitionsRevoked(c.revoke), kgo.OnPartitionsLost(c.revoke),
	)
	groupClient, err := kgo.NewClient(opts...)
	if err != nil {
		return nil, err
	}
	c.client = groupClient
	return c, nil
}

func (c *Consumer) revoke(_ context.Context, _ *kgo.Client, revoked map[string][]int32) {
	var pending []*partitionTask
	c.tasksMu.Lock()
	for _, partitions := range revoked {
		for _, p := range partitions {
			if task := c.tasks[p]; task != nil {
				task.cancel()
				pending = append(pending, task)
			}
		}
	}
	c.tasksMu.Unlock()
	for _, task := range pending {
		<-task.done
	}
}

func (c *Consumer) Close() { c.client.CloseAllowingRebalance() }

func (c *Consumer) Run(pollCtx, workCtx context.Context) {
	const maxActivePartitions = 4
	slots := make(chan struct{}, maxActivePartitions)
	var workers sync.WaitGroup
	defer workers.Wait()
	for pollCtx.Err() == nil {
		select {
		case slots <- struct{}{}:
		case <-pollCtx.Done():
			return
		}
		batch := c.client.PollRecords(pollCtx, 1)
		if pollCtx.Err() == nil && !batch.IsClientClosed() {
			for _, fetchErr := range batch.Errors() {
				c.log.ErrorContext(pollCtx, "fetch commands", "topic", fetchErr.Topic, "partition", fetchErr.Partition, "error", fetchErr.Err)
			}
		}

		it := batch.RecordIter()
		if it.Done() {
			<-slots
		} else {
			c.dispatch(workCtx, it.Next(), &workers, slots)
		}
		c.client.AllowRebalance()
		if batch.IsClientClosed() {
			return
		}
	}
}

func (c *Consumer) dispatch(workCtx context.Context, r *kgo.Record, workers *sync.WaitGroup, slots <-chan struct{}) {
	partition := map[string][]int32{r.Topic: {r.Partition}}
	c.client.PauseFetchPartitions(partition)
	ctx, cancel := context.WithCancel(workCtx)
	task := &partitionTask{cancel: cancel, done: make(chan struct{})}
	c.tasksMu.Lock()
	c.tasks[r.Partition] = task
	c.tasksMu.Unlock()

	workers.Go(func() {
		defer cancel()
		c.process(ctx, r)

		c.tasksMu.Lock()
		delete(c.tasks, r.Partition)
		c.client.ResumeFetchPartitions(partition)
		close(task.done)
		c.tasksMu.Unlock()
		<-slots
	})
}

func (c *Consumer) process(ctx context.Context, r *kgo.Record) {
	ctx, span := c.tracer.Start(extract(ctx, r), "consume", trace.WithSpanKind(trace.SpanKindConsumer), trace.WithAttributes(attribute.String("messaging.destination.name", r.Topic)))
	defer span.End()
	err := c.handler.Handle(ctx, r)
	c.offsetsMu.Lock()
	defer c.offsetsMu.Unlock()
	if err == nil {
		commitCtx, cancel := context.WithTimeout(ctx, c.timeout)
		err = c.client.CommitRecords(commitCtx, r)
		cancel()
	}
	if err == nil {
		return
	}
	span.RecordError(err)
	span.SetStatus(codes.Error, "offset unconfirmed")
	c.log.ErrorContext(ctx, "command offset unconfirmed", "topic", r.Topic, "partition", r.Partition, "offset", r.Offset, "error", err)
	if ctx.Err() == nil {
		c.client.SetOffsets(map[string]map[int32]kgo.EpochOffset{r.Topic: {r.Partition: {Epoch: r.LeaderEpoch, Offset: r.Offset}}})
	}
}
