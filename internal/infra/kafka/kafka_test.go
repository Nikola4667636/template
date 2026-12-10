package kafka

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	kafkago "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/mock/gomock"

	"github.com/Nikola4667636/template/internal/domain/trip"
)

const testBroker = "localhost:1"

func TestCompletedEvent(t *testing.T) {
	ctrl := gomock.NewController(t)
	writer := NewMockmessageWriter(ctrl)
	provider := sdktrace.NewTracerProvider()
	defer func() { _ = provider.Shutdown(t.Context()) }()
	meter := noop.NewMeterProvider().Meter("test")
	p, err := NewPublisher([]string{testBroker}, "trip.events.v1", time.Second, meter, provider.Tracer("test"))
	if err != nil {
		t.Fatal(err)
	}
	p.writer = writer
	id, driver, user := uuid.New(), uuid.New(), uuid.New()
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	writer.EXPECT().WriteMessages(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, messages ...kafkago.Message) error {
		if len(messages) != 1 {
			t.Fatalf("messages = %d", len(messages))
		}
		m := messages[0]
		if m.Topic != "trip.events.v1" || string(m.Key) != id.String() {
			t.Fatalf("message = %+v", m)
		}
		var event completedEvent
		if err := json.Unmarshal(m.Value, &event); err != nil {
			t.Fatal(err)
		}
		if event.TripID != id || event.DriverID != driver || event.UserID != user || event.EventType != "trip.completed" {
			t.Fatalf("event = %+v", event)
		}
		headers := map[string]string{}
		for _, h := range m.Headers {
			headers[h.Key] = string(h.Value)
		}
		if headers["event_id"] != event.EventID || headers["event_type"] != event.EventType || headers["content-type"] != "application/json" || headers["traceparent"] == "" {
			t.Fatalf("headers = %v", headers)
		}
		return nil
	})
	if err := p.Publish(t.Context(), &trip.Trip{ID: id, DriverID: driver, UserID: user, StartedAt: at, FinishedAt: &at}); err != nil {
		t.Fatal(err)
	}
}

func TestPublishFailureCountsError(t *testing.T) {
	ctrl := gomock.NewController(t)
	writer := NewMockmessageWriter(ctrl)
	reader := sdkmetric.NewManualReader()
	meters := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	defer func() { _ = meters.Shutdown(t.Context()) }()
	traces := sdktrace.NewTracerProvider()
	defer func() { _ = traces.Shutdown(t.Context()) }()
	publisher, err := NewPublisher([]string{testBroker}, "topic", time.Second, meters.Meter("test"), traces.Tracer("test"))
	if err != nil {
		t.Fatal(err)
	}
	publisher.writer = writer
	failure := errors.New("broker unavailable")
	writer.EXPECT().WriteMessages(gomock.Any(), gomock.Any()).Return(failure)
	at := time.Now()
	if err := publisher.Publish(t.Context(), &trip.Trip{ID: uuid.New(), FinishedAt: &at}); !errors.Is(err, failure) {
		t.Fatalf("got %v", err)
	}
	var data metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &data); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, scope := range data.ScopeMetrics {
		for _, m := range scope.Metrics {
			if m.Name != "tripgo.events.published" {
				continue
			}
			sum, ok := m.Data.(metricdata.Sum[int64])
			if !ok {
				continue
			}
			for _, point := range sum.DataPoints {
				result, ok := point.Attributes.Value("result")
				if ok && result.AsString() == "error" && point.Value == 1 {
					found = true
				}
			}
		}
	}
	if !found {
		t.Fatal("missing publish error metric")
	}
}

func TestDLQFailureReturnsError(t *testing.T) {
	ctrl := gomock.NewController(t)
	writer := NewMockmessageWriter(ctrl)
	handler := NewMockcommandHandler(ctrl)
	traces := sdktrace.NewTracerProvider()
	defer func() { _ = traces.Shutdown(t.Context()) }()
	consumer, err := NewConsumer([]string{testBroker}, "topic", "dlq", "group", time.Second, handler, slog.New(slog.NewJSONHandler(io.Discard, nil)), noop.NewMeterProvider().Meter("test"), traces.Tracer("test"))
	if err != nil {
		t.Fatal(err)
	}
	consumer.writer = writer
	message := kafkago.Message{Topic: "topic", Value: []byte("bad")}
	handler.EXPECT().Execute(gomock.Any(), message.Value, message.Key).Return("invalid", errors.New("invalid"))
	failure := errors.New("DLQ unavailable")
	writer.EXPECT().WriteMessages(gomock.Any(), gomock.Any()).Return(failure)
	if err := consumer.process(t.Context(), message); !errors.Is(err, failure) {
		t.Fatalf("got %v", err)
	}
}

