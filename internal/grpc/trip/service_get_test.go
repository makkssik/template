package trip

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"

	domain "github.com/makkssik/template/internal/domain/trip"
	pb "github.com/makkssik/template/internal/generated/trip/v1"
)

func TestService_GetTrip(t *testing.T) {
	trip := activeTrip()
	in := &pb.GetTripRequest{TripId: trip.TripID.String()}

	tests := []struct {
		name    string
		setup   func(ctrl *gomock.Controller) *Service
		in      *pb.GetTripRequest
		want    *pb.Trip
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name: "поездка найдена",
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockgetter(ctrl)
				uc.EXPECT().
					GetTrip(gomock.Any(), trip.TripID).
					Return(trip, nil)

				return New(nil, uc, nil, nil, nil, nil, 0)
			},
			in:      in,
			want:    expectedTrip(trip),
			wantErr: assert.NoError,
		},
		{
			name: invalidRequestCase,
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockgetter(ctrl)
				uc.EXPECT().
					GetTrip(gomock.Any(), trip.TripID).
					Return(nil, fmt.Errorf("get: %w", invalidRequest()))

				return New(nil, uc, nil, nil, nil, nil, 0)
			},
			in:      in,
			want:    nil,
			wantErr: wantCode(codes.InvalidArgument),
		},
		{
			name: notFoundCase,
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockgetter(ctrl)
				uc.EXPECT().
					GetTrip(gomock.Any(), trip.TripID).
					Return(nil, fmt.Errorf("get: %w", domain.ErrTripNotFound))

				return New(nil, uc, nil, nil, nil, nil, 0)
			},
			in:      in,
			want:    nil,
			wantErr: wantCode(codes.NotFound),
		},
		{
			name: driverBusyCase,
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockgetter(ctrl)
				uc.EXPECT().
					GetTrip(gomock.Any(), trip.TripID).
					Return(nil, fmt.Errorf("get: %w", domain.ErrDriverBusy))

				return New(nil, uc, nil, nil, nil, nil, 0)
			},
			in:      in,
			want:    nil,
			wantErr: wantCode(codes.AlreadyExists),
		},
		{
			name: completedCase,
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockgetter(ctrl)
				uc.EXPECT().
					GetTrip(gomock.Any(), trip.TripID).
					Return(nil, fmt.Errorf("get: %w", domain.ErrTripCompleted))

				return New(nil, uc, nil, nil, nil, nil, 0)
			},
			in:      in,
			want:    nil,
			wantErr: wantCode(codes.FailedPrecondition),
		},
		{
			name: internalErrorCase,
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockgetter(ctrl)
				uc.EXPECT().
					GetTrip(gomock.Any(), trip.TripID).
					Return(nil, assert.AnError)

				return New(nil, uc, nil, nil, nil, nil, 0)
			},
			in:      in,
			want:    nil,
			wantErr: wantInternalError,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			ctx := rpcContext(t)

			svc := tt.setup(ctrl)
			client := dial(t, svc)
			got, err := client.GetTrip(ctx, tt.in)

			tt.wantErr(t, err)
			assert.Truef(t, proto.Equal(tt.want, got), "want %v, got %v", tt.want, got)
		})
	}
}
