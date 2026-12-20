package create

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	domaintrips "github.com/makkssik/template/internal/domain/trip"
)

func (s *Usecase) CreateTrip(ctx context.Context, opts Input) (*domaintrips.Trip, error) {
	return s.create(ctx, opts, func(ctx context.Context, trip domaintrips.Trip) (bool, error) {
		err := s.tripsRepository.CreateTrip(ctx, trip)
		return err == nil, err
	})
}

type Inbox interface {
	CreateTripOnce(ctx context.Context, commandID uuid.UUID, trip domaintrips.Trip) (bool, error)
}

type Commands struct {
	Trips *Usecase
	Inbox Inbox
}

func (c Commands) Apply(ctx context.Context, commandID uuid.UUID, opts Input) (bool, error) {
	created, err := c.Trips.create(ctx, opts, func(ctx context.Context, trip domaintrips.Trip) (bool, error) {
		return c.Inbox.CreateTripOnce(ctx, commandID, trip)
	})
	return created != nil, err
}

func (s *Usecase) create(ctx context.Context, opts Input, insert func(context.Context, domaintrips.Trip) (bool, error)) (*domaintrips.Trip, error) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	trip, err := domaintrips.New(uuid.New(), now, domaintrips.NewParams{
		UserID:     opts.UserID,
		DriverID:   opts.DriverID,
		StartPoint: opts.StartPoint,
		EndPoint:   opts.EndPoint,
		Price:      opts.Price,
	})
	if err != nil {
		return nil, err
	}
	var inserted bool
	err = s.txManager.Do(ctx, func(txCtx context.Context) error {
		var err error
		inserted, err = insert(txCtx, trip)
		if err != nil || !inserted {
			return err
		}
		return s.statusHistoryRepository.RegisterStatusChange(txCtx, domaintrips.StatusChange{
			TripID:    trip.TripID,
			ToStatus:  domaintrips.StatusActive,
			ChangedAt: trip.StartedAt,
		})
	})
	if err != nil {
		return nil, fmt.Errorf("create trip: %w", err)
	}
	if !inserted {
		return nil, nil
	}
	s.events.Created(ctx, trip.TripID)
	return &trip, nil
}

type Input struct {
	UserID     uuid.UUID
	DriverID   uuid.UUID
	StartPoint domaintrips.Coordinates
	EndPoint   domaintrips.Coordinates
	Price      int64
}

type Usecase struct {
	events                  events
	tripsRepository         tripRepository
	statusHistoryRepository historyRepository
	txManager               txManager
}

func New(repo tripRepository, history historyRepository, tx txManager, observer events) *Usecase {
	return &Usecase{
		tripsRepository:         repo,
		statusHistoryRepository: history,
		txManager:               tx,
		events:                  observer,
	}
}
