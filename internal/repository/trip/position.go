package trip

import (
	"context"
	"fmt"

	"github.com/Nikola4667636/template/internal/domain/trip"
)

func (r *TripRepository) AddPosition(ctx context.Context, position *trip.Position) error {
	ctx, cancel := r.withTimeout(ctx)
	defer cancel()

	query, args, err := psql.Insert("trip_positions").
		Columns(
			"trip_id", "latitude", "longitude", "recorded_at",
		).
		Values(
			position.TripID, position.Coordinates.Latitude, position.Coordinates.Longitude,
			position.RecordedAt,
		).
		Suffix("RETURNING id, recorded_at").
		ToSql()
	if err != nil {
		return fmt.Errorf("failed to build insert trip_position query: %w", err)
	}

	if err := r.executor(ctx).QueryRow(ctx, query, args...).Scan(&position.ID, &position.RecordedAt); err != nil {
		return withQuery(query, fmt.Errorf("failed to insert trip position: %w", err))
	}
	position.RecordedAt = position.RecordedAt.UTC()

	return nil
}

func (r *TripRepository) UpdateLastPositionAt(ctx context.Context, position *trip.Position) error {
	ctx, cancel := r.withTimeout(ctx)
	defer cancel()

	query, args, err := psql.Update("trips").
		Set("last_position_at", position.RecordedAt).
		Where("id = ? AND (last_position_at < ? OR last_position_at IS NULL)", position.TripID, position.RecordedAt).
		ToSql()
	if err != nil {
		return fmt.Errorf("failed to build update trip query: %w", err)
	}

	if _, err := r.executor(ctx).Exec(ctx, query, args...); err != nil {
		return withQuery(query, fmt.Errorf("failed to update last_position_at: %w", err))
	}

	return nil
}
