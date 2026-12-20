package listpositions_test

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
	"github.com/makkssik/template/internal/grpc/trip/listpositions"
)

func TestHandler_Handle(t *testing.T) {
	tripID := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	from := time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)
	to := from.Add(2 * time.Minute)
	start := timestamppb.New(from)
	end := timestamppb.New(to)
	points := []position.Position{
		{ID: 10, TripID: tripID, Coordinates: trip.Coordinates{Latitude: 59, Longitude: 30}, RecordedAt: from.Add(-time.Second)},
		{ID: 20, TripID: tripID, Coordinates: trip.Coordinates{Latitude: 59, Longitude: 30}, RecordedAt: from},
		{ID: 30, TripID: tripID, Coordinates: trip.Coordinates{Latitude: 59, Longitude: 30}, RecordedAt: from.Add(time.Minute)},
		{ID: 40, TripID: tripID, Coordinates: trip.Coordinates{Latitude: 59, Longitude: 30}, RecordedAt: to},
		{ID: 50, TripID: tripID, Coordinates: trip.Coordinates{Latitude: 59, Longitude: 30}, RecordedAt: to.Add(time.Second)},
	}

	point := &pb.Coordinates{Latitude: proto.Float64(59), Longitude: proto.Float64(30)}
	before := &pb.Position{Id: 10, TripId: tripID.String(), Coordinates: point, RecordedAt: timestamppb.New(from.Add(-time.Second))}
	first := &pb.Position{Id: 20, TripId: tripID.String(), Coordinates: point, RecordedAt: timestamppb.New(from)}
	middle := &pb.Position{Id: 30, TripId: tripID.String(), Coordinates: point, RecordedAt: timestamppb.New(from.Add(time.Minute))}
	last := &pb.Position{Id: 40, TripId: tripID.String(), Coordinates: point, RecordedAt: timestamppb.New(to)}
	after := &pb.Position{Id: 50, TripId: tripID.String(), Coordinates: point, RecordedAt: timestamppb.New(to.Add(time.Second))}

	tests := []struct {
		name    string
		setup   func(ctrl *gomock.Controller) *listpositions.Handler
		in      *pb.ListPositionsRequest
		want    *pb.ListPositionsResponse
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name: "успех, пустой маршрут",
			setup: func(ctrl *gomock.Controller) *listpositions.Handler {
				uc := NewMockpositionUsecase(ctrl)
				uc.EXPECT().
					List(gomock.Any(), tripID).
					Return(nil, nil)

				return listpositions.New(uc)
			},
			in:      &pb.ListPositionsRequest{TripId: tripID.String()},
			want:    &pb.ListPositionsResponse{},
			wantErr: assert.NoError,
		},
		{
			name: "успех, весь маршрут без фильтров",
			setup: func(ctrl *gomock.Controller) *listpositions.Handler {
				uc := NewMockpositionUsecase(ctrl)
				uc.EXPECT().
					List(gomock.Any(), tripID).
					Return(points, nil)

				return listpositions.New(uc)
			},
			in:      &pb.ListPositionsRequest{TripId: tripID.String()},
			want:    &pb.ListPositionsResponse{Positions: []*pb.Position{before, first, middle, last, after}},
			wantErr: assert.NoError,
		},
		{
			name: "успех, обе границы входят в диапазон",
			setup: func(ctrl *gomock.Controller) *listpositions.Handler {
				uc := NewMockpositionUsecase(ctrl)
				uc.EXPECT().
					List(gomock.Any(), tripID).
					Return(points, nil)

				return listpositions.New(uc)
			},
			in:      &pb.ListPositionsRequest{TripId: tripID.String(), From: start, To: end},
			want:    &pb.ListPositionsResponse{Positions: []*pb.Position{first, middle, last}},
			wantErr: assert.NoError,
		},
		{
			name: "успех, только нижняя граница",
			setup: func(ctrl *gomock.Controller) *listpositions.Handler {
				uc := NewMockpositionUsecase(ctrl)
				uc.EXPECT().
					List(gomock.Any(), tripID).
					Return(points, nil)

				return listpositions.New(uc)
			},
			in:      &pb.ListPositionsRequest{TripId: tripID.String(), From: start},
			want:    &pb.ListPositionsResponse{Positions: []*pb.Position{first, middle, last, after}},
			wantErr: assert.NoError,
		},
		{
			name: "успех, только верхняя граница",
			setup: func(ctrl *gomock.Controller) *listpositions.Handler {
				uc := NewMockpositionUsecase(ctrl)
				uc.EXPECT().
					List(gomock.Any(), tripID).
					Return(points, nil)

				return listpositions.New(uc)
			},
			in:      &pb.ListPositionsRequest{TripId: tripID.String(), To: end},
			want:    &pb.ListPositionsResponse{Positions: []*pb.Position{before, first, middle, last}},
			wantErr: assert.NoError,
		},
		{
			name: "успех, равные границы",
			setup: func(ctrl *gomock.Controller) *listpositions.Handler {
				uc := NewMockpositionUsecase(ctrl)
				uc.EXPECT().
					List(gomock.Any(), tripID).
					Return(points, nil)

				return listpositions.New(uc)
			},
			in:      &pb.ListPositionsRequest{TripId: tripID.String(), From: start, To: start},
			want:    &pb.ListPositionsResponse{Positions: []*pb.Position{first}},
			wantErr: assert.NoError,
		},
		{
			name: "успех, лимит применяется после фильтрации",
			setup: func(ctrl *gomock.Controller) *listpositions.Handler {
				uc := NewMockpositionUsecase(ctrl)
				uc.EXPECT().
					List(gomock.Any(), tripID).
					Return(points, nil)

				return listpositions.New(uc)
			},
			in:      &pb.ListPositionsRequest{TripId: tripID.String(), From: start, Limit: 2},
			want:    &pb.ListPositionsResponse{Positions: []*pb.Position{first, middle}},
			wantErr: assert.NoError,
		},
		{
			name: "ошибка, поездка не найдена",
			setup: func(ctrl *gomock.Controller) *listpositions.Handler {
				uc := NewMockpositionUsecase(ctrl)
				uc.EXPECT().
					List(gomock.Any(), tripID).
					Return(nil, trip.ErrTripNotFound)

				return listpositions.New(uc)
			},
			in:   &pb.ListPositionsRequest{TripId: tripID.String()},
			want: nil,
			wantErr: func(t assert.TestingT, err error, msgAndArgs ...any) bool {
				return assert.ErrorIs(t, err, trip.ErrTripNotFound, msgAndArgs...)
			},
		},
		{
			name: "ошибка, не удалось получить маршрут",
			setup: func(ctrl *gomock.Controller) *listpositions.Handler {
				uc := NewMockpositionUsecase(ctrl)
				uc.EXPECT().
					List(gomock.Any(), tripID).
					Return(nil, assert.AnError)

				return listpositions.New(uc)
			},
			in:   &pb.ListPositionsRequest{TripId: tripID.String()},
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
	const filterField = "filter"
	tripID := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	from := time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)
	to := from.Add(2 * time.Minute)
	start := timestamppb.New(from)
	end := timestamppb.New(to)
	invalidTime := &timestamppb.Timestamp{Nanos: -1}

	tests := []struct {
		name    string
		setup   func(ctrl *gomock.Controller) *listpositions.Handler
		in      *pb.ListPositionsRequest
		want    *pb.ListPositionsResponse
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name: "ошибка, некорректный ID поездки",
			setup: func(ctrl *gomock.Controller) *listpositions.Handler {
				uc := NewMockpositionUsecase(ctrl)
				uc.EXPECT().
					List(gomock.Any(), gomock.Any()).
					Times(0)

				return listpositions.New(uc)
			},
			in:   &pb.ListPositionsRequest{TripId: "bad"},
			want: nil,
			wantErr: func(t assert.TestingT, err error, msgAndArgs ...any) bool {
				var invalid *trip.ValidationError
				return assert.ErrorAs(t, err, &invalid, msgAndArgs...) &&
					assert.Equal(t, "trip_id", invalid.Field, msgAndArgs...)
			},
		},
		{
			name: "ошибка, начало позже конца",
			setup: func(ctrl *gomock.Controller) *listpositions.Handler {
				uc := NewMockpositionUsecase(ctrl)
				uc.EXPECT().
					List(gomock.Any(), gomock.Any()).
					Times(0)

				return listpositions.New(uc)
			},
			in:   &pb.ListPositionsRequest{TripId: tripID.String(), From: end, To: start},
			want: nil,
			wantErr: func(t assert.TestingT, err error, msgAndArgs ...any) bool {
				var invalid *trip.ValidationError
				return assert.ErrorAs(t, err, &invalid, msgAndArgs...) &&
					assert.Equal(t, filterField, invalid.Field, msgAndArgs...)
			},
		},
		{
			name: "ошибка, некорректная нижняя граница",
			setup: func(ctrl *gomock.Controller) *listpositions.Handler {
				uc := NewMockpositionUsecase(ctrl)
				uc.EXPECT().
					List(gomock.Any(), gomock.Any()).
					Times(0)

				return listpositions.New(uc)
			},
			in:   &pb.ListPositionsRequest{TripId: tripID.String(), From: invalidTime},
			want: nil,
			wantErr: func(t assert.TestingT, err error, msgAndArgs ...any) bool {
				var invalid *trip.ValidationError
				return assert.ErrorAs(t, err, &invalid, msgAndArgs...) &&
					assert.Equal(t, filterField, invalid.Field, msgAndArgs...)
			},
		},
		{
			name: "ошибка, некорректная верхняя граница",
			setup: func(ctrl *gomock.Controller) *listpositions.Handler {
				uc := NewMockpositionUsecase(ctrl)
				uc.EXPECT().
					List(gomock.Any(), gomock.Any()).
					Times(0)

				return listpositions.New(uc)
			},
			in:   &pb.ListPositionsRequest{TripId: tripID.String(), To: invalidTime},
			want: nil,
			wantErr: func(t assert.TestingT, err error, msgAndArgs ...any) bool {
				var invalid *trip.ValidationError
				return assert.ErrorAs(t, err, &invalid, msgAndArgs...) &&
					assert.Equal(t, filterField, invalid.Field, msgAndArgs...)
			},
		},
		{
			name: "ошибка, отрицательный лимит",
			setup: func(ctrl *gomock.Controller) *listpositions.Handler {
				uc := NewMockpositionUsecase(ctrl)
				uc.EXPECT().
					List(gomock.Any(), gomock.Any()).
					Times(0)

				return listpositions.New(uc)
			},
			in:   &pb.ListPositionsRequest{TripId: tripID.String(), Limit: -1},
			want: nil,
			wantErr: func(t assert.TestingT, err error, msgAndArgs ...any) bool {
				var invalid *trip.ValidationError
				return assert.ErrorAs(t, err, &invalid, msgAndArgs...) &&
					assert.Equal(t, filterField, invalid.Field, msgAndArgs...)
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
