package addposition

import (
	"context"

	"github.com/makkssik/template/internal/domain/position"
	domain "github.com/makkssik/template/internal/domain/trip"
	pb "github.com/makkssik/template/internal/generated/trip/v1"
	"github.com/makkssik/template/internal/grpc/trip/convert"
	pc "github.com/makkssik/template/internal/usecase/position/create"
)

func Handle(ctx context.Context, r *pb.AddPositionRequest, run func(context.Context, pc.Input) (*position.Position, error)) (*pb.Position, error) {
	key, err := convert.ID(r.GetTripId(), "trip_id")
	if err != nil {
		return nil, err
	}
	if convert.MissingCoordinates(r.GetCoordinates()) || r.GetRecordedAt().CheckValid() != nil {
		return nil, &domain.ValidationError{Field: "position", Detail: "coordinates and a valid recorded_at are required"}
	}
	p, err := run(ctx, pc.Input{TripID: key, Coordinates: convert.Coordinates(r.Coordinates), RecordedAt: r.RecordedAt.AsTime()})
	if err != nil {
		return nil, err
	}
	return convert.PositionMessage(*p), nil
}
