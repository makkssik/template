package kafka

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/metric"
)

func registerLag(client *kgo.Client, group, topic string, timeout time.Duration, meter metric.Meter, logger *slog.Logger) error {
	admin := kadm.NewClient(client)
	_, err := meter.Int64ObservableGauge("tripgo.consumer.lag", metric.WithInt64Callback(func(ctx context.Context, o metric.Int64Observer) error {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		value, err := groupLag(ctx, admin, group, topic)
		if err != nil {
			logger.WarnContext(ctx, "read consumer group lag", "group", group, "error", err)
			return nil
		}
		o.Observe(value)
		return nil
	}))
	return err
}

func groupLag(ctx context.Context, admin *kadm.Client, group, topic string) (int64, error) {
	groups, err := admin.Lag(ctx, group)
	if err != nil {
		return 0, err
	}
	lag, ok := groups[group]
	if !ok {
		return 0, fmt.Errorf("group %s missing from lag response", group)
	}
	if err := lag.Error(); err != nil {
		return 0, err
	}
	for _, partition := range lag.Lag[topic] {
		if partition.Err != nil {
			return 0, partition.Err
		}
	}
	return lag.Lag.TotalByTopic()[topic].Lag, nil
}
