package database

import (
	"context"
	_ "embed"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/TicketsBot-cloud/patreon-proxy/internal/config"
	"github.com/TicketsBot-cloud/patreon-proxy/internal/models"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed sql/schema.sql
var schemaSQL string

//go:embed sql/get_tokens.sql
var getTokensSQL string

//go:embed sql/insert_tokens.sql
var insertTokensSQL string

// DB represents a database connection
type DB struct {
	pool *pgxpool.Pool
}

// New creates a new database connection
func New(cfg *config.Config) (*DB, error) {
	// Parse database URI to extract pool size if specified
	dbURL, err := url.Parse(cfg.DatabaseURI)
	if err != nil {
		return nil, fmt.Errorf("failed to parse database URI: %w", err)
	}

	// Check for max_size parameter
	poolSize := 4 // default
	if maxSize := dbURL.Query().Get("max_size"); maxSize != "" {
		if size, err := strconv.Atoi(maxSize); err == nil {
			poolSize = size
		}
	}

	// Create pool config
	poolConfig, err := pgxpool.ParseConfig(cfg.DatabaseURI)
	if err != nil {
		return nil, fmt.Errorf("failed to parse pool config: %w", err)
	}
	poolConfig.MaxConns = int32(poolSize)

	// Connect to database
	pool, err := pgxpool.NewWithConfig(context.Background(), poolConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to database: %w", err)
	}

	return &DB{pool: pool}, nil
}

// CreateSchema creates the database schema if it doesn't exist
func (db *DB) CreateSchema() error {
	_, err := db.pool.Exec(context.Background(), schemaSQL)
	if err != nil {
		return fmt.Errorf("failed to create schema: %w", err)
	}
	return nil
}

// GetTokens retrieves tokens for a given client ID
func (db *DB) GetTokens(clientID string) (*models.Tokens, error) {
	var accessToken, refreshToken string
	var expires time.Time

	err := db.pool.QueryRow(context.Background(), getTokensSQL, clientID).Scan(
		&accessToken,
		&refreshToken,
		&expires,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to get tokens for client %s: %w", clientID, err)
	}

	return &models.Tokens{
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		Expires:      expires.Unix(),
	}, nil
}

// UpdateTokens updates tokens for a given client ID
func (db *DB) UpdateTokens(clientID string, tokens *models.Tokens) error {
	expiresTime := time.Unix(tokens.Expires, 0)

	_, err := db.pool.Exec(
		context.Background(),
		insertTokensSQL,
		clientID,
		tokens.AccessToken,
		tokens.RefreshToken,
		expiresTime,
	)
	if err != nil {
		return fmt.Errorf("failed to update tokens: %w", err)
	}

	return nil
}

// Close closes the database connection
func (db *DB) Close() {
	db.pool.Close()
}
