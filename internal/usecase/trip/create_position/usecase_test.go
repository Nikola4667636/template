package createposition_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"

	"github.com/Nikola4667636/template/internal/domain/trip"
	createposition "github.com/Nikola4667636/template/internal/usecase/trip/create_position"
)

func TestExecute(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	getErr := errors.New("read trip failed")
	insertErr := errors.New("insert position failed")
	updateErr := errors.New("update last position failed")
	beginErr := errors.New("begin failed")
	commitErr := errors.New("commit failed")
	tests := []struct {
		name      string
		status    trip.TripStatus
		getErr    error
		insertErr error
		updateErr error
		beginErr  error
		commitErr error
		wantErr   error
	}{
		{name: "position saved", status: trip.TripStatusActive},
		{name: "trip missing", getErr: trip.ErrTripNotFound, wantErr: trip.ErrTripNotFound},
		{name: "trip read failed", getErr: getErr, wantErr: getErr},
		{name: "completed trip", status: trip.TripStatusCompleted, wantErr: trip.ErrTripCompleted},
		{name: "insert failed", status: trip.TripStatusActive, insertErr: insertErr, wantErr: insertErr},
		{name: "update failed", status: trip.TripStatusActive, updateErr: updateErr, wantErr: updateErr},
		{name: "begin failed", beginErr: beginErr, wantErr: beginErr},
		{name: "commit failed", status: trip.TripStatusActive, commitErr: commitErr, wantErr: commitErr},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			repo, tx := NewMocktripRepository(ctrl), NewMocktxManager(ctrl)
			params := validParams(now)
			ctx := t.Context()
			txCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			var inserted *trip.Position
			if tt.beginErr == nil {
				getCall := repo.EXPECT().GetByIDForUpdate(txCtx, params.TripID).Return(
					&trip.Trip{ID: params.TripID, Status: tt.status}, tt.getErr,
				)
				if tt.getErr == nil && tt.status != trip.TripStatusCompleted {
					insertCall := repo.EXPECT().AddPosition(txCtx, gomock.Any()).DoAndReturn(
						func(_ context.Context, position *trip.Position) error {
							want := &trip.Position{TripID: params.TripID, Coordinates: params.Coordinates, RecordedAt: params.RecordedAt}
							if !reflect.DeepEqual(position, want) {
								t.Errorf("inserted position = %+v, want %+v", position, want)
							}
							position.ID = 42
							inserted = position
							return tt.insertErr
						},
					)
					gomock.InOrder(getCall, insertCall)
					if tt.insertErr == nil {
						updateCall := repo.EXPECT().UpdateLastPositionAt(txCtx, gomock.Any()).DoAndReturn(
							func(_ context.Context, position *trip.Position) error {
								if position != inserted || position.ID != 42 {
									t.Error("last position update must use the inserted position")
								}
								return tt.updateErr
							},
						)
						gomock.InOrder(insertCall, updateCall)
					}
				}
			}
			var callbackErr error
			tx.EXPECT().Do(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, fn func(context.Context) error) error {
				if tt.beginErr != nil {
					return tt.beginErr
				}
				callbackErr = fn(txCtx)
				if callbackErr != nil {
					return callbackErr
				}
				return tt.commitErr
			})
			clockCalls := 0
			uc := createposition.New(repo, tx, func() time.Time { clockCalls++; return now })
			got, err := uc.Execute(ctx, params)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Execute error = %v, want %v", err, tt.wantErr)
			}
			if clockCalls != 1 {
				t.Errorf("clock calls = %d, want 1", clockCalls)
			}
			if tt.wantErr != nil {
				if got != nil {
					t.Errorf("Execute result = %+v, want nil after transaction failure", got)
				}
				if tt.getErr != nil || tt.insertErr != nil || tt.updateErr != nil || tt.status == trip.TripStatusCompleted {
					if !errors.Is(callbackErr, tt.wantErr) {
						t.Errorf("callback error = %v, want %v for rollback", callbackErr, tt.wantErr)
					}
				}
				return
			}
			if got != inserted || got.ID != 42 {
				t.Errorf("Execute result = %+v, want inserted position %+v", got, inserted)
			}
		})
	}
}

func TestExecuteValidationUsesInjectedClock(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		modify func(*trip.CreatePositionParams)
		field  string
	}{
		{name: "trip ID", modify: func(p *trip.CreatePositionParams) { p.TripID = uuid.Nil }, field: "trip_id"},
		{name: "timestamp", modify: func(p *trip.CreatePositionParams) { p.RecordedAt = time.Time{} }, field: "recorded_at"},
		{name: "future timestamp", modify: func(p *trip.CreatePositionParams) { p.RecordedAt = now.Add(time.Minute + time.Nanosecond) }, field: "recorded_at"},
		{name: "latitude", modify: func(p *trip.CreatePositionParams) { p.Coordinates.Latitude = 91 }, field: "coordinates.latitude"},
		{name: "longitude", modify: func(p *trip.CreatePositionParams) { p.Coordinates.Longitude = 181 }, field: "coordinates.longitude"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			params := validParams(now)
			tt.modify(&params)
			uc := createposition.New(NewMocktripRepository(ctrl), NewMocktxManager(ctrl), func() time.Time { return now })
			got, err := uc.Execute(t.Context(), params)
			var validationErr *trip.ValidationError
			if got != nil || !errors.Is(err, trip.ErrInvalidArguments) || !errors.As(err, &validationErr) {
				t.Fatalf("Execute = %+v, %v; want wrapped validation error", got, err)
			}
			if validationErr.Field != tt.field {
				t.Errorf("validation field = %q, want %q", validationErr.Field, tt.field)
			}
		})
	}
}

func validParams(now time.Time) trip.CreatePositionParams {
	return trip.CreatePositionParams{
		TripID: uuid.UUID{1}, Coordinates: trip.Coordinates{Latitude: 59.935, Longitude: 30.335}, RecordedAt: now,
	}
}
