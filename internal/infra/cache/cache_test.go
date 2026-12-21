package cache

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.uber.org/goleak"
	"go.uber.org/mock/gomock"

	"github.com/makkssik/template/internal/config"
	"github.com/makkssik/template/internal/domain/trip"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func newCache(t gomock.TestHelper, repo repository) *Cache {
	t.Helper()
	c, err := New(repo, config.Cache{
		TTL:        time.Minute,
		MaxEntries: 2,
		Shards:     1,
	}, noop.NewMeterProvider().Meter("test"))
	if err != nil {
		t.Fatalf("создание кеша: %v", err)
	}
	return c
}

func TestCache_GetTripByID(t *testing.T) {
	id := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	active := &trip.Trip{TripID: id, Status: trip.StatusActive}

	tests := []struct {
		name    string
		setup   func(ctrl *gomock.Controller) *Cache
		in      uuid.UUID
		want    *trip.Trip
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name: "повторное чтение попадает в кеш",
			setup: func(ctrl *gomock.Controller) *Cache {
				repo := NewMockrepository(ctrl)
				repo.EXPECT().
					GetTripByID(gomock.Any(), id).
					Return(active, nil)

				return newCache(ctrl.T, repo)
			},
			in:      id,
			want:    active,
			wantErr: assert.NoError,
		},
		{
			name: "ошибка репозитория не кешируется",
			setup: func(ctrl *gomock.Controller) *Cache {
				repo := NewMockrepository(ctrl)
				repo.EXPECT().
					GetTripByID(gomock.Any(), id).
					Return(nil, trip.ErrTripNotFound).
					Times(2)

				return newCache(ctrl.T, repo)
			},
			in:   id,
			want: nil,
			wantErr: func(t assert.TestingT, err error, args ...any) bool {
				return assert.ErrorIs(t, err, trip.ErrTripNotFound, args...)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Ошибка мока в горутине загрузки должна прервать ожидание результата.
			ctrl, ctx := gomock.WithContext(t.Context(), t)
			c := tt.setup(ctrl)
			for range 2 {
				got, err := c.GetTripByID(ctx, tt.in)
				tt.wantErr(t, err)
				assert.Equal(t, tt.want, got)
			}
		})
	}
}

func TestCache_Invalidate(t *testing.T) {
	ctrl, ctx := gomock.WithContext(t.Context(), t)
	repo := NewMockrepository(ctrl)
	id := uuid.New()
	at := time.Now()
	active := &trip.Trip{TripID: id, Status: trip.StatusActive, LastPositionAt: &at}
	completed := &trip.Trip{TripID: id, Status: trip.StatusCompleted, FinishedAt: &at}
	gomock.InOrder(
		repo.EXPECT().GetTripByID(gomock.Any(), id).Return(active, nil),
		repo.EXPECT().GetTripByID(gomock.Any(), id).Return(completed, nil),
	)
	c := newCache(t, repo)
	first, err := c.GetTripByID(ctx, id)
	require.NoError(t, err)
	expected := *first.LastPositionAt
	first.LastPositionAt = nil
	cachedCopy, err := c.GetTripByID(ctx, id)
	require.NoError(t, err)
	require.NotNil(t, cachedCopy.LastPositionAt)
	*cachedCopy.LastPositionAt = time.Time{}
	cached, err := c.GetTripByID(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, expected, *cached.LastPositionAt)
	c.Invalidate(id)
	got, err := c.GetTripByID(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, completed, got)
}

func TestCache_TTL(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		repo := NewMockrepository(gomock.NewController(t))
		id := uuid.New()
		repo.EXPECT().GetTripByID(gomock.Any(), id).Return(&trip.Trip{TripID: id}, nil).Times(2)
		c := newCache(t, repo)
		_, err := c.GetTripByID(t.Context(), id)
		require.NoError(t, err)
		<-time.After(c.ttl)
		_, err = c.GetTripByID(t.Context(), id)
		require.NoError(t, err)
		assert.EqualValues(t, 1, c.size())

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan struct{})
		go func() {
			defer close(done)
			c.Run(ctx)
		}()
		synctest.Wait()
		<-time.After(c.ttl)
		synctest.Wait()
		assert.Zero(t, c.size())
		cancel()
		<-done
	})
}

