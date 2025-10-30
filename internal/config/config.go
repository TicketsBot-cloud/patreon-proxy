package config

import (
	"fmt"
	"os"
	"strconv"
)

// Config holds all application configuration
type Config struct {
	PatreonCampaignID   string
	PatreonClientID     string
	PatreonClientSecret string
	PatreonRedirectURI  string
	ServerAddr          string
	DatabaseURI         string
	SentryDSN           string
	RedisURL            string // Redis connection URL for distributed rate limiting
	DebugMode           bool
	JSONLog             bool
	LogRequests         bool // Enable detailed HTTP request logging
	RateLimitPerMinute  int  // Rate limit per IP per minute
	UseRedisRateLimit   bool // Use Redis for distributed rate limiting
}

// New creates a new Config from environment variables
func New() (*Config, error) {
	config := &Config{
		PatreonCampaignID:   os.Getenv("PATREON_CAMPAIGN_ID"),
		PatreonClientID:     os.Getenv("PATREON_CLIENT_ID"),
		PatreonClientSecret: os.Getenv("PATREON_CLIENT_SECRET"),
		PatreonRedirectURI:  os.Getenv("PATREON_REDIRECT_URI"),
		ServerAddr:          os.Getenv("SERVER_ADDR"),
		DatabaseURI:         os.Getenv("DATABASE_URI"),
		SentryDSN:           os.Getenv("SENTRY_DSN"),
		RedisURL:            os.Getenv("REDIS_URL"),
	}

	// Check required fields
	if config.PatreonCampaignID == "" {
		return nil, fmt.Errorf("PATREON_CAMPAIGN_ID is required")
	}
	if config.PatreonClientID == "" {
		return nil, fmt.Errorf("PATREON_CLIENT_ID is required")
	}
	if config.PatreonClientSecret == "" {
		return nil, fmt.Errorf("PATREON_CLIENT_SECRET is required")
	}
	if config.PatreonRedirectURI == "" {
		return nil, fmt.Errorf("PATREON_REDIRECT_URI is required")
	}
	if config.ServerAddr == "" {
		return nil, fmt.Errorf("SERVER_ADDR is required")
	}
	if config.DatabaseURI == "" {
		return nil, fmt.Errorf("DATABASE_URI is required")
	}

	// Parse boolean values
	debugMode, _ := strconv.ParseBool(os.Getenv("DEBUG_MODE"))
	config.DebugMode = debugMode

	// JSON_LOG defaults to true like in the original version
	jsonLog := os.Getenv("JSON_LOG")
	if jsonLog == "" {
		config.JSONLog = true
	} else {
		config.JSONLog, _ = strconv.ParseBool(jsonLog)
	}

	// LOG_REQUESTS defaults to true for better observability
	logRequests := os.Getenv("LOG_REQUESTS")
	if logRequests == "" {
		config.LogRequests = true
	} else {
		config.LogRequests, _ = strconv.ParseBool(logRequests)
	}

	// RATE_LIMIT_PER_MINUTE defaults to 100
	rateLimitStr := os.Getenv("RATE_LIMIT_PER_MINUTE")
	if rateLimitStr == "" {
		config.RateLimitPerMinute = 100
	} else {
		if limit, err := strconv.Atoi(rateLimitStr); err == nil && limit > 0 {
			config.RateLimitPerMinute = limit
		} else {
			config.RateLimitPerMinute = 100
		}
	}

	// USE_REDIS_RATE_LIMIT defaults to true if REDIS_URL is set
	useRedis := os.Getenv("USE_REDIS_RATE_LIMIT")
	if useRedis == "" {
		config.UseRedisRateLimit = config.RedisURL != ""
	} else {
		config.UseRedisRateLimit, _ = strconv.ParseBool(useRedis)
	}

	// Validate Redis URL if Redis rate limiting is enabled
	if config.UseRedisRateLimit && config.RedisURL == "" {
		return nil, fmt.Errorf("REDIS_URL is required when USE_REDIS_RATE_LIMIT is enabled")
	}

	return config, nil
}
