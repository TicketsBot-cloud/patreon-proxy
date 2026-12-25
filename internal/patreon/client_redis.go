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
	"github.com/TicketsBot-cloud/patreon-proxy/internal/ratelimit"
	"github.com/redis/go-redis/v9"
	"github.com/sirupsen/logrus"
)

// RedisClient is a Redis-backed rate-limited Patreon API client
// This client uses Redis for distributed rate limiting, allowing
// multiple replicas to safely share the same rate limits
type RedisClient struct {
	httpClient     *http.Client
	tokens         *models.Tokens
	tokensMu       sync.RWMutex
	campaignID     string
	rateLimiter    *ratelimit.PatreonRateLimiter
	maxRetries     int
	baseRetryDelay time.Duration
}

// NewRedisClient creates a new Redis-backed rate-limited Patreon client
func NewRedisClient(tokens *models.Tokens, campaignID string, redisClient *redis.Client) *RedisClient {
	baseLimiter := ratelimit.NewRateLimiter(redisClient, "patreon")
	patreonLimiter := ratelimit.NewPatreonRateLimiter(baseLimiter)

	return &RedisClient{
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
		tokens:         tokens,
		campaignID:     campaignID,
		rateLimiter:    patreonLimiter,
		maxRetries:     3,
		baseRetryDelay: 1 * time.Second,
	}
}

// UpdateTokens safely updates the tokens
func (c *RedisClient) UpdateTokens(tokens *models.Tokens) {
	c.tokensMu.Lock()
	c.tokens = tokens
	c.tokensMu.Unlock()
}

// getTokens safely gets the current tokens
func (c *RedisClient) getTokens() *models.Tokens {
	c.tokensMu.RLock()
	defer c.tokensMu.RUnlock()
	return c.tokens
}

// doRequest performs an HTTP request with rate limiting and retries
func (c *RedisClient) doRequest(ctx context.Context, method, endpoint string, body io.Reader) (*http.Response, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("parsing URL: %w", err)
	}

	var lastErr error
	for attempt := 0; attempt <= c.maxRetries; attempt++ {
		if attempt > 0 {
			// Exponential backoff
			delay := c.baseRetryDelay * time.Duration(1<<(attempt-1))
			logrus.WithFields(logrus.Fields{
				"attempt": attempt,
				"delay":   delay,
			}).Debug("Retrying request after delay")

			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(delay):
			}
		}

		// Wait for rate limit availability
		if err := c.rateLimiter.WaitForAvailable(ctx, c.campaignID); err != nil {
			return nil, fmt.Errorf("waiting for rate limit: %w", err)
		}

		req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
		if err != nil {
			return nil, fmt.Errorf("creating request: %w", err)
		}

		tokens := c.getTokens()
		req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", tokens.AccessToken))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

		resp, err := c.httpClient.Do(req)
		if err != nil {
			lastErr = err
			logrus.WithError(err).WithField("attempt", attempt).Warn("Request failed")
			continue
		}

		// Record 4xx errors for rate limiting
		if resp.StatusCode >= 400 && resp.StatusCode < 500 {
			if err := c.rateLimiter.RecordError(ctx, c.campaignID, resp.StatusCode); err != nil {
				logrus.WithError(err).Error("Failed to record error for rate limiting")
			}
		}

		// Handle rate limit responses
		if resp.StatusCode == 429 {
			_ = resp.Body.Close()

			// Check Retry-After header
			if retryAfter := resp.Header.Get("Retry-After"); retryAfter != "" {
				if seconds, parseErr := time.ParseDuration(retryAfter + "s"); parseErr == nil {
					logrus.WithField("retry_after", seconds).Info("Rate limited by Patreon, waiting")
					select {
					case <-ctx.Done():
						return nil, ctx.Err()
					case <-time.After(seconds):
					}
					continue
				}
			}

			// Default wait if no Retry-After header
			wait := time.Duration(attempt+1) * 5 * time.Second
			logrus.WithField("wait", wait).Info("Rate limited, waiting before retry")
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(wait):
			}
			continue
		}

		// Success or non-retryable error
		if resp.StatusCode < 500 {
			return resp, nil
		}

		// Server error, retry
		_ = resp.Body.Close()
		lastErr = fmt.Errorf("server error: %d", resp.StatusCode)
		logrus.WithFields(logrus.Fields{
			"status":  resp.StatusCode,
			"attempt": attempt,
		}).Warn("Server error, retrying")
	}

	if lastErr != nil {
		return nil, fmt.Errorf("all retries exhausted: %w", lastErr)
	}

	return nil, fmt.Errorf("all retries exhausted")
}

