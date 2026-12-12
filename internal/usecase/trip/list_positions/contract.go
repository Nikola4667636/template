//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}_test
package listpositions

import (
	"context"

	"github.com/google/uuid"

	"github.com/Nikola4667636/template/internal/domain/trip"
)

type tripRepository interface {
	GetByID(ctx context.Context, id uuid.UUID) (*trip.Trip, error)
	GetListTripPositions(ctx context.Context, tripID uuid.UUID) (*trip.TripRoute, error)
}
