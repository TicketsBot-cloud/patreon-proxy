package patreon

import (
	"context"
	"testing"
	"time"

	"github.com/TicketsBot-cloud/patreon-proxy/internal/models"
)

func TestRateLimiting(t *testing.T) {
	// Create a test client
	tokens := &models.Tokens{
		AccessToken:  "test_token",
		RefreshToken: "test_refresh",
		Expires:      time.Now().Add(time.Hour).Unix(),
	}

	client := NewClient(tokens)

	// Test that client limiter allows 100 requests in 2 seconds
	ctx := context.Background()
	start := time.Now()

	// Try to make 50 requests quickly (should be allowed)
	for i := 0; i < 50; i++ {
		if err := client.clientLimiter.Wait(ctx); err != nil {
			t.Fatalf("Rate limiter failed on request %d: %v", i, err)
		}
	}

	elapsed := time.Since(start)
	// 50 requests at 50/sec rate should take about 1 second
	if elapsed > 2*time.Second {
		t.Errorf("Rate limiting too strict: 50 requests took %v", elapsed)
	}

	t.Logf("50 requests completed in %v", elapsed)
}

func TestErrorTracking(t *testing.T) {
	tokens := &models.Tokens{
		AccessToken:  "test_token",
		RefreshToken: "test_refresh",
		Expires:      time.Now().Add(time.Hour).Unix(),
	}

	client := NewClient(tokens)

	// Simulate 4xx errors
	for i := 0; i < 100; i++ {
		client.trackError(400)
	}

	if client.errorCount != 100 {
		t.Errorf("Expected error count to be 100, got %d", client.errorCount)
	}

	// Simulate reaching edge limit
	for i := 0; i < 1900; i++ {
		client.trackError(401)
	}

	if !client.isBlocked() {
		t.Error("Expected client to be blocked after 2000 4xx errors")
	}

	t.Log("Error tracking and blocking works correctly")
}
