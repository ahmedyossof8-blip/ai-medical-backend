package handler

import (
	"errors"
	"math"
	"strings"

	"github.com/ahmed/medical-ai-backend/pkg/response"
	"github.com/go-playground/validator/v10"
)

var validate = validator.New()

// ValidationFieldError describes a single request field validation failure.
type ValidationFieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

func validateStruct(payload interface{}) []ValidationFieldError {
	err := validate.Struct(payload)
	if err == nil {
		return nil
	}

	var valErrs validator.ValidationErrors
	if !errors.As(err, &valErrs) {
		return []ValidationFieldError{{Field: "request", Message: err.Error()}}
	}

	out := make([]ValidationFieldError, 0, len(valErrs))
	for _, fe := range valErrs {
		out = append(out, ValidationFieldError{
			Field:   strings.ToLower(fe.Field()),
			Message: formatValidationMessage(fe),
		})
	}
	return out
}

func formatValidationMessage(fe validator.FieldError) string {
	switch fe.Tag() {
	case "required":
		return "is required"
	case "email":
		return "must be a valid email address"
	case "min":
		return "must be at least " + fe.Param() + " characters"
	case "max":
		return "must be at most " + fe.Param() + " characters"
	case "oneof":
		return "must be one of: " + fe.Param()
	default:
		return "failed validation rule: " + fe.Tag()
	}
}

func buildPaginationMeta(total int64, page, limit int) response.PaginationMeta {
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 20
	}
	totalPages := int(math.Ceil(float64(total) / float64(limit)))
	return response.PaginationMeta{
		Total:      total,
		Page:       page,
		Limit:      limit,
		TotalPages: totalPages,
	}
}

