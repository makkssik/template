package create

import (
	"context"

	domain "github.com/makkssik/template/internal/domain/trip"
	pb "github.com/makkssik/template/internal/generated/trip/v1"
	"github.com/makkssik/template/internal/grpc/trip/convert"
	tc "github.com/makkssik/template/internal/usecase/trip/create"
)

func Handle(ctx context.Context, r *pb.CreateTripRequest, run func(context.Context, tc.Input) (*domain.Trip, error)) (*pb.Trip, error) {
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
	t, err := run(ctx, tc.Input{UserID: user, DriverID: driver, StartPoint: convert.Coordinates(r.StartPoint), EndPoint: convert.Coordinates(r.EndPoint), Price: r.GetPrice()})
	if err != nil {
		return nil, err
	}
	return convert.TripMessage(t), nil
}
