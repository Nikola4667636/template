package trip

import (
	"math"
	"testing"
	"time"

	"github.com/google/uuid"
)

const (
	testPositionLatitude  = "coordinates.latitude"
	testPositionLongitude = "coordinates.longitude"
)

func TestCreatePositionParamsValidate(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 123456789, time.UTC)
	const futureReason = "must not be more than one minute in the future"
	tests := []struct {
		name   string
		modify func(*CreatePositionParams)
		field  string
		reason string
	}{
		{name: "valid position"},
		{name: "zero coordinates", modify: func(p *CreatePositionParams) { p.Coordinates = Coordinates{} }},
		{name: "minimum coordinates", modify: func(p *CreatePositionParams) { p.Coordinates = Coordinates{Latitude: -90, Longitude: -180} }},
		{name: "maximum coordinates", modify: func(p *CreatePositionParams) { p.Coordinates = Coordinates{Latitude: 90, Longitude: 180} }},
		{name: "old offline position", modify: func(p *CreatePositionParams) { p.RecordedAt = now.Add(-24 * time.Hour) }},
		{name: "exact future boundary", modify: func(p *CreatePositionParams) { p.RecordedAt = now.Add(time.Minute) }},
		{name: "before future boundary", modify: func(p *CreatePositionParams) { p.RecordedAt = now.Add(time.Minute - time.Nanosecond) }},
		{name: "after future boundary", modify: func(p *CreatePositionParams) { p.RecordedAt = now.Add(time.Minute + time.Nanosecond) }, field: recordedAtParam, reason: futureReason},
		{name: "same instant in another timezone", modify: func(p *CreatePositionParams) {
			p.RecordedAt = now.Add(time.Minute).In(time.FixedZone("UTC+3", 3*60*60))
		}},
		{name: "empty trip ID", modify: func(p *CreatePositionParams) { p.TripID = uuid.Nil }, field: "trip_id", reason: isRequiredParam},
		{name: "missing timestamp", modify: func(p *CreatePositionParams) { p.RecordedAt = time.Time{} }, field: recordedAtParam, reason: isRequiredParam},
		{name: "latitude below range", modify: func(p *CreatePositionParams) { p.Coordinates.Latitude = -90.1 }, field: testPositionLatitude, reason: testLatitudeReason},
		{name: "latitude above range", modify: func(p *CreatePositionParams) { p.Coordinates.Latitude = 90.1 }, field: testPositionLatitude, reason: testLatitudeReason},
		{name: "longitude below range", modify: func(p *CreatePositionParams) { p.Coordinates.Longitude = -180.1 }, field: testPositionLongitude, reason: testLongitudeReason},
		{name: "longitude above range", modify: func(p *CreatePositionParams) { p.Coordinates.Longitude = 180.1 }, field: testPositionLongitude, reason: testLongitudeReason},
		{name: "NaN latitude", modify: func(p *CreatePositionParams) { p.Coordinates.Latitude = math.NaN() }, field: testPositionLatitude, reason: testLatitudeReason},
		{name: "NaN longitude", modify: func(p *CreatePositionParams) { p.Coordinates.Longitude = math.NaN() }, field: testPositionLongitude, reason: testLongitudeReason},
		{name: "infinite latitude", modify: func(p *CreatePositionParams) { p.Coordinates.Latitude = math.Inf(1) }, field: testPositionLatitude, reason: testLatitudeReason},
		{name: "infinite longitude", modify: func(p *CreatePositionParams) { p.Coordinates.Longitude = math.Inf(-1) }, field: testPositionLongitude, reason: testLongitudeReason},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := CreatePositionParams{
				TripID: uuid.UUID{1}, Coordinates: Coordinates{Latitude: 59.935, Longitude: 30.335}, RecordedAt: now,
			}
			if tt.modify != nil {
				tt.modify(&params)
			}
			assertValidationResult(t, params.Validate(now), tt.field, tt.reason)
		})
	}
}
