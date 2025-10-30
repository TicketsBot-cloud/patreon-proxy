package patreon

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/TicketsBot-cloud/patreon-proxy/internal/models"
	"github.com/sirupsen/logrus"
	"golang.org/x/time/rate"
)

// Client is a rate-limited Patreon API client
type Client struct {
	httpClient *http.Client
	tokens     *models.Tokens
	tokensMu   sync.RWMutex

	// Rate limiters based on Patreon's documented limits
	clientLimiter *rate.Limiter // 100 requests per 2 seconds
	tokenLimiter  *rate.Limiter // 100 requests per minute

	// Error tracking for edge rate limiting (2000 4xx errors in 10 minutes)
	errorCount   int
	errorCountMu sync.Mutex
	errorWindow  time.Time
	blockedUntil time.Time

	// Retry configuration
	maxRetries     int
	baseRetryDelay time.Duration
}

// NewClient creates a new rate-limited Patreon client
func NewClient(tokens *models.Tokens) *Client {
	return &Client{
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
		tokens: tokens,
		// 100 requests per 2 seconds = 50 requests per second
		clientLimiter: rate.NewLimiter(rate.Every(20*time.Millisecond), 100),
		// 100 requests per minute
		tokenLimiter:   rate.NewLimiter(rate.Every(600*time.Millisecond), 100),
		errorWindow:    time.Now(),
		maxRetries:     3,
		baseRetryDelay: 1 * time.Second,
	}
}

// UpdateTokens safely updates the tokens
func (c *Client) UpdateTokens(tokens *models.Tokens) {
	c.tokensMu.Lock()
	c.tokens = tokens
	c.tokensMu.Unlock()
}

// getTokens safely gets the current tokens
func (c *Client) getTokens() *models.Tokens {
	c.tokensMu.RLock()
	defer c.tokensMu.RUnlock()
	return c.tokens
}

// trackError tracks 4xx errors for edge rate limiting
func (c *Client) trackError(statusCode int) {
	if statusCode < 400 || statusCode >= 500 {
		return
	}

	c.errorCountMu.Lock()
	defer c.errorCountMu.Unlock()

	now := time.Now()
	// Reset error count if we're in a new 10-minute window
	if now.Sub(c.errorWindow) > 10*time.Minute {
		c.errorCount = 0
		c.errorWindow = now
	}

	c.errorCount++

	// If we hit 2000 errors in 10 minutes, block for 30 minutes
	if c.errorCount >= 2000 {
		c.blockedUntil = now.Add(30 * time.Minute)
		logrus.Warnf("Hit edge rate limit (2000 4xx errors in 10 minutes), blocking until %v", c.blockedUntil)
	}
}

// isBlocked checks if we're currently blocked by edge rate limiting
func (c *Client) isBlocked() bool {
	c.errorCountMu.Lock()
	defer c.errorCountMu.Unlock()

	if time.Now().Before(c.blockedUntil) {
		return true
	}
	return false
}

