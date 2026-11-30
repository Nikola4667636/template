package trip

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/Nikola4667636/template/internal/domain/trip"
)

var positionColumns = []string{
	"id", "trip_id", "latitude", "longitude", "recorded_at",
}

func (r *TripRepository) GetListTripPositions(ctx context.Context, tripID uuid.UUID) (*trip.TripRoute, error) {
	ctx, cancel := r.withTimeout(ctx)
	defer cancel()
	tripRoute := &trip.TripRoute{ListTripPositions: make([]trip.Position, 0)}

	query, args, err := psql.Select(positionColumns...).
		From("trip_positions").
		Where("trip_id = ?", tripID).
		Suffix("ORDER BY recorded_at ASC, id ASC").
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("failed to build sql command: %w", err)
	}

	raw, err := r.executor(ctx).Query(ctx, query, args...)
	if err != nil {
		return nil, withQuery(query, fmt.Errorf("failed to select trip positions: %w", err))
	}
	defer raw.Close()

	for raw.Next() {
		var position trip.Position
		err := raw.Scan(
			&position.ID,
			&position.TripID,
			&position.Coordinates.Latitude,
			&position.Coordinates.Longitude,
			&position.RecordedAt,
		)
		if err != nil {
			return nil, withQuery(query, fmt.Errorf("failed to scan a position: %w", err))
		}
		position.RecordedAt = position.RecordedAt.UTC()
		tripRoute.ListTripPositions = append(tripRoute.ListTripPositions, position)
	}

	if err := raw.Err(); err != nil {
		return nil, withQuery(query, fmt.Errorf("failed to read trip positions: %w", err))
	}

	return tripRoute, nil
}
