package grpcserver

import (
	"context"
	"errors"
	"fmt"
	"net"

	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthv1 "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/reflection"

	api "github.com/Nikola4667636/template/internal/generated/trip/v1"
	"github.com/Nikola4667636/template/internal/infra/rpc"
)

type Server struct {
	address string
	server  *grpc.Server
	health  *health.Server
}

func New(address string, service api.TripServiceServer, instrumentation *rpc.Instruments) *Server {
	server := grpc.NewServer(grpc.ChainUnaryInterceptor(instrumentation.UnaryServer), grpc.ChainStreamInterceptor(instrumentation.StreamServer))
	api.RegisterTripServiceServer(server, service)
	checks := health.NewServer()
	healthv1.RegisterHealthServer(server, checks)
	checks.SetServingStatus("", healthv1.HealthCheckResponse_SERVING)
	checks.SetServingStatus("tripgo.trip.v1.TripService", healthv1.HealthCheckResponse_SERVING)
	reflection.Register(server)
	return &Server{address: address, server: server, health: checks}
}

func (s *Server) Run(_ context.Context) error {
	listener, err := net.Listen("tcp", s.address)
	if err != nil {
		return fmt.Errorf("listen grpc: %w", err)
	}
	if err := s.server.Serve(listener); err != nil && !errors.Is(err, grpc.ErrServerStopped) {
		return fmt.Errorf("serve grpc: %w", err)
	}
	return nil
}

func (s *Server) Shutdown(ctx context.Context) error {
	s.health.Shutdown()
	done := make(chan struct{})
	go func() { s.server.GracefulStop(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		s.server.Stop()
		return fmt.Errorf("stop grpc: %w", ctx.Err())
	}
}
