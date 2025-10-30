package models

import (
	"encoding/json"
	"testing"
	"time"
)

func TestTierSerialization(t *testing.T) {
	// Test that Tier serializes as an int32
	tier := TierPremium

	data, err := json.Marshal(tier)
	if err != nil {
		t.Fatalf("Failed to marshal tier: %v", err)
	}

	if string(data) != "0" {
		t.Errorf("Expected tier to serialize as '0', got %s", string(data))
	}

	// Test unmarshaling
	var unmarshaled Tier
	err = json.Unmarshal([]byte("1"), &unmarshaled)
	if err != nil {
		t.Fatalf("Failed to unmarshal tier: %v", err)
	}

	if unmarshaled != TierWhitelabel {
		t.Errorf("Expected TierWhitelabel, got %v", unmarshaled)
	}
}

func TestEntitlementSerialization(t *testing.T) {
	// Test that Entitlement serializes with tier as int32
	ent := Entitlement{
		Tier:          TierWhitelabel,
		Label:         "whitelabel",
		PatreonTierID: 24807722,
		IsLegacy:      true,
		Priority:      3,
		ExpiresAt:     time.Date(2025, 11, 1, 0, 0, 0, 0, time.UTC),
	}

	data, err := json.Marshal(ent)
	if err != nil {
		t.Fatalf("Failed to marshal entitlement: %v", err)
	}

	// Parse back to verify structure
	var result map[string]interface{}
	err = json.Unmarshal(data, &result)
	if err != nil {
		t.Fatalf("Failed to unmarshal to map: %v", err)
	}

	// Check that tier is a number
	tierValue, ok := result["tier"].(float64) // JSON numbers unmarshal as float64
	if !ok {
		t.Errorf("Expected tier to be a number, got %T", result["tier"])
	}

	if tierValue != 1 {
		t.Errorf("Expected tier value to be 1, got %v", tierValue)
	}

	// Check other fields
	if result["label"] != "whitelabel" {
		t.Errorf("Expected label to be 'whitelabel', got %v", result["label"])
	}

	if result["is_legacy"] != true {
		t.Errorf("Expected is_legacy to be true, got %v", result["is_legacy"])
	}
}

func TestTierString(t *testing.T) {
	tests := []struct {
		tier     Tier
		expected string
	}{
		{TierPremium, "premium"},
		{TierWhitelabel, "whitelabel"},
		{Tier(999), "unknown"},
	}

	for _, tt := range tests {
		result := tt.tier.String()
		if result != tt.expected {
			t.Errorf("Tier(%d).String() = %s, want %s", tt.tier, result, tt.expected)
		}
	}
}
