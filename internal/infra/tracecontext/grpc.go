package tracecontext

import (
	"context"

	"go.opentelemetry.io/otel/propagation"
	"google.golang.org/grpc/metadata"
)

func Incoming(ctx context.Context) context.Context {
	md, _ := metadata.FromIncomingContext(ctx)
	tc := propagation.TraceContext{}
	carrier := propagation.MapCarrier{}
	for _, key := range tc.Fields() {
		if values := md.Get(key); len(values) > 0 {
			carrier.Set(key, values[0])
		}
	}
	return tc.Extract(ctx, carrier)
}

func Outgoing(ctx context.Context) context.Context {
	md, _ := metadata.FromOutgoingContext(ctx)
	if md == nil {
		md = metadata.MD{}
	}
	carrier := propagation.MapCarrier{}
	propagation.TraceContext{}.Inject(ctx, carrier)
	for key, value := range carrier {
		md.Set(key, value)
	}
	return metadata.NewOutgoingContext(ctx, md)
}
