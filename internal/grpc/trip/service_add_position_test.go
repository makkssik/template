package trip

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/makkssik/template/internal/domain/position"
	domain "github.com/makkssik/template/internal/domain/trip"
	pb "github.com/makkssik/template/internal/generated/trip/v1"
	add "github.com/makkssik/template/internal/usecase/position/create"
)

func TestService_AddPosition(t *testing.T) {
	id := uuid.New()
	at := time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)
	in := &pb.AddPositionRequest{
		TripId: id.String(), RecordedAt: timestamppb.New(at),
		Coordinates: &pb.Coordinates{Latitude: proto.Float64(59), Longitude: proto.Float64(30)},
	}
	input := add.Input{TripID: id, Coordinates: domain.Coordinates{Latitude: 59, Longitude: 30}, RecordedAt: at}
	saved := &position.Position{ID: 5, TripID: id, Coordinates: input.Coordinates, RecordedAt: at}

	tests := []struct {
		name    string
		setup   func(ctrl *gomock.Controller) *Service
		in      *pb.AddPositionRequest
		want    *pb.Position
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name: "точка сохранена",
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockpositionCreator(ctrl)
				uc.EXPECT().
					CreatePosition(gomock.Any(), input).
					Return(saved, nil)

				return New(nil, nil, nil, uc, nil, nil, 0)
			},
			in:      in,
			want:    &pb.Position{Id: 5, TripId: id.String(), Coordinates: in.Coordinates, RecordedAt: timestamppb.New(at)},
			wantErr: assert.NoError,
		},
		{
			name: invalidRequestCase,
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockpositionCreator(ctrl)
				uc.EXPECT().
					CreatePosition(gomock.Any(), input).
					Return(nil, fmt.Errorf("add position: %w", invalidRequest()))

				return New(nil, nil, nil, uc, nil, nil, 0)
			},
			in:      in,
			want:    nil,
			wantErr: wantCode(codes.InvalidArgument),
		},
		{
			name: notFoundCase,
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockpositionCreator(ctrl)
				uc.EXPECT().
					CreatePosition(gomock.Any(), input).
					Return(nil, fmt.Errorf("add position: %w", domain.ErrTripNotFound))

				return New(nil, nil, nil, uc, nil, nil, 0)
			},
			in:      in,
			want:    nil,
			wantErr: wantCode(codes.NotFound),
		},
		{
			name: driverBusyCase,
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockpositionCreator(ctrl)
				uc.EXPECT().
					CreatePosition(gomock.Any(), input).
					Return(nil, fmt.Errorf("add position: %w", domain.ErrDriverBusy))

				return New(nil, nil, nil, uc, nil, nil, 0)
			},
			in:      in,
			want:    nil,
			wantErr: wantCode(codes.AlreadyExists),
		},
		{
			name: completedCase,
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockpositionCreator(ctrl)
				uc.EXPECT().
					CreatePosition(gomock.Any(), input).
					Return(nil, fmt.Errorf("add position: %w", domain.ErrTripCompleted))

				return New(nil, nil, nil, uc, nil, nil, 0)
			},
			in:      in,
			want:    nil,
			wantErr: wantCode(codes.FailedPrecondition),
		},
		{
			name: internalErrorCase,
			setup: func(ctrl *gomock.Controller) *Service {
				uc := NewMockpositionCreator(ctrl)
				uc.EXPECT().
					CreatePosition(gomock.Any(), input).
					Return(nil, assert.AnError)

				return New(nil, nil, nil, uc, nil, nil, 0)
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
			got, err := client.AddPosition(ctx, tt.in)

			tt.wantErr(t, err)
			assert.Truef(t, proto.Equal(tt.want, got), "want %v, got %v", tt.want, got)
		})
	}
}
