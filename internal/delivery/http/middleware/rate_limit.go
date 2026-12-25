package middleware

import (
	"fmt"
	"time"

	"github.com/ahmed/medical-ai-backend/pkg/response"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/limiter"
)

// ScanRateLimiter limits how frequently a user (or IP) can invoke AI scan endpoints.
func ScanRateLimiter(maxRequests int, window time.Duration) fiber.Handler {
	if maxRequests <= 0 {
		maxRequests = 20
	}
	if window <= 0 {
		window = time.Minute
	}

	return limiter.New(limiter.Config{
		Max:        maxRequests,
		Expiration: window,
		KeyGenerator: func(c *fiber.Ctx) string {
			if userID, ok := GetUserID(c); ok {
				return fmt.Sprintf("scan_user_%d", userID)
			}
			return "scan_ip_" + c.IP()
		},
		LimitReached: func(c *fiber.Ctx) error {
			return response.Error(
				c,
				fiber.StatusTooManyRequests,
				"rate limit exceeded for scan requests, please try again shortly",
				nil,
			)
		},
	})
}

