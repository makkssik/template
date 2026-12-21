package trip

import (
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"

	"github.com/makkssik/template/internal/domain/position"
	domain "github.com/makkssik/template/internal/domain/trip"
	pb "github.com/makkssik/template/internal/generated/trip/v1"
)

func TestService_ListPositions(t *testing.T) {
	id := uuid.New()
	in := &pb.ListPositionsRequest{TripId: id.String(), Limit: 1}
	points := []position.Position{{ID: 1, TripID: id}, {ID: 2, TripID: id}}

	tests := []struct {
		name    string
		setup   func(ctrl *gomock.Controller) *Service
		in      *pb.ListPositionsRequest
		want    *pb.ListPositionsResponse
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name: "возвращается первая точка по лимиту",
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockpositionLister(ctrl)
				uc.EXPECT().
					List(gomock.Any(), id).
					Return(points, nil)

				return New(nil, nil, nil, nil, uc, nil, 0)
			},
			in: in,
			want: &pb.ListPositionsResponse{Positions: []*pb.Position{
				{Id: 1, TripId: id.String(), Coordinates: &pb.Coordinates{Latitude: proto.Float64(0), Longitude: proto.Float64(0)}},
			}},
			wantErr: assert.NoError,
		},
		{
			name: invalidRequestCase,
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockpositionLister(ctrl)
				uc.EXPECT().
					List(gomock.Any(), id).
					Return(nil, fmt.Errorf("list positions: %w", invalidRequest()))

				return New(nil, nil, nil, nil, uc, nil, 0)
			},
			in:      in,
			want:    nil,
			wantErr: wantCode(codes.InvalidArgument),
		},
		{
			name: notFoundCase,
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockpositionLister(ctrl)
				uc.EXPECT().
					List(gomock.Any(), id).
					Return(nil, fmt.Errorf("list positions: %w", domain.ErrTripNotFound))

				return New(nil, nil, nil, nil, uc, nil, 0)
			},
			in:      in,
			want:    nil,
			wantErr: wantCode(codes.NotFound),
		},
		{
			name: driverBusyCase,
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockpositionLister(ctrl)
				uc.EXPECT().
					List(gomock.Any(), id).
					Return(nil, fmt.Errorf("list positions: %w", domain.ErrDriverBusy))

				return New(nil, nil, nil, nil, uc, nil, 0)
			},
			in:      in,
			want:    nil,
			wantErr: wantCode(codes.AlreadyExists),
		},
		{
			name: completedCase,
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockpositionLister(ctrl)
				uc.EXPECT().
					List(gomock.Any(), id).
					Return(nil, fmt.Errorf("list positions: %w", domain.ErrTripCompleted))

				return New(nil, nil, nil, nil, uc, nil, 0)
			},
			in:      in,
			want:    nil,
			wantErr: wantCode(codes.FailedPrecondition),
		},
		{
			name: internalErrorCase,
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockpositionLister(ctrl)
				uc.EXPECT().
					List(gomock.Any(), id).
					Return(nil, assert.AnError)

				return New(nil, nil, nil, nil, uc, nil, 0)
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
			got, err := client.ListPositions(ctx, tt.in)

			tt.wantErr(t, err)
			assert.Truef(t, proto.Equal(tt.want, got), "want %v, got %v", tt.want, got)
		})
	}
}
