package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/ahmed/medical-ai-backend/internal/domain"
	"github.com/ahmed/medical-ai-backend/pkg/utils"
	"github.com/google/uuid"
)

type scanService struct {
	scanRepo     domain.ScanRepository
	medicineRepo domain.MedicineRepository
	aiClient     domain.AIClientService
	uploadDir    string
}

// NewScanService creates a new ScanService.
func NewScanService(
	scanRepo domain.ScanRepository,
	medicineRepo domain.MedicineRepository,
	aiClient domain.AIClientService,
	uploadDir string,
) domain.ScanService {
	return &scanService{
		scanRepo:     scanRepo,
		medicineRepo: medicineRepo,
		aiClient:     aiClient,
		uploadDir:    uploadDir,
	}
}

func (s *scanService) Analyze(
	ctx context.Context,
	userID int64,
	frontImage *utils.ValidatedImage,
	sideImage *utils.ValidatedImage,
) (*domain.AnalyzeScanResponse, error) {
	savedDiskPath, imageURL, err := s.saveScanImage(userID, frontImage)
	if err != nil {
		return nil, err
	}

	aiResp, err := s.aiClient.Predict(ctx, frontImage, sideImage)
	if err != nil {
		if savedDiskPath != "" {
			_ = os.Remove(savedDiskPath)
		}
		return nil, err
	}

	var (
		matched           bool
		medicineID        *int64
		medicineDetail    *domain.MedicineDetail
		detectedBrandName string
		confidence        float64
	)

	if aiResp.Medicine.Status == "matched" {
		matched = true
		detectedBrandName = aiResp.Medicine.BrandName
		confidence = aiResp.Medicine.Confidence

		if aiResp.Medicine.Source == "egyptian_drugs" {
			dosages := aiResp.Medicine.DosagesByAge
			if len(dosages) == 0 && len(aiResp.Medicine.Dosages) > 0 {
				dosages = aiResp.Medicine.Dosages
			}
			medicineDetail = &domain.MedicineDetail{
				Medicine: domain.Medicine{
					BrandName:    aiResp.Medicine.BrandName,
					DosageForm:   aiResp.Medicine.DosageForm,
					Route:        aiResp.Medicine.Route,
					Manufacturer: aiResp.Medicine.Manufacturer,
					Indications:  aiResp.Medicine.Indications,
					Warnings:     aiResp.Medicine.Warnings,
					Source:       "egyptian_drugs",
				},
				BrandNameAR:             aiResp.Medicine.BrandNameAR,
				DrugClass:               aiResp.Medicine.DrugClass,
				PriceEGP:                aiResp.Medicine.PriceEGP,
				UsesAR:                  aiResp.Medicine.UsesAR,
				IndicationsAR:           aiResp.Medicine.IndicationsAR,
				WarningsAR:              aiResp.Medicine.WarningsAR,
				ClinicalReferenceSource: aiResp.Medicine.ClinicalReferenceSource,
				ActiveIngredients:       aiResp.Medicine.ActiveIngredients,
				DosagesByAge:            dosages,
				Dosages:                 dosages,
				DosagesAR:               aiResp.Medicine.DosagesAR,
				Alternatives:            aiResp.Medicine.Alternatives,
				EgAlternatives:          aiResp.Medicine.EgAlternatives,
				TranslationNote:         aiResp.Medicine.TranslationNote,
				Disclaimer:              aiResp.Medicine.Disclaimer,
			}
		} else {
			detail, lookupErr := s.medicineRepo.FindByBrandAndForm(ctx, aiResp.Medicine.BrandName, aiResp.Medicine.DosageForm)
			if lookupErr == nil && detail != nil {
				medicineID = &detail.ID
				medicineDetail = detail
			} else {
				if lookupErr != nil && !errors.Is(lookupErr, domain.ErrNotFound) {
					slog.Warn("failed enriching matched medicine from DB", "brand_name", aiResp.Medicine.BrandName, "error", lookupErr)
				}
				dosages := aiResp.Medicine.DosagesByAge
				if len(dosages) == 0 && len(aiResp.Medicine.Dosages) > 0 {
					dosages = aiResp.Medicine.Dosages
				}
				medicineDetail = &domain.MedicineDetail{
					Medicine: domain.Medicine{
						BrandName:    aiResp.Medicine.BrandName,
						DosageForm:   aiResp.Medicine.DosageForm,
						Route:        aiResp.Medicine.Route,
						Manufacturer: aiResp.Medicine.Manufacturer,
						Indications:  aiResp.Medicine.Indications,
						Warnings:     aiResp.Medicine.Warnings,
						Source:       aiResp.Medicine.Source,
					},
					ActiveIngredients: aiResp.Medicine.ActiveIngredients,
					DosagesByAge:      dosages,
					Dosages:           dosages,
					Alternatives:      aiResp.Medicine.Alternatives,
				}
			}

			// Always forward translation & Egyptian enrichment fields regardless of source.
			if medicineDetail.BrandNameAR == "" {
				medicineDetail.BrandNameAR = aiResp.Medicine.BrandNameAR
			}
			if medicineDetail.DrugClass == "" {
				medicineDetail.DrugClass = aiResp.Medicine.DrugClass
			}
			if medicineDetail.PriceEGP == nil {
				medicineDetail.PriceEGP = aiResp.Medicine.PriceEGP
			}
			if medicineDetail.UsesAR == "" {
				medicineDetail.UsesAR = aiResp.Medicine.UsesAR
			}
			if medicineDetail.IndicationsAR == "" {
				medicineDetail.IndicationsAR = aiResp.Medicine.IndicationsAR
			}
			if medicineDetail.WarningsAR == "" {
				medicineDetail.WarningsAR = aiResp.Medicine.WarningsAR
			}
			if len(medicineDetail.DosagesAR) == 0 && len(aiResp.Medicine.DosagesAR) > 0 {
				medicineDetail.DosagesAR = aiResp.Medicine.DosagesAR
			}
			if len(medicineDetail.Dosages) == 0 && len(aiResp.Medicine.Dosages) > 0 {
				medicineDetail.Dosages = aiResp.Medicine.Dosages
			} else if len(medicineDetail.Dosages) == 0 && len(medicineDetail.DosagesByAge) > 0 {
				medicineDetail.Dosages = medicineDetail.DosagesByAge
			}
			if len(medicineDetail.EgAlternatives) == 0 && len(aiResp.Medicine.EgAlternatives) > 0 {
				medicineDetail.EgAlternatives = aiResp.Medicine.EgAlternatives
			}
			if medicineDetail.ClinicalReferenceSource == "" {
				medicineDetail.ClinicalReferenceSource = aiResp.Medicine.ClinicalReferenceSource
			}
			if medicineDetail.TranslationNote == "" {
				medicineDetail.TranslationNote = aiResp.Medicine.TranslationNote
			}
			if medicineDetail.Disclaimer == "" {
				medicineDetail.Disclaimer = aiResp.Medicine.Disclaimer
			}
		}
	} else {
		matched = false
		confidence = aiResp.Medicine.BestScore
		if len(aiResp.Medicine.OCRDetected) > 0 {
			detectedBrandName = aiResp.Medicine.OCRDetected[0]
		} else {
			detectedBrandName = "Unknown Medicine"
		}
	}

	isExpired := false
	if aiResp.Expiry.IsExpired != nil {
		isExpired = *aiResp.Expiry.IsExpired
	}

	scanRecord := &domain.ScanHistory{
		UserID:            userID,
		MedicineID:        medicineID,
		DetectedBrandName: detectedBrandName,
		ExpiryDate:        aiResp.Expiry.ParsedDate,
		IsExpired:         isExpired,
		DaysRemaining:     aiResp.Expiry.DaysRemaining,
		Confidence:        confidence,
		ImageURL:          imageURL,
	}

	if err := s.scanRepo.Create(ctx, scanRecord); err != nil {
		if savedDiskPath != "" {
			_ = os.Remove(savedDiskPath)
		}
		return nil, err
	}

	return &domain.AnalyzeScanResponse{
		ScanID:             scanRecord.ID,
		UserID:             userID,
		MedicineID:         medicineID,
		Matched:            matched,
		DetectedBrandName:  detectedBrandName,
		Confidence:         confidence,
		Expiry:             aiResp.Expiry,
		Medicine:           medicineDetail,
		OCRDetected:        aiResp.Medicine.OCRDetected,
		ImageURL:           imageURL,
		TimingBreakdownSec: aiResp.TimingBreakdownSec,
		ScannedAt:          scanRecord.ScannedAt,
	}, nil
}

