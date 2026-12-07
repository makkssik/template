package convert

import (
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/makkssik/template/internal/domain/position"
	domain "github.com/makkssik/template/internal/domain/trip"
	pb "github.com/makkssik/template/internal/generated/trip/v1"
)

func Coordinates(c *pb.Coordinates) domain.Coordinates {
	return domain.Coordinates{Latitude: c.GetLatitude(), Longitude: c.GetLongitude()}
}

func MissingCoordinates(c *pb.Coordinates) bool {
	return c == nil || c.Latitude == nil || c.Longitude == nil
}

func point(c domain.Coordinates) *pb.Coordinates {
	return &pb.Coordinates{Latitude: &c.Latitude, Longitude: &c.Longitude}
}

func TripMessage(t *domain.Trip) *pb.Trip {
	status := pb.TripStatus_TRIP_STATUS_UNSPECIFIED
	switch t.Status {
	case domain.StatusActive:
		status = pb.TripStatus_TRIP_STATUS_ACTIVE
	case domain.StatusCompleted:
		status = pb.TripStatus_TRIP_STATUS_COMPLETED
	}
	return &pb.Trip{
		Id: t.TripID.String(), UserId: t.UserID.String(), DriverId: t.DriverID.String(),
		StartPoint: point(t.StartPoint), EndPoint: point(t.EndPoint),
		Price: t.Price, Status: status,
		StartedAt: timestamp(&t.StartedAt), FinishedAt: timestamp(t.FinishedAt),
		LastPositionAt: timestamp(t.LastPositionAt),
	}
}

func PositionMessage(p position.Position) *pb.Position {
	return &pb.Position{Id: p.ID, TripId: p.TripID.String(), Coordinates: point(p.Coordinates), RecordedAt: timestamp(&p.RecordedAt)}
}

func ID(value, field string) (uuid.UUID, error) {
	id, err := uuid.Parse(value)
	if err != nil || id == uuid.Nil {
		return uuid.Nil, &domain.ValidationError{Field: field, Detail: "must be a non-zero UUID"}
	}
	return id, nil
}

func timestamp(t *time.Time) *timestamppb.Timestamp {
	if t == nil || t.IsZero() {
		return nil
	}
	return timestamppb.New(*t)
}
