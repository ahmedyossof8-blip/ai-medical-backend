package config

import (
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

// Config holds all application configuration loaded from environment variables.
type Config struct {
	AppEnv            string
	Port              string
	DatabaseURL       string
	DBMaxOpenConns    int
	DBMaxIdleConns    int
	DBConnMaxLifetime time.Duration
	DBMaxConnIdleTime time.Duration
	DBPath            string
	JWTSecret         string
	JWTAccessTTL      time.Duration
	JWTRefreshTTL     time.Duration
	AIWorkerURL       string
	AIWorkerTimeout   time.Duration
	UploadDir         string
	BaseURL           string
	RateLimitMax      int
	RateLimitWindow   time.Duration
	CORSAllowOrigins  string
}

// Load reads .env (if present) and parses configuration from environment variables.
func Load() (*Config, error) {
	if err := godotenv.Load(); err != nil && !os.IsNotExist(err) {
		slog.Warn("could not load .env file, falling back to environment variables", "error", err)
	}

	appEnv := getEnv("APP_ENV", "development")
	databaseURL := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if databaseURL == "" {
		return nil, fmt.Errorf("missing required environment variable DATABASE_URL (Supabase PostgreSQL pooler URI)")
	}

	jwtSecret := getEnv("JWT_SECRET", "dev-insecure-secret-change-in-production")
	if appEnv == "production" && jwtSecret == "dev-insecure-secret-change-in-production" {
		slog.Warn("JWT_SECRET is using the default development secret in production mode")
	}

	allowedOrigins := getEnv("ALLOWED_ORIGINS", "")
	if allowedOrigins == "" {
		allowedOrigins = getEnv("CORS_ALLOW_ORIGINS", "")
	}

	return &Config{
		AppEnv:            appEnv,
		Port:              getEnv("PORT", "8080"),
		DatabaseURL:       databaseURL,
		DBMaxOpenConns:    getIntEnv("DB_MAX_OPEN_CONNS", 10),
		DBMaxIdleConns:    getIntEnv("DB_MAX_IDLE_CONNS", 5),
		DBConnMaxLifetime: getDurationEnv("DB_CONN_MAX_LIFETIME", 30*time.Minute),
		DBMaxConnIdleTime: getDurationEnv("DB_MAX_CONN_IDLE_TIME", 5*time.Minute),
		DBPath:            getEnv("DB_PATH", ""),
		JWTSecret:         jwtSecret,
		JWTAccessTTL:      getDurationEnv("JWT_ACCESS_TTL", 24*time.Hour),
		JWTRefreshTTL:     getDurationEnv("JWT_REFRESH_TTL", 7*24*time.Hour),
		AIWorkerURL:       getEnv("AI_WORKER_URL", "http://localhost:8001"),
		AIWorkerTimeout:   getDurationEnv("AI_WORKER_TIMEOUT", 60*time.Second),
		UploadDir:         getEnv("UPLOAD_DIR", "./uploads"),
		BaseURL:           getEnv("BASE_URL", "http://localhost:8080"),
		RateLimitMax:      getIntEnv("SCAN_RATE_LIMIT_MAX", 20),
		RateLimitWindow:   getDurationEnv("SCAN_RATE_LIMIT_WINDOW", time.Minute),
		CORSAllowOrigins:  allowedOrigins,
	}, nil
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getIntEnv(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil {
			return parsed
		}
	}
	return fallback
}

func getDurationEnv(key string, fallback time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if parsed, err := time.ParseDuration(v); err == nil {
			return parsed
		}
	}
	return fallback
}