func TestCommandTimeoutStillAllowsDLQ(t *testing.T) {
	ctrl := gomock.NewController(t)
	writer := NewMockmessageWriter(ctrl)
	handler := NewMockcommandHandler(ctrl)
	traces := sdktrace.NewTracerProvider()
	defer func() { _ = traces.Shutdown(t.Context()) }()
	consumer, err := NewConsumer([]string{testBroker}, "topic", "dlq", "group", 100*time.Millisecond, handler, slog.New(slog.NewJSONHandler(io.Discard, nil)), noop.NewMeterProvider().Meter("test"), traces.Tracer("test"))
	if err != nil {
		t.Fatal(err)
	}
	consumer.writer = writer
	message := kafkago.Message{Topic: "topic", Value: []byte("command")}
	handler.EXPECT().Execute(gomock.Any(), message.Value, message.Key).DoAndReturn(func(ctx context.Context, _, _ []byte) (string, error) {
		<-ctx.Done()
		return "processing_error", ctx.Err()
	})
	writer.EXPECT().WriteMessages(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, messages ...kafkago.Message) error {
		if err := ctx.Err(); err != nil {
			t.Errorf("DLQ context is already cancelled: %v", err)
		}
		if len(messages) != 1 || messages[0].Topic != "dlq" {
			t.Errorf("unexpected DLQ message: %v", messages)
		}
		return nil
	})
	if err := consumer.process(t.Context(), message); err != nil {
		t.Fatal(err)
	}
}

func TestTracePropagationThroughMessage(t *testing.T) {
	ctrl := gomock.NewController(t)
	writer := NewMockmessageWriter(ctrl)
	handler := NewMockcommandHandler(ctrl)
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	defer func() { _ = provider.Shutdown(t.Context()) }()
	tracer := provider.Tracer("test")
	meter := noop.NewMeterProvider().Meter("test")
	publisher, err := NewPublisher([]string{testBroker}, "topic", time.Second, meter, tracer)
	if err != nil {
		t.Fatal(err)
	}
	publisher.writer = writer
	consumer, err := NewConsumer([]string{testBroker}, "topic", "dlq", "group", time.Second, handler, slog.New(slog.NewJSONHandler(io.Discard, nil)), meter, tracer)
	if err != nil {
		t.Fatal(err)
	}
	var message kafkago.Message
	writer.EXPECT().WriteMessages(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, values ...kafkago.Message) error { message = values[0]; return nil })
	ctx, parent := tracer.Start(t.Context(), "parent")
	finished := time.Now()
	if err := publisher.Publish(ctx, &trip.Trip{ID: uuid.New(), FinishedAt: &finished}); err != nil {
		t.Fatal(err)
	}
	handler.EXPECT().Execute(gomock.Any(), message.Value, message.Key).DoAndReturn(func(ctx context.Context, _, _ []byte) (string, error) {
		if trace.SpanContextFromContext(ctx).TraceID() != parent.SpanContext().TraceID() {
			t.Error("trace ID changed")
		}
		return "ok", nil
	})
	if err := consumer.process(t.Context(), message); err != nil {
		t.Fatal(err)
	}
	parent.End()
	spans := exporter.GetSpans()
	if len(spans) != 3 {
		t.Fatalf("got %d spans", len(spans))
	}
	if spans[0].Name != "publish topic" || spans[1].Name != "consume topic" || spans[1].Parent.SpanID() != spans[0].SpanContext.SpanID() {
		t.Fatalf("broken span chain: %+v", spans)
	}
}

func TestDLQPreservesMessage(t *testing.T) {
	ctrl := gomock.NewController(t)
	handler := NewMockcommandHandler(ctrl)
	writer := NewMockmessageWriter(ctrl)
	provider := sdktrace.NewTracerProvider()
	defer func() { _ = provider.Shutdown(t.Context()) }()
	c, err := NewConsumer([]string{testBroker}, "trip.commands.v1", "trip.commands.v1.dlq", "test", time.Second, handler, slog.New(slog.NewJSONHandler(io.Discard, nil)), noop.NewMeterProvider().Meter("test"), provider.Tracer("test"))
	if err != nil {
		t.Fatal(err)
	}
	c.writer = writer
	bad := kafkago.Message{Topic: "trip.commands.v1", Partition: 2, Offset: 17, Key: []byte("key"), Value: []byte("bad")}
	good := kafkago.Message{Topic: "trip.commands.v1", Partition: 2, Offset: 18, Key: []byte("key"), Value: []byte("good")}
	first := handler.EXPECT().Execute(gomock.Any(), bad.Value, bad.Key).Return("invalid_json", errors.New("bad JSON"))
	handler.EXPECT().Execute(gomock.Any(), good.Value, good.Key).Return("ok", nil).After(first)
	writer.EXPECT().WriteMessages(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, messages ...kafkago.Message) error {
		m := messages[0]
		if m.Topic != "trip.commands.v1.dlq" || string(m.Value) != "bad" || string(m.Key) != "key" {
			t.Fatalf("DLQ message = %+v", m)
		}
		headers := map[string]string{}
		for _, h := range m.Headers {
			headers[h.Key] = string(h.Value)
		}
		for _, key := range []string{"dlq.reason", "dlq.error", "dlq.original_topic", "dlq.original_partition", "dlq.original_offset", "dlq.occurred_at"} {
			if headers[key] == "" {
				t.Errorf("missing %s", key)
			}
		}
		if headers["dlq.original_partition"] != "2" || headers["dlq.original_offset"] != "17" || !strings.Contains(headers["dlq.error"], "bad JSON") {
			t.Errorf("headers = %v", headers)
		}
		return nil
	})
	if err := c.process(t.Context(), bad); err != nil {
		t.Fatal(err)
	}
	if err := c.process(t.Context(), good); err != nil {
		t.Fatal(err)
	}
}
