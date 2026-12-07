package positions

import (
	"errors"
	"sync"

	"github.com/google/uuid"

	"github.com/makkssik/template/internal/domain/position"
)

var ErrOverflow = errors.New("position subscriber buffer full")

type Subscription struct {
	points chan position.Position
	done   chan struct{}
	err    error
}

func (s *Subscription) Points() <-chan position.Position { return s.points }
func (s *Subscription) Done() <-chan struct{}            { return s.done }

func (s *Subscription) Err() error { return s.err }

type Hub struct {
	mu       sync.Mutex
	trips    map[uuid.UUID]map[*Subscription]struct{}
	capacity int
	stopped  chan struct{}
}

func New(capacity int) *Hub {
	return &Hub{trips: make(map[uuid.UUID]map[*Subscription]struct{}), capacity: capacity, stopped: make(chan struct{})}
}

func (h *Hub) Subscribe(id uuid.UUID) (*Subscription, func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := &Subscription{points: make(chan position.Position, h.capacity), done: make(chan struct{})}
	if h.trips != nil {
		if h.trips[id] == nil {
			h.trips[id] = make(map[*Subscription]struct{})
		}
		h.trips[id][s] = struct{}{}
	}
	return s, func() { h.mu.Lock(); defer h.mu.Unlock(); h.remove(id, s) }
}

func (h *Hub) remove(id uuid.UUID, s *Subscription) {
	delete(h.trips[id], s)
	if len(h.trips[id]) == 0 {
		delete(h.trips, id)
	}
}

func (h *Hub) Publish(p position.Position) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.trips[p.TripID] {
		select {
		case s.points <- p:
		default:
			s.err = ErrOverflow
			close(s.done)
			close(s.points)
			h.remove(p.TripID, s)
		}
	}
}

func (h *Hub) Finish(id uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.trips[id] {
		close(s.points)
		close(s.done)
	}
	delete(h.trips, id)
}

func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.trips != nil {
		close(h.stopped)
		h.trips = nil
	}
}
func (h *Hub) Stopped() <-chan struct{} { return h.stopped }
