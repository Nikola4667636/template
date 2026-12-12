package createcommand

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"

	"github.com/Nikola4667636/template/internal/domain/trip"
)

func TestCreateAndDuplicate(t *testing.T) {
	for _, duplicate := range []bool{false, true} {
		t.Run(map[bool]string{false: "new", true: "duplicate"}[duplicate], func(t *testing.T) {
			ctrl := gomock.NewController(t)
			repo := NewMockrepository(ctrl)
			tx := NewMocktransaction(ctrl)
			create := NewMockcreator(ctrl)
			ctx := t.Context()
			commandID, tripID := uuid.New(), uuid.New()
			params := trip.CreateTripParams{UserID: uuid.New(), DriverID: uuid.New()}
			committed := false
			tx.EXPECT().Do(ctx, gomock.Any()).DoAndReturn(func(ctx context.Context, fn func(context.Context) error) error {
				err := fn(ctx)
				committed = err == nil
				return err
			})
			lock := repo.EXPECT().LockCommand(ctx, commandID).Return(nil)
			check := repo.EXPECT().CommandProcessed(ctx, commandID).Return(duplicate, nil).After(lock)
			if !duplicate {
				created := create.EXPECT().Execute(ctx, params).Return(&trip.Trip{ID: tripID}, nil).After(check)
				repo.EXPECT().MarkCommandProcessed(ctx, commandID, tripID).Return(nil).After(created)
			}
			observed := false
			got, err := New(repo, tx, create, func(_ context.Context, created *trip.Trip) {
				if !committed || created.ID != tripID {
					t.Errorf("observed before commit or wrong trip: %v", created)
				}
				observed = true
			}).Execute(ctx, commandID, params)
			if err != nil || got != duplicate {
				t.Fatalf("got duplicate %v, error %v", got, err)
			}
			if observed == duplicate {
				t.Fatalf("observed = %v, duplicate = %v", observed, duplicate)
			}
		})
	}
}

func TestCreateErrorIsPreserved(t *testing.T) {
	ctrl := gomock.NewController(t)
	repo := NewMockrepository(ctrl)
	tx := NewMocktransaction(ctrl)
	create := NewMockcreator(ctrl)
	ctx := t.Context()
	id := uuid.New()
	expected := errors.New("commit failed")
	tx.EXPECT().Do(ctx, gomock.Any()).Return(expected)
	_, err := New(repo, tx, create).Execute(ctx, id, trip.CreateTripParams{})
	if !errors.Is(err, expected) {
		t.Fatalf("error = %v", err)
	}
}
