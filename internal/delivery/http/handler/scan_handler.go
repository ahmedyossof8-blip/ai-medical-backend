package handler

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/ahmed/medical-ai-backend/internal/delivery/http/middleware"
	"github.com/ahmed/medical-ai-backend/internal/domain"
	"github.com/ahmed/medical-ai-backend/pkg/response"
	"github.com/ahmed/medical-ai-backend/pkg/utils"
	"github.com/gofiber/fiber/v2"
)

// ScanHandler handles AI medicine scanning and personal medicine cabinet endpoints.
type ScanHandler struct {
	scanService domain.ScanService
}

// NewScanHandler creates a new ScanHandler.
func NewScanHandler(scanService domain.ScanService) *ScanHandler {
	return &ScanHandler{scanService: scanService}
}

// Analyze handles POST /api/v1/scans/analyze
func (h *ScanHandler) Analyze(c *fiber.Ctx) error {
	userID, ok := middleware.GetUserID(c)
	if !ok {
		return response.Error(c, fiber.StatusUnauthorized, "unauthorized", nil)
	}

	frontHeader, err := c.FormFile("front_image")
	if err != nil {
		return response.Error(c, fiber.StatusBadRequest, "front_image file is required", nil)
	}

	frontImg, err := utils.ValidateImageFile(frontHeader)
	if err != nil {
		return response.Error(c, fiber.StatusBadRequest, "invalid front_image: "+err.Error(), nil)
	}

	var sideImg *utils.ValidatedImage
	sideHeader, err := c.FormFile("side_image")
	if err != nil {
		if !errors.Is(err, http.ErrMissingFile) {
			// Check if form field wasn't provided vs real parse error; fasthttp returns ErrMissingFileHeader
			sideHeader = nil
		}
	}
	if sideHeader != nil && sideHeader.Size > 0 {
		sideImg, err = utils.ValidateImageFile(sideHeader)
		if err != nil {
			return response.Error(c, fiber.StatusBadRequest, "invalid side_image: "+err.Error(), nil)
		}
	}

	result, err := h.scanService.Analyze(c.UserContext(), userID, frontImg, sideImg)
	if err != nil {
		if errors.Is(err, domain.ErrAIWorkerUnavailable) {
			slog.Error("AI worker unavailable during scan", "user_id", userID, "error", err)
			return response.Error(c, fiber.StatusServiceUnavailable, "AI inference service is currently unavailable", nil)
		}
		slog.Error("scan analysis failed", "user_id", userID, "error", err)
		return response.Error(c, fiber.StatusInternalServerError, "failed to analyze medicine image", nil)
	}

	return response.Created(c, "scan analyzed successfully", result)
}

// History handles GET /api/v1/scans/history
func (h *ScanHandler) History(c *fiber.Ctx) error {
	userID, ok := middleware.GetUserID(c)
	if !ok {
		return response.Error(c, fiber.StatusUnauthorized, "unauthorized", nil)
	}

	page := c.QueryInt("page", 1)
	if page < 1 {
		page = 1
	}
	limit := c.QueryInt("limit", 20)
	if limit < 1 {
		limit = 20
	} else if limit > 100 {
		limit = 100
	}

	items, total, err := h.scanService.GetHistory(c.UserContext(), userID, page, limit)
	if err != nil {
		slog.Error("failed fetching scan history", "user_id", userID, "error", err)
		return response.Error(c, fiber.StatusInternalServerError, "failed to fetch scan history", nil)
	}

	return response.OKWithMeta(
		c,
		"scan history fetched successfully",
		items,
		buildPaginationMeta(total, page, limit),
	)
}

// ExpiringSoon handles GET /api/v1/scans/expiring-soon
func (h *ScanHandler) ExpiringSoon(c *fiber.Ctx) error {
	userID, ok := middleware.GetUserID(c)
	if !ok {
		return response.Error(c, fiber.StatusUnauthorized, "unauthorized", nil)
	}

	days := c.QueryInt("days", 30)
	if days <= 0 {
		days = 30
	}

	items, err := h.scanService.GetExpiringSoon(c.UserContext(), userID, days)
	if err != nil {
		slog.Error("failed fetching expiring scans", "user_id", userID, "error", err)
		return response.Error(c, fiber.StatusInternalServerError, "failed to fetch expiring medicines", nil)
	}

	return response.OK(c, "expiring medicines fetched successfully", items)
}

// DeleteHistory handles DELETE /api/v1/scans/history/:id
func (h *ScanHandler) DeleteHistory(c *fiber.Ctx) error {
	userID, ok := middleware.GetUserID(c)
	if !ok {
		return response.Error(c, fiber.StatusUnauthorized, "unauthorized", nil)
	}

	scanID, err := strconv.ParseInt(c.Params("id"), 10, 64)
	if err != nil || scanID <= 0 {
		return response.Error(c, fiber.StatusBadRequest, "invalid scan history id", nil)
	}

	if err := h.scanService.DeleteScan(c.UserContext(), scanID, userID); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return response.Error(c, fiber.StatusNotFound, "scan record not found", nil)
		}
		slog.Error("failed deleting scan record", "user_id", userID, "scan_id", scanID, "error", err)
		return response.Error(c, fiber.StatusInternalServerError, "failed to delete scan record", nil)
	}

	return response.OK(c, "scan record deleted successfully", nil)
}

