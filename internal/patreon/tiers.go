package patreon

import (
	"github.com/TicketsBot-cloud/patreon-proxy/internal/models"
	"github.com/sirupsen/logrus"
)

var (
	// Tier ID mappings
	TiersPremiumLegacy    = []int{}
	TiersWhitelabelLegacy = []int{24807722}
	TiersPremium          = []int{24807710, 24860764}
	TiersWhitelabel       = []int{}

	// Priority mappings
	TierPriority = map[int]int{
		24807722: 3,
		24860764: 2,
		24807710: 1,
		24807661: 0,
	}
)

// GetTierPriority returns the priority for a Patreon tier ID
func GetTierPriority(tier models.Tier, patreonID int) int {
	if priority, exists := TierPriority[patreonID]; exists {
		return priority
	}
	logrus.Warnf("Tier %d not found in TIER_PRIORITY", patreonID)
	return 4 // Default highest priority
}

// GetTierByPatreonID returns a tier based on the Patreon tier ID
func GetTierByPatreonID(patreonID int) *models.Tier {
	if contains(TiersWhitelabelLegacy, patreonID) || contains(TiersWhitelabel, patreonID) {
		tier := models.TierWhitelabel
		return &tier
	}
	if contains(TiersPremiumLegacy, patreonID) || contains(TiersPremium, patreonID) {
		tier := models.TierPremium
		return &tier
	}
	return nil
}

// GetInheritedTiers returns the tiers that are inherited by a given tier
func GetInheritedTiers(tier models.Tier) []models.Tier {
	switch tier {
	case models.TierWhitelabel:
		return []models.Tier{models.TierPremium}
	default:
		return []models.Tier{}
	}
}

// contains checks if a slice contains an item
func contains(slice []int, item int) bool {
	for _, v := range slice {
		if v == item {
			return true
		}
	}
	return false
}
