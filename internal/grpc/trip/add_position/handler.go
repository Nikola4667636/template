package add_position

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	domain "github.com/Nikola4667636/template/internal/domain/trip"
	api "github.com/Nikola4667636/template/internal/generated/trip/v1"
	"github.com/Nikola4667636/template/internal/grpc/trip/common"
)

type usecase interface {
	Execute(context.Context, domain.CreatePositionParams) (*domain.Position, error)
}
type Handler struct{ usecase usecase }

func New(u usecase) *Handler { return &Handler{usecase: u} }
func (h *Handler) Handle(ctx context.Context, req *api.AddPositionRequest) (*api.Position, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	id, err := common.ParseID(req.TripId, "trip_id")
	if err != nil {
		return nil, common.MapError(err)
	}
	point, err := common.Coordinates(req.Coordinates, "coordinates")
	if err != nil {
		return nil, common.MapError(err)
	}
	at, err := common.Timestamp(req.RecordedAt, "recorded_at")
	if err != nil {
		return nil, common.MapError(err)
	}
	result, err := h.usecase.Execute(ctx, domain.CreatePositionParams{TripID: id, Coordinates: point, RecordedAt: at})
	return common.PositionToAPI(result), common.MapError(err)
}
