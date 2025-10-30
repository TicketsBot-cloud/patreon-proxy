package patreon

import "time"

// PledgeResponse represents the Patreon API response for pledges
type PledgeResponse struct {
	Data     []Member         `json:"data"`
	Included []PatronMetadata `json:"included"`
	Links    *Links           `json:"links"`
}

// MembersResponse represents the Patreon API response for members
type MembersResponse struct {
	Data     []Member         `json:"data"`
	Included []PatronMetadata `json:"included"`
	Links    *Links           `json:"links"`
	Meta     *Meta            `json:"meta"`
}

// Meta represents pagination metadata
type Meta struct {
	Pagination *Pagination `json:"pagination"`
}

// Pagination represents pagination info
type Pagination struct {
	Cursors *Cursors `json:"cursors"`
	Total   int      `json:"total"`
}

// Cursors represents pagination cursors
type Cursors struct {
	Next string `json:"next"`
}

// Member represents a member in the Patreon API response
type Member struct {
	Attributes    MemberAttributes `json:"attributes"`
	Relationships Relationships    `json:"relationships"`
}

// MemberAttributes represents member attributes
type MemberAttributes struct {
	LastChargeDate   *time.Time `json:"last_charge_date"`
	LastChargeStatus *string    `json:"last_charge_status"`
	NextChargeDate   *time.Time `json:"next_charge_date"`
	PledgeCadence    *int       `json:"pledge_cadence"`
	PatronStatus     *string    `json:"patron_status"`
}

// Relationships represents member relationships
type Relationships struct {
	User                   User          `json:"user"`
	CurrentlyEntitledTiers EntitledTiers `json:"currently_entitled_tiers"`
}

// User represents a user relationship
type User struct {
	Data UserData `json:"data"`
}

// UserData represents user data
type UserData struct {
	ID string `json:"id"`
}

// EntitledTiers represents entitled tiers
type EntitledTiers struct {
	Data []EntitledTier `json:"data"`
}

// EntitledTier represents a single entitled tier
type EntitledTier struct {
	ID string `json:"id"`
}

// PatronMetadata represents patron metadata
type PatronMetadata struct {
	ID         string           `json:"id"`
	Attributes PatronAttributes `json:"attributes"`
}

// PatronAttributes represents patron attributes
type PatronAttributes struct {
	SocialConnections *SocialConnections `json:"social_connections"`
}

// SocialConnections represents social connections
type SocialConnections struct {
	Discord *DiscordConnection `json:"discord"`
}

// DiscordConnection represents a Discord connection
type DiscordConnection struct {
	UserID *string `json:"user_id"`
}

// Links represents pagination links
type Links struct {
	Next *string `json:"next"`
}
