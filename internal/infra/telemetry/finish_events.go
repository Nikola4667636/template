//go:generate go tool mockgen -source ${GOFILE} -destination mocks_finish_events_test.go -package ${GOPACKAGE}_test
package telemetry

import (
	"context"
	"log/slog"

	"github.com/google/uuid"

	"github.com/Nikola4667636/template/internal/domain/trip"
)

type eventPublisher interface {
	Publish(context.Context, *trip.Trip) error
}
type tripStreams interface{ Finish(uuid.UUID) }

type FinishEvents struct {
	next      tripFinisher
	publisher eventPublisher
	streams   tripStreams
	logger    *slog.Logger
}

func ObserveFinishEvents(next tripFinisher, publisher eventPublisher, streams tripStreams, logger *slog.Logger) *FinishEvents {
	return &FinishEvents{next: next, publisher: publisher, streams: streams, logger: logger}
}

func (o *FinishEvents) Execute(ctx context.Context, id uuid.UUID) (*trip.Trip, error) {
	result, err := o.next.Execute(ctx, id)
	if err != nil {
		return nil, err
	}
	o.streams.Finish(id)
	if err := o.publisher.Publish(ctx, result); err != nil {
		o.logger.ErrorContext(ctx, "publish trip completed failed", "trip_id", id, "error", err)
	}
	return result, nil
}
