//go:build integration

package trip_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	kafkago "github.com/segmentio/kafka-go"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/Nikola4667636/template/internal/consumer/tripcommands"
	domain "github.com/Nikola4667636/template/internal/domain/trip"
	kafkainfra "github.com/Nikola4667636/template/internal/infra/kafka"
	"github.com/Nikola4667636/template/internal/usecase/trip/create"
	createcommand "github.com/Nikola4667636/template/internal/usecase/trip/create_command"
)

func TestProcessedCommandsMigrationDownAndUp(t *testing.T) {
	db := newTestDatabase(t)
	migrationDB := stdlib.OpenDBFromPool(db.pool)
	defer func() { _ = migrationDB.Close() }()
	provider, err := goose.NewProvider(goose.DialectPostgres, migrationDB, os.DirFS(filepath.Join("..", "..", "..", "migrations")), goose.WithDisableGlobalRegistry(true))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Down(t.Context()); err != nil {
		t.Fatalf("migration down: %v", err)
	}
	var exists bool
	if err := db.pool.QueryRow(t.Context(), "SELECT to_regclass('processed_commands') IS NOT NULL").Scan(&exists); err != nil || exists {
		t.Fatalf("table after down: exists = %v, error = %v", exists, err)
	}
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatalf("migration up: %v", err)
	}
	if err := db.pool.QueryRow(t.Context(), "SELECT to_regclass('processed_commands') IS NOT NULL").Scan(&exists); err != nil || !exists {
		t.Fatalf("table after up: exists = %v, error = %v", exists, err)
	}
}

func TestCommandKafkaToDatabase(t *testing.T) {
	db := newTestDatabase(t)
	broker := os.Getenv("BROKER_BROKERS")
	if broker == "" {
		t.Fatal("BROKER_BROKERS is required")
	}
	brokers := strings.Split(broker, ",")
	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")
	topic, dlq, group := "trip.test."+suffix, "trip.test.dlq."+suffix, "trip.test.group."+suffix
	client := &kafkago.Client{Addr: kafkago.TCP(brokers...), Timeout: 5 * time.Second}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	response, err := client.CreateTopics(ctx, &kafkago.CreateTopicsRequest{Topics: []kafkago.TopicConfig{{Topic: topic, NumPartitions: 1, ReplicationFactor: 1}, {Topic: dlq, NumPartitions: 1, ReplicationFactor: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	for name, topicErr := range response.Errors {
		if topicErr != nil {
			t.Fatalf("create topic %s: %v", name, topicErr)
		}
	}
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.WithoutCancel(t.Context()), 5*time.Second)
		defer done()
		_, _ = client.DeleteTopics(cleanup, &kafkago.DeleteTopicsRequest{Topics: []string{topic, dlq}})
	})
	creator := createcommand.New(db.repo, db.tx, create.New(db.repo, db.tx, time.Now))
	traces := sdktrace.NewTracerProvider()
	defer func() { _ = traces.Shutdown(context.WithoutCancel(t.Context())) }()
	reader := sdkmetric.NewManualReader()
	meters := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = meters.Shutdown(context.WithoutCancel(t.Context())) })
	consumer, err := kafkainfra.NewConsumer(brokers, topic, dlq, group, 5*time.Second, tripcommands.New(creator), slog.New(slog.NewJSONHandler(io.Discard, nil)), meters.Meter("test"), traces.Tracer("test"))
	if err != nil {
		t.Fatal(err)
	}
	if err := consumer.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stop, done := context.WithTimeout(context.WithoutCancel(t.Context()), 5*time.Second)
		defer done()
		if err := consumer.Shutdown(stop); err != nil {
			t.Errorf("stop consumer: %v", err)
		}
	})
	id, user, driver := uuid.New(), uuid.New(), uuid.New()
	payload, err := json.Marshal(map[string]any{"command_id": id, "user_id": user, "driver_id": driver, "start_point": map[string]any{"latitude": 1, "longitude": 2}, "end_point": map[string]any{"latitude": 3, "longitude": 4}, "price": 10, "issued_at": time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	writer := &kafkago.Writer{Addr: kafkago.TCP(brokers...), Topic: topic, RequiredAcks: kafkago.RequireAll}
	defer writer.Close()
	invalid := kafkago.Message{Key: []byte(driver.String()), Value: []byte("{"), Headers: []kafkago.Header{{Key: "source", Value: []byte("test")}}}
	if err := writer.WriteMessages(ctx, invalid, kafkago.Message{Key: []byte(driver.String()), Value: payload}, kafkago.Message{Key: []byte(driver.String()), Value: payload}); err != nil {
		t.Fatal(err)
	}
	dlqReader := kafkago.NewReader(kafkago.ReaderConfig{Brokers: brokers, Topic: dlq, Partition: 0, MaxWait: time.Second})
	defer dlqReader.Close()
	message, err := dlqReader.FetchMessage(ctx)
	if err != nil {
		t.Fatalf("read DLQ: %v", err)
	}
	if string(message.Value) != string(invalid.Value) || string(message.Key) != string(invalid.Key) {
		t.Fatalf("DLQ changed original message: %s %s", message.Key, message.Value)
	}
	headers := make(map[string]string)
	for _, header := range message.Headers {
		headers[header.Key] = string(header.Value)
	}
	if headers["source"] != "test" || headers["dlq.reason"] == "" || headers["dlq.original_topic"] != topic || headers["dlq.original_offset"] != "0" {
		t.Fatalf("invalid DLQ headers: %v", headers)
	}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		var count int
		err := db.pool.QueryRow(ctx, "SELECT count(*) FROM processed_commands WHERE command_id = $1", id).Scan(&count)
		var data metricdata.ResourceMetrics
		collectErr := reader.Collect(ctx, &data)
		if err == nil && count == 1 && collectErr == nil && hasDuplicate(data) {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("command not processed: %v (%v)", ctx.Err(), err)
		case <-ticker.C:
		}
	}
	var count int
	if err := db.pool.QueryRow(ctx, "SELECT count(*) FROM trips WHERE driver_id = $1 AND status = $2", driver, string(domain.TripStatusActive)).Scan(&count); err != nil || count != 1 {
		t.Fatalf("trips count %d: %v", count, err)
	}
	var processedID uuid.UUID
	if err := db.pool.QueryRow(ctx, "SELECT trip_id FROM processed_commands WHERE command_id = $1", id).Scan(&processedID); err != nil {
		t.Fatal(fmt.Errorf("processed trip: %w", err))
	}
}