func TestCache_LRU(t *testing.T) {
	ctrl, ctx := gomock.WithContext(t.Context(), t)
	repo := NewMockrepository(ctrl)
	a, b, d := uuid.New(), uuid.New(), uuid.New()
	gomock.InOrder(
		repo.EXPECT().GetTripByID(gomock.Any(), a).Return(&trip.Trip{TripID: a}, nil),
		repo.EXPECT().GetTripByID(gomock.Any(), b).Return(&trip.Trip{TripID: b}, nil),
		repo.EXPECT().GetTripByID(gomock.Any(), d).Return(&trip.Trip{TripID: d}, nil),
		repo.EXPECT().GetTripByID(gomock.Any(), b).Return(&trip.Trip{TripID: b}, nil),
	)
	c := newCache(t, repo)
	// После повторного обращения к A вытесняется B.
	for _, id := range []uuid.UUID{a, b, a, d, a, b} {
		got, err := c.GetTripByID(ctx, id)
		require.NoError(t, err)
		assert.Equal(t, id, got.TripID)
	}
	assert.EqualValues(t, 2, c.size())
}

func TestCache_SingleFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		repo := NewMockrepository(gomock.NewController(t))
		id := uuid.New()
		active := &trip.Trip{TripID: id, Status: trip.StatusActive}
		release := make(chan struct{})
		repo.EXPECT().GetTripByID(gomock.Any(), id).DoAndReturn(func(context.Context, uuid.UUID) (*trip.Trip, error) {
			<-release
			return active, nil
		}).Times(1)
		c := newCache(t, repo)
		for range 100 {
			go func() {
				got, err := c.GetTripByID(t.Context(), id)
				assert.NoError(t, err)
				assert.Equal(t, active, got)
			}()
		}
		synctest.Wait()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go func() {
			_, err := c.GetTripByID(ctx, id)
			assert.ErrorIs(t, err, context.Canceled)
		}()
		synctest.Wait()
		cancel()
		synctest.Wait()
		close(release)
		synctest.Wait()
		assert.EqualValues(t, 1, c.size())
	})
}

func TestCache_InvalidateDuringLoad(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		repo := NewMockrepository(gomock.NewController(t))
		id := uuid.New()
		release := make(chan struct{})
		active := &trip.Trip{TripID: id, Status: trip.StatusActive}
		completed := &trip.Trip{TripID: id, Status: trip.StatusCompleted}
		gomock.InOrder(
			repo.EXPECT().GetTripByID(gomock.Any(), id).DoAndReturn(func(context.Context, uuid.UUID) (*trip.Trip, error) {
				<-release
				return active, nil
			}),
			repo.EXPECT().GetTripByID(gomock.Any(), id).Return(completed, nil),
		)
		c := newCache(t, repo)
		go func() {
			_, err := c.GetTripByID(t.Context(), id)
			assert.NoError(t, err)
		}()
		synctest.Wait()
		c.Invalidate(id)
		got, err := c.GetTripByID(t.Context(), id)
		require.NoError(t, err)
		assert.Equal(t, completed, got)
		close(release)
		synctest.Wait()
		got, err = c.GetTripByID(t.Context(), id)
		require.NoError(t, err)
		assert.Equal(t, completed, got)
	})
}

func TestCache_ShardCapacity(t *testing.T) {
	repo := NewMockrepository(gomock.NewController(t))
	cfg := config.Cache{
		TTL:        time.Minute,
		MaxEntries: 7,
		Shards:     3,
	}
	c, err := New(repo, cfg, noop.NewMeterProvider().Meter("test"))
	require.NoError(t, err)
	require.Len(t, c.shards, 3)
	assert.Equal(t, 3, c.shards[0].capacity)
	assert.Equal(t, 2, c.shards[1].capacity)
	assert.Equal(t, 2, c.shards[2].capacity)
}

