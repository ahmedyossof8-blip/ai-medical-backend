package handler

import (
	"errors"
	"log/slog"

	"github.com/ahmed/medical-ai-backend/internal/delivery/http/middleware"
	"github.com/ahmed/medical-ai-backend/internal/domain"
	"github.com/ahmed/medical-ai-backend/pkg/response"
	"github.com/gofiber/fiber/v2"
)

// AuthHandler handles authentication and user profile HTTP endpoints.
type AuthHandler struct {
	authService domain.AuthService
}

// NewAuthHandler creates a new AuthHandler.
func NewAuthHandler(authService domain.AuthService) *AuthHandler {
	return &AuthHandler{authService: authService}
}

// Register creates a new user account and returns JWT tokens.
func (h *AuthHandler) Register(c *fiber.Ctx) error {
	var req domain.RegisterRequest
	if err := c.BodyParser(&req); err != nil {
		return response.Error(c, fiber.StatusBadRequest, "invalid request body", nil)
	}

	if errs := validateStruct(req); len(errs) > 0 {
		return response.Error(c, fiber.StatusUnprocessableEntity, "validation failed", errs)
	}

	res, err := h.authService.Register(c.UserContext(), req)
	if err != nil {
		if errors.Is(err, domain.ErrEmailAlreadyExists) {
			return response.Error(c, fiber.StatusConflict, "email is already registered", nil)
		}
		slog.Error("failed registering user", "error", err)
		return response.Error(c, fiber.StatusInternalServerError, "failed to register user", nil)
	}

	return response.Created(c, "user registered successfully", res)
}

// Login authenticates a user and returns JWT tokens.
func (h *AuthHandler) Login(c *fiber.Ctx) error {
	var req domain.LoginRequest
	if err := c.BodyParser(&req); err != nil {
		return response.Error(c, fiber.StatusBadRequest, "invalid request body", nil)
	}

	if errs := validateStruct(req); len(errs) > 0 {
		return response.Error(c, fiber.StatusUnprocessableEntity, "validation failed", errs)
	}

	res, err := h.authService.Login(c.UserContext(), req)
	if err != nil {
		if errors.Is(err, domain.ErrInvalidCredentials) {
			return response.Error(c, fiber.StatusUnauthorized, "invalid email or password", nil)
		}
		slog.Error("failed logging in user", "error", err)
		return response.Error(c, fiber.StatusInternalServerError, "failed to login", nil)
	}

	return response.OK(c, "login successful", res)
}

// Refresh issues a new token pair using a valid refresh token.
func (h *AuthHandler) Refresh(c *fiber.Ctx) error {
	var req domain.RefreshTokenRequest
	if err := c.BodyParser(&req); err != nil {
		return response.Error(c, fiber.StatusBadRequest, "invalid request body", nil)
	}

	if errs := validateStruct(req); len(errs) > 0 {
		return response.Error(c, fiber.StatusUnprocessableEntity, "validation failed", errs)
	}

	tokens, err := h.authService.RefreshToken(c.UserContext(), req.RefreshToken)
	if err != nil {
		if errors.Is(err, domain.ErrInvalidToken) {
			return response.Error(c, fiber.StatusUnauthorized, "invalid or expired refresh token", nil)
		}
		slog.Error("failed refreshing token", "error", err)
		return response.Error(c, fiber.StatusInternalServerError, "failed to refresh token", nil)
	}

	return response.OK(c, "token refreshed successfully", tokens)
}

// Me returns the authenticated user's profile.
func (h *AuthHandler) Me(c *fiber.Ctx) error {
	userID, ok := middleware.GetUserID(c)
	if !ok {
		return response.Error(c, fiber.StatusUnauthorized, "unauthorized", nil)
	}

	user, err := h.authService.GetProfile(c.UserContext(), userID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return response.Error(c, fiber.StatusNotFound, "user not found", nil)
		}
		slog.Error("failed loading user profile", "user_id", userID, "error", err)
		return response.Error(c, fiber.StatusInternalServerError, "failed to load profile", nil)
	}

	return response.OK(c, "profile fetched successfully", user)
}

