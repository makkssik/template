package trip

import (
	"context"

	sq "github.com/Masterminds/squirrel"
	"github.com/google/uuid"

	domain "github.com/makkssik/template/internal/domain/trip"
)

func (t *tripsRepository) CreateTripOnce(ctx context.Context, commandID uuid.UUID, trip domain.Trip) (bool, error) {
	const acceptCommand = `WITH accepted AS (
		INSERT INTO processed_commands (command_id, trip_id) VALUES (?, ?)
		ON CONFLICT (command_id) DO NOTHING
		RETURNING trip_id
	)`
	values := tripValues(trip)
	source := sq.Select().Column(sq.Placeholders(len(values)), values...).From("accepted")
	query := tripInsert().Prefix(acceptCommand, commandID, trip.TripID).Select(source)
	return t.execTripInsert(ctx, query)
}
