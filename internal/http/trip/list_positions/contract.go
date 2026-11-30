//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}_test
package listpositions

import (
	"context"

	"github.com/google/uuid"

	"github.com/Nikola4667636/template/internal/domain/trip"
)

type useCase interface {
	Execute(ctx context.Context, tripID uuid.UUID) (*trip.TripRoute, error)
}
