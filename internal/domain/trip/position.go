package trip

import (
	"time"

	"github.com/google/uuid"
)

const (
	isRequiredParam = "is required"
	recordedAtParam = "recorded_at"
)

type Position struct {
	ID          int64
	TripID      uuid.UUID
	Coordinates Coordinates
	RecordedAt  time.Time
}

type CreatePositionParams struct {
	TripID      uuid.UUID
	Coordinates Coordinates
	RecordedAt  time.Time
}

type TripRoute struct {
	ListTripPositions []Position
}

func (p CreatePositionParams) Validate(timestamp time.Time) error {
	if err := validateCoordinates("coordinates", p.Coordinates); err != nil {
		return err
	}

	if p.TripID == uuid.Nil {
		return &ValidationError{
			Field:  "trip_id",
			Reason: isRequiredParam,
		}
	}

	if p.RecordedAt.IsZero() {
		return &ValidationError{
			Field:  recordedAtParam,
			Reason: isRequiredParam,
		}
	}

	if p.RecordedAt.After(timestamp.Add(time.Minute)) {
		return &ValidationError{
			Field:  recordedAtParam,
			Reason: "must not be more than one minute in the future",
		}
	}

	return nil
}
