package create

import (
	"context"

	domain "github.com/makkssik/template/internal/domain/trip"
	pb "github.com/makkssik/template/internal/generated/trip/v1"
	"github.com/makkssik/template/internal/grpc/trip/convert"
	tc "github.com/makkssik/template/internal/usecase/trip/create"
)

type Handler struct {
	usecase tripUsecase
}

func New(uc tripUsecase) *Handler {
	return &Handler{usecase: uc}
}

func (h *Handler) Handle(ctx context.Context, r *pb.CreateTripRequest) (*pb.Trip, error) {
	user, err := convert.ID(r.GetUserId(), "user_id")
	if err != nil {
		return nil, err
	}
	driver, err := convert.ID(r.GetDriverId(), "driver_id")
	if err != nil {
		return nil, err
	}
	if convert.MissingCoordinates(r.GetStartPoint()) || convert.MissingCoordinates(r.GetEndPoint()) {
		return nil, &domain.ValidationError{Field: "coordinates", Detail: "start_point and end_point are required"}
	}
	if r.Price == nil {
		return nil, &domain.ValidationError{Field: "price", Detail: "required"}
	}
	t, err := h.usecase.CreateTrip(ctx, tc.Input{
		UserID:     user,
		DriverID:   driver,
		StartPoint: convert.Coordinates(r.StartPoint),
		EndPoint:   convert.Coordinates(r.EndPoint),
		Price:      r.GetPrice(),
	})
	if err != nil {
		return nil, err
	}
	return convert.TripMessage(t), nil
}
