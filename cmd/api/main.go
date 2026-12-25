package main

import (
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ahmed/medical-ai-backend/internal/config"
	httpdelivery "github.com/ahmed/medical-ai-backend/internal/delivery/http"
	"github.com/ahmed/medical-ai-backend/internal/delivery/http/handler"
	"github.com/ahmed/medical-ai-backend/internal/repository/postgres"
	"github.com/ahmed/medical-ai-backend/internal/service"
	"github.com/ahmed/medical-ai-backend/pkg/response"
	"github.com/gofiber/fiber/v2"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))
	slog.SetDefault(logger)

	cfg, err := config.Load()
	if err != nil {
		slog.Error("failed loading configuration", "error", err)
		os.Exit(1)
	}

	db, err := postgres.NewDB(cfg.DatabaseURL, postgres.PoolConfig{
		MaxOpenConns:    cfg.DBMaxOpenConns,
		MaxIdleConns:    cfg.DBMaxIdleConns,
		ConnMaxLifetime: cfg.DBConnMaxLifetime,
		ConnMaxIdleTime: cfg.DBMaxConnIdleTime,
	})
	if err != nil {
		slog.Error("failed initializing Supabase PostgreSQL database", "error", err)
		os.Exit(1)
	}
	defer func() {
		if closeErr := db.Close(); closeErr != nil {
			slog.Error("error closing database", "error", closeErr)
		}
	}()

	userRepo := postgres.NewUserRepository(db)
	medicineRepo := postgres.NewMedicineRepository(db)
	scanRepo := postgres.NewScanRepository(db)

	// Services
	authService := service.NewAuthService(userRepo, cfg.JWTSecret, cfg.JWTAccessTTL, cfg.JWTRefreshTTL)
	medicineService := service.NewMedicineService(medicineRepo)
	aiClient := service.NewAIClientService(cfg.AIWorkerURL, cfg.AIWorkerTimeout)
	scanService := service.NewScanService(scanRepo, medicineRepo, aiClient, cfg.UploadDir)

	// Handlers
	authHandler := handler.NewAuthHandler(authService)
	medicineHandler := handler.NewMedicineHandler(medicineService)
	scanHandler := handler.NewScanHandler(scanService)

	app := fiber.New(fiber.Config{
		AppName:      "Medical AI Backend v1.0",
		BodyLimit:    25 * 1024 * 1024, // 25MB to accommodate up to two 10MB images
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 90 * time.Second,
		IdleTimeout:  60 * time.Second,
		ErrorHandler: func(c *fiber.Ctx, err error) error {
			code := fiber.StatusInternalServerError
			msg := "internal server error"
			var fiberErr *fiber.Error
			if errors.As(err, &fiberErr) {
				code = fiberErr.Code
				msg = fiberErr.Message
			}
			return response.Error(c, code, msg, nil)
		},
	})

	httpdelivery.SetupRouter(app, httpdelivery.RouterDeps{
		Config:          cfg,
		DB:              db,
		AIClient:        aiClient,
		AuthHandler:     authHandler,
		MedicineHandler: medicineHandler,
		ScanHandler:     scanHandler,
	})

	errCh := make(chan error, 1)
	go func() {
		slog.Info("starting HTTP server", "port", cfg.Port, "env", cfg.AppEnv, "ai_worker_url", cfg.AIWorkerURL)
		errCh <- app.Listen(":" + cfg.Port)
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	select {
	case sig := <-quit:
		slog.Info("shutdown signal received", "signal", sig.String())
		if shutdownErr := app.ShutdownWithTimeout(15 * time.Second); shutdownErr != nil {
			slog.Error("graceful shutdown failed", "error", shutdownErr)
		}
	case listenErr := <-errCh:
		if listenErr != nil {
			slog.Error("http server stopped unexpectedly", "error", listenErr)
			os.Exit(1)
		}
	}

	slog.Info("server shutdown complete")
}

