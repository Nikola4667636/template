package listpositions

import (
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"github.com/Nikola4667636/template/internal/http/response"
)

const getListPositions = "get list positions"

type Handler struct {
	ucase  useCase
	logger *slog.Logger
}

func New(ucase useCase, logger *slog.Logger) *Handler {
	return &Handler{ucase: ucase, logger: logger}
}

func (h *Handler) Handle(w http.ResponseWriter, r *http.Request, tripID uuid.UUID) {
	tripRoute, err := h.ucase.Execute(r.Context(), tripID)
	if err != nil {
		response.Error(w, r, h.logger, getListPositions, err)
		return
	}

	response.JSON(w, http.StatusOK, toAPI(tripRoute))
}
