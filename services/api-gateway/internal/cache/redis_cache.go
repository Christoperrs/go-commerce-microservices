package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/portfolio/go-commerce-microservices/services/api-gateway/internal/domain"
)

const orderKeyPrefix = "order:"

// RedisOrderCache implements domain.OrderCache using Redis.
type RedisOrderCache struct {
	client *redis.Client
	ttl    time.Duration
}

// NewRedisOrderCache constructs a Redis cache with the given TTL.
func NewRedisOrderCache(client *redis.Client, ttl time.Duration) *RedisOrderCache {
	if ttl <= 0 {
		ttl = 60 * time.Second
	}
	return &RedisOrderCache{
		client: client,
		ttl:    ttl,
	}
}

// Ping checks Redis connectivity.
func (c *RedisOrderCache) Ping(ctx context.Context) error {
	return c.client.Ping(ctx).Err()
}

// GetOrder fetches a cached order by ID, returning (nil, nil) on cache miss.
func (c *RedisOrderCache) GetOrder(ctx context.Context, id string) (*domain.OrderDTO, error) {
	val, err := c.client.Get(ctx, orderKey(id)).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return nil, nil
		}
		return nil, fmt.Errorf("redis get order %s: %w", id, err)
	}

	var order domain.OrderDTO
	if err := json.Unmarshal([]byte(val), &order); err != nil {
		return nil, fmt.Errorf("unmarshal cached order %s: %w", id, err)
	}
	return &order, nil
}

// SetOrder stores an order JSON payload in Redis with the configured TTL.
func (c *RedisOrderCache) SetOrder(ctx context.Context, order *domain.OrderDTO) error {
	if order == nil {
		return nil
	}
	payload, err := json.Marshal(order)
	if err != nil {
		return fmt.Errorf("marshal order for cache: %w", err)
	}
	if err := c.client.Set(ctx, orderKey(order.ID), payload, c.ttl).Err(); err != nil {
		return fmt.Errorf("redis set order %s: %w", order.ID, err)
	}
	return nil
}

// InvalidateOrder removes an order entry from Redis.
func (c *RedisOrderCache) InvalidateOrder(ctx context.Context, id string) error {
	if err := c.client.Del(ctx, orderKey(id)).Err(); err != nil {
		return fmt.Errorf("redis del order %s: %w", id, err)
	}
	return nil
}

func orderKey(id string) string {
	return orderKeyPrefix + id
}
