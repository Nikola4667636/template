package listpositions

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/Nikola4667636/template/internal/domain/trip"
)

type UseCase struct {
	repo tripRepository
}

func New(repo tripRepository) *UseCase {
	return &UseCase{repo: repo}
}

func (ucase *UseCase) Execute(ctx context.Context, tripID uuid.UUID) (*trip.TripRoute, error) {
	_, fail := ucase.repo.GetByID(ctx, tripID)
	if fail != nil {
		return nil, fmt.Errorf("failed to find a trip: %w", fail)
	}

	tripRoute, fail := ucase.repo.GetListTripPositions(ctx, tripID)
	if fail != nil {
		return nil, fmt.Errorf("failed to select tripRoute: %w", fail)
	}

	return tripRoute, nil
}
