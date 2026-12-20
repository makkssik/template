package trip

import (
	"context"
	"time"

	pb "github.com/makkssik/template/internal/generated/trip/v1"
	"github.com/makkssik/template/internal/grpc/trip/addposition"
	"github.com/makkssik/template/internal/grpc/trip/create"
	"github.com/makkssik/template/internal/grpc/trip/finish"
	"github.com/makkssik/template/internal/grpc/trip/get"
	"github.com/makkssik/template/internal/grpc/trip/listpositions"
	"github.com/makkssik/template/internal/stream/positions"
)

type Service struct {
	pb.UnimplementedTripServiceServer
	create       *create.Handler
	get          *get.Handler
	finish       *finish.Handler
	add          *addposition.Handler
	list         *listpositions.Handler
	watchGetter  getter
	hub          *positions.Hub
	drainTimeout time.Duration
}

func New(
	createTrip creator,
	getTrip getter,
	finishTrip finisher,
	addPosition positionCreator,
	listPositions positionLister,
	hub *positions.Hub,
	drain time.Duration,
) *Service {
	return &Service{
		create:       create.New(createTrip),
		get:          get.New(getTrip),
		finish:       finish.New(finishTrip),
		add:          addposition.New(addPosition),
		list:         listpositions.New(listPositions),
		watchGetter:  getTrip,
		hub:          hub,
		drainTimeout: drain,
	}
}

func (s *Service) CreateTrip(ctx context.Context, r *pb.CreateTripRequest) (*pb.Trip, error) {
	return s.create.Handle(ctx, r)
}

func (s *Service) GetTrip(ctx context.Context, r *pb.GetTripRequest) (*pb.Trip, error) {
	return s.get.Handle(ctx, r)
}

func (s *Service) FinishTrip(ctx context.Context, r *pb.FinishTripRequest) (*pb.Trip, error) {
	return s.finish.Handle(ctx, r)
}

func (s *Service) AddPosition(ctx context.Context, r *pb.AddPositionRequest) (*pb.Position, error) {
	return s.add.Handle(ctx, r)
}

func (s *Service) ListPositions(ctx context.Context, r *pb.ListPositionsRequest) (*pb.ListPositionsResponse, error) {
	return s.list.Handle(ctx, r)
}
