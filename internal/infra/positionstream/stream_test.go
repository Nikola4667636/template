package positionstream

import (
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/Nikola4667636/template/internal/domain/trip"
)

func TestSubscribersAndSlowClient(t *testing.T) {
	h := New(1)
	id := uuid.New()
	slow, closeSlow := h.Subscribe(id)
	defer closeSlow()
	fast, closeFast := h.Subscribe(id)
	defer closeFast()
	first := trip.Position{ID: 1, TripID: id}
	second := trip.Position{ID: 2, TripID: id}
	h.Publish(first)
	if got := <-fast.Positions(); got.ID != first.ID {
		t.Fatalf("first position: %v", got.ID)
	}
	h.Publish(second)
	if err := <-slow.Done(); !errors.Is(err, ErrSlowConsumer) {
		t.Fatalf("slow client: %v", err)
	}
	if got := <-fast.Positions(); got.ID != second.ID {
		t.Fatalf("second position: %v", got.ID)
	}
	h.Finish(id)
	if err, ok := <-fast.Done(); ok || err != nil {
		t.Fatalf("finish: %v, %v", err, ok)
	}
}

func TestCloseStopsAllSubscriptions(t *testing.T) {
	h := New(1)
	s, unsubscribe := h.Subscribe(uuid.New())
	h.Close()
	if _, ok := <-s.Done(); ok {
		t.Fatal("subscriber still open")
	}
	unsubscribe()
	next, unsubscribeNext := h.Subscribe(uuid.New())
	defer unsubscribeNext()
	if _, ok := <-next.Done(); ok {
		t.Fatal("subscribed after shutdown")
	}
}
