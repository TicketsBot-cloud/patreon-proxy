package models

import (
	"sync"
	"time"
)

// PatronData holds the current patron data with thread-safe access
type PatronData struct {
	sync.RWMutex
	Data         map[string][]Entitlement `json:"data"`
	LastPollTime time.Time                `json:"last_poll_time"`
}

// Tokens represents OAuth tokens for Patreon API
type Tokens struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	Expires      int64  `json:"expires"`
}

// Tier represents a subscription tier as an int32
type Tier int32

// Tier constants
const (
	TierPremium    Tier = 0
	TierWhitelabel Tier = 1
)

// String returns the label for a tier
func (t Tier) String() string {
	switch t {
	case TierPremium:
		return "premium"
	case TierWhitelabel:
		return "whitelabel"
	default:
		return "unknown"
	}
}

// Entitlement represents a user's entitlement
type Entitlement struct {
	Tier          Tier      `json:"tier"`
	Label         string    `json:"label"`
	PatreonTierID int       `json:"patreon_tier_id"`
	IsLegacy      bool      `json:"is_legacy"`
	Priority      int       `json:"priority"`
	ExpiresAt     time.Time `json:"expires_at"`
}

// OAuthResponse represents the response from Patreon OAuth endpoint
type OAuthResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
	Scope        string `json:"scope"`
	TokenType    string `json:"token_type"`
}
