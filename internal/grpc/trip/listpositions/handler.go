package listpositions

import (
	"context"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/makkssik/template/internal/domain/position"
	domain "github.com/makkssik/template/internal/domain/trip"
	pb "github.com/makkssik/template/internal/generated/trip/v1"
	"github.com/makkssik/template/internal/grpc/trip/convert"
)

func Handle(ctx context.Context, r *pb.ListPositionsRequest, run func(context.Context, uuid.UUID) ([]position.Position, error)) (*pb.ListPositionsResponse, error) {
	key, err := convert.ID(r.GetTripId(), "trip_id")
	if err != nil {
		return nil, err
	}
	from, to := r.GetFrom(), r.GetTo()
	if invalidTime(from) || invalidTime(to) || r.GetLimit() < 0 || (from != nil && to != nil && from.AsTime().After(to.AsTime())) {
		return nil, &domain.ValidationError{Field: "filter", Detail: "invalid time range or limit"}
	}
	points, err := run(ctx, key)
	if err != nil {
		return nil, err
	}
	res := &pb.ListPositionsResponse{}
	for _, p := range points {
		if from != nil && p.RecordedAt.Before(from.AsTime()) || to != nil && p.RecordedAt.After(to.AsTime()) {
			continue
		}
		res.Positions = append(res.Positions, convert.PositionMessage(p))
		if r.Limit > 0 && len(res.Positions) == int(r.Limit) {
			break
		}
	}
	return res, nil
}

func invalidTime(t *timestamppb.Timestamp) bool { return t != nil && t.CheckValid() != nil }
