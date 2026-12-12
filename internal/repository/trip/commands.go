package trip

import (
	"context"
	"fmt"

	"github.com/google/uuid"
)

func (r *TripRepository) LockCommand(ctx context.Context, id uuid.UUID) error {
	ctx, cancel := r.withTimeout(ctx)
	defer cancel()
	query := "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))"
	if _, err := r.executor(ctx).Exec(ctx, query, id.String()); err != nil {
		return withQuery(query, fmt.Errorf("lock command: %w", err))
	}
	return nil
}

func (r *TripRepository) CommandProcessed(ctx context.Context, id uuid.UUID) (bool, error) {
	ctx, cancel := r.withTimeout(ctx)
	defer cancel()
	query := "SELECT EXISTS (SELECT 1 FROM processed_commands WHERE command_id = $1)"
	var exists bool
	if err := r.executor(ctx).QueryRow(ctx, query, id).Scan(&exists); err != nil {
		return false, withQuery(query, fmt.Errorf("check command: %w", err))
	}
	return exists, nil
}

func (r *TripRepository) MarkCommandProcessed(ctx context.Context, commandID, tripID uuid.UUID) error {
	ctx, cancel := r.withTimeout(ctx)
	defer cancel()
	query := "INSERT INTO processed_commands (command_id, trip_id) VALUES ($1, $2)"
	if _, err := r.executor(ctx).Exec(ctx, query, commandID, tripID); err != nil {
		return withQuery(query, fmt.Errorf("save processed command: %w", err))
	}
	return nil
}
