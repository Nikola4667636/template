package createposition_test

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
	createposition "github.com/Nikola4667636/template/internal/http/trip/create_position"
)

const (
	invalidRequestCode = "invalid_request"
	recordedAtField    = "recorded_at"
)

func TestHandleSuccess(t *testing.T) {
	for _, point := range []trip.Coordinates{{Latitude: 59.935, Longitude: 30.335}, {}} {
		t.Run(fmt.Sprintf("coordinates=%v", point), func(t *testing.T) {
			ctrl := gomock.NewController(t)
			uc := NewMockuseCase(ctrl)
			params := validParams()
			params.Coordinates = point
			position := &trip.Position{ID: 42, TripID: params.TripID, Coordinates: point, RecordedAt: params.RecordedAt}
			req := httptest.NewRequest(http.MethodPost, positionPath(params.TripID), strings.NewReader(encodeBody(t, bodyFor(params)))).WithContext(t.Context())
			uc.EXPECT().Execute(req.Context(), params).Return(position, nil)
			recorder := httptest.NewRecorder()

			createposition.New(uc, testLogger()).Handle(recorder, req, params.TripID)

			if recorder.Code != http.StatusCreated || recorder.Header().Get("Content-Type") != "application/json" {
				t.Fatalf("response = %d %v %s, want 201 JSON", recorder.Code, recorder.Header(), recorder.Body)
			}
			var got api.TripPosition
			if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			want := api.TripPosition{
				Id: 42, TripId: params.TripID, RecordedAt: params.RecordedAt,
				Coordinates: api.Coordinates{Latitude: point.Latitude, Longitude: point.Longitude},
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("response = %+v, want %+v", got, want)
			}
		})
	}
}

func TestHandleUseCaseError(t *testing.T) {
	internalErr := errors.New("database failed: INSERT trip_positions")
	tests := []struct {
		name   string
		err    error
		status int
		code   string
		detail string
	}{
		{name: "missing trip", err: fmt.Errorf("save: %w", trip.ErrTripNotFound), status: http.StatusNotFound, code: "trip_not_found", detail: "trip not found"},
		{name: "completed trip", err: fmt.Errorf("save: %w", trip.ErrTripCompleted), status: http.StatusConflict, code: "trip_completed", detail: "trip is already completed"},
		{name: "invalid latitude", err: fmt.Errorf("validate: %w", &trip.ValidationError{Field: "coordinates.latitude", Reason: "must be between -90 and 90"}), status: http.StatusBadRequest, code: invalidRequestCode, detail: "coordinates.latitude: must be between -90 and 90"},
		{name: "future timestamp", err: &trip.ValidationError{Field: recordedAtField, Reason: "must not be more than one minute in the future"}, status: http.StatusBadRequest, code: invalidRequestCode, detail: "recorded_at: must not be more than one minute in the future"},
		{name: "internal details hidden", err: fmt.Errorf("save: %w", internalErr), status: http.StatusInternalServerError, code: "internal_error", detail: "internal error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			uc, params := NewMockuseCase(ctrl), validParams()
			req := httptest.NewRequest(http.MethodPost, positionPath(params.TripID), strings.NewReader(encodeBody(t, bodyFor(params)))).WithContext(t.Context())
			uc.EXPECT().Execute(req.Context(), params).Return(nil, tt.err)
			recorder := httptest.NewRecorder()

			createposition.New(uc, testLogger()).Handle(recorder, req, params.TripID)

			assertProblem(t, recorder, req.URL.Path, tt.status, tt.code, tt.detail)
			if strings.Contains(recorder.Body.String(), internalErr.Error()) {
				t.Error("response exposes database details")
			}
		})
	}
}