func TestCache_FirstCallerCancels(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		repo := NewMockrepository(gomock.NewController(t))
		id := uuid.New()
		active := &trip.Trip{TripID: id, Status: trip.StatusActive}
		release := make(chan struct{})
		repo.EXPECT().GetTripByID(gomock.Any(), id).DoAndReturn(func(ctx context.Context, _ uuid.UUID) (*trip.Trip, error) {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-release:
				return active, nil
			}
		}).Times(1)
		c := newCache(t, repo)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		first := make(chan error, 1)
		go func() {
			_, err := c.GetTripByID(ctx, id)
			first <- err
		}()
		synctest.Wait()

		type result struct {
			value *trip.Trip
			err   error
		}
		results := make(chan result, 99)
		for range 99 {
			go func() {
				got, err := c.GetTripByID(t.Context(), id)
				results <- result{value: got, err: err}
			}()
		}
		synctest.Wait()
		cancel()
		synctest.Wait()
		select {
		case err := <-first:
			assert.ErrorIs(t, err, context.Canceled)
		default:
			t.Error("отменённый клиент продолжает ждать ответ БД")
		}
		close(release)
		for range 99 {
			got := <-results
			require.NoError(t, got.err)
			assert.Equal(t, active, got.value)
		}
		assert.EqualValues(t, 1, c.size())
	})
}

func TestCache_LastCallerCancels(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		repo := NewMockrepository(gomock.NewController(t))
		id := uuid.New()
		stopped := make(chan struct{})
		repo.EXPECT().GetTripByID(gomock.Any(), id).DoAndReturn(func(ctx context.Context, _ uuid.UUID) (*trip.Trip, error) {
			<-ctx.Done()
			close(stopped)
			return nil, ctx.Err()
		})
		c := newCache(t, repo)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go func() {
			_, err := c.GetTripByID(ctx, id)
			assert.ErrorIs(t, err, context.Canceled)
		}()
		synctest.Wait()
		cancel()
		synctest.Wait()
		select {
		case <-stopped:
		default:
			t.Error("запрос к БД остался без клиентов")
		}
		repo.EXPECT().GetTripByID(gomock.Any(), id).Return(&trip.Trip{TripID: id}, nil)
		got, err := c.GetTripByID(t.Context(), id)
		require.NoError(t, err)
		assert.Equal(t, id, got.TripID)
	})
}

func TestCache_ExpiredBeforeLRU(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, ctx := gomock.WithContext(t.Context(), t)
		repo := NewMockrepository(ctrl)
		a, b, c, d := uuid.New(), uuid.New(), uuid.New(), uuid.New()
		for _, id := range []uuid.UUID{a, b, c, d} {
			repo.EXPECT().
				GetTripByID(gomock.Any(), id).
				Return(&trip.Trip{TripID: id}, nil)
		}

		reader := sdkmetric.NewManualReader()
		provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
		defer func() {
			require.NoError(t, provider.Shutdown(ctx))
		}()
		cached, err := New(repo, config.Cache{
			TTL:        10 * time.Second,
			Shards:     1,
			MaxEntries: 2,
		}, provider.Meter("test"))
		require.NoError(t, err)
		read := func(id uuid.UUID) {
			t.Helper()
			got, err := cached.GetTripByID(ctx, id)
			require.NoError(t, err)
			require.Equal(t, id, got.TripID)
		}

		read(a)
		<-time.After(time.Second)
		read(b)
		read(a)
		<-time.After(9 * time.Second)

		// A читали последней, но её TTL уже истёк. B остаётся в кеше.
		read(c)
		read(b)
		// Обе записи свежие, поэтому D вытесняет C по LRU.
		read(d)
		read(b)

		var data metricdata.ResourceMetrics
		require.NoError(t, reader.Collect(ctx, &data))
		require.Len(t, data.ScopeMetrics, 1)
		got := make(map[string]int64)
		for _, m := range data.ScopeMetrics[0].Metrics {
			if m.Name == "tripgo.cache.size" {
				gauge, ok := m.Data.(metricdata.Gauge[int64])
				require.True(t, ok)
				require.Len(t, gauge.DataPoints, 1)
				got[m.Name] = gauge.DataPoints[0].Value
				continue
			}
			sum, ok := m.Data.(metricdata.Sum[int64])
			require.True(t, ok)
			for _, point := range sum.DataPoints {
				got[m.Name+"{"+point.Attributes.Encoded(attribute.DefaultEncoder())+"}"] = point.Value
			}
		}
		assert.Equal(t, map[string]int64{
			"tripgo.cache.size":                   2,
			"tripgo.cache.requests{result=hit}":   3,
			"tripgo.cache.requests{result=miss}":  4,
			"tripgo.cache.evictions{reason=ttl}":  1,
			"tripgo.cache.evictions{reason=size}": 1,
		}, got)
	})
}
