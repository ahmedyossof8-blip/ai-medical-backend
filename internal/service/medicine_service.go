package service

import (
	"context"

	"github.com/ahmed/medical-ai-backend/internal/domain"
)

type medicineService struct {
	repo domain.MedicineRepository
}

// NewMedicineService creates a new MedicineService.
func NewMedicineService(repo domain.MedicineRepository) domain.MedicineService {
	return &medicineService{repo: repo}
}

func (s *medicineService) Search(ctx context.Context, query string, page, limit int) ([]domain.MedicineSearchItem, int64, error) {
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 20
	} else if limit > 100 {
		limit = 100
	}
	offset := (page - 1) * limit
	return s.repo.Search(ctx, query, limit, offset)
}

func (s *medicineService) GetByID(ctx context.Context, id int64) (*domain.MedicineDetail, error) {
	if id <= 0 {
		return nil, domain.ErrNotFound
	}
	return s.repo.GetByID(ctx, id)
}

