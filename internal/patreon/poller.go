package patreon

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/TicketsBot-cloud/patreon-proxy/internal/models"
	"github.com/sirupsen/logrus"
)

// PollMembers polls the Patreon API for campaign members with rate limiting
func (c *Client) PollMembers(ctx context.Context, campaignID string) (map[string][]models.Entitlement, error) {
	patrons := make(map[string][]models.Entitlement)

	firstURL := fmt.Sprintf(
		"https://www.patreon.com/api/oauth2/v2/campaigns/%s/members?include=currently_entitled_tiers,user&page[count]=1000&fields%%5Bmember%%5D=last_charge_date,last_charge_status,patron_status,pledge_cadence,next_charge_date&fields%%5Buser%%5D=social_connections",
		campaignID,
	)

	pageCount := 0
	nextURL := firstURL

	for nextURL != "" {
		pageCount++
		logrus.Debugf("Fetching page %d of members", pageCount)

		req, err := http.NewRequestWithContext(ctx, "GET", nextURL, nil)
		if err != nil {
			return nil, fmt.Errorf("failed to create request: %w", err)
		}

		resp, err := c.doRequest(ctx, req)
		if err != nil {
			return nil, fmt.Errorf("failed to fetch page %d: %w", pageCount, err)
		}

		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("failed to read response body: %w", err)
		}

		if resp.StatusCode == http.StatusUnauthorized {
			// Return a specific error for unauthorized so the main loop can handle token refresh
			return nil, fmt.Errorf("unauthorized: token may be expired (status %d): %s", resp.StatusCode, string(body))
		}

		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("patreon API returned status %d: %s", resp.StatusCode, string(body))
		}

		var pledgeResponse PledgeResponse
		if err := json.Unmarshal(body, &pledgeResponse); err != nil {
			return nil, fmt.Errorf("failed to decode response: %w", err)
		}

		// Convert the response data
		converted := c.convertResponse(&pledgeResponse)
		for k, v := range converted {
			patrons[k] = v
		}

		logrus.Infof("Processed page %d, got %d patrons (total so far: %d)", pageCount, len(converted), len(patrons))

		// Check for next page
		if pledgeResponse.Links != nil && pledgeResponse.Links.Next != nil {
			nextURL = *pledgeResponse.Links.Next
		} else {
			nextURL = ""
		}
	}

	logrus.Infof("Completed polling, retrieved %d total patrons across %d pages", len(patrons), pageCount)
	return patrons, nil
}

// convertResponse converts the Patreon API response to our internal format
func (c *Client) convertResponse(res *PledgeResponse) map[string][]models.Entitlement {
	result := make(map[string][]models.Entitlement)

	for _, member := range res.Data {
		// Check if member is active patron
		if member.Attributes.PatronStatus == nil || *member.Attributes.PatronStatus != "active_patron" {
			continue
		}

		// Check charge status
		if member.Attributes.LastChargeStatus != nil {
			status := *member.Attributes.LastChargeStatus
			if status != "Paid" && status != "Pending" && status != "Free Trial" && status != "None" {
				continue
			}
		}

		// Check if user has entitled tiers
		if len(member.Relationships.CurrentlyEntitledTiers.Data) == 0 {
			continue
		}

		// Find user metadata
		userID := member.Relationships.User.Data.ID
		meta := c.getMetaByID(res, userID)
		if meta == nil {
			continue
		}

		// Get Discord ID
		var discordID string
		if meta.Attributes.SocialConnections != nil &&
			meta.Attributes.SocialConnections.Discord != nil &&
			meta.Attributes.SocialConnections.Discord.UserID != nil {
			discordID = *meta.Attributes.SocialConnections.Discord.UserID
		}

		if discordID == "" {
			continue
		}

		// Get entitlements for each tier
		var entitlements []models.Entitlement
		for _, tier := range member.Relationships.CurrentlyEntitledTiers.Data {
			tierID, err := strconv.Atoi(tier.ID)
			if err != nil {
				logrus.Warnf("Failed to parse tier ID: %v", err)
				continue
			}

			tierEntitlements := getEntitledSkus(tierID, &member.Attributes)
			entitlements = append(entitlements, tierEntitlements...)
		}

		if len(entitlements) > 0 {
			result[discordID] = entitlements
		}
	}

	return result
}

// getMetaByID finds patron metadata by ID
func (c *Client) getMetaByID(res *PledgeResponse, id string) *PatronMetadata {
	for _, meta := range res.Included {
		if meta.ID == id {
			return &meta
		}
	}
	return nil
}

// getEntitledSkus returns the SKUs a patron is entitled to based on their tier
func getEntitledSkus(patreonID int, attributes *MemberAttributes) []models.Entitlement {
	var entitlements []models.Entitlement

	tier := GetTierByPatreonID(patreonID)
	if tier == nil {
		return entitlements
	}

	isLegacy := false
	if *tier == models.TierPremium {
		isLegacy = contains(TiersPremiumLegacy, patreonID)
	} else if *tier == models.TierWhitelabel {
		isLegacy = contains(TiersWhitelabelLegacy, patreonID)
	}

	priority := GetTierPriority(*tier, patreonID)
	expiresAt := calculateExpiry(attributes)

	// Add inherited tiers
	for _, inherited := range GetInheritedTiers(*tier) {
		entitlements = append(entitlements, models.Entitlement{
			Tier:          inherited,
			Label:         inherited.String(),
			PatreonTierID: patreonID,
			IsLegacy:      isLegacy,
			Priority:      priority,
			ExpiresAt:     expiresAt,
		})
	}

	// Add main tier
	entitlements = append(entitlements, models.Entitlement{
		Tier:          *tier,
		Label:         (*tier).String(),
		PatreonTierID: patreonID,
		IsLegacy:      isLegacy,
		Priority:      priority,
		ExpiresAt:     expiresAt,
	})

	return entitlements
}

// calculateExpiry calculates when a patron's membership expires
func calculateExpiry(attributes *MemberAttributes) time.Time {
	if attributes.NextChargeDate != nil {
		return *attributes.NextChargeDate
	}

	if attributes.LastChargeDate == nil {
		return time.Now()
	}

	cadence := 1
	if attributes.PledgeCadence != nil {
		cadence = *attributes.PledgeCadence
	}

	return attributes.LastChargeDate.AddDate(0, cadence, 0)
}
