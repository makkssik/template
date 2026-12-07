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
	create       creator
	get          getter
	finish       finisher
	add          positionCreator
	list         positionLister
	hub          *positions.Hub
	drainTimeout time.Duration
}

func New(create creator, get getter, finish finisher, add positionCreator, list positionLister, hub *positions.Hub, drain time.Duration) *Service {
	return &Service{create: create, get: get, finish: finish, add: add, list: list, hub: hub, drainTimeout: drain}
}

func (s *Service) CreateTrip(ctx context.Context, r *pb.CreateTripRequest) (*pb.Trip, error) {
	return create.Handle(ctx, r, s.create.CreateTrip)
}

func (s *Service) GetTrip(ctx context.Context, r *pb.GetTripRequest) (*pb.Trip, error) {
	return get.Handle(ctx, r, s.get.GetTrip)
}

func (s *Service) FinishTrip(ctx context.Context, r *pb.FinishTripRequest) (*pb.Trip, error) {
	return finish.Handle(ctx, r, s.finish.FinishTrip)
}

func (s *Service) AddPosition(ctx context.Context, r *pb.AddPositionRequest) (*pb.Position, error) {
	return addposition.Handle(ctx, r, s.add.CreatePosition)
}

func (s *Service) ListPositions(ctx context.Context, r *pb.ListPositionsRequest) (*pb.ListPositionsResponse, error) {
	return listpositions.Handle(ctx, r, s.list.List)
}
