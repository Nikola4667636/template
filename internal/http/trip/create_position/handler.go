package createposition

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	domain "github.com/Nikola4667636/template/internal/domain/trip"
	"github.com/Nikola4667636/template/internal/http/response"
)

const (
	maxBodyBytes   = 1 << 20
	decodePosition = "decode create position"
)

type Handler struct {
	ucase  useCase
	logger *slog.Logger
}

func New(ucase useCase, logger *slog.Logger) *Handler {
	return &Handler{ucase: ucase, logger: logger}
}

func (h *Handler) Handle(w http.ResponseWriter, r *http.Request, tripID uuid.UUID) {
	var raw request
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&raw); err != nil {
		response.Error(w, r, h.logger, decodePosition,
			&domain.ValidationError{Field: "body", Reason: "has invalid JSON or field values"})
		return
	}

	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		response.Error(w, r, h.logger, decodePosition,
			&domain.ValidationError{Field: "body", Reason: "must contain a single JSON object"})
		return
	}

	params, err := toParams(raw, tripID)
	if err != nil {
		response.Error(w, r, h.logger, decodePosition, err)
		return
	}

	position, err := h.ucase.Execute(r.Context(), params)
	if err != nil {
		response.Error(w, r, h.logger, "create trip position", err)
		return
	}

	response.JSON(w, http.StatusCreated, toAPI(position))
}
