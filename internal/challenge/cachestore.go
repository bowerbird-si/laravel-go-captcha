package challenge

import (
	"context"
	"encoding/json"
	"time"

	"go.laravel.com/cache"
)

// CacheStore adapts a Laravel cache to [Store]. Values pass through as raw
// JSON, so the bytes a check compares are the bytes the store holds.
type CacheStore struct {
	Cache *cache.Cache
}

// Get returns the raw value under key, or nil when it is missing or expired.
func (s CacheStore) Get(ctx context.Context, key string) ([]byte, error) {
	raw, ok, err := s.Cache.Get[json.RawMessage](ctx, key)
	if err != nil || !ok {
		return nil, err
	}

	return raw, nil
}

// Add stores value under key only if key is absent.
func (s CacheStore) Add(ctx context.Context, key string, value []byte, ttl time.Duration) (bool, error) {
	return s.Cache.Add(ctx, key, json.RawMessage(value), ttl)
}

// Put stores value under key, replacing any value.
func (s CacheStore) Put(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	return s.Cache.Put(ctx, key, json.RawMessage(value), ttl)
}

// CompareAndSwap replaces old with value under key, atomically.
func (s CacheStore) CompareAndSwap(ctx context.Context, key string, old, value []byte, ttl time.Duration) (bool, error) {
	return s.Cache.CompareAndSwap(ctx, key, json.RawMessage(old), json.RawMessage(value), ttl)
}
