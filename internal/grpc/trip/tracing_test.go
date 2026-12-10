package trip

import (
	"context"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/metric/noop"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	domain "github.com/Nikola4667636/template/internal/domain/trip"
	api "github.com/Nikola4667636/template/internal/generated/trip/v1"
	"github.com/Nikola4667636/template/internal/infra/rpc"
)

func TestGRPCTracePropagation(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	t.Cleanup(func() { _ = provider.Shutdown(context.WithoutCancel(t.Context())) })
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	instrumentation, err := rpc.New(logger, noop.NewMeterProvider().Meter("test"), provider.Tracer("test"))
	if err != nil {
		t.Fatal(err)
	}
	ctrl := gomock.NewController(t)
	get := NewMockgetter(ctrl)
	id := uuid.New()
	var gotTrace trace.TraceID
	get.EXPECT().Execute(gomock.Any(), id).DoAndReturn(func(ctx context.Context, _ uuid.UUID) (*domain.Trip, error) {
		gotTrace = trace.SpanContextFromContext(ctx).TraceID()
		return &domain.Trip{ID: id, Status: domain.TripStatusActive}, nil
	})
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer(grpc.ChainUnaryInterceptor(instrumentation.UnaryServer))
	api.RegisterTripServiceServer(server, New(nil, get, nil, nil, nil, nil))
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { server.Stop(); _ = listener.Close() })
	conn, err := grpc.NewClient("passthrough:///buf", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }), grpc.WithChainUnaryInterceptor(instrumentation.UnaryClient))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ctx, parent := provider.Tracer("test").Start(ctx, "parent")
	_, err = api.NewTripServiceClient(conn).GetTrip(ctx, &api.GetTripRequest{TripId: id.String()})
	parent.End()
	if err != nil {
		t.Fatal(err)
	}
	if gotTrace != parent.SpanContext().TraceID() {
		t.Fatalf("trace ID = %v", gotTrace)
	}
	spans := exporter.GetSpans()
	if len(spans) != 3 {
		t.Fatalf("spans = %d, want parent, client and server", len(spans))
	}
}
