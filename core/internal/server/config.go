package server

import (
	"errors"
	"os"
	"strings"
	"time"
)

type Config struct {
	Address        string
	DatabaseURL    string
	JWTSecret      []byte
	TokenTTL       time.Duration
	UploadDir      string
	PublicAPIURL   string
	AllowedOrigins []string
	MaxUploadBytes int64
}

// Read configuration from environment variables
func LoadConfig() (Config, error) {
	secret := strings.TrimSpace(os.Getenv("JWT_SECRET"))
	if len(secret) < 32 {
		return Config{}, errors.New("JWT_SECRET must contain at least 32 characters")
	}

	databaseURL := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if databaseURL == "" {
		return Config{}, errors.New("DATABASE_URL is required")
	}

	ttl := 24 * time.Hour
	if raw := os.Getenv("JWT_TTL"); raw != "" {
		parsed, err := time.ParseDuration(raw)
		if err != nil || parsed < time.Minute {
			return Config{}, errors.New("JWT_TTL must be a duration of at least one minute")
		}
		ttl = parsed
	}

	address := strings.TrimSpace(os.Getenv("HTTP_ADDR"))
	if address == "" {
		address = ":8080"
	}
	uploadDir := strings.TrimSpace(os.Getenv("UPLOAD_DIR"))
	if uploadDir == "" {
		uploadDir = "./uploads"
	}

	var origins []string
	for _, origin := range strings.Split(os.Getenv("CORS_ALLOWED_ORIGINS"), ",") {
		if trimmed := strings.TrimSpace(origin); trimmed != "" {
			origins = append(origins, trimmed)
		}
	}
	if len(origins) == 0 {
		origins = []string{"http://localhost:3000", "http://localhost:5173"}
	}

	return Config{
		Address:        address,
		DatabaseURL:    databaseURL,
		JWTSecret:      []byte(secret),
		TokenTTL:       ttl,
		UploadDir:      uploadDir,
		PublicAPIURL:   strings.TrimRight(strings.TrimSpace(os.Getenv("PUBLIC_API_URL")), "/"),
		AllowedOrigins: origins,
		MaxUploadBytes: 10 << 20,
	}, nil
}
