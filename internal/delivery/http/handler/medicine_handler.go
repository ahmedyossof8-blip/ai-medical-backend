package handler

import (
	"errors"
	"log/slog"
	"strconv"
	"strings"

	"github.com/ahmed/medical-ai-backend/internal/domain"
	"github.com/ahmed/medical-ai-backend/pkg/response"
	"github.com/gofiber/fiber/v2"
)

// MedicineHandler handles medicine search and detail endpoints.
type MedicineHandler struct {
	medicineService domain.MedicineService
}

// NewMedicineHandler creates a new MedicineHandler.
func NewMedicineHandler(medicineService domain.MedicineService) *MedicineHandler {
	return &MedicineHandler{medicineService: medicineService}
}

// Search handles GET /api/v1/medicines/search?q=...
func (h *MedicineHandler) Search(c *fiber.Ctx) error {
	q := strings.TrimSpace(c.Query("q"))
	if q == "" {
		return response.Error(c, fiber.StatusBadRequest, "query parameter 'q' is required", nil)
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

	items, total, err := h.medicineService.Search(c.UserContext(), q, page, limit)
	if err != nil {
		slog.Error("medicine search failed", "query", q, "error", err)
		return response.Error(c, fiber.StatusInternalServerError, "failed to search medicines", nil)
	}

	return response.OKWithMeta(
		c,
		"medicines fetched successfully",
		items,
		buildPaginationMeta(total, page, limit),
	)
}

// GetByID handles GET /api/v1/medicines/:id
func (h *MedicineHandler) GetByID(c *fiber.Ctx) error {
	id, err := strconv.ParseInt(c.Params("id"), 10, 64)
	if err != nil || id <= 0 {
		return response.Error(c, fiber.StatusBadRequest, "invalid medicine id", nil)
	}

	detail, err := h.medicineService.GetByID(c.UserContext(), id)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return response.Error(c, fiber.StatusNotFound, "medicine not found", nil)
		}
		slog.Error("failed fetching medicine details", "medicine_id", id, "error", err)
		return response.Error(c, fiber.StatusInternalServerError, "failed to fetch medicine details", nil)
	}

	return response.OK(c, "medicine details fetched successfully", detail)
}

