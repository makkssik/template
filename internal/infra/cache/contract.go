//go:generate go tool mockgen -source contract.go -destination mocks_test.go -package cache
package cache

import (
	"context"

	"github.com/google/uuid"

	"github.com/makkssik/template/internal/domain/trip"
)

type repository interface {
	GetTripByID(context.Context, uuid.UUID) (*trip.Trip, error)
}
