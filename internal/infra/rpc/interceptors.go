package rpc

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"go.opentelemetry.io/otel/attribute"
	otelcodes "go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type carrier metadata.MD

func (c carrier) Get(key string) string {
	values := metadata.MD(c).Get(key)
	if len(values) == 0 {
		return ""
	}
	return values[0]
}
func (c carrier) Set(key, value string) { metadata.MD(c).Set(key, value) }
func (c carrier) Keys() []string {
	keys := make([]string, 0, len(c))
	for key := range c {
		keys = append(keys, key)
	}
	return keys
}

type Instruments struct {
	logger *slog.Logger
	tracer trace.Tracer
	server metric.Float64Histogram
	client metric.Float64Histogram
}

func New(logger *slog.Logger, meter metric.Meter, tracer trace.Tracer) (*Instruments, error) {
	server, err := meter.Float64Histogram("rpc.server.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, err
	}
	client, err := meter.Float64Histogram("rpc.client.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, err
	}
	return &Instruments{logger: logger, tracer: tracer, server: server, client: client}, nil
}

func (i *Instruments) start(ctx context.Context, method string, kind trace.SpanKind) (context.Context, trace.Span) {
	return i.tracer.Start(ctx, method, trace.WithSpanKind(kind), trace.WithAttributes(attribute.String("rpc.method", method)))
}

func (i *Instruments) finish(ctx context.Context, span trace.Span, method string, start time.Time, err error, histogram metric.Float64Histogram) {
	code := status.Code(err)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(otelcodes.Error, "rpc failed")
		span.SetAttributes(attribute.String("error.type", code.String()))
	}
	span.SetAttributes(attribute.Int("rpc.grpc.status_code", int(code)))
	histogram.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(attribute.String("rpc.method", method), attribute.Int("rpc.grpc.status_code", int(code))))
	span.End()
}

func (i *Instruments) UnaryServer(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (result any, err error) {
	md, _ := metadata.FromIncomingContext(ctx)
	ctx = propagation.TraceContext{}.Extract(ctx, carrier(md))
	ctx, span := i.start(ctx, info.FullMethod, trace.SpanKindServer)
	started := time.Now()
	defer func() {
		var panicValue any
		var stack string
		if value := recover(); value != nil {
			panicValue = value
			stack = string(debug.Stack())
			err = status.Error(codes.Internal, "internal error")
		}
		i.finish(ctx, span, info.FullMethod, started, err, i.server)
		level := slog.LevelInfo
		if status.Code(err) == codes.Internal {
			level = slog.LevelError
		}
		attrs := []any{"method", info.FullMethod, "status", status.Code(err).String(), "duration_ms", float64(time.Since(started).Microseconds()) / 1000}
		if panicValue != nil {
			attrs = append(attrs, "error", fmt.Sprint(panicValue), "stack", stack)
		} else if level == slog.LevelError {
			attrs = append(attrs, "error", err)
		}
		i.logger.Log(ctx, level, "grpc request handled", attrs...)
	}()
	return handler(ctx, req)
}

type serverStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (s *serverStream) Context() context.Context { return s.ctx }

func (i *Instruments) StreamServer(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) (err error) {
	md, _ := metadata.FromIncomingContext(stream.Context())
	ctx := propagation.TraceContext{}.Extract(stream.Context(), carrier(md))
	ctx, span := i.start(ctx, info.FullMethod, trace.SpanKindServer)
	started := time.Now()
	defer func() {
		var panicValue any
		var stack string
		if value := recover(); value != nil {
			panicValue = value
			stack = string(debug.Stack())
			err = status.Error(codes.Internal, "internal error")
		}
		i.finish(ctx, span, info.FullMethod, started, err, i.server)
		level := slog.LevelInfo
		if status.Code(err) == codes.Internal {
			level = slog.LevelError
		}
		attrs := []any{"method", info.FullMethod, "status", status.Code(err).String(), "duration_ms", float64(time.Since(started).Microseconds()) / 1000}
		if panicValue != nil {
			attrs = append(attrs, "error", fmt.Sprint(panicValue), "stack", stack)
		} else if level == slog.LevelError {
			attrs = append(attrs, "error", err)
		}
		i.logger.Log(ctx, level, "grpc stream handled", attrs...)
	}()
	return handler(srv, &serverStream{ServerStream: stream, ctx: ctx})
}

func (i *Instruments) UnaryClient(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) (err error) {
	ctx, span := i.start(ctx, method, trace.SpanKindClient)
	started := time.Now()
	defer func() { i.finish(ctx, span, method, started, err, i.client) }()
	md, _ := metadata.FromOutgoingContext(ctx)
	md = md.Copy()
	if md == nil {
		md = metadata.MD{}
	}
	propagation.TraceContext{}.Inject(ctx, carrier(md))
	ctx = metadata.NewOutgoingContext(ctx, md)
	return invoker(ctx, method, req, reply, cc, opts...)
}
