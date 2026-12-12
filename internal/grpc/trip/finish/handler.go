package finish

import (
	"context"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	domain "github.com/Nikola4667636/template/internal/domain/trip"
	api "github.com/Nikola4667636/template/internal/generated/trip/v1"
	"github.com/Nikola4667636/template/internal/grpc/trip/common"
)

type usecase interface {
	Execute(context.Context, uuid.UUID) (*domain.Trip, error)
}
type Handler struct{ usecase usecase }

func New(u usecase) *Handler { return &Handler{usecase: u} }
func (h *Handler) Handle(ctx context.Context, req *api.FinishTripRequest) (*api.Trip, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	id, err := common.ParseID(req.TripId, "trip_id")
	if err != nil {
		return nil, common.MapError(err)
	}
	result, err := h.usecase.Execute(ctx, id)
	return common.TripToAPI(result), common.MapError(err)
}
