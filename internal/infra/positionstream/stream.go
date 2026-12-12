package positionstream

import (
	"errors"
	"sync"

	"github.com/google/uuid"

	"github.com/Nikola4667636/template/internal/domain/trip"
)

var ErrSlowConsumer = errors.New("position subscriber is too slow")

type Subscription struct {
	positions chan trip.Position
	done      chan error
}

func (s *Subscription) Positions() <-chan trip.Position { return s.positions }
func (s *Subscription) Done() <-chan error              { return s.done }

type Hub struct {
	mu          sync.Mutex
	subscribers map[uuid.UUID]map[*Subscription]struct{}
	closed      bool
	capacity    int
}

func New(capacity int) *Hub {
	return &Hub{subscribers: make(map[uuid.UUID]map[*Subscription]struct{}), capacity: capacity}
}

func (h *Hub) Subscribe(id uuid.UUID) (*Subscription, func()) {
	s := &Subscription{positions: make(chan trip.Position, h.capacity), done: make(chan error, 1)}
	h.mu.Lock()
	if h.closed {
		close(s.done)
	} else {
		if h.subscribers[id] == nil {
			h.subscribers[id] = make(map[*Subscription]struct{})
		}
		h.subscribers[id][s] = struct{}{}
	}
	h.mu.Unlock()
	return s, func() { h.remove(id, s, nil) }
}

func (h *Hub) remove(id uuid.UUID, s *Subscription, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.removeLocked(id, s, err)
}

func (h *Hub) removeLocked(id uuid.UUID, s *Subscription, err error) {
	group := h.subscribers[id]
	if _, ok := group[s]; !ok {
		return
	}
	delete(group, s)
	if len(group) == 0 {
		delete(h.subscribers, id)
	}
	if err != nil {
		s.done <- err
	}
	close(s.done)
}

func (h *Hub) Publish(position trip.Position) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subscribers[position.TripID] {
		select {
		case s.positions <- position:
		default:
			h.removeLocked(position.TripID, s, ErrSlowConsumer)
		}
	}
}

func (h *Hub) Finish(id uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subscribers[id] {
		h.removeLocked(id, s, nil)
	}
}

func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for id, group := range h.subscribers {
		for s := range group {
			h.removeLocked(id, s, nil)
		}
	}
}
