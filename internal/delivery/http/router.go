package http

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/ahmed/medical-ai-backend/internal/config"
	"github.com/ahmed/medical-ai-backend/internal/delivery/http/handler"
	"github.com/ahmed/medical-ai-backend/internal/delivery/http/middleware"
	"github.com/ahmed/medical-ai-backend/internal/domain"
	"github.com/ahmed/medical-ai-backend/pkg/response"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/recover"
	"github.com/jmoiron/sqlx"
)

// RouterDeps holds dependencies required to configure HTTP routes.
type RouterDeps struct {
	Config          *config.Config
	DB              *sqlx.DB
	AIClient        domain.AIClientService
	AuthHandler     *handler.AuthHandler
	MedicineHandler *handler.MedicineHandler
	ScanHandler     *handler.ScanHandler
}

// SetupRouter registers global middlewares, health checks, and versioned API routes.
func SetupRouter(app *fiber.App, deps RouterDeps) {
	app.Use(recover.New())
	app.Use(cors.New(cors.Config{
		AllowOriginsFunc: buildCORSOriginChecker(deps.Config.CORSAllowOrigins),
		AllowHeaders:     "Origin, Content-Type, Accept, Authorization",
		AllowMethods:     "GET, POST, PUT, PATCH, DELETE, OPTIONS",
		AllowCredentials: true,
	}))
	app.Use(slogRequestLogger())

	if deps.Config.UploadDir != "" {
		app.Static("/uploads", deps.Config.UploadDir)
	}

	app.Get("/health", func(c *fiber.Ctx) error {
		ctx, cancel := context.WithTimeout(c.UserContext(), 3*time.Second)
		defer cancel()

		dbStatus := "ok"
		if err := deps.DB.PingContext(ctx); err != nil {
			dbStatus = "error: " + err.Error()
		}

		aiStatus := "ok"
		if err := deps.AIClient.Health(ctx); err != nil {
			aiStatus = "unavailable"
		}

		httpStatus := fiber.StatusOK
		if dbStatus != "ok" {
			httpStatus = fiber.StatusServiceUnavailable
		}

		return c.Status(httpStatus).JSON(fiber.Map{
			"success": dbStatus == "ok",
			"service": "medical-ai-backend",
			"checks": fiber.Map{
				"database":  dbStatus,
				"ai_worker": aiStatus,
			},
		})
	})

	v1 := app.Group("/api/v1")
	authMiddleware := middleware.AuthRequired(deps.Config.JWTSecret)
	scanLimiter := middleware.ScanRateLimiter(deps.Config.RateLimitMax, deps.Config.RateLimitWindow)

	// Authentication routes
	auth := v1.Group("/auth")
	auth.Post("/register", deps.AuthHandler.Register)
	auth.Post("/login", deps.AuthHandler.Login)
	auth.Post("/refresh", deps.AuthHandler.Refresh)
	auth.Get("/me", authMiddleware, deps.AuthHandler.Me)

	// Medicine & search routes
	medicines := v1.Group("/medicines")
	medicines.Get("/search", deps.MedicineHandler.Search)
	medicines.Get("/:id", deps.MedicineHandler.GetByID)

	// Protected AI scan & personal medicine cabinet routes
	scans := v1.Group("/scans", authMiddleware)
	scans.Post("/analyze", scanLimiter, deps.ScanHandler.Analyze)
	scans.Get("/history", deps.ScanHandler.History)
	scans.Get("/expiring-soon", deps.ScanHandler.ExpiringSoon)
	scans.Delete("/history/:id", deps.ScanHandler.DeleteHistory)

	app.Use(func(c *fiber.Ctx) error {
		return response.Error(c, fiber.StatusNotFound, "endpoint not found", nil)
	})
}

func slogRequestLogger() fiber.Handler {
	return func(c *fiber.Ctx) error {
		start := time.Now()
		err := c.Next()
		latency := time.Since(start)

		attrs := []slog.Attr{
			slog.String("method", c.Method()),
			slog.String("path", c.Path()),
			slog.Int("status", c.Response().StatusCode()),
			slog.Int64("latency_ms", latency.Milliseconds()),
			slog.String("ip", c.IP()),
		}
		if err != nil {
			attrs = append(attrs, slog.String("error", err.Error()))
		}
		slog.LogAttrs(c.UserContext(), slog.LevelInfo, "http_request", attrs...)
		return err
	}
}

func buildCORSOriginChecker(configuredOrigins string) func(origin string) bool {
	customOrigins := make([]string, 0)
	allowAll := false
	for _, item := range strings.Split(configuredOrigins, ",") {
		trimmed := strings.TrimRight(strings.TrimSpace(item), "/")
		if trimmed == "" {
			continue
		}
		if trimmed == "*" {
			allowAll = true
		}
		customOrigins = append(customOrigins, trimmed)
	}

	return func(origin string) bool {
		if allowAll || origin == "" {
			return true
		}
		normalized := strings.TrimRight(strings.TrimSpace(origin), "/")
		if normalized == "http://localhost:5500" ||
			normalized == "http://127.0.0.1:5500" ||
			normalized == "http://localhost:8080" ||
			normalized == "http://127.0.0.1:8080" ||
			normalized == "http://localhost:3000" {
			return true
		}
		if strings.HasPrefix(normalized, "https://") && strings.HasSuffix(normalized, ".pages.dev") {
			return true
		}
		for _, allowed := range customOrigins {
			if allowed == normalized {
				return true
			}
			if strings.HasPrefix(allowed, "https://*.") {
				suffix := strings.TrimPrefix(allowed, "https://*")
				if strings.HasPrefix(normalized, "https://") && strings.HasSuffix(normalized, suffix) {
					return true
				}
			}
		}
		return false
	}
}
