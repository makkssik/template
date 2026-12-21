package cache

import (
	"container/list"
	"context"
	"errors"
	"hash/maphash"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/makkssik/template/internal/config"
	"github.com/makkssik/template/internal/domain/trip"
)

type Cache struct {
	repo                repository
	ttl                 time.Duration
	seed                maphash.Seed
	shards              []shard
	requests, evictions metric.Int64Counter
}

type shard struct {
	mu       sync.Mutex
	capacity int
	entries  map[uuid.UUID]*list.Element
	lru      list.List
	byExpiry list.List
	loading  map[uuid.UUID]*flight
}

type entry struct {
	id      uuid.UUID
	value   *trip.Trip
	expires time.Time
	expiry  *list.Element
}

type flight struct {
	waiters int
	cancel  context.CancelFunc
	done    chan struct{}
	value   *trip.Trip
	err     error
}

func New(repo repository, cfg config.Cache, meter metric.Meter) (*Cache, error) {
	requests, e1 := meter.Int64Counter("tripgo.cache.requests")
	evictions, e2 := meter.Int64Counter("tripgo.cache.evictions")
	if err := errors.Join(e1, e2); err != nil {
		return nil, err
	}
	c := &Cache{
		repo:      repo,
		seed:      maphash.MakeSeed(),
		ttl:       cfg.TTL,
		shards:    make([]shard, cfg.Shards),
		requests:  requests,
		evictions: evictions,
	}
	for i := range c.shards {
		s := &c.shards[i]
		s.capacity = cfg.MaxEntries / cfg.Shards
		if i < cfg.MaxEntries%cfg.Shards {
			s.capacity++
		}
		s.entries = make(map[uuid.UUID]*list.Element)
		s.loading = make(map[uuid.UUID]*flight)
	}
	_, err := meter.Int64ObservableGauge("tripgo.cache.size", metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
		o.Observe(c.size())
		return nil
	}))
	return c, err
}

func (c *Cache) size() int64 {
	var total int64
	for i := range c.shards {
		s := &c.shards[i]
		s.mu.Lock()
		total += int64(len(s.entries))
		s.mu.Unlock()
	}
	return total
}

func (c *Cache) shard(id uuid.UUID) *shard {
	return &c.shards[maphash.Comparable(c.seed, id)%uint64(len(c.shards))]
}

func (c *Cache) GetTripByID(ctx context.Context, id uuid.UUID) (*trip.Trip, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s := c.shard(id)
	s.mu.Lock()
	if el := s.entries[id]; el != nil {
		item := el.Value.(entry)
		if time.Now().Before(item.expires) {
			s.lru.MoveToFront(el)
			s.mu.Unlock()
			c.requests.Add(ctx, 1, metric.WithAttributes(attribute.String("result", "hit")))
			return clone(item.value), nil
		}
		s.remove(el)
		c.evictions.Add(ctx, 1, metric.WithAttributes(attribute.String("reason", "ttl")))
	}
	c.requests.Add(ctx, 1, metric.WithAttributes(attribute.String("result", "miss")))
	pending := s.loading[id]
	if pending == nil {
		// У каждого клиента свой дедлайн. Общий запрос ограничен таймаутом репозитория.
		loadCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		pending = &flight{done: make(chan struct{}), cancel: cancel}
		s.loading[id] = pending
		go c.load(loadCtx, s, id, pending)
	}
	pending.waiters++
	s.mu.Unlock()

	select {
	case <-ctx.Done():
		s.mu.Lock()
		pending.waiters--
		if pending.waiters == 0 {
			if s.loading[id] == pending {
				delete(s.loading, id)
			}
			pending.cancel()
		}
		s.mu.Unlock()
		return nil, ctx.Err()
	case <-pending.done:
		return clone(pending.value), pending.err
	}
}

func (c *Cache) load(ctx context.Context, s *shard, id uuid.UUID, pending *flight) {
	defer pending.cancel()
	value, err := c.repo.GetTripByID(ctx, id)
	s.mu.Lock()
	defer s.mu.Unlock()
	pending.value, pending.err = value, err
	// Инвалидация во время SELECT отсоединяет старую загрузку от кеша.
	if s.loading[id] == pending {
		delete(s.loading, id)
		if err == nil && value != nil {
			now := time.Now()
			c.removeExpired(ctx, s, now)
			if len(s.entries) == s.capacity {
				s.remove(s.lru.Back())
				c.evictions.Add(ctx, 1, metric.WithAttributes(attribute.String("reason", "size")))
			}
			s.entries[id] = s.lru.PushFront(entry{
				id:      id,
				value:   value,
				expires: now.Add(c.ttl),
				expiry:  s.byExpiry.PushBack(id),
			})
		}
	}
	close(pending.done)
}

func clone(value *trip.Trip) *trip.Trip {
	if value == nil {
		return nil
	}
	result := *value
	if value.FinishedAt != nil {
		at := *value.FinishedAt
		result.FinishedAt = &at
	}
	if value.LastPositionAt != nil {
		at := *value.LastPositionAt
		result.LastPositionAt = &at
	}
	return &result
}

func (s *shard) remove(el *list.Element) {
	item := el.Value.(entry)
	delete(s.entries, item.id)
	s.byExpiry.Remove(item.expiry)
	s.lru.Remove(el)
}

func (c *Cache) Invalidate(id uuid.UUID) {
	s := c.shard(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.loading, id)
	if el := s.entries[id]; el != nil {
		s.remove(el)
	}
}

// TTL одинаков для всех записей. Чтение меняет порядок LRU, но не срок жизни.
// Вызывается под блокировкой шарда.
func (c *Cache) removeExpired(ctx context.Context, s *shard, now time.Time) {
	var expired int64
	for s.byExpiry.Len() > 0 {
		id := s.byExpiry.Front().Value.(uuid.UUID)
		el := s.entries[id]
		if now.Before(el.Value.(entry).expires) {
			break
		}
		s.remove(el)
		expired++
	}
	if expired > 0 {
		c.evictions.Add(ctx, expired, metric.WithAttributes(attribute.String("reason", "ttl")))
	}
}

func (c *Cache) Run(ctx context.Context) {
	ticker := time.NewTicker(c.ttl)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			for i := range c.shards {
				s := &c.shards[i]
				s.mu.Lock()
				c.removeExpired(ctx, s, now)
				s.mu.Unlock()
			}
		}
	}
}
