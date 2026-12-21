package create_test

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
	"github.com/makkssik/template/internal/grpc/trip/create"
	usecase "github.com/makkssik/template/internal/usecase/trip/create"
)

func TestHandler_Handle(t *testing.T) {
	tripID := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	userID := uuid.MustParse("00000000-0000-4000-8000-000000000002")
	driverID := uuid.MustParse("00000000-0000-4000-8000-000000000003")
	startedAt := time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)

	request := &pb.CreateTripRequest{
		UserId:     userID.String(),
		DriverId:   driverID.String(),
		StartPoint: &pb.Coordinates{Latitude: proto.Float64(59.75), Longitude: proto.Float64(30.25)},
		EndPoint:   &pb.Coordinates{Latitude: proto.Float64(60), Longitude: proto.Float64(31)},
		Price:      proto.Int64(1450),
	}
	input := usecase.Input{
		UserID:     userID,
		DriverID:   driverID,
		StartPoint: trip.Coordinates{Latitude: 59.75, Longitude: 30.25},
		EndPoint:   trip.Coordinates{Latitude: 60, Longitude: 31},
		Price:      1450,
	}
	createdTrip := &trip.Trip{
		TripID:     tripID,
		UserID:     userID,
		DriverID:   driverID,
		StartPoint: input.StartPoint,
		EndPoint:   input.EndPoint,
		Price:      input.Price,
		Status:     trip.StatusActive,
		StartedAt:  startedAt,
	}
	expectedTrip := &pb.Trip{
		Id:         tripID.String(),
		UserId:     userID.String(),
		DriverId:   driverID.String(),
		StartPoint: request.StartPoint,
		EndPoint:   request.EndPoint,
		Price:      1450,
		Status:     pb.TripStatus_TRIP_STATUS_ACTIVE,
		StartedAt:  timestamppb.New(startedAt),
	}

	tests := []struct {
		name    string
		setup   func(ctrl *gomock.Controller) *create.Handler
		in      *pb.CreateTripRequest
		want    *pb.Trip
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name: "успех, поездка создана с указанной ценой и координатами",
			setup: func(ctrl *gomock.Controller) *create.Handler {
				uc := NewMocktripUsecase(ctrl)
				uc.EXPECT().
					CreateTrip(gomock.Any(), input).
					Return(createdTrip, nil)

				return create.New(uc)
			},
			in:      request,
			want:    expectedTrip,
			wantErr: assert.NoError,
		},
		{
			name: "успех, нулевые цена и координаты старта переданы явно",
			setup: func(ctrl *gomock.Controller) *create.Handler {
				uc := NewMocktripUsecase(ctrl)
				uc.EXPECT().
					CreateTrip(gomock.Any(), usecase.Input{
						UserID:     userID,
						DriverID:   driverID,
						StartPoint: trip.Coordinates{},
						EndPoint:   input.EndPoint,
						Price:      0,
					}).
					Return(&trip.Trip{
						TripID:     tripID,
						UserID:     userID,
						DriverID:   driverID,
						StartPoint: trip.Coordinates{},
						EndPoint:   input.EndPoint,
						Price:      0,
						Status:     trip.StatusActive,
						StartedAt:  startedAt,
					}, nil)

				return create.New(uc)
			},
			in: &pb.CreateTripRequest{
				UserId:     userID.String(),
				DriverId:   driverID.String(),
				StartPoint: &pb.Coordinates{Latitude: proto.Float64(0), Longitude: proto.Float64(0)},
				EndPoint:   request.EndPoint,
				Price:      proto.Int64(0),
			},
			want: &pb.Trip{
				Id:         tripID.String(),
				UserId:     userID.String(),
				DriverId:   driverID.String(),
				StartPoint: &pb.Coordinates{Latitude: proto.Float64(0), Longitude: proto.Float64(0)},
				EndPoint:   request.EndPoint,
				Price:      0,
				Status:     pb.TripStatus_TRIP_STATUS_ACTIVE,
				StartedAt:  timestamppb.New(startedAt),
			},
			wantErr: assert.NoError,
		},
		{
			name: "ошибка, у водителя уже есть активная поездка",
			setup: func(ctrl *gomock.Controller) *create.Handler {
				uc := NewMocktripUsecase(ctrl)
				uc.EXPECT().
					CreateTrip(gomock.Any(), input).
					Return(nil, trip.ErrDriverBusy)

				return create.New(uc)
			},
			in:   request,
			want: nil,
			wantErr: func(t assert.TestingT, err error, msgAndArgs ...any) bool {
				return assert.ErrorIs(t, err, trip.ErrDriverBusy, msgAndArgs...)
			},
		},
		{
			name: "ошибка при создании поездки",
			setup: func(ctrl *gomock.Controller) *create.Handler {
				uc := NewMocktripUsecase(ctrl)
				uc.EXPECT().
					CreateTrip(gomock.Any(), input).
					Return(nil, assert.AnError)

				return create.New(uc)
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
		userID           = "00000000-0000-4000-8000-000000000002"
		driverID         = "00000000-0000-4000-8000-000000000003"
		coordinatesField = "coordinates"
	)
	start := &pb.Coordinates{Latitude: proto.Float64(59), Longitude: proto.Float64(30)}
	end := &pb.Coordinates{Latitude: proto.Float64(60), Longitude: proto.Float64(31)}

	tests := []struct {
		name    string
		setup   func(ctrl *gomock.Controller) *create.Handler
		in      *pb.CreateTripRequest
		want    *pb.Trip
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name: "ошибка, некорректный ID пользователя",
			setup: func(ctrl *gomock.Controller) *create.Handler {
				uc := NewMocktripUsecase(ctrl)
				uc.EXPECT().
					CreateTrip(gomock.Any(), gomock.Any()).
					Times(0)

				return create.New(uc)
			},
			in: &pb.CreateTripRequest{
				UserId:     "bad",
				DriverId:   driverID,
				StartPoint: start,
				EndPoint:   end,
				Price:      proto.Int64(1450),
			},
			want: nil,
			wantErr: func(t assert.TestingT, err error, msgAndArgs ...any) bool {
				var invalid *trip.ValidationError
				return assert.ErrorAs(t, err, &invalid, msgAndArgs...) &&
					assert.Equal(t, "user_id", invalid.Field, msgAndArgs...)
			},
		},
		{
			name: "ошибка, нулевой ID водителя",
			setup: func(ctrl *gomock.Controller) *create.Handler {
				uc := NewMocktripUsecase(ctrl)
				uc.EXPECT().
					CreateTrip(gomock.Any(), gomock.Any()).
					Times(0)

				return create.New(uc)
			},
			in: &pb.CreateTripRequest{
				UserId:     userID,
				DriverId:   uuid.Nil.String(),
				StartPoint: start,
				EndPoint:   end,
				Price:      proto.Int64(1450),
			},
			want: nil,
			wantErr: func(t assert.TestingT, err error, msgAndArgs ...any) bool {
				var invalid *trip.ValidationError
				return assert.ErrorAs(t, err, &invalid, msgAndArgs...) &&
					assert.Equal(t, "driver_id", invalid.Field, msgAndArgs...)
			},
		},
		{
			name: "ошибка, отсутствует начальная точка",
			setup: func(ctrl *gomock.Controller) *create.Handler {
				uc := NewMocktripUsecase(ctrl)
				uc.EXPECT().
					CreateTrip(gomock.Any(), gomock.Any()).
					Times(0)

				return create.New(uc)
			},
			in: &pb.CreateTripRequest{
				UserId:     userID,
				DriverId:   driverID,
				StartPoint: nil,
				EndPoint:   end,
				Price:      proto.Int64(1450),
			},
			want: nil,
			wantErr: func(t assert.TestingT, err error, msgAndArgs ...any) bool {
				var invalid *trip.ValidationError
				return assert.ErrorAs(t, err, &invalid, msgAndArgs...) &&
					assert.Equal(t, coordinatesField, invalid.Field, msgAndArgs...)
			},
		},
		{
			name: "ошибка, отсутствует конечная точка",
			setup: func(ctrl *gomock.Controller) *create.Handler {
				uc := NewMocktripUsecase(ctrl)
				uc.EXPECT().
					CreateTrip(gomock.Any(), gomock.Any()).
					Times(0)

				return create.New(uc)
			},
			in: &pb.CreateTripRequest{
				UserId:     userID,
				DriverId:   driverID,
				StartPoint: start,
				EndPoint:   nil,
				Price:      proto.Int64(1450),
			},
			want: nil,
			wantErr: func(t assert.TestingT, err error, msgAndArgs ...any) bool {
				var invalid *trip.ValidationError
				return assert.ErrorAs(t, err, &invalid, msgAndArgs...) &&
					assert.Equal(t, coordinatesField, invalid.Field, msgAndArgs...)
			},
		},
		{
			name: "ошибка, у начальной точки отсутствует широта",
			setup: func(ctrl *gomock.Controller) *create.Handler {
				uc := NewMocktripUsecase(ctrl)
				uc.EXPECT().
					CreateTrip(gomock.Any(), gomock.Any()).
					Times(0)

				return create.New(uc)
			},
			in: &pb.CreateTripRequest{
				UserId:     userID,
				DriverId:   driverID,
				StartPoint: &pb.Coordinates{Longitude: proto.Float64(30)},
				EndPoint:   end,
				Price:      proto.Int64(1450),
			},
			want: nil,
			wantErr: func(t assert.TestingT, err error, msgAndArgs ...any) bool {
				var invalid *trip.ValidationError
				return assert.ErrorAs(t, err, &invalid, msgAndArgs...) &&
					assert.Equal(t, coordinatesField, invalid.Field, msgAndArgs...)
			},
		},
		{
			name: "ошибка, у конечной точки отсутствует долгота",
			setup: func(ctrl *gomock.Controller) *create.Handler {
				uc := NewMocktripUsecase(ctrl)
				uc.EXPECT().
					CreateTrip(gomock.Any(), gomock.Any()).
					Times(0)

				return create.New(uc)
			},
			in: &pb.CreateTripRequest{
				UserId:     userID,
				DriverId:   driverID,
				StartPoint: start,
				EndPoint:   &pb.Coordinates{Latitude: proto.Float64(60)},
				Price:      proto.Int64(1450),
			},
			want: nil,
			wantErr: func(t assert.TestingT, err error, msgAndArgs ...any) bool {
				var invalid *trip.ValidationError
				return assert.ErrorAs(t, err, &invalid, msgAndArgs...) &&
					assert.Equal(t, coordinatesField, invalid.Field, msgAndArgs...)
			},
		},
		{
			name: "ошибка, отсутствует цена",
			setup: func(ctrl *gomock.Controller) *create.Handler {
				uc := NewMocktripUsecase(ctrl)
				uc.EXPECT().
					CreateTrip(gomock.Any(), gomock.Any()).
					Times(0)

				return create.New(uc)
			},
			in: &pb.CreateTripRequest{
				UserId:     userID,
				DriverId:   driverID,
				StartPoint: start,
				EndPoint:   end,
				Price:      nil,
			},
			want: nil,
			wantErr: func(t assert.TestingT, err error, msgAndArgs ...any) bool {
				var invalid *trip.ValidationError
				return assert.ErrorAs(t, err, &invalid, msgAndArgs...) &&
					assert.Equal(t, "price", invalid.Field, msgAndArgs...)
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
