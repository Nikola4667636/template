package listpositions_test

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"

	"github.com/Nikola4667636/template/internal/domain/trip"
	listpositions "github.com/Nikola4667636/template/internal/usecase/trip/list_positions"
)

func TestExecute(t *testing.T) {
	readErr := errors.New("read trip failed")
	listErr := errors.New("read positions failed")
	tests := []struct {
		name    string
		status  trip.TripStatus
		getErr  error
		listErr error
		route   *trip.TripRoute
		wantErr error
	}{
		{name: "empty active route", status: trip.TripStatusActive, route: &trip.TripRoute{ListTripPositions: []trip.Position{}}},
		{name: "completed trip remains readable", status: trip.TripStatusCompleted, route: &trip.TripRoute{ListTripPositions: []trip.Position{{ID: 42}}}},
		{name: "missing trip", getErr: trip.ErrTripNotFound, wantErr: trip.ErrTripNotFound},
		{name: "trip query failure", getErr: readErr, wantErr: readErr},
		{name: "positions query failure", status: trip.TripStatusActive, listErr: listErr, wantErr: listErr},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			repo := NewMocktripRepository(ctrl)
			ctx, id := t.Context(), uuid.UUID{1}
			getCall := repo.EXPECT().GetByID(ctx, id).Return(&trip.Trip{ID: id, Status: tt.status}, tt.getErr)
			if tt.getErr == nil {
				listCall := repo.EXPECT().GetListTripPositions(ctx, id).Return(tt.route, tt.listErr)
				gomock.InOrder(getCall, listCall)
			}
			got, err := listpositions.New(repo).Execute(ctx, id)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Execute error = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr != nil {
				if got != nil || err == tt.wantErr {
					t.Errorf("Execute = %+v, %v; want nil result and wrapped error", got, err)
				}
				return
			}
			if got != tt.route {
				t.Errorf("Execute route = %+v, want repository result %+v", got, tt.route)
			}
		})
	}
}
