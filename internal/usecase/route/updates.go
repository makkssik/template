package route

import (
	"context"
	"sync"

	"github.com/google/uuid"

	"github.com/makkssik/template/internal/domain/position"
	"github.com/makkssik/template/internal/domain/trip"
	"github.com/makkssik/template/internal/usecase/position/create"
)

type (
	positionCreator interface {
		CreatePosition(context.Context, create.Input) (*position.Position, error)
	}
	tripFinisher interface {
		FinishTrip(context.Context, uuid.UUID) (*trip.Trip, error)
	}
)

type gate struct {
	token chan struct{}
	refs  int
}

type Updates struct {
	positions positionCreator
	trips     tripFinisher
	mu        sync.Mutex
	gates     map[uuid.UUID]*gate
}

func New(positions positionCreator, trips tripFinisher) *Updates {
	return &Updates{positions: positions, trips: trips, gates: make(map[uuid.UUID]*gate)}
}

func (u *Updates) acquire(ctx context.Context, id uuid.UUID) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	u.mu.Lock()
	g := u.gates[id]
	if g == nil {
		g = &gate{token: make(chan struct{}, 1)}
		u.gates[id] = g
	}
	g.refs++
	u.mu.Unlock()
	releaseRef := func() {
		u.mu.Lock()
		defer u.mu.Unlock()
		g.refs--
		if g.refs == 0 {
			delete(u.gates, id)
		}
	}
	select {
	case <-ctx.Done():
		releaseRef()
		return nil, ctx.Err()
	case g.token <- struct{}{}:
		return func() {
			<-g.token
			releaseRef()
		}, nil
	}
}

func (u *Updates) CreatePosition(ctx context.Context, input create.Input) (*position.Position, error) {
	release, err := u.acquire(ctx, input.TripID)
	if err != nil {
		return nil, err
	}
	defer release()
	return u.positions.CreatePosition(ctx, input)
}

func (u *Updates) FinishTrip(ctx context.Context, id uuid.UUID) (*trip.Trip, error) {
	release, err := u.acquire(ctx, id)
	if err != nil {
		return nil, err
	}
	defer release()
	return u.trips.FinishTrip(ctx, id)
}
