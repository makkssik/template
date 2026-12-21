package kafka

import (
	"context"
	"slices"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/propagation"
)

func inject(ctx context.Context, r *kgo.Record) {
	tc := propagation.TraceContext{}
	fields := tc.Fields()
	r.Headers = slices.DeleteFunc(r.Headers, func(h kgo.RecordHeader) bool { return slices.Contains(fields, h.Key) })
	carrier := propagation.MapCarrier{}
	tc.Inject(ctx, carrier)
	for _, key := range fields {
		if value := carrier.Get(key); value != "" {
			r.Headers = append(r.Headers, kgo.RecordHeader{Key: key, Value: []byte(value)})
		}
	}
}

func extract(ctx context.Context, r *kgo.Record) context.Context {
	tc := propagation.TraceContext{}
	carrier := propagation.MapCarrier{}
	for _, h := range r.Headers {
		if slices.Contains(tc.Fields(), h.Key) {
			carrier.Set(h.Key, string(h.Value))
		}
	}
	return tc.Extract(ctx, carrier)
}
