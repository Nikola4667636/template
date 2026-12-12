package positions

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

type instruments struct {
	staleChecks metric.Int64Counter
	requests    metric.Int64Counter
	duration    metric.Float64Histogram
	tracer      trace.Tracer
}

func (p *WorkerPool) initTelemetry(s settings) error {
	staleChecks, err := s.meter.Int64Counter("tripgo.stale_checks", metric.WithUnit("{trip}"))
	if err != nil {
		return fmt.Errorf("create stale checks counter: %w", err)
	}
	requests, err := s.meter.Int64Counter("tripgo.position_requests", metric.WithUnit("{request}"))
	if err != nil {
		return fmt.Errorf("create position requests counter: %w", err)
	}
	duration, err := s.meter.Float64Histogram("tripgo.position_requests.duration", metric.WithUnit("s"))
	if err != nil {
		return fmt.Errorf("create position requests duration histogram: %w", err)
	}
	queueSize, err := s.meter.Int64ObservableGauge("tripgo.position_requests.queue.size", metric.WithUnit("{task}"))
	if err != nil {
		return fmt.Errorf("create position queue size gauge: %w", err)
	}
	workersActive, err := s.meter.Int64ObservableGauge("tripgo.position_requests.workers.active", metric.WithUnit("{worker}"))
	if err != nil {
		return fmt.Errorf("create active position workers gauge: %w", err)
	}
	_, err = s.meter.RegisterCallback(func(_ context.Context, observer metric.Observer) error {
		observer.ObserveInt64(queueSize, int64(len(p.queue)))
		observer.ObserveInt64(workersActive, p.activeWorkers.Load())
		return nil
	}, queueSize, workersActive)
	if err != nil {
		return fmt.Errorf("register position worker gauges: %w", err)
	}
	p.telemetry = instruments{staleChecks: staleChecks, requests: requests, duration: duration, tracer: s.tracer}
	return nil
}

func (m instruments) recordResult(ctx context.Context, result string) {
	m.requests.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
}

func (m instruments) recordDuration(ctx context.Context, duration time.Duration, result string) {
	m.duration.Record(ctx, duration.Seconds(), metric.WithAttributes(attribute.String("result", result)))
}