// GetCampaignMembers fetches members for the campaign
func (c *RedisClient) GetCampaignMembers(ctx context.Context, campaignID string, cursor string) (*MembersResponse, error) {
	endpoint := fmt.Sprintf("https://www.patreon.com/api/oauth2/v2/campaigns/%s/members", campaignID)

	params := url.Values{}
	params.Set("include", "currently_entitled_tiers,user")
	params.Set("fields[member]", "full_name,is_follower,last_charge_date,last_charge_status,lifetime_support_cents,currently_entitled_amount_cents,patron_status")
	params.Set("fields[user]", "social_connections")
	params.Set("page[count]", "500")

	if cursor != "" {
		params.Set("page[cursor]", cursor)
	}

	fullURL := fmt.Sprintf("%s?%s", endpoint, params.Encode())

	resp, err := c.doRequest(ctx, "GET", fullURL, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("unexpected status %d: %s", resp.StatusCode, body)
	}

	var members MembersResponse
	if err := json.NewDecoder(resp.Body).Decode(&members); err != nil {
		return nil, fmt.Errorf("decoding response: %w", err)
	}

	return &members, nil
}

// ExchangeCode exchanges an authorization code for tokens
func (c *RedisClient) ExchangeCode(ctx context.Context, code, clientID, clientSecret, redirectURI string) (*models.Tokens, error) {
	endpoint := "https://www.patreon.com/api/oauth2/token"

	data := url.Values{}
	data.Set("code", code)
	data.Set("grant_type", "authorization_code")
	data.Set("client_id", clientID)
	data.Set("client_secret", clientSecret)
	data.Set("redirect_uri", redirectURI)

	resp, err := c.doRequest(ctx, "POST", endpoint, strings.NewReader(data.Encode()))
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("unexpected status %d: %s", resp.StatusCode, body)
	}

	var tokens models.Tokens
	if err := json.NewDecoder(resp.Body).Decode(&tokens); err != nil {
		return nil, fmt.Errorf("decoding tokens: %w", err)
	}

	return &tokens, nil
}

// RefreshToken refreshes an access token using a refresh token
func (c *RedisClient) RefreshToken(ctx context.Context, refreshToken, clientID, clientSecret string) (*models.Tokens, error) {
	endpoint := "https://www.patreon.com/api/oauth2/token"

	data := url.Values{}
	data.Set("grant_type", "refresh_token")
	data.Set("refresh_token", refreshToken)
	data.Set("client_id", clientID)
	data.Set("client_secret", clientSecret)

	resp, err := c.doRequest(ctx, "POST", endpoint, strings.NewReader(data.Encode()))
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("unexpected status %d: %s", resp.StatusCode, body)
	}

	var tokens models.Tokens
	if err := json.NewDecoder(resp.Body).Decode(&tokens); err != nil {
		return nil, fmt.Errorf("decoding tokens: %w", err)
	}

	return &tokens, nil
}

// GetRateLimitStatus returns the current rate limit status
func (c *RedisClient) GetRateLimitStatus(ctx context.Context) (map[string]interface{}, error) {
	return c.rateLimiter.GetStatus(ctx, c.campaignID)
}
