//go:generate go tool mockgen -source contract.go -destination mocks_test.go -package trip
package trip

import (
	"context"

	"github.com/google/uuid"

	"github.com/makkssik/template/internal/domain/position"
	"github.com/makkssik/template/internal/domain/trip"
	pc "github.com/makkssik/template/internal/usecase/position/create"
	tc "github.com/makkssik/template/internal/usecase/trip/create"
)

type creator interface {
	CreateTrip(context.Context, tc.Input) (*trip.Trip, error)
}
type getter interface {
	GetTrip(context.Context, uuid.UUID) (*trip.Trip, error)
}
type finisher interface {
	FinishTrip(context.Context, uuid.UUID) (*trip.Trip, error)
}
type positionCreator interface {
	CreatePosition(context.Context, pc.Input) (*position.Position, error)
}
type positionLister interface {
	List(context.Context, uuid.UUID) ([]position.Position, error)
}
