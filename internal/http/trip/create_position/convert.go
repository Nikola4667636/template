package createposition

import (
	"time"

	"github.com/google/uuid"

	"github.com/Nikola4667636/template/internal/domain/trip"
	api "github.com/Nikola4667636/template/internal/generated"
)

type coordinates struct {
	Longitude *float64 `json:"longitude"`
	Latitude  *float64 `json:"latitude"`
}

type request struct {
	Position   *coordinates `json:"coordinates"`
	RecordedAt *time.Time   `json:"recorded_at"`
}

func toParams(raw request, tripID uuid.UUID) (trip.CreatePositionParams, error) {
	var missing string
	switch {
	case raw.Position == nil:
		missing = "coordinates"
	case raw.Position.Longitude == nil:
		missing = "coordinates.longitude"
	case raw.Position.Latitude == nil:
		missing = "coordinates.latitude"
	case raw.RecordedAt == nil:
		missing = "recorded_at"
	}
	if missing != "" {
		return trip.CreatePositionParams{}, &trip.ValidationError{Field: missing, Reason: "is required"}
	}

	return trip.CreatePositionParams{
		TripID:      tripID,
		Coordinates: trip.Coordinates{Latitude: *raw.Position.Latitude, Longitude: *raw.Position.Longitude},
		RecordedAt:  *raw.RecordedAt,
	}, nil
}

func toAPI(position *trip.Position) api.TripPosition {
	return api.TripPosition{
		Id:     position.ID,
		TripId: position.TripID,
		Coordinates: api.Coordinates{
			Latitude:  position.Coordinates.Latitude,
			Longitude: position.Coordinates.Longitude,
		},
		RecordedAt: position.RecordedAt,
	}
}
