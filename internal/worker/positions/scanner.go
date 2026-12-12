package positions

import (
	"context"
	"fmt"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
)

func (p *WorkerPool) runScanner(ctx context.Context, ticks ticker) {
	defer ticks.Stop()
	p.logger.InfoContext(ctx, "position scanner started")
	defer p.logger.InfoContext(ctx, "position scanner stopped")
	tickChannel := ticks.C()

	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-tickChannel:
			if !ok {
				return
			}
			if err := p.scan(ctx); err != nil && ctx.Err() != nil {
				return
			}
		}
	}
}

func (p *WorkerPool) scan(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	ctx, span := p.telemetry.tracer.Start(ctx, "positions.scan")
	defer span.End()

	trips, err := p.repo.SelectStaleTrips(ctx)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "select stale trips failed")
		if ctx.Err() == nil {
			p.logger.ErrorContext(ctx, "stale trip scan failed", "error", err)
		}
		return fmt.Errorf("select stale trips: %w", err)
	}

	for _, staleTrip := range trips {
		if err := ctx.Err(); err != nil {
			return err
		}

		result := p.enqueue(ctx, staleTrip)
		p.telemetry.staleChecks.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result.Status)))
		if result.Status == StatusDropped {
			p.logger.WarnContext(ctx, "position request queue is full", "trip_id", staleTrip.ID)
		}
	}

	return nil
}
