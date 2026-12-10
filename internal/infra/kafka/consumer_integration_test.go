//go:build integration

package kafka

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	kafkago "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel/metric/noop"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.uber.org/mock/gomock"
)

func TestConsumerFinishesAndCommitsBeforeShutdown(t *testing.T) {
	brokers := strings.Split(os.Getenv("BROKER_BROKERS"), ",")
	if len(brokers) == 1 && brokers[0] == "" {
		t.Fatal("BROKER_BROKERS is required")
	}
	name := strings.ReplaceAll(uuid.NewString(), "-", "")
	topic, group := "trip.shutdown."+name, "trip.shutdown.group."+name
	client := &kafkago.Client{Addr: kafkago.TCP(brokers...), Timeout: 5 * time.Second}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	created, err := client.CreateTopics(ctx, &kafkago.CreateTopicsRequest{Topics: []kafkago.TopicConfig{{Topic: topic, NumPartitions: 1, ReplicationFactor: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := created.Errors[topic]; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanupCtx, stop := context.WithTimeout(context.WithoutCancel(t.Context()), 5*time.Second)
		defer stop()
		_, _ = client.DeleteTopics(cleanupCtx, &kafkago.DeleteTopicsRequest{Topics: []string{topic}})
	})
	traces := sdktrace.NewTracerProvider()
	defer func() { _ = traces.Shutdown(context.WithoutCancel(t.Context())) }()
	handler := NewMockcommandHandler(gomock.NewController(t))
	started, release, stoppedReading := make(chan struct{}), make(chan struct{}), make(chan struct{})
	handler.EXPECT().Execute(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, _, _ []byte) (string, error) {
		close(started)
		select {
		case <-release:
			return "ok", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	})
	consumer, err := NewConsumer(brokers, topic, topic+".dlq", group, 5*time.Second, handler, slog.New(slog.NewJSONHandler(io.Discard, nil)), noop.NewMeterProvider().Meter("test"), traces.Tracer("test"))
	if err != nil {
		t.Fatal(err)
	}
	if err := consumer.Start(ctx); err != nil {
		t.Fatal(err)
	}
	var releaseOnce, stopOnce sync.Once
	releaseHandler := func() { releaseOnce.Do(func() { close(release) }) }
	originalCancel := consumer.cancel
	consumer.cancel = func() { originalCancel(); stopOnce.Do(func() { close(stoppedReading) }) }
	t.Cleanup(func() {
		releaseHandler()
		shutdownCtx, stop := context.WithTimeout(context.WithoutCancel(t.Context()), 5*time.Second)
		defer stop()
		if err := consumer.Shutdown(shutdownCtx); err != nil {
			t.Errorf("consumer cleanup: %v", err)
		}
	})
	writer := &kafkago.Writer{Addr: kafkago.TCP(brokers...), Topic: topic, RequiredAcks: kafkago.RequireAll}
	defer func() { _ = writer.Close() }()
	if err := writer.WriteMessages(ctx, kafkago.Message{Value: []byte("command")}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	shutdown := make(chan error, 1)
	go func() { shutdown <- consumer.Shutdown(ctx) }()
	select {
	case <-stoppedReading:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case err := <-shutdown:
		t.Fatalf("shutdown returned before completing the command: %v", err)
	default:
	}
	releaseHandler()
	select {
	case err := <-shutdown:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	offsets, err := client.OffsetFetch(ctx, &kafkago.OffsetFetchRequest{GroupID: group, Topics: map[string][]int{topic: {0}}})
	if err != nil {
		t.Fatal(err)
	}
	parts := offsets.Topics[topic]
	if offsets.Error != nil || len(parts) != 1 || parts[0].Error != nil || parts[0].CommittedOffset != 1 {
		t.Fatalf("committed offsets = %+v, error %v", parts, offsets.Error)
	}
}
