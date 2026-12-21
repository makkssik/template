package addposition_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/makkssik/template/internal/domain/position"
	"github.com/makkssik/template/internal/domain/trip"
	pb "github.com/makkssik/template/internal/generated/trip/v1"
	"github.com/makkssik/template/internal/grpc/trip/addposition"
	usecase "github.com/makkssik/template/internal/usecase/position/create"
)

func TestHandler_Handle(t *testing.T) {
	tripID := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	recordedAt := time.Date(2026, 8, 24, 12, 0, 0, 123, time.UTC)
	request := &pb.AddPositionRequest{
		TripId:      tripID.String(),
		Coordinates: &pb.Coordinates{Latitude: proto.Float64(59), Longitude: proto.Float64(30)},
		RecordedAt:  timestamppb.New(recordedAt),
	}
	input := usecase.Input{
		TripID:      tripID,
		Coordinates: trip.Coordinates{Latitude: 59, Longitude: 30},
		RecordedAt:  recordedAt,
	}
	saved := &position.Position{
		ID:          5,
		TripID:      tripID,
		Coordinates: input.Coordinates,
		RecordedAt:  recordedAt,
	}
	expectedPosition := &pb.Position{
		Id:          5,
		TripId:      tripID.String(),
		Coordinates: request.Coordinates,
		RecordedAt:  timestamppb.New(recordedAt),
	}

	tests := []struct {
		name    string
		setup   func(ctrl *gomock.Controller) *addposition.Handler
		in      *pb.AddPositionRequest
		want    *pb.Position
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name: "успех, сохранённая точка с присвоенным ID",
			setup: func(ctrl *gomock.Controller) *addposition.Handler {
				uc := NewMockpositionUsecase(ctrl)
				uc.EXPECT().
					CreatePosition(gomock.Any(), input).
					Return(saved, nil)

				return addposition.New(uc)
			},
			in:      request,
			want:    expectedPosition,
			wantErr: assert.NoError,
		},
		{
			name: "ошибка, поездка завершена",
			setup: func(ctrl *gomock.Controller) *addposition.Handler {
				uc := NewMockpositionUsecase(ctrl)
				uc.EXPECT().
					CreatePosition(gomock.Any(), input).
					Return(nil, trip.ErrTripCompleted)

				return addposition.New(uc)
			},
			in:   request,
			want: nil,
			wantErr: func(t assert.TestingT, err error, msgAndArgs ...any) bool {
				return assert.ErrorIs(t, err, trip.ErrTripCompleted, msgAndArgs...)
			},
		},
		{
			name: "ошибка, поездка не найдена",
			setup: func(ctrl *gomock.Controller) *addposition.Handler {
				uc := NewMockpositionUsecase(ctrl)
				uc.EXPECT().
					CreatePosition(gomock.Any(), input).
					Return(nil, trip.ErrTripNotFound)

				return addposition.New(uc)
			},
			in:   request,
			want: nil,
			wantErr: func(t assert.TestingT, err error, msgAndArgs ...any) bool {
				return assert.ErrorIs(t, err, trip.ErrTripNotFound, msgAndArgs...)
			},
		},
		{
			name: "ошибка при сохранении координат",
			setup: func(ctrl *gomock.Controller) *addposition.Handler {
				uc := NewMockpositionUsecase(ctrl)
				uc.EXPECT().
					CreatePosition(gomock.Any(), input).
					Return(nil, assert.AnError)

				return addposition.New(uc)
			},
			in:   request,
			want: nil,
			wantErr: func(t assert.TestingT, err error, msgAndArgs ...any) bool {
				return assert.ErrorIs(t, err, assert.AnError, msgAndArgs...)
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

func TestHandler_Handle_InvalidRequest(t *testing.T) {
	const (
		tripID        = "00000000-0000-4000-8000-000000000001"
		positionField = "position"
	)
	point := &pb.Coordinates{Latitude: proto.Float64(59), Longitude: proto.Float64(30)}
	at := timestamppb.New(time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC))

	tests := []struct {
		name    string
		setup   func(ctrl *gomock.Controller) *addposition.Handler
		in      *pb.AddPositionRequest
		want    *pb.Position
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name: "ошибка, некорректный ID поездки",
			setup: func(ctrl *gomock.Controller) *addposition.Handler {
				uc := NewMockpositionUsecase(ctrl)
				uc.EXPECT().
					CreatePosition(gomock.Any(), gomock.Any()).
					Times(0)

				return addposition.New(uc)
			},
			in: &pb.AddPositionRequest{
				TripId:      "invalid",
				Coordinates: point,
				RecordedAt:  at,
			},
			want: nil,
			wantErr: func(t assert.TestingT, err error, msgAndArgs ...any) bool {
				var invalid *trip.ValidationError
				return assert.ErrorAs(t, err, &invalid, msgAndArgs...) &&
					assert.Equal(t, "trip_id", invalid.Field, msgAndArgs...)
			},
		},
		{
			name: "ошибка, координаты пропущены",
			setup: func(ctrl *gomock.Controller) *addposition.Handler {
				uc := NewMockpositionUsecase(ctrl)
				uc.EXPECT().
					CreatePosition(gomock.Any(), gomock.Any()).
					Times(0)

				return addposition.New(uc)
			},
			in: &pb.AddPositionRequest{
				TripId:     tripID,
				RecordedAt: at,
			},
			want: nil,
			wantErr: func(t assert.TestingT, err error, msgAndArgs ...any) bool {
				var invalid *trip.ValidationError
				return assert.ErrorAs(t, err, &invalid, msgAndArgs...) &&
					assert.Equal(t, positionField, invalid.Field, msgAndArgs...)
			},
		},
		{
			name: "ошибка, время пропущено",
			setup: func(ctrl *gomock.Controller) *addposition.Handler {
				uc := NewMockpositionUsecase(ctrl)
				uc.EXPECT().
					CreatePosition(gomock.Any(), gomock.Any()).
					Times(0)

				return addposition.New(uc)
			},
			in: &pb.AddPositionRequest{
				TripId:      tripID,
				Coordinates: point,
			},
			want: nil,
			wantErr: func(t assert.TestingT, err error, msgAndArgs ...any) bool {
				var invalid *trip.ValidationError
				return assert.ErrorAs(t, err, &invalid, msgAndArgs...) &&
					assert.Equal(t, positionField, invalid.Field, msgAndArgs...)
			},
		},
		{
			name: "ошибка, некорректное время",
			setup: func(ctrl *gomock.Controller) *addposition.Handler {
				uc := NewMockpositionUsecase(ctrl)
				uc.EXPECT().
					CreatePosition(gomock.Any(), gomock.Any()).
					Times(0)

				return addposition.New(uc)
			},
			in: &pb.AddPositionRequest{
				TripId:      tripID,
				Coordinates: point,
				RecordedAt:  &timestamppb.Timestamp{Nanos: -1},
			},
			want: nil,
			wantErr: func(t assert.TestingT, err error, msgAndArgs ...any) bool {
				var invalid *trip.ValidationError
				return assert.ErrorAs(t, err, &invalid, msgAndArgs...) &&
					assert.Equal(t, positionField, invalid.Field, msgAndArgs...)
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