func hasDuplicate(data metricdata.ResourceMetrics) bool {
	for _, scope := range data.ScopeMetrics {
		for _, m := range scope.Metrics {
			if m.Name != "tripgo.commands.consumed" {
				continue
			}
			sum, ok := m.Data.(metricdata.Sum[int64])
			if !ok {
				continue
			}
			for _, point := range sum.DataPoints {
				value, ok := point.Attributes.Value("result")
				if ok && value.AsString() == "duplicate" && point.Value > 0 {
					return true
				}
			}
		}
	}
	return false
}

func TestConcurrentDuplicateCommandsAndRollback(t *testing.T) {
	db := newTestDatabase(t)
	creator := create.New(db.repo, db.tx, time.Now)
	command := createcommand.New(db.repo, db.tx, creator)
	commandID, driverID := uuid.New(), uuid.New()
	params := domain.CreateTripParams{UserID: uuid.New(), DriverID: driverID}
	type result struct {
		duplicate bool
		err       error
	}
	results := make(chan result, 2)
	start := make(chan struct{})
	for range 2 {
		go func() {
			<-start
			duplicate, err := command.Execute(t.Context(), commandID, params)
			results <- result{duplicate, err}
		}()
	}
	close(start)
	duplicates := 0
	for range 2 {
		got := <-results
		if got.err != nil {
			t.Fatal(got.err)
		}
		if got.duplicate {
			duplicates++
		}
	}
	if duplicates != 1 {
		t.Fatalf("duplicates = %d, want 1", duplicates)
	}
	var count int
	if err := db.pool.QueryRow(t.Context(), "SELECT count(*) FROM trips WHERE driver_id = $1", driverID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("trips count %d: %v", count, err)
	}
	otherDriver := uuid.New()
	err := db.tx.Do(t.Context(), func(ctx context.Context) error {
		if _, err := creator.Execute(ctx, domain.CreateTripParams{UserID: uuid.New(), DriverID: otherDriver}); err != nil {
			return err
		}
		return db.repo.MarkCommandProcessed(ctx, uuid.New(), uuid.New())
	})
	if err == nil {
		t.Fatal("expected foreign key error")
	}
	if err := db.pool.QueryRow(t.Context(), "SELECT count(*) FROM trips WHERE driver_id = $1", otherDriver).Scan(&count); err != nil || count != 0 {
		t.Fatalf("rolled back trips count %d: %v", count, err)
	}
}
