//go:generate go tool mockgen -source contract.go -destination mocks_test.go -package listpositions_test
package listpositions

import (
	"context"

	"github.com/google/uuid"

	"github.com/makkssik/template/internal/domain/position"
)

type positionUsecase interface {
	List(context.Context, uuid.UUID) ([]position.Position, error)
}
