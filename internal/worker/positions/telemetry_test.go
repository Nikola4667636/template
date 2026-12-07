package positions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.uber.org/mock/gomock"

	"github.com/Nikola4667636/template/internal/domain/trip"
)

func collectMetrics(t *testing.T, reader *sdkmetric.ManualReader) map[string]metricdata.Metrics {
	t.Helper()
	var data metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &data); err != nil {
		t.Fatal(err)
	}
	metrics := make(map[string]metricdata.Metrics)
	for _, scope := range data.ScopeMetrics {
		for _, current := range scope.Metrics {
			metrics[current.Name] = current
		}
	}
	return metrics
}

func resultCounts(data metricdata.Metrics) map[string]int64 {
	counts := make(map[string]int64)
	for _, point := range data.Data.(metricdata.Sum[int64]).DataPoints {
		result, _ := point.Attributes.Value(attribute.Key("result"))
		counts[result.AsString()] = point.Value
	}
	return counts
}

func TestScanAndProcessingEmitMetricsAndSpanLinks(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	meterProvider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	recorder := tracetest.NewSpanRecorder()
	traceProvider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	t.Cleanup(func() {
		_ = meterProvider.Shutdown(context.Background())
		_ = traceProvider.Shutdown(context.Background())
	})
	pool, repo, push, _ := testPool(t, 1, 1, WithTelemetry(meterProvider.Meter("test"), traceProvider.Tracer("test")))
	first, second, third := staleTrip(), staleTrip(), staleTrip()
	repo.EXPECT().SelectStaleTrips(gomock.Any()).Return([]trip.StaleTrip{first, second}, nil).Times(2)
	for range 2 {
		if err := pool.scan(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	pool.Cancel(first.ID)
	if _, err := pool.process(t.Context(), <-pool.queue); err != nil {
		t.Fatal(err)
	}
	push.EXPECT().RequestPosition(gomock.Any(), second.ID, second.DriverID).Return(errors.New("push unavailable"))
	requireStatus(t, pool.enqueue(t.Context(), second), StatusQueued)
	if _, err := pool.process(t.Context(), <-pool.queue); err == nil {
		t.Fatal("push failure must be returned")
	}
	push.EXPECT().RequestPosition(gomock.Any(), third.ID, third.DriverID).Return(nil)
	requireStatus(t, pool.enqueue(t.Context(), third), StatusQueued)
	if _, err := pool.process(t.Context(), <-pool.queue); err != nil {
		t.Fatal(err)
	}

	metrics := collectMetrics(t, reader)
	checks := resultCounts(metrics["tripgo.stale_checks"])
	for result, want := range map[string]int64{StatusQueued: 1, StatusDuplicate: 1, StatusDropped: 2} {
		if checks[result] != want {
			t.Errorf("stale_checks[%s] = %d, want %d", result, checks[result], want)
		}
	}
	requests := resultCounts(metrics["tripgo.position_requests"])
	for _, result := range []string{StatusSuccess, StatusError, StatusCancelled} {
		if requests[result] != 1 {
			t.Errorf("position_requests[%s] = %d, want one", result, requests[result])
		}
	}
	histogram := metrics["tripgo.position_requests.duration"]
	if histogram.Unit != "s" {
		t.Errorf("duration unit = %q, want seconds", histogram.Unit)
	}
	var durations uint64
	for _, point := range histogram.Data.(metricdata.Histogram[float64]).DataPoints {
		durations += point.Count
	}
	if durations != 2 {
		t.Errorf("push duration observations = %d, want two actual calls", durations)
	}

	var scan, cancelled sdktrace.ReadOnlySpan
	for _, span := range recorder.Ended() {
		if span.Name() == "positions.scan" && scan == nil {
			scan = span
		}
		if span.Name() == "positions.request" {
			for _, attr := range span.Attributes() {
				if attr.Key == "result" && attr.Value.AsString() == StatusCancelled {
					cancelled = span
				}
			}
		}
	}
	if scan == nil || cancelled == nil {
		t.Fatal("missing scan or worker span")
	}
	if cancelled.Parent().IsValid() || cancelled.SpanContext().TraceID() == scan.SpanContext().TraceID() {
		t.Error("asynchronous worker span must start a separate trace")
	}
	links := cancelled.Links()
	if len(links) != 1 || !links[0].SpanContext.Equal(scan.SpanContext()) {
		t.Errorf("worker links = %v, want link to scanner span", links)
	}
}

func TestGaugesReflectBlockedWorkerAndQueuedTask(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	pool, _, push, _ := testPool(t, 1, 2, WithTelemetry(provider.Meter("test"), nil))
	first, second := staleTrip(), staleTrip()
	started := make(chan struct{})
	release := make(chan struct{})
	gomock.InOrder(
		push.EXPECT().RequestPosition(gomock.Any(), first.ID, first.DriverID).DoAndReturn(
			func(ctx context.Context, _, _ uuid.UUID) error {
				close(started)
				select {
				case <-release:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			},
		),
		push.EXPECT().RequestPosition(gomock.Any(), second.ID, second.DriverID).Return(nil),
	)
	requireStatus(t, pool.enqueue(t.Context(), first), StatusQueued)
	requireStatus(t, pool.enqueue(t.Context(), second), StatusQueued)
	if err := pool.Start(t.Context(), time.Hour); err != nil {
		t.Fatal(err)
	}
	waitValue(t, started)
	metrics := collectMetrics(t, reader)
	for _, name := range []string{"tripgo.position_requests.queue.size", "tripgo.position_requests.workers.active"} {
		points := metrics[name].Data.(metricdata.Gauge[int64]).DataPoints
		if len(points) != 1 || points[0].Value != 1 {
			t.Errorf("gauge %s = %v, want one", name, points)
		}
	}
	close(release)
	if err := pool.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	metrics = collectMetrics(t, reader)
	for _, name := range []string{"tripgo.position_requests.queue.size", "tripgo.position_requests.workers.active"} {
		if actual := metrics[name].Data.(metricdata.Gauge[int64]).DataPoints[0].Value; actual != 0 {
			t.Errorf("gauge %s after drain = %d, want zero", name, actual)
		}
	}
}

func TestWorkerRecoversFromPanicAndProcessesNextTask(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	meterProvider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	recorder := tracetest.NewSpanRecorder()
	traceProvider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	t.Cleanup(func() {
		_ = meterProvider.Shutdown(context.Background())
		_ = traceProvider.Shutdown(context.Background())
	})
	pool, _, push, _ := testPool(t, 1, 2, WithTelemetry(meterProvider.Meter("test"), traceProvider.Tracer("test")))
	var logs bytes.Buffer
	pool.logger = slog.New(slog.NewJSONHandler(&logs, nil))
	first, second := staleTrip(), staleTrip()
	secondStarted := make(chan struct{})
	releaseSecond := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseSecond) }) }
	defer release()
	gomock.InOrder(
		push.EXPECT().RequestPosition(gomock.Any(), first.ID, first.DriverID).DoAndReturn(
			func(context.Context, uuid.UUID, uuid.UUID) error { panic("gateway panic") },
		),
		push.EXPECT().RequestPosition(gomock.Any(), second.ID, second.DriverID).DoAndReturn(
			func(ctx context.Context, _, _ uuid.UUID) error {
				close(secondStarted)
				select {
				case <-releaseSecond:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			},
		),
		push.EXPECT().RequestPosition(gomock.Any(), first.ID, first.DriverID).Return(nil),
	)
	requireStatus(t, pool.enqueue(t.Context(), first), StatusQueued)
	requireStatus(t, pool.enqueue(t.Context(), second), StatusQueued)
	if err := pool.Start(t.Context(), time.Hour); err != nil {
		t.Fatal(err)
	}
	waitValue(t, secondStarted)

	pool.mu.Lock()
	_, stillPending := pool.pending[first.ID]
	pool.mu.Unlock()
	if stillPending {
		t.Fatal("panicked task is still registered as pending")
	}
	requireStatus(t, pool.enqueue(t.Context(), first), StatusQueued)
	metrics := collectMetrics(t, reader)
	if got := resultCounts(metrics["tripgo.position_requests"])[StatusError]; got != 1 {
		t.Errorf("panic errors = %d, want one", got)
	}
	if got := metrics["tripgo.position_requests.workers.active"].Data.(metricdata.Gauge[int64]).DataPoints[0].Value; got != 1 {
		t.Errorf("active workers while second task runs = %d, want one", got)
	}

	release()
	if err := pool.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	metrics = collectMetrics(t, reader)
	counts := resultCounts(metrics["tripgo.position_requests"])
	if counts[StatusError] != 1 || counts[StatusSuccess] != 2 || counts[StatusCancelled] != 0 {
		t.Errorf("request results = %v, want one error and two successes", counts)
	}
	if got := metrics["tripgo.position_requests.workers.active"].Data.(metricdata.Gauge[int64]).DataPoints[0].Value; got != 0 {
		t.Errorf("active workers after processing = %d, want zero", got)
	}
	durations := make(map[string]uint64)
	for _, point := range metrics["tripgo.position_requests.duration"].Data.(metricdata.Histogram[float64]).DataPoints {
		result, _ := point.Attributes.Value(attribute.Key("result"))
		durations[result.AsString()] += point.Count
	}
	if durations[StatusError] != 1 || durations[StatusSuccess] != 2 {
		t.Errorf("push durations = %v, want one error and two successes", durations)
	}

	var panicSpan sdktrace.ReadOnlySpan
	for _, span := range recorder.Ended() {
		for _, attr := range span.Attributes() {
			if attr.Key == "result" && attr.Value.AsString() == StatusError {
				panicSpan = span
			}
		}
	}
	if panicSpan == nil || panicSpan.Status().Code != codes.Error || len(panicSpan.Events()) == 0 {
		t.Fatalf("panic span must record an error and exception: %v", panicSpan)
	}
	var errorLogs int
	for _, line := range bytes.Split(bytes.TrimSpace(logs.Bytes()), []byte("\n")) {
		var entry map[string]any
		if err := json.Unmarshal(line, &entry); err != nil {
			t.Fatalf("decode log: %v", err)
		}
		if entry["level"] == "ERROR" {
			errorLogs++
			stack, _ := entry["stack"].(string)
			if entry["msg"] != "position task panicked" || !strings.Contains(stack, "TestWorkerRecoversFromPanic") ||
				!strings.Contains(entry["error"].(string), "gateway panic") {
				t.Errorf("unexpected panic log: %v", entry)
			}
		}
	}
	if errorLogs != 1 {
		t.Errorf("panic error logs = %d, want one", errorLogs)
	}
}
