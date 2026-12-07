package finish

import (
	"context"

	"github.com/google/uuid"

	domain "github.com/makkssik/template/internal/domain/trip"
	pb "github.com/makkssik/template/internal/generated/trip/v1"
	"github.com/makkssik/template/internal/grpc/trip/convert"
)

func Handle(ctx context.Context, r *pb.FinishTripRequest, run func(context.Context, uuid.UUID) (*domain.Trip, error)) (*pb.Trip, error) {
	key, err := convert.ID(r.GetTripId(), "trip_id")
	if err != nil {
		return nil, err
	}
	t, err := run(ctx, key)
	if err != nil {
		return nil, err
	}
	return convert.TripMessage(t), nil
}
