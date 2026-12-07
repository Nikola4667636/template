package listpositions_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"

	"github.com/Nikola4667636/template/internal/domain/trip"
	api "github.com/Nikola4667636/template/internal/generated"
	listpositions "github.com/Nikola4667636/template/internal/http/trip/list_positions"
)

func TestHandleSuccess(t *testing.T) {
	id := uuid.UUID{1}
	recordedAt := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name      string
		positions []trip.Position
	}{
		{name: "nil positions become JSON array"},
		{name: "empty positions", positions: []trip.Position{}},
		{name: "positions preserve order", positions: []trip.Position{
			{ID: 7, TripID: id, Coordinates: trip.Coordinates{Latitude: 59, Longitude: 30}, RecordedAt: recordedAt},
			{ID: 2, TripID: id, Coordinates: trip.Coordinates{}, RecordedAt: recordedAt.Add(time.Second)},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			uc := NewMockuseCase(ctrl)
			req := httptest.NewRequest(http.MethodGet, "/api/v1/trips/"+id.String()+"/positions", nil).WithContext(t.Context())
			uc.EXPECT().Execute(req.Context(), id).Return(&trip.TripRoute{ListTripPositions: tt.positions}, nil)
			recorder := httptest.NewRecorder()

			listpositions.New(uc, testLogger()).Handle(recorder, req, id)

			if recorder.Code != http.StatusOK || recorder.Header().Get("Content-Type") != "application/json" {
				t.Fatalf("response = %d %v %s, want 200 JSON", recorder.Code, recorder.Header(), recorder.Body)
			}
			var got api.TripPositionsResponse
			if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got.Positions == nil || len(got.Positions) != len(tt.positions) {
				t.Fatalf("positions = %+v, want non-nil array with length %d", got.Positions, len(tt.positions))
			}
			for i, position := range tt.positions {
				want := api.TripPosition{
					Id: position.ID, TripId: position.TripID, RecordedAt: position.RecordedAt,
					Coordinates: api.Coordinates{Latitude: position.Coordinates.Latitude, Longitude: position.Coordinates.Longitude},
				}
				if !reflect.DeepEqual(got.Positions[i], want) {
					t.Errorf("positions[%d] = %+v, want %+v", i, got.Positions[i], want)
				}
			}
		})
	}
}

func TestHandleError(t *testing.T) {
	internalErr := errors.New("database connection password detail")
	tests := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{name: "trip not found", err: fmt.Errorf("list route: %w", trip.ErrTripNotFound), status: http.StatusNotFound, code: "trip_not_found"},
		{name: "internal error hidden", err: fmt.Errorf("list route: %w", internalErr), status: http.StatusInternalServerError, code: "internal_error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			uc, id := NewMockuseCase(ctrl), uuid.UUID{1}
			req := httptest.NewRequest(http.MethodGet, "/api/v1/trips/"+id.String()+"/positions", nil).WithContext(t.Context())
			uc.EXPECT().Execute(req.Context(), id).Return(nil, tt.err)
			recorder := httptest.NewRecorder()

			listpositions.New(uc, testLogger()).Handle(recorder, req, id)

			if recorder.Code != tt.status || recorder.Header().Get("Content-Type") != "application/problem+json" {
				t.Fatalf("response = %d %s, want problem status %d", recorder.Code, recorder.Body, tt.status)
			}
			var problem api.Problem
			if err := json.Unmarshal(recorder.Body.Bytes(), &problem); err != nil {
				t.Fatal(err)
			}
			if problem.Code != tt.code || int(problem.Status) != tt.status || problem.Detail == nil ||
				problem.Instance == nil || *problem.Instance != req.URL.Path {
				t.Errorf("problem = %+v, want code %q and request path", problem, tt.code)
			}
			if strings.Contains(recorder.Body.String(), internalErr.Error()) {
				t.Error("response exposes internal error details")
			}
		})
	}
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(io.Discard, nil))
}
