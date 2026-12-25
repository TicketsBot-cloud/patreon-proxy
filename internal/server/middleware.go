package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/mux"
	"github.com/sirupsen/logrus"
)

// responseWriter wraps http.ResponseWriter to capture status code and response size
type responseWriter struct {
	http.ResponseWriter
	statusCode int
	size       int
}

func newResponseWriter(w http.ResponseWriter) *responseWriter {
	return &responseWriter{
		ResponseWriter: w,
		statusCode:     http.StatusOK,
	}
}

func (rw *responseWriter) WriteHeader(code int) {
	rw.statusCode = code
	rw.ResponseWriter.WriteHeader(code)
}

func (rw *responseWriter) Write(b []byte) (int, error) {
	size, err := rw.ResponseWriter.Write(b)
	rw.size += size
	return size, err
}

// loggingMiddleware logs HTTP requests with detailed information
func loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		// Get request ID from header or generate one
		requestID := r.Header.Get("X-Request-ID")
		if requestID == "" {
			requestID = generateRequestID()
		}

		// Capture request body if it's small enough (for debugging)
		var requestBody string
		if r.Body != nil && r.ContentLength > 0 && r.ContentLength < 10240 { // Only log bodies under 10KB
			bodyBytes, err := io.ReadAll(r.Body)
			if err == nil {
				requestBody = string(bodyBytes)
				// Restore the body for the handler
				r.Body = io.NopCloser(bytes.NewReader(bodyBytes))
			}
		}

		// Create wrapped response writer to capture status and size
		wrapped := newResponseWriter(w)

		// Set request ID in response header
		wrapped.Header().Set("X-Request-ID", requestID)

		// Create log entry with request details
		entry := logrus.WithFields(logrus.Fields{
			"request_id":  requestID,
			"method":      r.Method,
			"path":        r.URL.Path,
			"query":       sanitizeQuery(r.URL.Query().Encode()),
			"remote_addr": getClientIP(r),
			"user_agent":  r.UserAgent(),
		})

		// Add body to log if present
		if requestBody != "" && !strings.Contains(r.URL.Path, "token") {
			// Don't log sensitive token endpoints bodies
			entry = entry.WithField("request_body", requestBody)
		}

		// Log incoming request
		entry.Info("Incoming HTTP request")

		// Process request
		next.ServeHTTP(wrapped, r)

		// Calculate duration
		duration := time.Since(start)

		// Log completed request
		completedEntry := logrus.WithFields(logrus.Fields{
			"request_id":  requestID,
			"method":      r.Method,
			"path":        r.URL.Path,
			"status":      wrapped.statusCode,
			"size":        wrapped.size,
			"duration_ms": duration.Milliseconds(),
			"duration":    duration.String(),
		})

		// Add route info if using mux
		if route := mux.CurrentRoute(r); route != nil {
			if name := route.GetName(); name != "" {
				completedEntry = completedEntry.WithField("route", name)
			}
		}

		// Choose log level based on status code
		switch {
		case wrapped.statusCode >= 500:
			completedEntry.Error("HTTP request completed with server error")
		case wrapped.statusCode >= 400:
			completedEntry.Warn("HTTP request completed with client error")
		case wrapped.statusCode >= 300:
			completedEntry.Info("HTTP request completed with redirect")
		default:
			completedEntry.Info("HTTP request completed successfully")
		}
	})
}

// metricsMiddleware tracks metrics for each endpoint
func metricsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		wrapped := newResponseWriter(w)
		next.ServeHTTP(wrapped, r)

		duration := time.Since(start)

		// Log metrics (could be sent to Prometheus, DataDog, etc.)
		logrus.WithFields(logrus.Fields{
			"type":        "metric",
			"endpoint":    r.URL.Path,
			"method":      r.Method,
			"status":      wrapped.statusCode,
			"duration_ms": duration.Milliseconds(),
			"size_bytes":  wrapped.size,
		}).Debug("Request metric")
	})
}

// recoveryMiddleware recovers from panics and logs them
func recoveryMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if err := recover(); err != nil {
				logrus.WithFields(logrus.Fields{
					"error":       err,
					"path":        r.URL.Path,
					"method":      r.Method,
					"remote_addr": getClientIP(r),
				}).Error("Panic recovered in HTTP handler")

				// Return 500 error
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]string{
					"error": "Internal server error",
				})
			}
		}()

		next.ServeHTTP(w, r)
	})
}

// corsMiddleware adds CORS headers
func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Set CORS headers
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Request-ID")

		// Handle preflight requests
		if r.Method == "OPTIONS" {
			w.WriteHeader(http.StatusOK)
			return
		}

		next.ServeHTTP(w, r)
	})
}

// rateLimitMiddleware adds basic rate limiting per IP
func rateLimitMiddleware(requestsPerMinute int) mux.MiddlewareFunc {
	// Simple in-memory rate limiting
	// In production, use a proper rate limiter with Redis
	requests := make(map[string][]time.Time)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := getClientIP(r)
			now := time.Now()
			windowStart := now.Add(-time.Minute)

			// Clean old requests
			if reqs, exists := requests[ip]; exists {
				var filtered []time.Time
				for _, t := range reqs {
					if t.After(windowStart) {
						filtered = append(filtered, t)
					}
				}
				requests[ip] = filtered
			}

			// Check rate limit
			if len(requests[ip]) >= requestsPerMinute {
				logrus.WithFields(logrus.Fields{
					"ip":    ip,
					"path":  r.URL.Path,
					"limit": requestsPerMinute,
				}).Warn("Rate limit exceeded")

				w.WriteHeader(http.StatusTooManyRequests)
				_ = json.NewEncoder(w).Encode(map[string]string{
					"error": "Rate limit exceeded",
				})
				return
			}

			// Add current request
			requests[ip] = append(requests[ip], now)

			next.ServeHTTP(w, r)
		})
	}
}

// Helper functions

// getClientIP extracts the real client IP from the request
func getClientIP(r *http.Request) string {
	// Check X-Forwarded-For header
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		ips := strings.Split(xff, ",")
		if len(ips) > 0 {
			return strings.TrimSpace(ips[0])
		}
	}

	// Check X-Real-IP header
	if xri := r.Header.Get("X-Real-IP"); xri != "" {
		return xri
	}

	// Fall back to RemoteAddr
	ip := r.RemoteAddr
	if colon := strings.LastIndex(ip, ":"); colon != -1 {
		ip = ip[:colon]
	}

	return ip
}

// generateRequestID generates a unique request ID
func generateRequestID() string {
	// Simple implementation - in production use UUID
	return time.Now().Format("20060102150405") + "-" + randomString(8)
}

// randomString generates a random string of specified length
func randomString(n int) string {
	const letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, n)
	for i := range b {
		b[i] = letters[time.Now().UnixNano()%int64(len(letters))]
	}
	return string(b)
}

// sanitizeQuery removes sensitive data from query strings
func sanitizeQuery(query string) string {
	if query == "" {
		return ""
	}

	// List of sensitive parameter names to redact
	sensitiveParams := []string{"token", "secret", "password", "key", "api_key"}

	parts := strings.Split(query, "&")
	for i, part := range parts {
		for _, sensitive := range sensitiveParams {
			if strings.HasPrefix(strings.ToLower(part), sensitive+"=") {
				kv := strings.SplitN(part, "=", 2)
				if len(kv) == 2 {
					parts[i] = kv[0] + "=REDACTED"
				}
			}
		}
	}

	return strings.Join(parts, "&")
}
