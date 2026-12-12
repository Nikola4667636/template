package list_positions

import (
	"context"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	domain "github.com/Nikola4667636/template/internal/domain/trip"
	api "github.com/Nikola4667636/template/internal/generated/trip/v1"
	"github.com/Nikola4667636/template/internal/grpc/trip/common"
)

type usecase interface {
	Execute(context.Context, uuid.UUID) (*domain.TripRoute, error)
}
type Handler struct{ usecase usecase }

func New(u usecase) *Handler { return &Handler{usecase: u} }
func (h *Handler) Handle(ctx context.Context, req *api.ListPositionsRequest) (*api.ListPositionsResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	id, err := common.ParseID(req.TripId, "trip_id")
	if err != nil {
		return nil, common.MapError(err)
	}
	var from, to time.Time
	if req.From != nil {
		from, err = common.Timestamp(req.From, "from")
		if err != nil {
			return nil, common.MapError(err)
		}
	}
	if req.To != nil {
		to, err = common.Timestamp(req.To, "to")
		if err != nil {
			return nil, common.MapError(err)
		}
	}
	if req.Limit < 0 || (!from.IsZero() && !to.IsZero() && from.After(to)) {
		return nil, status.Error(codes.InvalidArgument, "invalid position range")
	}
	result, err := h.usecase.Execute(ctx, id)
	if err != nil {
		return nil, common.MapError(err)
	}
	response := &api.ListPositionsResponse{Positions: make([]*api.Position, 0, len(result.ListTripPositions))}
	for i := range result.ListTripPositions {
		point := &result.ListTripPositions[i]
		if !from.IsZero() && point.RecordedAt.Before(from) || !to.IsZero() && point.RecordedAt.After(to) {
			continue
		}
		response.Positions = append(response.Positions, common.PositionToAPI(point))
		if req.Limit > 0 && len(response.Positions) >= int(req.Limit) {
			break
		}
	}
	return response, nil
}
