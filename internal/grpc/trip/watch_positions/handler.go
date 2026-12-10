package watch_positions

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	domain "github.com/Nikola4667636/template/internal/domain/trip"
	api "github.com/Nikola4667636/template/internal/generated/trip/v1"
	"github.com/Nikola4667636/template/internal/grpc/trip/common"
	"github.com/Nikola4667636/template/internal/infra/positionstream"
)

type usecase interface {
	Execute(context.Context, uuid.UUID) (*domain.Trip, error)
}
type Handler struct {
	usecase usecase
	hub     *positionstream.Hub
}

func New(u usecase, hub *positionstream.Hub) *Handler { return &Handler{usecase: u, hub: hub} }
func (h *Handler) Handle(req *api.WatchTripPositionsRequest, stream grpc.ServerStreamingServer[api.Position]) error {
	if req == nil {
		return status.Error(codes.InvalidArgument, "request is required")
	}
	id, err := common.ParseID(req.TripId, "trip_id")
	if err != nil {
		return common.MapError(err)
	}
	subscription, unsubscribe := h.hub.Subscribe(id)
	defer unsubscribe()
	current, err := h.usecase.Execute(stream.Context(), id)
	if err != nil {
		return common.MapError(err)
	}
	if current.Status == domain.TripStatusCompleted {
		return nil
	}
	sendErr := make(chan error, 1)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-stream.Context().Done():
				return
			case position := <-subscription.Positions():
				if err := stream.Send(common.PositionToAPI(&position)); err != nil {
					sendErr <- err
					return
				}
			}
		}
	}()
	for {
		select {
		case <-stream.Context().Done():
			return status.FromContextError(stream.Context().Err()).Err()
		case err := <-subscription.Done():
			if errors.Is(err, positionstream.ErrSlowConsumer) {
				return status.Error(codes.ResourceExhausted, "subscriber is too slow")
			}
			return nil
		case err := <-sendErr:
			return err
		}
	}
}
