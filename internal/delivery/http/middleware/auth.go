package middleware

import (
	"strings"

	"github.com/ahmed/medical-ai-backend/internal/service"
	"github.com/ahmed/medical-ai-backend/pkg/response"
	"github.com/gofiber/fiber/v2"
)

const (
	localUserIDKey    = "user_id"
	localUserEmailKey = "user_email"
)

// AuthRequired verifies the Bearer JWT access token and injects user context locals.
func AuthRequired(jwtSecret string) fiber.Handler {
	secretBytes := []byte(jwtSecret)
	return func(c *fiber.Ctx) error {
		authHeader := strings.TrimSpace(c.Get("Authorization"))
		if authHeader == "" {
			return response.Error(c, fiber.StatusUnauthorized, "authorization header is required", nil)
		}

		parts := strings.SplitN(authHeader, " ", 2)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || strings.TrimSpace(parts[1]) == "" {
			return response.Error(c, fiber.StatusUnauthorized, "invalid authorization header format", nil)
		}

		claims, err := service.ParseToken(strings.TrimSpace(parts[1]), secretBytes)
		if err != nil || claims.TokenType != "access" {
			return response.Error(c, fiber.StatusUnauthorized, "invalid or expired access token", nil)
		}

		c.Locals(localUserIDKey, claims.UserID)
		c.Locals(localUserEmailKey, claims.Email)
		return c.Next()
	}
}

// GetUserID extracts the authenticated user ID set by AuthRequired.
func GetUserID(c *fiber.Ctx) (int64, bool) {
	val := c.Locals(localUserIDKey)
	if val == nil {
		return 0, false
	}
	userID, ok := val.(int64)
	return userID, ok
}

