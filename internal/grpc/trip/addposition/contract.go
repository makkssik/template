//go:generate go tool mockgen -source contract.go -destination mocks_test.go -package addposition_test
package addposition

import (
	"context"

	"github.com/makkssik/template/internal/domain/position"
	"github.com/makkssik/template/internal/usecase/position/create"
)

type positionUsecase interface {
	CreatePosition(context.Context, create.Input) (*position.Position, error)
}
