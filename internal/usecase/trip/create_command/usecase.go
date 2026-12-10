//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}
package createcommand

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/Nikola4667636/template/internal/domain/trip"
)

type repository interface {
	LockCommand(context.Context, uuid.UUID) error
	CommandProcessed(context.Context, uuid.UUID) (bool, error)
	MarkCommandProcessed(context.Context, uuid.UUID, uuid.UUID) error
}
type transaction interface {
	Do(context.Context, func(context.Context) error) error
}
type creator interface {
	Execute(context.Context, trip.CreateTripParams) (*trip.Trip, error)
}

type UseCase struct {
	repo    repository
	tx      transaction
	create  creator
	observe func(context.Context, *trip.Trip)
}

func New(repo repository, tx transaction, create creator, observers ...func(context.Context, *trip.Trip)) *UseCase {
	u := &UseCase{repo: repo, tx: tx, create: create}
	if len(observers) > 0 {
		u.observe = observers[0]
	}
	return u
}

func (u *UseCase) Execute(ctx context.Context, commandID uuid.UUID, params trip.CreateTripParams) (bool, error) {
	var duplicate bool
	var created *trip.Trip
	err := u.tx.Do(ctx, func(ctx context.Context) error {
		if err := u.repo.LockCommand(ctx, commandID); err != nil {
			return err
		}
		processed, err := u.repo.CommandProcessed(ctx, commandID)
		if err != nil {
			return err
		}
		if processed {
			duplicate = true
			return nil
		}
		created, err = u.create.Execute(ctx, params)
		if err != nil {
			return err
		}
		return u.repo.MarkCommandProcessed(ctx, commandID, created.ID)
	})
	if err != nil {
		return false, fmt.Errorf("create trip from command: %w", err)
	}
	if !duplicate && u.observe != nil {
		u.observe(ctx, created)
	}
	return duplicate, nil
}