func (s *scanService) GetHistory(ctx context.Context, userID int64, page, limit int) ([]domain.ScanHistory, int64, error) {
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 20
	} else if limit > 100 {
		limit = 100
	}
	offset := (page - 1) * limit
	return s.scanRepo.GetHistoryByUser(ctx, userID, limit, offset)
}

func (s *scanService) GetExpiringSoon(ctx context.Context, userID int64, withinDays int) ([]domain.ScanHistory, error) {
	if withinDays <= 0 {
		withinDays = 30
	}
	return s.scanRepo.GetExpiringSoonByUser(ctx, userID, withinDays)
}

func (s *scanService) DeleteScan(ctx context.Context, id, userID int64) error {
	existing, err := s.scanRepo.GetByIDAndUser(ctx, id, userID)
	if err != nil {
		return err
	}

	if err := s.scanRepo.DeleteByIDAndUser(ctx, id, userID); err != nil {
		return err
	}

	if existing.ImageURL != nil && strings.HasPrefix(*existing.ImageURL, "/uploads/") {
		relPath := strings.TrimPrefix(*existing.ImageURL, "/uploads/")
		diskPath := filepath.Join(s.uploadDir, filepath.FromSlash(relPath))
		if removeErr := os.Remove(diskPath); removeErr != nil && !os.IsNotExist(removeErr) {
			slog.Warn("failed removing scan image from disk", "path", diskPath, "error", removeErr)
		}
	}
	return nil
}

func (s *scanService) saveScanImage(userID int64, img *utils.ValidatedImage) (string, *string, error) {
	if strings.TrimSpace(s.uploadDir) == "" {
		return "", nil, nil
	}

	userDir := filepath.Join(s.uploadDir, "scans", fmt.Sprintf("%d", userID))
	if err := os.MkdirAll(userDir, 0o755); err != nil {
		return "", nil, fmt.Errorf("failed creating upload directory: %w", err)
	}

	filename := uuid.NewString() + img.Extension
	diskPath := filepath.Join(userDir, filename)
	if err := os.WriteFile(diskPath, img.Data, 0o644); err != nil {
		return "", nil, fmt.Errorf("failed saving scan image: %w", err)
	}

	urlPath := fmt.Sprintf("/uploads/scans/%d/%s", userID, filename)
	return diskPath, &urlPath, nil
}