// doRequest performs an HTTP request with rate limiting and retries
func (c *Client) doRequest(ctx context.Context, req *http.Request) (*http.Response, error) {
	tokens := c.getTokens()
	req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", tokens.AccessToken))
	req.Header.Set("User-Agent", "patreon-proxy/1.0")

	var lastErr error
	for attempt := 0; attempt <= c.maxRetries; attempt++ {
		// Check if we're blocked by edge rate limiting
		if c.isBlocked() {
			waitTime := time.Until(c.blockedUntil)
			logrus.Warnf("Blocked by edge rate limit, waiting %v", waitTime)
			select {
			case <-time.After(waitTime):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}

		// Apply rate limiting
		if err := c.clientLimiter.Wait(ctx); err != nil {
			return nil, fmt.Errorf("client rate limiter error: %w", err)
		}
		if err := c.tokenLimiter.Wait(ctx); err != nil {
			return nil, fmt.Errorf("token rate limiter error: %w", err)
		}

		// Log the outgoing request
		logrus.WithFields(logrus.Fields{
			"method":  req.Method,
			"url":     req.URL.String(),
			"attempt": attempt + 1,
		}).Debug("Making Patreon API request")

		resp, err := c.httpClient.Do(req)
		if err != nil {
			lastErr = err
			if attempt < c.maxRetries {
				delay := c.baseRetryDelay * time.Duration(1<<uint(attempt))
				logrus.WithFields(logrus.Fields{
					"error":   err.Error(),
					"attempt": attempt + 1,
					"max":     c.maxRetries + 1,
					"delay":   delay.String(),
				}).Warn("Patreon API request failed, retrying")
				select {
				case <-time.After(delay):
					continue
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			continue
		}

		// Track 4xx errors for edge rate limiting
		c.trackError(resp.StatusCode)

		// Handle rate limiting response
		if resp.StatusCode == http.StatusTooManyRequests {
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()

			var rateLimitResp struct {
				Errors []struct {
					RetryAfterSeconds int `json:"retry_after_seconds"`
				} `json:"errors"`
			}

			retryAfter := 60 * time.Second // Default retry after 60 seconds
			if err := json.Unmarshal(body, &rateLimitResp); err == nil && len(rateLimitResp.Errors) > 0 {
				if rateLimitResp.Errors[0].RetryAfterSeconds > 0 {
					retryAfter = time.Duration(rateLimitResp.Errors[0].RetryAfterSeconds) * time.Second
				}
			}

			if attempt < c.maxRetries {
				logrus.WithFields(logrus.Fields{
					"status":      429,
					"retry_after": retryAfter.String(),
					"attempt":     attempt + 1,
					"url":         req.URL.String(),
				}).Warn("Patreon API rate limited, waiting before retry")
				select {
				case <-time.After(retryAfter):
					continue
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}

			logrus.WithFields(logrus.Fields{
				"status":   429,
				"attempts": c.maxRetries + 1,
				"url":      req.URL.String(),
			}).Error("Patreon API rate limited, max retries exceeded")
			return nil, fmt.Errorf("rate limited after %d attempts", c.maxRetries+1)
		}

		// Handle other error status codes with exponential backoff
		if resp.StatusCode >= 500 {
			resp.Body.Close()
			if attempt < c.maxRetries {
				delay := c.baseRetryDelay * time.Duration(1<<uint(attempt))
				logrus.Warnf("Server error %d (attempt %d/%d), retrying in %v", resp.StatusCode, attempt+1, c.maxRetries+1, delay)
				select {
				case <-time.After(delay):
					continue
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			return nil, fmt.Errorf("server error %d after %d attempts", resp.StatusCode, c.maxRetries+1)
		}

		// Success or client error that shouldn't be retried
		return resp, nil
	}

	return nil, fmt.Errorf("request failed after %d attempts: %w", c.maxRetries+1, lastErr)
}

// RefreshTokens refreshes OAuth tokens with rate limiting
func (c *Client) RefreshTokens(ctx context.Context, refreshToken, clientID, clientSecret string) (*models.OAuthResponse, error) {
	data := url.Values{}
	data.Set("grant_type", "refresh_token")
	data.Set("refresh_token", refreshToken)
	data.Set("client_id", clientID)
	data.Set("client_secret", clientSecret)

	req, err := http.NewRequestWithContext(ctx, "POST", "https://www.patreon.com/api/oauth2/token", strings.NewReader(data.Encode()))
	if err != nil {
		return nil, fmt.Errorf("failed to create refresh request: %w", err)
	}

	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "patreon-proxy/1.0")

	// Use a simplified version of doRequest for OAuth endpoints
	if err := c.clientLimiter.Wait(ctx); err != nil {
		return nil, fmt.Errorf("rate limiter error: %w", err)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to refresh tokens: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("oauth refresh returned status %d: %s", resp.StatusCode, string(body))
	}

	var oauthResp models.OAuthResponse
	if err := json.NewDecoder(resp.Body).Decode(&oauthResp); err != nil {
		return nil, fmt.Errorf("failed to decode oauth response: %w", err)
	}

	return &oauthResp, nil
}
