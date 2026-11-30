package telemetry

import (
	"context"
	"fmt"

	"go.opentelemetry.io/otel/metric"

	"github.com/Nikola4667636/template/internal/domain/trip"
)

type PositionObserver struct {
	next      positionCreator
	canceller positionCanceller
	saved     metric.Int64Counter
}

func ObservePosition(next positionCreator, canceller positionCanceller, meter metric.Meter) (*PositionObserver, error) {
	saved, err := meter.Int64Counter("tripgo.positions.saved", metric.WithUnit("{position}"))
	if err != nil {
		return nil, fmt.Errorf("create positions saved counter: %w", err)
	}
	return &PositionObserver{next: next, canceller: canceller, saved: saved}, nil
}

func (o *PositionObserver) Execute(ctx context.Context, params trip.CreatePositionParams) (*trip.Position, error) {
	position, err := o.next.Execute(ctx, params)
	if err != nil {
		return nil, err
	}

	// The usecase returns only after commit. A failed transaction must not cancel polling.
	o.canceller.Cancel(position.TripID)
	o.saved.Add(ctx, 1)
	return position, nil
}
