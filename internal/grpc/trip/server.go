//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}
package trip

import (
	"context"

	"github.com/google/uuid"
	"google.golang.org/grpc"

	domain "github.com/Nikola4667636/template/internal/domain/trip"
	api "github.com/Nikola4667636/template/internal/generated/trip/v1"
	addposition "github.com/Nikola4667636/template/internal/grpc/trip/add_position"
	create "github.com/Nikola4667636/template/internal/grpc/trip/create"
	finish "github.com/Nikola4667636/template/internal/grpc/trip/finish"
	get "github.com/Nikola4667636/template/internal/grpc/trip/get"
	listpositions "github.com/Nikola4667636/template/internal/grpc/trip/list_positions"
	watchpositions "github.com/Nikola4667636/template/internal/grpc/trip/watch_positions"
	"github.com/Nikola4667636/template/internal/infra/positionstream"
)

type creator interface {
	Execute(context.Context, domain.CreateTripParams) (*domain.Trip, error)
}
type getter interface {
	Execute(context.Context, uuid.UUID) (*domain.Trip, error)
}
type positionCreator interface {
	Execute(context.Context, domain.CreatePositionParams) (*domain.Position, error)
}
type positionLister interface {
	Execute(context.Context, uuid.UUID) (*domain.TripRoute, error)
}

type Server struct {
	api.UnimplementedTripServiceServer
	create         *create.Handler
	get            *get.Handler
	finish         *finish.Handler
	addposition    *addposition.Handler
	listpositions  *listpositions.Handler
	watchpositions *watchpositions.Handler
}

func New(c creator, g, f getter, a positionCreator, l positionLister, hub *positionstream.Hub) *Server {
	return &Server{create: create.New(c), get: get.New(g), finish: finish.New(f), addposition: addposition.New(a), listpositions: listpositions.New(l), watchpositions: watchpositions.New(g, hub)}
}

func (s *Server) CreateTrip(ctx context.Context, req *api.CreateTripRequest) (*api.Trip, error) {
	return s.create.Handle(ctx, req)
}

func (s *Server) GetTrip(ctx context.Context, req *api.GetTripRequest) (*api.Trip, error) {
	return s.get.Handle(ctx, req)
}

func (s *Server) FinishTrip(ctx context.Context, req *api.FinishTripRequest) (*api.Trip, error) {
	return s.finish.Handle(ctx, req)
}

func (s *Server) AddPosition(ctx context.Context, req *api.AddPositionRequest) (*api.Position, error) {
	return s.addposition.Handle(ctx, req)
}

func (s *Server) ListPositions(ctx context.Context, req *api.ListPositionsRequest) (*api.ListPositionsResponse, error) {
	return s.listpositions.Handle(ctx, req)
}

func (s *Server) WatchTripPositions(req *api.WatchTripPositionsRequest, stream grpc.ServerStreamingServer[api.Position]) error {
	return s.watchpositions.Handle(req, stream)
}
