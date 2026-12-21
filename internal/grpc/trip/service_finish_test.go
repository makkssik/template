package trip

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	domain "github.com/makkssik/template/internal/domain/trip"
	pb "github.com/makkssik/template/internal/generated/trip/v1"
)

func TestService_FinishTrip(t *testing.T) {
	trip := activeTrip()
	finished := trip.StartedAt.Add(15 * time.Minute)
	trip.Status = domain.StatusCompleted
	trip.FinishedAt = &finished
	in := &pb.FinishTripRequest{TripId: trip.TripID.String()}

	want := expectedTrip(trip)
	want.Status = pb.TripStatus_TRIP_STATUS_COMPLETED
	want.FinishedAt = timestamppb.New(finished)

	tests := []struct {
		name    string
		setup   func(ctrl *gomock.Controller) *Service
		in      *pb.FinishTripRequest
		want    *pb.Trip
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name: "поездка завершена",
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockfinisher(ctrl)
				uc.EXPECT().
					FinishTrip(gomock.Any(), trip.TripID).
					Return(trip, nil)

				return New(nil, nil, uc, nil, nil, nil, 0)
			},
			in:      in,
			want:    want,
			wantErr: assert.NoError,
		},
		{
			name: invalidRequestCase,
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockfinisher(ctrl)
				uc.EXPECT().
					FinishTrip(gomock.Any(), trip.TripID).
					Return(nil, fmt.Errorf("finish: %w", invalidRequest()))

				return New(nil, nil, uc, nil, nil, nil, 0)
			},
			in:      in,
			want:    nil,
			wantErr: wantCode(codes.InvalidArgument),
		},
		{
			name: notFoundCase,
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockfinisher(ctrl)
				uc.EXPECT().
					FinishTrip(gomock.Any(), trip.TripID).
					Return(nil, fmt.Errorf("finish: %w", domain.ErrTripNotFound))

				return New(nil, nil, uc, nil, nil, nil, 0)
			},
			in:      in,
			want:    nil,
			wantErr: wantCode(codes.NotFound),
		},
		{
			name: driverBusyCase,
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockfinisher(ctrl)
				uc.EXPECT().
					FinishTrip(gomock.Any(), trip.TripID).
					Return(nil, fmt.Errorf("finish: %w", domain.ErrDriverBusy))

				return New(nil, nil, uc, nil, nil, nil, 0)
			},
			in:      in,
			want:    nil,
			wantErr: wantCode(codes.AlreadyExists),
		},
		{
			name: completedCase,
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockfinisher(ctrl)
				uc.EXPECT().
					FinishTrip(gomock.Any(), trip.TripID).
					Return(nil, fmt.Errorf("finish: %w", domain.ErrTripCompleted))

				return New(nil, nil, uc, nil, nil, nil, 0)
			},
			in:      in,
			want:    nil,
			wantErr: wantCode(codes.FailedPrecondition),
		},
		{
			name: internalErrorCase,
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockfinisher(ctrl)
				uc.EXPECT().
					FinishTrip(gomock.Any(), trip.TripID).
					Return(nil, assert.AnError)

				return New(nil, nil, uc, nil, nil, nil, 0)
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
			got, err := client.FinishTrip(ctx, tt.in)

			tt.wantErr(t, err)
			assert.Truef(t, proto.Equal(tt.want, got), "want %v, got %v", tt.want, got)
		})
	}
}