func TestHandleRequiredFields(t *testing.T) {
	for _, field := range []string{"coordinates", "coordinates.latitude", "coordinates.longitude", recordedAtField} {
		for _, null := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/null=%t", field, null), func(t *testing.T) {
				ctrl := gomock.NewController(t)
				uc, params := NewMockuseCase(ctrl), validParams()
				body := bodyFor(params)
				parts := strings.Split(field, ".")
				target := body
				if len(parts) == 2 {
					target = body[parts[0]].(map[string]any)
				}
				key := parts[len(parts)-1]
				if null {
					target[key] = nil
				} else {
					delete(target, key)
				}
				req := httptest.NewRequest(http.MethodPost, positionPath(params.TripID), strings.NewReader(encodeBody(t, body)))
				recorder := httptest.NewRecorder()

				createposition.New(uc, testLogger()).Handle(recorder, req, params.TripID)

				assertProblem(t, recorder, req.URL.Path, http.StatusBadRequest, invalidRequestCode, field+": is required")
			})
		}
	}
}

func TestHandleInvalidBody(t *testing.T) {
	valid := encodeBody(t, bodyFor(validParams()))
	tests := []struct {
		name string
		body string
	}{
		{name: "empty body"},
		{name: "invalid JSON", body: "{"},
		{name: "null", body: "null"},
		{name: "array", body: "[]"},
		{name: "multiple objects", body: valid + valid},
		{name: "trailing garbage", body: valid + " garbage"},
		{name: "unknown field", body: strings.Replace(valid, "{", `{"unknown":true,`, 1)},
		{name: "unknown nested field", body: strings.Replace(valid, `"coordinates":{`, `"coordinates":{"unknown":true,`, 1)},
		{name: "invalid time format", body: strings.Replace(valid, validParams().RecordedAt.Format(time.RFC3339), "yesterday", 1)},
		{name: "time must be string", body: `{"coordinates":{"latitude":0,"longitude":0},"recorded_at":123}`},
		{name: "coordinate must be number", body: `{"coordinates":{"latitude":"north","longitude":0},"recorded_at":"2026-11-30T12:00:00Z"}`},
		{name: "oversized body", body: strings.Repeat(" ", (1<<20)+1) + valid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			uc := NewMockuseCase(ctrl)
			id := validParams().TripID
			req := httptest.NewRequest(http.MethodPost, positionPath(id), strings.NewReader(tt.body))
			recorder := httptest.NewRecorder()

			createposition.New(uc, testLogger()).Handle(recorder, req, id)

			assertProblem(t, recorder, req.URL.Path, http.StatusBadRequest, invalidRequestCode, "")
		})
	}
}

func validParams() trip.CreatePositionParams {
	return trip.CreatePositionParams{
		TripID: uuid.UUID{1}, Coordinates: trip.Coordinates{Latitude: 59.935, Longitude: 30.335},
		RecordedAt: time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC),
	}
}

func bodyFor(params trip.CreatePositionParams) map[string]any {
	return map[string]any{
		"coordinates":   map[string]any{"latitude": params.Coordinates.Latitude, "longitude": params.Coordinates.Longitude},
		recordedAtField: params.RecordedAt,
	}
}

func encodeBody(t *testing.T, body map[string]any) string {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func positionPath(id uuid.UUID) string {
	return "/api/v1/trips/" + id.String() + "/positions"
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(io.Discard, nil))
}

func assertProblem(t *testing.T, recorder *httptest.ResponseRecorder, path string, status int, code, detail string) {
	t.Helper()
	if recorder.Code != status || recorder.Header().Get("Content-Type") != "application/problem+json" {
		t.Fatalf("response = %d %v %s, want %d problem JSON", recorder.Code, recorder.Header(), recorder.Body, status)
	}
	var got api.Problem
	if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Code != code || int(got.Status) != status || got.Type == "" || got.Title == "" {
		t.Errorf("problem = %+v, want status %d code %q", got, status, code)
	}
	if got.Instance == nil || *got.Instance != path || got.Detail == nil || *got.Detail == "" {
		t.Fatalf("problem lacks request instance or detail: %+v", got)
	}
	if detail != "" && *got.Detail != detail {
		t.Errorf("detail = %q, want %q", *got.Detail, detail)
	}
}
