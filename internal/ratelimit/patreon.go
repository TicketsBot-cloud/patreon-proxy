package ratelimit

import (
	"context"
	"fmt"
	"time"

	"github.com/sirupsen/logrus"
)

// PatreonRateLimiter manages rate limits specifically for Patreon API calls
// Enforces Patreon's rate limits:
// - 100 requests per 2 seconds (burst limit)
// - 100 requests per minute (sustained limit)
// - 2000 4xx errors per 10 minutes (error limit)
type PatreonRateLimiter struct {
	limiter *RateLimiter
}

// NewPatreonRateLimiter creates a new Patreon API rate limiter
func NewPatreonRateLimiter(limiter *RateLimiter) *PatreonRateLimiter {
	return &PatreonRateLimiter{
		limiter: limiter,
	}
}

// AllowAPICall checks if a Patreon API call is allowed
// campaignID is used as the key to ensure rate limits are per campaign
func (p *PatreonRateLimiter) AllowAPICall(ctx context.Context, campaignID string) (bool, error) {
	// Check burst limit (100 requests per 2 seconds)
	burstKey := fmt.Sprintf("patreon:burst:%s", campaignID)
	burstAllowed, err := p.limiter.AllowRequest(ctx, burstKey, 100, 2*time.Second)
	if err != nil {
		return false, fmt.Errorf("checking burst limit: %w", err)
	}
	if !burstAllowed {
		logrus.WithField("campaign_id", campaignID).Warn("Patreon API burst limit reached")
		return false, nil
	}

	// Check sustained limit (100 requests per minute)
	sustainedKey := fmt.Sprintf("patreon:sustained:%s", campaignID)
	sustainedAllowed, err := p.limiter.AllowRequest(ctx, sustainedKey, 100, time.Minute)
	if err != nil {
		return false, fmt.Errorf("checking sustained limit: %w", err)
	}
	if !sustainedAllowed {
		logrus.WithField("campaign_id", campaignID).Warn("Patreon API sustained limit reached")
		return false, nil
	}

	return true, nil
}

// RecordError records a 4xx error for the error limit tracking
func (p *PatreonRateLimiter) RecordError(ctx context.Context, campaignID string, statusCode int) error {
	// Only track 4xx errors
	if statusCode < 400 || statusCode >= 500 {
		return nil
	}

	errorKey := fmt.Sprintf("patreon:errors:%s", campaignID)
	allowed, err := p.limiter.AllowRequest(ctx, errorKey, 2000, 10*time.Minute)
	if err != nil {
		return fmt.Errorf("recording error: %w", err)
	}

	if !allowed {
		logrus.WithFields(logrus.Fields{
			"campaign_id": campaignID,
			"status_code": statusCode,
		}).Error("Patreon API error limit reached - API calls should be paused")
	}

	return nil
}

// GetStatus returns the current rate limit status for a campaign
func (p *PatreonRateLimiter) GetStatus(ctx context.Context, campaignID string) (map[string]interface{}, error) {
	burstKey := fmt.Sprintf("patreon:burst:%s", campaignID)
	sustainedKey := fmt.Sprintf("patreon:sustained:%s", campaignID)
	errorKey := fmt.Sprintf("patreon:errors:%s", campaignID)

	burstRemaining, err := p.limiter.GetRemainingRequests(ctx, burstKey, 100, 2*time.Second)
	if err != nil {
		return nil, fmt.Errorf("getting burst status: %w", err)
	}

	sustainedRemaining, err := p.limiter.GetRemainingRequests(ctx, sustainedKey, 100, time.Minute)
	if err != nil {
		return nil, fmt.Errorf("getting sustained status: %w", err)
	}

	errorsRemaining, err := p.limiter.GetRemainingRequests(ctx, errorKey, 2000, 10*time.Minute)
	if err != nil {
		return nil, fmt.Errorf("getting error status: %w", err)
	}

	return map[string]interface{}{
		"burst": map[string]interface{}{
			"remaining": burstRemaining,
			"limit":     100,
			"window":    "2s",
		},
		"sustained": map[string]interface{}{
			"remaining": sustainedRemaining,
			"limit":     100,
			"window":    "1m",
		},
		"errors": map[string]interface{}{
			"remaining": errorsRemaining,
			"limit":     2000,
			"window":    "10m",
		},
	}, nil
}

// WaitForAvailable blocks until a Patreon API call is allowed
// Returns an error if the context is cancelled
func (p *PatreonRateLimiter) WaitForAvailable(ctx context.Context, campaignID string) error {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			allowed, err := p.AllowAPICall(ctx, campaignID)
			if err != nil {
				return err
			}
			if allowed {
				return nil
			}
		}
	}
}
