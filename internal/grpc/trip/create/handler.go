package create

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	domain "github.com/Nikola4667636/template/internal/domain/trip"
	api "github.com/Nikola4667636/template/internal/generated/trip/v1"
	"github.com/Nikola4667636/template/internal/grpc/trip/common"
)

type usecase interface {
	Execute(context.Context, domain.CreateTripParams) (*domain.Trip, error)
}
type Handler struct{ usecase usecase }

func New(u usecase) *Handler { return &Handler{usecase: u} }
func (h *Handler) Handle(ctx context.Context, req *api.CreateTripRequest) (*api.Trip, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	userID, err := common.ParseID(req.UserId, "user_id")
	if err != nil {
		return nil, common.MapError(err)
	}
	driverID, err := common.ParseID(req.DriverId, "driver_id")
	if err != nil {
		return nil, common.MapError(err)
	}
	start, err := common.Coordinates(req.StartPoint, "start_point")
	if err != nil {
		return nil, common.MapError(err)
	}
	end, err := common.Coordinates(req.EndPoint, "end_point")
	if err != nil {
		return nil, common.MapError(err)
	}
	result, err := h.usecase.Execute(ctx, domain.CreateTripParams{UserID: userID, DriverID: driverID, StartPoint: start, EndPoint: end, Price: req.Price})
	return common.TripToAPI(result), common.MapError(err)
}
