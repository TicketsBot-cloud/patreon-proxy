package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/TicketsBot-cloud/patreon-proxy/internal/models"
)

func TestIsPremiumResponse(t *testing.T) {
	// Create test patron data
	patronData := &models.PatronData{
		Data: map[string][]models.Entitlement{
			"123456789": {
				{
					Tier:          models.TierWhitelabel,
					Label:         "whitelabel",
					PatreonTierID: 24807722,
					IsLegacy:      false,
					Priority:      1,
					ExpiresAt:     time.Date(2025, 11, 1, 0, 0, 0, 0, time.UTC),
				},
			},
		},
		LastPollTime: time.Now(),
	}

	// Create server
	s := New(":8080", patronData, false, 100)

	// Test premium user
	req := httptest.NewRequest("GET", "/ispremium?id=123456789", nil)
	rec := httptest.NewRecorder()
	s.handleIsPremium(rec, req)

	// Check response
	if rec.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %d", rec.Code)
	}

	// Parse response
	var response map[string]interface{}
	err := json.Unmarshal(rec.Body.Bytes(), &response)
	if err != nil {
		t.Fatalf("Failed to parse response: %v", err)
	}

	// Check that tier is a number (int32)
	tierValue, ok := response["tier"].(float64)
	if !ok {
		t.Errorf("Expected tier to be a number, got %T", response["tier"])
	}

	if tierValue != 1 {
		t.Errorf("Expected tier value to be 1 (Whitelabel), got %v", tierValue)
	}

	// Check premium status
	if response["premium"] != true {
		t.Errorf("Expected premium to be true")
	}

	// Test non-premium user
	req2 := httptest.NewRequest("GET", "/ispremium?id=nonexistent", nil)
	rec2 := httptest.NewRecorder()
	s.handleIsPremium(rec2, req2)

	var response2 map[string]interface{}
	err = json.Unmarshal(rec2.Body.Bytes(), &response2)
	if err != nil {
		t.Fatalf("Failed to parse response: %v", err)
	}

	if response2["premium"] != false {
		t.Errorf("Expected premium to be false for non-existent user")
	}

	// Tier should not be present in non-premium response
	if _, exists := response2["tier"]; exists {
		t.Errorf("Tier should not be present in non-premium response")
	}
}

func TestAllPatronsResponse(t *testing.T) {
	// Create test patron data
	patronData := &models.PatronData{
		Data: map[string][]models.Entitlement{
			"user1": {
				{
					Tier:          models.TierPremium,
					Label:         "premium",
					PatreonTierID: 24807710,
					IsLegacy:      false,
					Priority:      1,
					ExpiresAt:     time.Date(2025, 11, 1, 0, 0, 0, 0, time.UTC),
				},
			},
			"user2": {
				{
					Tier:          models.TierWhitelabel,
					Label:         "whitelabel",
					PatreonTierID: 24807722,
					IsLegacy:      true,
					Priority:      3,
					ExpiresAt:     time.Date(2025, 11, 1, 0, 0, 0, 0, time.UTC),
				},
			},
		},
		LastPollTime: time.Now(),
	}

	// Create server
	s := New(":8080", patronData, false, 100)

	// Test all patrons
	req := httptest.NewRequest("GET", "/all", nil)
	rec := httptest.NewRecorder()
	s.handleAllPatrons(rec, req)

	// Parse response
	var response map[string]interface{}
	err := json.Unmarshal(rec.Body.Bytes(), &response)
	if err != nil {
		t.Fatalf("Failed to parse response: %v", err)
	}

	entitlements, ok := response["entitlements"].(map[string]interface{})
	if !ok {
		t.Fatalf("Expected entitlements to be a map")
	}

	// Check user1's tier
	user1Data, ok := entitlements["user1"].([]interface{})
	if !ok {
		t.Fatalf("Expected user1 data to be an array")
	}

	if len(user1Data) != 1 {
		t.Errorf("Expected 1 entitlement for user1, got %d", len(user1Data))
	}

	user1Ent := user1Data[0].(map[string]interface{})
	if tierValue, ok := user1Ent["tier"].(float64); !ok || tierValue != 0 {
		t.Errorf("Expected user1 tier to be 0 (Premium), got %v", user1Ent["tier"])
	}

	// Test legacy_only filter
	req2 := httptest.NewRequest("GET", "/all?legacy_only=true", nil)
	rec2 := httptest.NewRecorder()
	s.handleAllPatrons(rec2, req2)

	var response2 map[string]interface{}
	err = json.Unmarshal(rec2.Body.Bytes(), &response2)
	if err != nil {
		t.Fatalf("Failed to parse response: %v", err)
	}

	entitlements2 := response2["entitlements"].(map[string]interface{})

	// Should only have user2 (legacy)
	if len(entitlements2) != 1 {
		t.Errorf("Expected 1 legacy user, got %d", len(entitlements2))
	}

	if _, exists := entitlements2["user2"]; !exists {
		t.Errorf("Expected user2 to be in legacy_only results")
	}
}
