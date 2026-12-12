package trip

import (
	"context"
	"io"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	domain "github.com/Nikola4667636/template/internal/domain/trip"
	api "github.com/Nikola4667636/template/internal/generated/trip/v1"
	"github.com/Nikola4667636/template/internal/infra/positionstream"
)

func TestWatchPositionsMultipleSubscribersAndFinish(t *testing.T) {
	ctrl := gomock.NewController(t)
	get := NewMockgetter(ctrl)
	id := uuid.New()
	ready := make(chan struct{}, 2)
	get.EXPECT().Execute(gomock.Any(), id).DoAndReturn(func(context.Context, uuid.UUID) (*domain.Trip, error) {
		ready <- struct{}{}
		return &domain.Trip{ID: id, Status: domain.TripStatusActive}, nil
	}).Times(2)
	hub := positionstream.New(2)
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	api.RegisterTripServiceServer(server, New(nil, get, nil, nil, nil, hub))
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { server.Stop(); _ = listener.Close() })
	conn, err := grpc.NewClient("passthrough:///buf", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	client := api.NewTripServiceClient(conn)
	first, err := client.WatchTripPositions(ctx, &api.WatchTripPositionsRequest{TripId: id.String()})
	if err != nil {
		t.Fatal(err)
	}
	second, err := client.WatchTripPositions(ctx, &api.WatchTripPositionsRequest{TripId: id.String()})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		select {
		case <-ready:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	hub.Publish(domain.Position{ID: 42, TripID: id, RecordedAt: time.Now().UTC()})
	for _, stream := range []grpc.ServerStreamingClient[api.Position]{first, second} {
		point, err := stream.Recv()
		if err != nil || point.Id != 42 {
			t.Fatalf("position = %v, error = %v", point, err)
		}
	}
	hub.Finish(id)
	for _, stream := range []grpc.ServerStreamingClient[api.Position]{first, second} {
		if _, err := stream.Recv(); err != io.EOF {
			t.Fatalf("expected stream EOF, got %v", err)
		}
	}
}

type blockedStream struct {
	ctx     context.Context
	started chan struct{}
	release chan struct{}
}

func (s *blockedStream) SetHeader(metadata.MD) error  { return nil }
func (s *blockedStream) SendHeader(metadata.MD) error { return nil }
func (s *blockedStream) SetTrailer(metadata.MD)       {}
func (s *blockedStream) Context() context.Context     { return s.ctx }
func (s *blockedStream) SendMsg(any) error            { return nil }
func (s *blockedStream) RecvMsg(any) error            { return nil }
func (s *blockedStream) Send(*api.Position) error {
	close(s.started)
	<-s.release
	return context.Canceled
}

func TestWatchPositionsClosesSlowClient(t *testing.T) {
	ctrl := gomock.NewController(t)
	get := NewMockgetter(ctrl)
	id := uuid.New()
	ready := make(chan struct{})
	get.EXPECT().Execute(gomock.Any(), id).DoAndReturn(func(context.Context, uuid.UUID) (*domain.Trip, error) {
		close(ready)
		return &domain.Trip{ID: id, Status: domain.TripStatusActive}, nil
	})
	hub := positionstream.New(1)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	stream := &blockedStream{ctx: ctx, started: make(chan struct{}), release: make(chan struct{})}
	defer close(stream.release)
	result := make(chan error, 1)
	go func() {
		result <- New(nil, get, nil, nil, nil, hub).WatchTripPositions(&api.WatchTripPositionsRequest{TripId: id.String()}, stream)
	}()
	select {
	case <-ready:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	hub.Publish(domain.Position{ID: 1, TripID: id})
	select {
	case <-stream.started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	hub.Publish(domain.Position{ID: 2, TripID: id})
	hub.Publish(domain.Position{ID: 3, TripID: id})
	select {
	case err := <-result:
		if status.Code(err) != codes.ResourceExhausted {
			t.Fatalf("got %v", err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
