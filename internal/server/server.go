package server

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/TicketsBot-cloud/patreon-proxy/internal/models"
	"github.com/TicketsBot-cloud/patreon-proxy/internal/patreon"
	"github.com/gorilla/mux"
	"github.com/redis/go-redis/v9"
	"github.com/sirupsen/logrus"
)

// Server represents the HTTP server
type Server struct {
	router      *mux.Router
	patronData  *models.PatronData
	addr        string
	logRequests bool
	rateLimit   int
	redisClient *redis.Client
	useRedis    bool
}

// New creates a new HTTP server
func New(addr string, patronData *models.PatronData, logRequests bool, rateLimit int) *Server {
	return NewWithRedis(addr, patronData, logRequests, rateLimit, false, nil)
}

// NewWithRedis creates a new HTTP server with optional Redis support for distributed rate limiting
func NewWithRedis(addr string, patronData *models.PatronData, logRequests bool, rateLimit int, useRedis bool, redisClient *redis.Client) *Server {
	s := &Server{
		router:      mux.NewRouter(),
		patronData:  patronData,
		addr:        addr,
		logRequests: logRequests,
		rateLimit:   rateLimit,
		redisClient: redisClient,
		useRedis:    useRedis,
	}

	// Apply middleware in order (executed in reverse)
	s.router.Use(recoveryMiddleware) // Recover from panics first

	// Only add request logging if enabled
	if s.logRequests {
		s.router.Use(loggingMiddleware) // Log all requests
		s.router.Use(metricsMiddleware) // Track metrics
	}

	s.router.Use(corsMiddleware) // Add CORS headers

	// Apply rate limiting if configured
	if s.rateLimit > 0 {
		s.router.Use(CreateRateLimitMiddleware(s.useRedis, s.redisClient, s.rateLimit))
	}

	// Register routes with names for better logging
	s.router.HandleFunc("/ping", s.handlePing).Methods("GET").Name("ping")
	s.router.HandleFunc("/ispremium", s.handleIsPremium).Methods("GET").Name("ispremium")
	s.router.HandleFunc("/all", s.handleAllPatrons).Methods("GET").Name("all_patrons")
	s.router.HandleFunc("/count", s.handlePatronCount).Methods("GET").Name("patron_count")

	// Add health check endpoint
	s.router.HandleFunc("/health", s.handleHealth).Methods("GET").Name("health")

	// Add rate limit status endpoint if using Redis
	if s.useRedis && s.redisClient != nil {
		s.router.HandleFunc("/rate-limit-status", RateLimitStatusHandler(s.redisClient, s.rateLimit)).Methods("GET").Name("rate_limit_status")
	}

	return s
}

// Start starts the HTTP server
func (s *Server) Start() error {
	logrus.Infof("HTTP server listening on %s", s.addr)
	return http.ListenAndServe(s.addr, s.router)
}

// Response types
type pingResponse struct {
	Success bool `json:"success"`
}

type premiumResponse struct {
	Premium       bool      `json:"premium"`
	Tier          int32     `json:"tier"`
	UserID        string    `json:"user_id"`
	PatreonTierID int       `json:"patreon_tier_id"`
	ExpiresAt     time.Time `json:"expires_at"`
}

type nonPremiumResponse struct {
	Premium bool `json:"premium"`
}

type countResponse struct {
	Count int `json:"count"`
}

type allPatronsResponse struct {
	LastPollTime time.Time                       `json:"last_poll_time"`
	Entitlements map[string][]models.Entitlement `json:"entitlements"`
}

// Handlers
func (s *Server) handlePing(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(pingResponse{Success: true})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	// Check database connectivity and patron data freshness
	s.patronData.RLock()
	lastPoll := s.patronData.LastPollTime
	patronCount := len(s.patronData.Data)
	s.patronData.RUnlock()

	// Consider unhealthy if data is more than 5 minutes old
	isHealthy := time.Since(lastPoll) < 5*time.Minute

	status := "healthy"
	if !isHealthy {
		status = "degraded"
		w.WriteHeader(http.StatusServiceUnavailable)
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"status":         status,
		"last_poll_time": lastPoll,
		"patron_count":   patronCount,
		"data_age":       time.Since(lastPoll).String(),
	})
}

