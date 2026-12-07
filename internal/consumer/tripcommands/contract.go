//go:generate go tool mockgen -source contract.go -destination mocks_test.go -package tripcommands
package tripcommands

import (
	"context"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/makkssik/template/internal/usecase/trip/create"
)

type creator interface {
	Apply(context.Context, uuid.UUID, create.Input) (bool, error)
}
type writer interface {
	Write(context.Context, *kgo.Record) error
}
