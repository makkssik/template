package finish_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/makkssik/template/internal/domain/trip"
	pb "github.com/makkssik/template/internal/generated/trip/v1"
	"github.com/makkssik/template/internal/grpc/trip/finish"
)

func TestHandler_Handle(t *testing.T) {
	tripID := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	startedAt := time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)
	finishedAt := startedAt.Add(15 * time.Minute)
	request := &pb.FinishTripRequest{TripId: tripID.String()}
	result := &trip.Trip{
		TripID:     tripID,
		UserID:     uuid.MustParse("00000000-0000-4000-8000-000000000002"),
		DriverID:   uuid.MustParse("00000000-0000-4000-8000-000000000003"),
		StartPoint: trip.Coordinates{Latitude: 59, Longitude: 30},
		EndPoint:   trip.Coordinates{Latitude: 60, Longitude: 31},
		Price:      1450,
		Status:     trip.StatusCompleted,
		StartedAt:  startedAt,
		FinishedAt: &finishedAt,
	}
	expectedTrip := &pb.Trip{
		Id:         tripID.String(),
		UserId:     result.UserID.String(),
		DriverId:   result.DriverID.String(),
		StartPoint: &pb.Coordinates{Latitude: proto.Float64(59), Longitude: proto.Float64(30)},
		EndPoint:   &pb.Coordinates{Latitude: proto.Float64(60), Longitude: proto.Float64(31)},
		Price:      1450,
		Status:     pb.TripStatus_TRIP_STATUS_COMPLETED,
		StartedAt:  timestamppb.New(startedAt),
		FinishedAt: timestamppb.New(finishedAt),
	}

	tests := []struct {
		name    string
		setup   func(ctrl *gomock.Controller) *finish.Handler
		in      *pb.FinishTripRequest
		want    *pb.Trip
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name: "успех, поездка завершена и время окончания заполнено",
			setup: func(ctrl *gomock.Controller) *finish.Handler {
				uc := NewMocktripUsecase(ctrl)
				uc.EXPECT().
					FinishTrip(gomock.Any(), tripID).
					Return(result, nil)

				return finish.New(uc)
			},
			in:      request,
			want:    expectedTrip,
			wantErr: assert.NoError,
		},
		{
			name: "ошибка, поездка не найдена",
			setup: func(ctrl *gomock.Controller) *finish.Handler {
				uc := NewMocktripUsecase(ctrl)
				uc.EXPECT().
					FinishTrip(gomock.Any(), tripID).
					Return(nil, trip.ErrTripNotFound)

				return finish.New(uc)
			},
			in:   request,
			want: nil,
			wantErr: func(t assert.TestingT, err error, msgAndArgs ...any) bool {
				return assert.ErrorIs(t, err, trip.ErrTripNotFound, msgAndArgs...)
			},
		},
		{
			name: "ошибка, поездка уже завершена",
			setup: func(ctrl *gomock.Controller) *finish.Handler {
				uc := NewMocktripUsecase(ctrl)
				uc.EXPECT().
					FinishTrip(gomock.Any(), tripID).
					Return(nil, trip.ErrTripCompleted)

				return finish.New(uc)
			},
			in:   request,
			want: nil,
			wantErr: func(t assert.TestingT, err error, msgAndArgs ...any) bool {
				return assert.ErrorIs(t, err, trip.ErrTripCompleted, msgAndArgs...)
			},
		},
		{
			name: "ошибка при завершении поездки",
			setup: func(ctrl *gomock.Controller) *finish.Handler {
				uc := NewMocktripUsecase(ctrl)
				uc.EXPECT().
					FinishTrip(gomock.Any(), tripID).
					Return(nil, assert.AnError)

				return finish.New(uc)
			},
			in:   request,
			want: nil,
			wantErr: func(t assert.TestingT, err error, msgAndArgs ...any) bool {
				return assert.ErrorIs(t, err, assert.AnError, msgAndArgs...)
			},
		},
		{
			name: "ошибка, некорректный ID поездки",
			setup: func(ctrl *gomock.Controller) *finish.Handler {
				uc := NewMocktripUsecase(ctrl)
				uc.EXPECT().
					FinishTrip(gomock.Any(), gomock.Any()).
					Times(0)

				return finish.New(uc)
			},
			in:   &pb.FinishTripRequest{TripId: "invalid"},
			want: nil,
			wantErr: func(t assert.TestingT, err error, msgAndArgs ...any) bool {
				var invalid *trip.ValidationError
				return assert.ErrorAs(t, err, &invalid, msgAndArgs...) &&
					assert.Equal(t, "trip_id", invalid.Field, msgAndArgs...)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			ctx := context.Background()

			handler := tt.setup(ctrl)
			got, err := handler.Handle(ctx, tt.in)

			tt.wantErr(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
