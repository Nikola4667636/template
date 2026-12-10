package common

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	domain "github.com/Nikola4667636/template/internal/domain/trip"
	api "github.com/Nikola4667636/template/internal/generated/trip/v1"
)

type internalError struct{ cause error }

func (e *internalError) Error() string { return e.cause.Error() }
func (e *internalError) Unwrap() error { return e.cause }
func (e *internalError) GRPCStatus() *status.Status {
	return status.New(codes.Internal, "internal error")
}

func MapError(err error) error {
	if err == nil {
		return nil
	}
	var invalid *domain.ValidationError
	switch {
	case errors.As(err, &invalid):
		return status.Error(codes.InvalidArgument, invalid.Error())
	case errors.Is(err, domain.ErrInvalidArguments):
		return status.Error(codes.InvalidArgument, "invalid arguments")
	case errors.Is(err, domain.ErrTripNotFound):
		return status.Error(codes.NotFound, "trip not found")
	case errors.Is(err, domain.ErrTripCompleted):
		return status.Error(codes.FailedPrecondition, "trip already completed")
	case errors.Is(err, domain.ErrDriverBusy):
		return status.Error(codes.AlreadyExists, "driver already has an active trip")
	case errors.Is(err, context.Canceled):
		return status.Error(codes.Canceled, context.Canceled.Error())
	case errors.Is(err, context.DeadlineExceeded):
		return status.Error(codes.DeadlineExceeded, context.DeadlineExceeded.Error())
	default:
		return &internalError{cause: err}
	}
}

func ParseID(value, field string) (uuid.UUID, error) {
	id, err := uuid.Parse(value)
	if err != nil || id == uuid.Nil {
		return uuid.Nil, &domain.ValidationError{Field: field, Reason: "must be a non-empty UUID"}
	}
	return id, nil
}

func Coordinates(value *api.Coordinates, field string) (domain.Coordinates, error) {
	if value == nil {
		return domain.Coordinates{}, &domain.ValidationError{Field: field, Reason: "is required"}
	}
	return domain.Coordinates{Latitude: value.Latitude, Longitude: value.Longitude}, nil
}

func Timestamp(value *timestamppb.Timestamp, field string) (time.Time, error) {
	if value == nil || value.CheckValid() != nil || value.AsTime().IsZero() {
		return time.Time{}, &domain.ValidationError{Field: field, Reason: "must be a valid timestamp"}
	}
	return value.AsTime().UTC(), nil
}

func TripToAPI(t *domain.Trip) *api.Trip {
	if t == nil {
		return nil
	}
	result := &api.Trip{
		Id: t.ID.String(), UserId: t.UserID.String(), DriverId: t.DriverID.String(), Price: t.Price,
		StartPoint: &api.Coordinates{Latitude: t.StartPoint.Latitude, Longitude: t.StartPoint.Longitude},
		EndPoint:   &api.Coordinates{Latitude: t.EndPoint.Latitude, Longitude: t.EndPoint.Longitude},
		Status:     api.TripStatus_TRIP_STATUS_UNSPECIFIED,
	}
	if t.Status == domain.TripStatusActive {
		result.Status = api.TripStatus_TRIP_STATUS_ACTIVE
	}
	if t.Status == domain.TripStatusCompleted {
		result.Status = api.TripStatus_TRIP_STATUS_COMPLETED
	}
	if !t.StartedAt.IsZero() {
		result.StartedAt = timestamppb.New(t.StartedAt)
	}
	if t.FinishedAt != nil && !t.FinishedAt.IsZero() {
		result.FinishedAt = timestamppb.New(*t.FinishedAt)
	}
	if t.LastPositionAt != nil && !t.LastPositionAt.IsZero() {
		result.LastPositionAt = timestamppb.New(*t.LastPositionAt)
	}
	return result
}

func PositionToAPI(p *domain.Position) *api.Position {
	if p == nil {
		return nil
	}
	result := &api.Position{Id: p.ID, TripId: p.TripID.String(), Coordinates: &api.Coordinates{Latitude: p.Coordinates.Latitude, Longitude: p.Coordinates.Longitude}}
	if !p.RecordedAt.IsZero() {
		result.RecordedAt = timestamppb.New(p.RecordedAt)
	}
	return result
}
