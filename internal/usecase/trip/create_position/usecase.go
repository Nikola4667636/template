package createposition

import (
	"context"
	"fmt"
	"time"

	"github.com/Nikola4667636/template/internal/domain/trip"
)

type UseCase struct {
	repo tripRepository
	tx   txManager
	now  func() time.Time
}

func New(repo tripRepository, tx txManager, now func() time.Time) *UseCase {
	return &UseCase{
		repo: repo,
		tx:   tx,
		now:  now,
	}
}

func (ucase *UseCase) Execute(ctx context.Context, params trip.CreatePositionParams) (*trip.Position, error) {
	if err := params.Validate(ucase.now()); err != nil {
		return nil, fmt.Errorf("CreatePositionParams validate error: %w", err)
	}

	output_position := &trip.Position{
		TripID:      params.TripID,
		Coordinates: params.Coordinates,
		RecordedAt:  params.RecordedAt,
	}

	err := ucase.tx.Do(ctx, func(ctx context.Context) error {
		selectedTrip, err := ucase.repo.GetByIDForUpdate(ctx, params.TripID)
		if err != nil {
			return fmt.Errorf("failed to search trip: %w", err)
		}

		if selectedTrip.Status == trip.TripStatusCompleted {
			return trip.ErrTripCompleted
		}

		if err := ucase.repo.AddPosition(ctx, output_position); err != nil {
			return fmt.Errorf("failed to save a position: %w", err)
		}

		if err := ucase.repo.UpdateLastPositionAt(ctx, output_position); err != nil {
			return fmt.Errorf("failed to update a trip: %w", err)
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("create position: %w", err)
	}

	return output_position, nil
}
