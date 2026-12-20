package get_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"

	"github.com/makkssik/template/internal/domain/trip"
	"github.com/makkssik/template/internal/usecase/trip/get"
)

func TestUsecase_GetTrip(t *testing.T) {
	tripID := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	expectedTrip := &trip.Trip{TripID: tripID, Status: trip.StatusActive}

	tests := []struct {
		name    string
		setup   func(ctrl *gomock.Controller) *get.Usecase
		in      uuid.UUID
		want    *trip.Trip
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name: "успех, поездка найдена",
			setup: func(ctrl *gomock.Controller) *get.Usecase {
				repo := NewMocktripRepository(ctrl)
				repo.EXPECT().
					GetTripByID(gomock.Any(), tripID).
					Return(expectedTrip, nil)

				return get.New(repo)
			},
			in:      tripID,
			want:    expectedTrip,
			wantErr: assert.NoError,
		},
		{
			name: "ошибка, поездка не найдена",
			setup: func(ctrl *gomock.Controller) *get.Usecase {
				repo := NewMocktripRepository(ctrl)
				repo.EXPECT().
					GetTripByID(gomock.Any(), tripID).
					Return(nil, trip.ErrTripNotFound)

				return get.New(repo)
			},
			in:   tripID,
			want: nil,
			wantErr: func(t assert.TestingT, err error, msgAndArgs ...any) bool {
				return assert.ErrorIs(t, err, trip.ErrTripNotFound, msgAndArgs...)
			},
		},
		{
			name: "ошибка репозитория",
			setup: func(ctrl *gomock.Controller) *get.Usecase {
				repo := NewMocktripRepository(ctrl)
				repo.EXPECT().
					GetTripByID(gomock.Any(), tripID).
					Return(nil, assert.AnError)

				return get.New(repo)
			},
			in:   tripID,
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

			uc := tt.setup(ctrl)
			got, err := uc.GetTrip(ctx, tt.in)

			tt.wantErr(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
