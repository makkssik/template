package trip

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	domain "github.com/makkssik/template/internal/domain/trip"
	pb "github.com/makkssik/template/internal/generated/trip/v1"
	"github.com/makkssik/template/internal/usecase/trip/create"
)

func TestService_CreateTrip(t *testing.T) {
	trip := activeTrip()
	in := &pb.CreateTripRequest{
		UserId: trip.UserID.String(), DriverId: trip.DriverID.String(),
		StartPoint: &pb.Coordinates{Latitude: proto.Float64(59), Longitude: proto.Float64(30)},
		EndPoint:   &pb.Coordinates{Latitude: proto.Float64(60), Longitude: proto.Float64(31)},
		Price:      proto.Int64(125),
	}
	input := create.Input{
		UserID: trip.UserID, DriverID: trip.DriverID,
		StartPoint: trip.StartPoint, EndPoint: trip.EndPoint, Price: 125,
	}

	zeroTrip := activeTrip()
	zeroTrip.Price = 0
	zeroTrip.StartPoint = domain.Coordinates{}
	zeroTrip.EndPoint = domain.Coordinates{}
	zero := &pb.Coordinates{Latitude: proto.Float64(0), Longitude: proto.Float64(0)}
	zeroRequest := &pb.CreateTripRequest{
		UserId: zeroTrip.UserID.String(), DriverId: zeroTrip.DriverID.String(),
		StartPoint: zero, EndPoint: zero, Price: proto.Int64(0),
	}
	missingPrice := proto.CloneOf(zeroRequest)
	missingPrice.Price = nil
	missingLongitude := proto.CloneOf(zeroRequest)
	missingLongitude.StartPoint.Longitude = nil

	tests := []struct {
		name    string
		setup   func(ctrl *gomock.Controller) *Service
		in      *pb.CreateTripRequest
		want    *pb.Trip
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name: "поездка создана",
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockcreator(ctrl)
				uc.EXPECT().
					CreateTrip(gomock.Any(), input).
					Return(trip, nil)

				return New(uc, nil, nil, nil, nil, nil, 0)
			},
			in:      in,
			want:    expectedTrip(trip),
			wantErr: assert.NoError,
		},
		{
			name: invalidRequestCase,
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockcreator(ctrl)
				uc.EXPECT().
					CreateTrip(gomock.Any(), input).
					Return(nil, fmt.Errorf("create: %w", invalidRequest()))

				return New(uc, nil, nil, nil, nil, nil, 0)
			},
			in:      in,
			want:    nil,
			wantErr: wantCode(codes.InvalidArgument),
		},
		{
			name: notFoundCase,
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockcreator(ctrl)
				uc.EXPECT().
					CreateTrip(gomock.Any(), input).
					Return(nil, fmt.Errorf("create: %w", domain.ErrTripNotFound))

				return New(uc, nil, nil, nil, nil, nil, 0)
			},
			in:      in,
			want:    nil,
			wantErr: wantCode(codes.NotFound),
		},
		{
			name: driverBusyCase,
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockcreator(ctrl)
				uc.EXPECT().
					CreateTrip(gomock.Any(), input).
					Return(nil, fmt.Errorf("create: %w", domain.ErrDriverBusy))

				return New(uc, nil, nil, nil, nil, nil, 0)
			},
			in:      in,
			want:    nil,
			wantErr: wantCode(codes.AlreadyExists),
		},
		{
			name: completedCase,
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockcreator(ctrl)
				uc.EXPECT().
					CreateTrip(gomock.Any(), input).
					Return(nil, fmt.Errorf("create: %w", domain.ErrTripCompleted))

				return New(uc, nil, nil, nil, nil, nil, 0)
			},
			in:      in,
			want:    nil,
			wantErr: wantCode(codes.FailedPrecondition),
		},
		{
			name: internalErrorCase,
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockcreator(ctrl)
				uc.EXPECT().
					CreateTrip(gomock.Any(), input).
					Return(nil, assert.AnError)

				return New(uc, nil, nil, nil, nil, nil, 0)
			},
			in:      in,
			want:    nil,
			wantErr: wantInternalError,
		},
		{
			name: "нулевые цена и координаты переданы явно",
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockcreator(ctrl)
				uc.EXPECT().
					CreateTrip(gomock.Any(), create.Input{UserID: zeroTrip.UserID, DriverID: zeroTrip.DriverID}).
					Return(zeroTrip, nil)

				return New(uc, nil, nil, nil, nil, nil, 0)
			},
			in: zeroRequest,
			want: &pb.Trip{
				Id: zeroTrip.TripID.String(), UserId: zeroTrip.UserID.String(), DriverId: zeroTrip.DriverID.String(),
				StartPoint: zero, EndPoint: zero, StartedAt: timestamppb.New(zeroTrip.StartedAt),
				Status: pb.TripStatus_TRIP_STATUS_ACTIVE,
			},
			wantErr: assert.NoError,
		},
		{
			name: "цена пропущена",
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockcreator(ctrl)

				return New(uc, nil, nil, nil, nil, nil, 0)
			},
			in:      missingPrice,
			want:    nil,
			wantErr: wantCode(codes.InvalidArgument),
		},
		{
			name: "долгота пропущена",
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockcreator(ctrl)

				return New(uc, nil, nil, nil, nil, nil, 0)
			},
			in:      missingLongitude,
			want:    nil,
			wantErr: wantCode(codes.InvalidArgument),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			ctx := rpcContext(t)

			svc := tt.setup(ctrl)
			client := dial(t, svc)
			got, err := client.CreateTrip(ctx, tt.in)

			tt.wantErr(t, err)
			assert.Truef(t, proto.Equal(tt.want, got), "want %v, got %v", tt.want, got)
		})
	}
}
