package main

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/getsentry/sentry-go"
	_ "github.com/joho/godotenv/autoload"
	"github.com/redis/go-redis/v9"
	"github.com/sirupsen/logrus"

	"github.com/TicketsBot-cloud/patreon-proxy/internal/config"
	"github.com/TicketsBot-cloud/patreon-proxy/internal/database"
	"github.com/TicketsBot-cloud/patreon-proxy/internal/models"
	"github.com/TicketsBot-cloud/patreon-proxy/internal/patreon"
	"github.com/TicketsBot-cloud/patreon-proxy/internal/server"
)

func main() {
	// Load configuration
	cfg, err := config.New()
	if err != nil {
		log.Fatalf("Failed to load config from environment variables: %v", err)
	}

	// Configure observability
	configureObservability(cfg)
	defer sentry.Flush(2 * time.Second)

	logrus.Info("Connecting to database...")
	db, err := database.New(cfg)
	if err != nil {
		logrus.Fatalf("Failed to connect to database: %v", err)
	}
	defer db.Close()

	if err := db.CreateSchema(); err != nil {
		logrus.Fatalf("Failed to create database schema: %v", err)
	}
	logrus.Info("Database connection established")

	// Get initial tokens
	tokens, err := db.GetTokens(cfg.PatreonClientID)
	if err != nil {
		logrus.Fatalf("Failed to get tokens: %v", err)
	}

	// Initialize appropriate Patreon client based on Redis configuration
	var patreonClient *patreon.Client
	var redisClient *redis.Client

	if cfg.UseRedisRateLimit && cfg.RedisURL != "" {
		logrus.Info("Connecting to Redis for distributed rate limiting...")
		opt, err := redis.ParseURL(cfg.RedisURL)
		if err != nil {
			logrus.Errorf("Failed to parse Redis URL, falling back to in-memory rate limiting: %v", err)
			patreonClient = patreon.NewClient(tokens)
		} else {
			redisClient = redis.NewClient(opt)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			if err := redisClient.Ping(ctx).Err(); err != nil {
				logrus.Errorf("Failed to connect to Redis, falling back to in-memory rate limiting: %v", err)
				_ = redisClient.Close()
				redisClient = nil
				patreonClient = patreon.NewClient(tokens)
			} else {
				logrus.Info("Redis connection established - using distributed rate limiting")
				// For now, still use the regular client but with Redis for HTTP rate limiting
				// The Patreon API client rate limiting will be handled separately
				patreonClient = patreon.NewClient(tokens)
				defer func() { _ = redisClient.Close() }()
			}
		}
	} else {
		logrus.Info("Using in-memory rate limiting (not suitable for multiple replicas)")
		patreonClient = patreon.NewClient(tokens)
	}

	// Refresh tokens if needed
	tokens, err = handleRefresh(tokens, cfg, db, patreonClient)
	if err != nil {
		logrus.Fatalf("Failed to refresh tokens: %v", err)
	}
	patreonClient.UpdateTokens(tokens)

	// Initialize patron data store
	patronData := &models.PatronData{
		Data:         make(map[string][]models.Entitlement),
		LastPollTime: time.Unix(0, 0),
	}

	// Start HTTP server with Redis support if available
	httpServer := server.NewWithRedis(cfg.ServerAddr, patronData, cfg.LogRequests, cfg.RateLimitPerMinute, redisClient != nil, redisClient)
	go func() {
		logrus.Info("Starting server...")
		logrus.WithFields(logrus.Fields{
			"address":      cfg.ServerAddr,
			"log_requests": cfg.LogRequests,
			"rate_limit":   cfg.RateLimitPerMinute,
		}).Info("HTTP server configuration")

		if err := httpServer.Start(); err != nil {
			logrus.Fatalf("Server error: %v", err)
		}
	}()

	// Main polling loop
	runPollingLoop(tokens, cfg, db, patreonClient, patronData)
}

