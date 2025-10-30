package ratelimit

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/sirupsen/logrus"
)

// RateLimiter provides distributed rate limiting using Redis
type RateLimiter struct {
	client *redis.Client
	prefix string
}

// NewRateLimiter creates a new Redis-based rate limiter
func NewRateLimiter(client *redis.Client, prefix string) *RateLimiter {
	return &RateLimiter{
		client: client,
		prefix: prefix,
	}
}

// AllowRequest checks if a request is allowed under the rate limit
// Uses a sliding window counter algorithm
func (rl *RateLimiter) AllowRequest(ctx context.Context, key string, limit int, window time.Duration) (bool, error) {
	now := time.Now()
	windowStart := now.Add(-window).UnixMilli()

	// Create a unique key for this rate limit bucket
	redisKey := fmt.Sprintf("%s:%s", rl.prefix, key)

	// Pipeline for atomic operations
	pipe := rl.client.Pipeline()

	// Remove old entries outside the window
	pipe.ZRemRangeByScore(ctx, redisKey, "0", fmt.Sprintf("%d", windowStart))

	// Count current entries in the window
	countCmd := pipe.ZCard(ctx, redisKey)

	// Execute pipeline
	_, err := pipe.Exec(ctx)
	if err != nil {
		logrus.WithError(err).Error("Failed to clean rate limit window")
		return false, err
	}

	count := countCmd.Val()

	// Check if we're at the limit
	if count >= int64(limit) {
		return false, nil
	}

	// Add current request with timestamp as score
	err = rl.client.ZAdd(ctx, redisKey, redis.Z{
		Score:  float64(now.UnixMilli()),
		Member: fmt.Sprintf("%d-%d", now.UnixNano(), count),
	}).Err()
	if err != nil {
		logrus.WithError(err).Error("Failed to add rate limit entry")
		return false, err
	}

	// Set expiry on the key
	rl.client.Expire(ctx, redisKey, window+time.Minute)

	return true, nil
}

// GetRemainingRequests returns the number of requests remaining in the current window
func (rl *RateLimiter) GetRemainingRequests(ctx context.Context, key string, limit int, window time.Duration) (int, error) {
	now := time.Now()
	windowStart := now.Add(-window).UnixMilli()

	redisKey := fmt.Sprintf("%s:%s", rl.prefix, key)

	// Remove old entries and count current ones
	pipe := rl.client.Pipeline()
	pipe.ZRemRangeByScore(ctx, redisKey, "0", fmt.Sprintf("%d", windowStart))
	countCmd := pipe.ZCard(ctx, redisKey)

	_, err := pipe.Exec(ctx)
	if err != nil {
		return 0, err
	}

	remaining := limit - int(countCmd.Val())
	if remaining < 0 {
		remaining = 0
	}

	return remaining, nil
}

// Reset clears the rate limit for a specific key
func (rl *RateLimiter) Reset(ctx context.Context, key string) error {
	redisKey := fmt.Sprintf("%s:%s", rl.prefix, key)
	return rl.client.Del(ctx, redisKey).Err()
}
