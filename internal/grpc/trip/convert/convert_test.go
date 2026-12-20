package convert_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/makkssik/template/internal/domain/position"
	"github.com/makkssik/template/internal/domain/trip"
	pb "github.com/makkssik/template/internal/generated/trip/v1"
	"github.com/makkssik/template/internal/grpc/trip/convert"
)

func TestTripMessage(t *testing.T) {
	start := time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)
	last := start.Add(time.Minute)
	finish := start.Add(2 * time.Minute)
	zero := time.Time{}

	tests := []struct {
		name       string
		in         trip.Trip
		wantStatus pb.TripStatus
		wantStart  *timestamppb.Timestamp
		wantLast   *timestamppb.Timestamp
		wantFinish *timestamppb.Timestamp
	}{
		{
			name: "активная поездка без координат и времени завершения",
			in: trip.Trip{
				Status:    trip.StatusActive,
				StartedAt: start,
			},
			wantStatus: pb.TripStatus_TRIP_STATUS_ACTIVE,
			wantStart:  timestamppb.New(start),
		},
		{
			name: "нулевые временные метки отсутствуют в ответе",
			in: trip.Trip{
				FinishedAt:     &zero,
				LastPositionAt: &zero,
			},
			wantStatus: pb.TripStatus_TRIP_STATUS_UNSPECIFIED,
		},
		{
			name: "у завершённой поездки сохранены все временные метки",
			in: trip.Trip{
				Status:         trip.StatusCompleted,
				StartedAt:      start,
				LastPositionAt: &last,
				FinishedAt:     &finish,
			},
			wantStatus: pb.TripStatus_TRIP_STATUS_COMPLETED,
			wantStart:  timestamppb.New(start),
			wantLast:   timestamppb.New(last),
			wantFinish: timestamppb.New(finish),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := convert.TripMessage(&tt.in)

			assert.Equal(t, tt.wantStatus, got.Status)
			assert.Equal(t, tt.wantStart, got.StartedAt)
			assert.Equal(t, tt.wantLast, got.LastPositionAt)
			assert.Equal(t, tt.wantFinish, got.FinishedAt)
		})
	}
}

func TestPositionMessage(t *testing.T) {
	id := uuid.New()
	at := time.Unix(1, 123).UTC()
	in := position.Position{
		ID:          5,
		TripID:      id,
		Coordinates: trip.Coordinates{Latitude: 0, Longitude: -8},
		RecordedAt:  at,
	}
	want := &pb.Position{
		Id:          5,
		TripId:      id.String(),
		Coordinates: &pb.Coordinates{Latitude: proto.Float64(0), Longitude: proto.Float64(-8)},
		RecordedAt:  timestamppb.New(at),
	}

	got := convert.PositionMessage(in)

	assert.Truef(t, proto.Equal(want, got), "want %v, got %v", want, got)
}

func TestCoordinates(t *testing.T) {
	in := &pb.Coordinates{Latitude: proto.Float64(-15.5), Longitude: proto.Float64(0)}
	want := trip.Coordinates{Latitude: -15.5, Longitude: 0}

	got := convert.Coordinates(in)

	assert.Equal(t, want, got)
}

func TestMissingCoordinates(t *testing.T) {
	tests := []struct {
		name string
		in   *pb.Coordinates
		want bool
	}{
		{
			name: "точка отсутствует",
			in:   nil,
			want: true,
		},
		{
			name: "пропущена широта",
			in:   &pb.Coordinates{Longitude: proto.Float64(0)},
			want: true,
		},
		{
			name: "пропущена долгота",
			in:   &pb.Coordinates{Latitude: proto.Float64(0)},
			want: true,
		},
		{
			name: "обе координаты явно равны нулю",
			in:   &pb.Coordinates{Latitude: proto.Float64(0), Longitude: proto.Float64(0)},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := convert.MissingCoordinates(tt.in)

			assert.Equal(t, tt.want, got)
		})
	}
}

func TestID(t *testing.T) {
	id := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	wantInvalidID := func(t assert.TestingT, err error, args ...any) bool {
		var invalid *trip.ValidationError
		return assert.ErrorAs(t, err, &invalid, args...) && assert.Equal(t, "driver_id", invalid.Field)
	}

	tests := []struct {
		name    string
		in      string
		want    uuid.UUID
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name:    "корректный UUID",
			in:      id.String(),
			want:    id,
			wantErr: assert.NoError,
		},
		{
			name:    "некорректный формат UUID",
			in:      "bad",
			want:    uuid.Nil,
			wantErr: wantInvalidID,
		},
		{
			name:    "нулевой UUID",
			in:      uuid.Nil.String(),
			want:    uuid.Nil,
			wantErr: wantInvalidID,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := convert.ID(tt.in, "driver_id")

			tt.wantErr(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
