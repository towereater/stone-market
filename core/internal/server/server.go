package server

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

type API struct {
	cfg    Config
	db     *pgxpool.Pool
	logger *slog.Logger
}

type contextKey string

const userContextKey contextKey = "authenticated-user"

// Create a new API instance with the given configuration, database pool and logger
func New(cfg Config, db *pgxpool.Pool, logger *slog.Logger) *API {
	if logger == nil {
		logger = slog.Default()
	}
	return &API{cfg: cfg, db: db, logger: logger}
}

// Run database migrations
func Migrate(ctx context.Context, db *pgxpool.Pool) error {
	content, err := migrationFiles.ReadFile("migrations/001_init.sql")
	if err != nil {
		return err
	}
	for _, statement := range strings.Split(string(content), ";") {
		statement = strings.TrimSpace(statement)
		if statement == "" {
			continue
		}
		if _, err := db.Exec(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

// Create the HTTP handler for the API, setting up routes and middleware
func (api *API) Handler() http.Handler {
	if err := os.MkdirAll(api.cfg.UploadDir, 0o750); err != nil {
		api.logger.Error("create upload directory", "error", err)
	}

	mux := http.NewServeMux()

	// Health check
	mux.HandleFunc("GET /healthz", api.health)

	// Users
	mux.HandleFunc("POST /api/v1/users", api.register)
	mux.Handle("GET /api/v1/users/me", api.requireAuth(http.HandlerFunc(api.getCurrentUser)))
	mux.Handle("PATCH /api/v1/users/me", api.requireAuth(http.HandlerFunc(api.updateCurrentUser)))

	// Sessions
	mux.HandleFunc("POST /api/v1/sessions", api.createSession)
	mux.Handle("DELETE /api/v1/sessions", api.requireAuth(http.HandlerFunc(api.deleteSession)))

	// Uploads
	mux.HandleFunc("GET /uploads/{name}", api.serveUpload)
	mux.Handle("POST /api/v1/uploads", api.requireAuth(http.HandlerFunc(api.upload)))

	// Listings
	mux.HandleFunc("GET /api/v1/listings/featured", api.featuredListings)
	mux.HandleFunc("GET /api/v1/listings", api.listListings)
	mux.HandleFunc("GET /api/v1/listings/{id}", api.getListing)
	mux.Handle("POST /api/v1/listings", api.requireAuth(http.HandlerFunc(api.createListing)))
	mux.Handle("POST /api/v1/listings/{id}/archive", api.requireAuth(http.HandlerFunc(api.archiveListing)))

	// Orders
	mux.Handle("GET /api/v1/orders", api.requireAuth(http.HandlerFunc(api.listOrders)))
	mux.Handle("POST /api/v1/orders", api.requireAuth(http.HandlerFunc(api.createOrder)))
	mux.Handle("PATCH /api/v1/orders/{id}/status", api.requireAuth(http.HandlerFunc(api.updateOrderStatus)))

	// Add middleware management
	return api.middleware(mux)
}

// Create the HTTP middleware handler for the API, adding security and CORS headers
func (api *API) middleware(next http.Handler) http.Handler {
	allowed := make(map[string]struct{}, len(api.cfg.AllowedOrigins))
	for _, origin := range api.cfg.AllowedOrigins {
		allowed[origin] = struct{}{}
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Add security headers for all responses
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("X-Frame-Options", "DENY")

		// Set CORS headers if the origin is allowed
		origin := r.Header.Get("Origin")
		if _, ok := allowed[origin]; ok {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Accept")
			w.Header().Set("Access-Control-Max-Age", "600")
		}
		// Handle preflight OPTIONS requests for CORS
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		// Serve the request and log its duration
		start := time.Now()
		next.ServeHTTP(w, r)
		api.logger.Info("http request", "method", r.Method, "path", r.URL.Path, "duration", time.Since(start))
	})
}

// Check authentication header for middleware
func (api *API) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authorized, ok := api.authenticate(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthorized", "A valid bearer token is required.")
			return
		}
		ctx := context.WithValue(r.Context(), userContextKey, authorized)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// Retrieve the authenticated user from the request context
func authenticatedUser(r *http.Request) user {
	value, _ := r.Context().Value(userContextKey).(user)
	return value
}

// Write a JSON response, including content header
func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		return
	}
}

type apiError struct {
	Message string            `json:"message"`
	Code    string            `json:"code"`
	Fields  map[string]string `json:"fields,omitempty"`
}

// Write an error response
func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, apiError{Message: message, Code: code})
}

// Decode the JSON request input
func decodeJSON(w http.ResponseWriter, r *http.Request, target any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("request body must contain a single JSON value")
	}
	return nil
}

// Generate a new unique ID (UUID v4)
func newID() (string, error) {
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return "", err
	}
	bytes[6] = (bytes[6] & 0x0f) | 0x40
	bytes[8] = (bytes[8] & 0x3f) | 0x80
	encoded := hex.EncodeToString(bytes[:])
	return encoded[:8] + "-" + encoded[8:12] + "-" + encoded[12:16] + "-" + encoded[16:20] + "-" + encoded[20:], nil
}

// Generate the full upload path for a given filename based on the configuration
func uploadPath(cfg Config, filename string) string {
	return filepath.Join(cfg.UploadDir, filepath.Base(filename))
}

// Validate that a value is one of the allowed enum options
func validateEnum(value string, allowed ...string) bool {
	for _, candidate := range allowed {
		if value == candidate {
			return true
		}
	}
	return false
}

// Clean and truncate text to a maximum length
func cleanText(value string, max int) string {
	value = strings.TrimSpace(value)
	if len(value) > max {
		runes := []rune(value)
		if len(runes) > max {
			return string(runes[:max])
		}
	}
	return value
}

// Health check endpoint
func (api *API) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := api.db.Ping(ctx); err != nil {
		writeError(w, http.StatusServiceUnavailable, "database_unavailable", "The database is unavailable.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
