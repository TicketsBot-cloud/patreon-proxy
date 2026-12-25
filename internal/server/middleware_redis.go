package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/TicketsBot-cloud/patreon-proxy/internal/ratelimit"
	"github.com/gorilla/mux"
	"github.com/redis/go-redis/v9"
	"github.com/sirupsen/logrus"
)

// RedisRateLimitMiddleware creates a distributed rate limiting middleware using Redis
// This allows multiple replicas to share the same rate limit
func RedisRateLimitMiddleware(redisClient *redis.Client, requestsPerMinute int) mux.MiddlewareFunc {
	limiter := ratelimit.NewRateLimiter(redisClient, "client")

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := r.Context()
			ip := getClientIP(r)

			// Use IP as the rate limit key
			allowed, err := limiter.AllowRequest(ctx, ip, requestsPerMinute, time.Minute)
			if err != nil {
				logrus.WithError(err).Error("Failed to check rate limit")
				// On error, allow the request but log it
				next.ServeHTTP(w, r)
				return
			}

			if !allowed {
				// Get remaining info for the response
				remaining, _ := limiter.GetRemainingRequests(ctx, ip, requestsPerMinute, time.Minute)

				logrus.WithFields(logrus.Fields{
					"ip":        ip,
					"path":      r.URL.Path,
					"limit":     requestsPerMinute,
					"remaining": remaining,
				}).Warn("Rate limit exceeded")

				w.Header().Set("X-RateLimit-Limit", strconv.Itoa(requestsPerMinute))
				w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(remaining))
				w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(time.Minute).Unix(), 10))

				w.WriteHeader(http.StatusTooManyRequests)
				_ = json.NewEncoder(w).Encode(map[string]string{
					"error": "Rate limit exceeded. Please try again later.",
				})
				return
			}

			// Add rate limit headers
			remaining, _ := limiter.GetRemainingRequests(ctx, ip, requestsPerMinute, time.Minute)
			w.Header().Set("X-RateLimit-Limit", strconv.Itoa(requestsPerMinute))
			w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(remaining))

			next.ServeHTTP(w, r)
		})
	}
}

// CreateRateLimitMiddleware creates either Redis or in-memory rate limiting middleware
// based on configuration
func CreateRateLimitMiddleware(useRedis bool, redisClient *redis.Client, requestsPerMinute int) mux.MiddlewareFunc {
	if useRedis && redisClient != nil {
		logrus.Info("Using Redis-based distributed rate limiting")
		return RedisRateLimitMiddleware(redisClient, requestsPerMinute)
	}

	logrus.Info("Using in-memory rate limiting (not suitable for multiple replicas)")
	return rateLimitMiddleware(requestsPerMinute)
}

// RateLimitStatusHandler returns the current rate limit status for an IP
func RateLimitStatusHandler(redisClient *redis.Client, requestsPerMinute int) http.HandlerFunc {
	limiter := ratelimit.NewRateLimiter(redisClient, "client")

	return func(w http.ResponseWriter, r *http.Request) {
		ctx := context.Background()
		ip := getClientIP(r)

		remaining, err := limiter.GetRemainingRequests(ctx, ip, requestsPerMinute, time.Minute)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"error": "Failed to get rate limit status",
			})
			return
		}

		status := map[string]interface{}{
			"ip":        ip,
			"limit":     requestsPerMinute,
			"remaining": remaining,
			"window":    "1m",
			"reset":     time.Now().Add(time.Minute).Unix(),
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(status)
	}
}
