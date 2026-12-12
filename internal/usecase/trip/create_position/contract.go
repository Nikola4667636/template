//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}_test
package createposition

import (
	"context"

	"github.com/google/uuid"

	"github.com/Nikola4667636/template/internal/domain/trip"
)

type tripRepository interface {
	GetByIDForUpdate(ctx context.Context, id uuid.UUID) (*trip.Trip, error)
	AddPosition(ctx context.Context, position *trip.Position) error
	UpdateLastPositionAt(ctx context.Context, position *trip.Position) error
}

type txManager interface {
	Do(ctx context.Context, fn func(ctx context.Context) error) error
}
