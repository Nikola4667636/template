//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}
package tripcommands

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/Nikola4667636/template/internal/domain/trip"
)

const invalidCommand = "invalid_command"

type commandCreator interface {
	Execute(context.Context, uuid.UUID, trip.CreateTripParams) (bool, error)
}

type Handler struct{ create commandCreator }

func New(create commandCreator) *Handler { return &Handler{create: create} }

type point struct {
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
}
type command struct {
	CommandID  string     `json:"command_id"`
	UserID     string     `json:"user_id"`
	DriverID   string     `json:"driver_id"`
	StartPoint *point     `json:"start_point"`
	EndPoint   *point     `json:"end_point"`
	Price      *int64     `json:"price"`
	IssuedAt   *time.Time `json:"issued_at"`
}

func parseID(value string) (uuid.UUID, error) {
	id, err := uuid.Parse(value)
	if err != nil || id == uuid.Nil {
		return uuid.Nil, fmt.Errorf("invalid UUID")
	}
	return id, nil
}

func (h *Handler) Execute(ctx context.Context, payload, key []byte) (string, error) {
	var input command
	if err := json.Unmarshal(payload, &input); err != nil {
		return "invalid_json", fmt.Errorf("decode command: %w", err)
	}
	commandID, err := parseID(input.CommandID)
	if err != nil {
		return invalidCommand, fmt.Errorf("invalid command_id: %w", err)
	}
	userID, err := parseID(input.UserID)
	if err != nil {
		return invalidCommand, fmt.Errorf("invalid user_id: %w", err)
	}
	driverID, err := parseID(input.DriverID)
	if err != nil {
		return invalidCommand, fmt.Errorf("invalid driver_id: %w", err)
	}
	if string(key) != input.DriverID {
		return invalidCommand, fmt.Errorf("message key must match driver_id")
	}
	if input.StartPoint == nil || input.EndPoint == nil || input.StartPoint.Latitude == nil || input.StartPoint.Longitude == nil || input.EndPoint.Latitude == nil || input.EndPoint.Longitude == nil || input.Price == nil || input.IssuedAt == nil || input.IssuedAt.IsZero() {
		return invalidCommand, fmt.Errorf("required command field is missing")
	}
	params := trip.CreateTripParams{UserID: userID, DriverID: driverID, StartPoint: trip.Coordinates{Latitude: *input.StartPoint.Latitude, Longitude: *input.StartPoint.Longitude}, EndPoint: trip.Coordinates{Latitude: *input.EndPoint.Latitude, Longitude: *input.EndPoint.Longitude}, Price: *input.Price}
	if err := params.Validate(); err != nil {
		return invalidCommand, fmt.Errorf("validate command: %w", err)
	}
	duplicate, err := h.create.Execute(ctx, commandID, params)
	if err != nil {
		return "processing_error", fmt.Errorf("execute command: %w", err)
	}
	if duplicate {
		return "duplicate", nil
	}
	return "ok", nil
}
