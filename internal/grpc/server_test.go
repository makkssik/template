package grpc

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/makkssik/template/internal/domain/trip"
	pb "github.com/makkssik/template/internal/generated/trip/v1"
)

func TestRPCError(t *testing.T) {
	invalidPrice := &trip.ValidationError{Field: "price", Detail: "required"}

	tests := []struct {
		name    string
		method  string
		in      error
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name:    "успех, ошибка отсутствует",
			method:  pb.TripService_GetTrip_FullMethodName,
			in:      nil,
			wantErr: assert.NoError,
		},
		{
			name:    "ошибка валидации сохраняет имя поля и причину",
			method:  pb.TripService_CreateTrip_FullMethodName,
			in:      fmt.Errorf("create: %w", invalidPrice),
			wantErr: wantStatus(codes.InvalidArgument, "price: required"),
		},
		{
			name:    "поездка не найдена, контекст репозитория скрыт",
			method:  pb.TripService_GetTrip_FullMethodName,
			in:      fmt.Errorf("get: %w", trip.ErrTripNotFound),
			wantErr: wantStatus(codes.NotFound, trip.ErrTripNotFound.Error()),
		},
		{
			name:    "у водителя уже есть активная поездка",
			method:  pb.TripService_CreateTrip_FullMethodName,
			in:      trip.ErrDriverBusy,
			wantErr: wantStatus(codes.AlreadyExists, trip.ErrDriverBusy.Error()),
		},
		{
			name:    "поездка уже завершена",
			method:  pb.TripService_FinishTrip_FullMethodName,
			in:      trip.ErrTripCompleted,
			wantErr: wantStatus(codes.FailedPrecondition, trip.ErrTripCompleted.Error()),
		},
		{
			name:    "клиент отменил запрос",
			method:  pb.TripService_GetTrip_FullMethodName,
			in:      context.Canceled,
			wantErr: wantStatus(codes.Canceled, context.Canceled.Error()),
		},
		{
			name:    "истёк срок выполнения запроса",
			method:  pb.TripService_GetTrip_FullMethodName,
			in:      context.DeadlineExceeded,
			wantErr: wantStatus(codes.DeadlineExceeded, context.DeadlineExceeded.Error()),
		},
		{
			name:    "текст неизвестной ошибки скрыт от клиента",
			method:  pb.TripService_GetTrip_FullMethodName,
			in:      assert.AnError,
			wantErr: wantStatus(codes.Internal, "internal error"),
		},
		{
			name:    "код и сообщение ошибки внешнего сервиса скрыты от клиента",
			method:  pb.TripService_GetTrip_FullMethodName,
			in:      status.Error(codes.Unavailable, "private details"),
			wantErr: wantStatus(codes.Internal, "internal error"),
		},
		{
			name:    "медленный подписчик получает причину закрытия потока",
			method:  pb.TripService_WatchTripPositions_FullMethodName,
			in:      status.Error(codes.ResourceExhausted, "slow subscriber"),
			wantErr: wantStatus(codes.ResourceExhausted, "slow subscriber"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := rpcError(tt.method, tt.in)

			tt.wantErr(t, err)
		})
	}
}

func wantStatus(code codes.Code, message string) assert.ErrorAssertionFunc {
	return func(t assert.TestingT, err error, args ...any) bool {
		return assert.Equal(t, code, status.Code(err), args...) &&
			assert.Equal(t, message, status.Convert(err).Message(), args...)
	}
}