func runPollingLoop(tokens *models.Tokens, cfg *config.Config, db *database.DB, patreonClient *patreon.Client, patronData *models.PatronData) {
	consecutiveErrors := 0
	maxConsecutiveErrors := 5

	for {
		logrus.Info("Starting loop")

		// Check if tokens need refreshing (3 days before expiry)
		if time.Now().Unix()+(86400*3) > tokens.Expires {
			logrus.Info("Needs new credentials")
			newTokens, err := handleRefresh(tokens, cfg, db, patreonClient)
			if err != nil {
				logrus.Errorf("Failed to refresh tokens: %v", err)
				consecutiveErrors++
				if consecutiveErrors >= maxConsecutiveErrors {
					logrus.Errorf("Too many consecutive token refresh errors (%d), waiting 5 minutes", consecutiveErrors)
					time.Sleep(5 * time.Minute)
					consecutiveErrors = 0
				}
			} else {
				tokens = newTokens
				patreonClient.UpdateTokens(tokens)
				logrus.Info("Retrieved new credentials")
				consecutiveErrors = 0
			}
		}

		// Poll Patreon with rate limiting
		logrus.Info("Polling Patreon API with rate limiting")
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		patrons, err := patreonClient.PollMembers(ctx, cfg.PatreonCampaignID)
		cancel()

		if err != nil {
			logrus.Errorf("An error occurred whilst polling Patreon: %v", err)

			// Check if it's an authorization error and try to refresh tokens immediately
			if strings.Contains(err.Error(), "unauthorized") || strings.Contains(err.Error(), "401") {
				logrus.Info("Detected unauthorized error, attempting to refresh tokens immediately")
				newTokens, refreshErr := handleRefresh(tokens, cfg, db, patreonClient)
				if refreshErr != nil {
					logrus.Errorf("Failed to refresh tokens after unauthorized error: %v", refreshErr)
					consecutiveErrors++
				} else {
					tokens = newTokens
					patreonClient.UpdateTokens(tokens)
					logrus.Info("Successfully refreshed tokens after unauthorized error")
					consecutiveErrors = 0
					// Skip the wait and try again immediately
					continue
				}
			} else {
				consecutiveErrors++
			}

			// Implement backoff for consecutive errors
			if consecutiveErrors >= maxConsecutiveErrors {
				waitTime := time.Duration(consecutiveErrors) * time.Minute
				if waitTime > 30*time.Minute {
					waitTime = 30 * time.Minute
				}
				logrus.Errorf("Too many consecutive polling errors (%d), waiting %v", consecutiveErrors, waitTime)
				time.Sleep(waitTime)
			}
		} else {
			logrus.Infof("Poll successful, retrieved %d patrons", len(patrons))
			consecutiveErrors = 0

			// Update patron data
			patronData.Lock()
			patronData.Data = patrons
			patronData.LastPollTime = time.Now()
			patronData.Unlock()

			logrus.Debug("Data updated")
		}

		// Wait before next poll
		pollInterval := 30 * time.Second
		if consecutiveErrors > 0 {
			// Add extra delay based on error count
			pollInterval += time.Duration(consecutiveErrors*10) * time.Second
		}
		logrus.Infof("Waiting %v before next poll", pollInterval)
		time.Sleep(pollInterval)
	}
}

func handleRefresh(tokens *models.Tokens, cfg *config.Config, db *database.DB, client *patreon.Client) (*models.Tokens, error) {
	logrus.Info("handle_refresh called")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	newTokens, err := client.RefreshTokens(
		ctx,
		tokens.RefreshToken,
		cfg.PatreonClientID,
		cfg.PatreonClientSecret,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to refresh tokens: %w", err)
	}

	updatedTokens := &models.Tokens{
		AccessToken:  newTokens.AccessToken,
		RefreshToken: newTokens.RefreshToken,
		Expires:      time.Now().Unix() + newTokens.ExpiresIn,
	}

	if err := db.UpdateTokens(cfg.PatreonClientID, updatedTokens); err != nil {
		return nil, fmt.Errorf("failed to update tokens in database: %w", err)
	}

	return updatedTokens, nil
}

func configureObservability(cfg *config.Config) {
	// Initialize Sentry
	err := sentry.Init(sentry.ClientOptions{
		Dsn:         cfg.SentryDSN,
		Debug:       cfg.DebugMode,
		Environment: "production",
	})
	if err != nil {
		logrus.Warnf("Failed to initialize Sentry: %v", err)
	}

	// Configure logging
	if cfg.JSONLog {
		logrus.SetFormatter(&logrus.JSONFormatter{})
	} else {
		logrus.SetFormatter(&logrus.TextFormatter{})
	}

	if cfg.DebugMode {
		logrus.SetLevel(logrus.DebugLevel)
	} else {
		logrus.SetLevel(logrus.InfoLevel)
	}
}
