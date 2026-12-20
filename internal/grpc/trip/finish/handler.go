package finish

import (
	"context"

	pb "github.com/makkssik/template/internal/generated/trip/v1"
	"github.com/makkssik/template/internal/grpc/trip/convert"
)

type Handler struct {
	usecase tripUsecase
}

func New(uc tripUsecase) *Handler {
	return &Handler{usecase: uc}
}

func (h *Handler) Handle(ctx context.Context, r *pb.FinishTripRequest) (*pb.Trip, error) {
	key, err := convert.ID(r.GetTripId(), "trip_id")
	if err != nil {
		return nil, err
	}
	t, err := h.usecase.FinishTrip(ctx, key)
	if err != nil {
		return nil, err
	}
	return convert.TripMessage(t), nil
}
