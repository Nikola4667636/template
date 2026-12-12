package trip

import (
	"context"
	"fmt"

	"github.com/Nikola4667636/template/internal/domain/trip"
)

var staleTripColumns = []string{
	"id", "driver_id",
}

func (r *TripRepository) SelectStaleTrips(ctx context.Context) ([]trip.StaleTrip, error) {
	ctx, cancel := r.withTimeout(ctx)
	defer cancel()

	query, args, err := psql.Select(staleTripColumns...).
		From("trips").
		Where("status = 'active' AND COALESCE(last_position_at, started_at) < NOW() - (?::double precision * INTERVAL '1 second')",
			r.staleAfter.Seconds()).
		OrderBy("COALESCE(last_position_at, started_at) ASC").
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("build select stale trips query: %w", err)
	}

	raw, err := r.executor(ctx).Query(ctx, query, args...)
	if err != nil {
		return nil, withQuery(query, fmt.Errorf("select stale trips: %w", err))
	}

	defer raw.Close()
	staleTrips := make([]trip.StaleTrip, 0)

	for raw.Next() {
		var staleTrip trip.StaleTrip
		if err := raw.Scan(&staleTrip.ID, &staleTrip.DriverID); err != nil {
			return nil, withQuery(query, fmt.Errorf("scan stale trip: %w", err))
		}
		staleTrips = append(staleTrips, staleTrip)
	}

	if err := raw.Err(); err != nil {
		return nil, withQuery(query, fmt.Errorf("read stale trips: %w", err))
	}

	return staleTrips, nil
}