func (s *Server) handleIsPremium(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	// Get IDs from query parameter
	idParam := r.URL.Query().Get("id")
	if idParam == "" {
		logrus.WithField("path", r.URL.Path).Warn("IsPremium request with missing ID parameter")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error": "User ID is missing",
		})
		return
	}

	ids := strings.Split(idParam, ",")

	// Log the request
	logrus.WithFields(logrus.Fields{
		"ids_count": len(ids),
		"ids":       ids,
	}).Debug("Processing isPremium request")

	// Find highest tier among all IDs
	s.patronData.RLock()
	defer s.patronData.RUnlock()

	var highestEntitlement *models.Entitlement
	var foundUserID string
	highestTierID := getHighestPossibleTierID()

	for _, id := range ids {
		entitlements, exists := s.patronData.Data[id]
		if !exists {
			continue
		}

		// Find highest tier for this user
		for i := range entitlements {
			e := &entitlements[i]
			if highestEntitlement == nil || e.Tier > highestEntitlement.Tier {
				highestEntitlement = e
				foundUserID = id
			}
		}

		// Early exit if we found the highest possible tier
		if highestEntitlement != nil && int32(highestEntitlement.Tier) == int32(highestTierID) {
			break
		}
	}

	// Log the result
	if highestEntitlement != nil {
		logrus.WithFields(logrus.Fields{
			"found":      true,
			"user_id":    foundUserID,
			"tier_id":    highestEntitlement.Tier,
			"expires_at": highestEntitlement.ExpiresAt,
		}).Info("Premium status check - user is premium")

		_ = json.NewEncoder(w).Encode(premiumResponse{
			Premium:       true,
			Tier:          int32(highestEntitlement.Tier),
			UserID:        foundUserID,
			PatreonTierID: highestEntitlement.PatreonTierID,
			ExpiresAt:     highestEntitlement.ExpiresAt,
		})
	} else {
		logrus.WithFields(logrus.Fields{
			"found":   false,
			"checked": len(ids),
		}).Info("Premium status check - user is not premium")

		_ = json.NewEncoder(w).Encode(nonPremiumResponse{
			Premium: false,
		})
	}
}

func (s *Server) handleAllPatrons(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	s.patronData.RLock()
	data := make(map[string][]models.Entitlement)
	for k, v := range s.patronData.Data {
		data[k] = make([]models.Entitlement, len(v))
		copy(data[k], v)
	}
	lastPollTime := s.patronData.LastPollTime
	totalPatrons := len(data)
	s.patronData.RUnlock()

	// Check for legacy_only parameter
	legacyOnly := r.URL.Query().Get("legacy_only") == "true"
	if legacyOnly {
		filteredData := make(map[string][]models.Entitlement)
		for userID, entitlements := range data {
			var filtered []models.Entitlement
			for _, e := range entitlements {
				if e.IsLegacy {
					filtered = append(filtered, e)
				}
			}
			if len(filtered) > 0 {
				filteredData[userID] = filtered
			}
		}
		data = filteredData

		logrus.WithFields(logrus.Fields{
			"legacy_only":    true,
			"total_patrons":  totalPatrons,
			"legacy_patrons": len(data),
		}).Info("Fetching all patrons - legacy only")
	} else {
		logrus.WithFields(logrus.Fields{
			"legacy_only":   false,
			"total_patrons": totalPatrons,
			"last_poll":     lastPollTime,
			"data_age":      time.Since(lastPollTime).String(),
		}).Info("Fetching all patrons")
	}

	response := allPatronsResponse{
		LastPollTime: lastPollTime,
		Entitlements: data,
	}

	if err := json.NewEncoder(w).Encode(response); err != nil {
		logrus.WithError(err).Error("Failed to encode all patrons response")
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error": "Unable to serialize response",
		})
	}
}

func (s *Server) handlePatronCount(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	s.patronData.RLock()
	count := len(s.patronData.Data)
	lastPollTime := s.patronData.LastPollTime
	s.patronData.RUnlock()

	logrus.WithFields(logrus.Fields{
		"patron_count": count,
		"last_poll":    lastPollTime,
		"data_age":     time.Since(lastPollTime).String(),
	}).Info("Patron count requested")

	_ = json.NewEncoder(w).Encode(countResponse{
		Count: count,
	})
}

func getHighestPossibleTierID() int {
	// Get all tiers and find the highest ID
	slice1 := patreon.TiersPremium
	slice2 := patreon.TiersWhitelabel
	tiers := append(slice1, slice2...)
	sort.Sort(sort.Reverse(sort.IntSlice(tiers)))
	if len(tiers) > 0 {
		return tiers[0]
	}
	return 0
}
