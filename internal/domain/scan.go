package domain

import (
	"context"
	"time"

	"github.com/ahmed/medical-ai-backend/pkg/utils"
)

// AITimingBreakdown captures inference latency metrics from the Python AI worker.
type AITimingBreakdown struct {
	YOLODetection float64 `json:"yolo_detection"`
	OCRReading    float64 `json:"ocr_reading"`
	DBMatching    float64 `json:"db_matching"`
	Total         float64 `json:"total"`
}

// AIExpiryResult mirrors the expiry block returned by scan_medicine_turbo.
type AIExpiryResult struct {
	ParsedDate    *string `json:"parsed_date"`
	IsExpired     *bool   `json:"is_expired,omitempty"`
	DaysRemaining *int    `json:"days_remaining,omitempty"`
	Status        string  `json:"status"`
}

// AIMedicineResult mirrors the medicine block returned by scan_medicine_turbo.
type AIMedicineResult struct {
	Status                  string                `json:"status"`
	Source                  string                `json:"source,omitempty"`
	MatchedFrom             string                `json:"matched_from,omitempty"`
	Confidence              float64               `json:"confidence,omitempty"`
	BrandName               string                `json:"brand_name,omitempty"`
	BrandNameAR             string                `json:"brand_name_ar,omitempty"`
	DosageForm              string                `json:"dosage_form,omitempty"`
	Manufacturer            string                `json:"manufacturer,omitempty"`
	DrugClass               string                `json:"drug_class,omitempty"`
	Route                   string                `json:"route,omitempty"`
	PriceEGP                *float64              `json:"price_egp,omitempty"`
	UsesAR                  string                `json:"uses_ar,omitempty"`
	Indications             string                `json:"indications,omitempty"`
	IndicationsAR           string                `json:"indications_ar,omitempty"`
	WarningsAR              string                `json:"warnings_ar,omitempty"`
	ClinicalReferenceSource string                `json:"clinical_reference_source,omitempty"`
	ActiveIngredients       []ActiveIngredient    `json:"active_ingredients,omitempty"`
	DosagesByAge            []Dosage              `json:"dosages_by_age,omitempty"`
	Dosages                 []Dosage              `json:"dosages,omitempty"`
	DosagesAR               []DosageAR            `json:"dosages_ar,omitempty"`
	Alternatives            []MedicineAlternative `json:"alternatives,omitempty"`
	EgAlternatives          []EgyptianAlternative `json:"eg_alternatives,omitempty"`
	Warnings                string                `json:"warnings,omitempty"`
	TranslationNote         string                `json:"translation_note,omitempty"`
	Disclaimer              string                `json:"disclaimer,omitempty"`
	OCRDetected             []string              `json:"ocr_detected,omitempty"`
	BestScore               float64               `json:"best_score,omitempty"`
}

// AIPredictResponse represents the full JSON payload from POST /internal/predict.
type AIPredictResponse struct {
	TimingBreakdownSec AITimingBreakdown `json:"timing_breakdown_sec"`
	Expiry             AIExpiryResult    `json:"expiry"`
	Medicine           AIMedicineResult  `json:"medicine"`
}

// ScanHistory represents a persisted row in the scan_history table.
type ScanHistory struct {
	ID                int64           `db:"id" json:"id"`
	UserID            int64           `db:"user_id" json:"user_id"`
	MedicineID        *int64          `db:"medicine_id" json:"medicine_id"`
	DetectedBrandName string          `db:"detected_brand_name" json:"detected_brand_name"`
	ExpiryDate        *string         `db:"expiry_date" json:"expiry_date"`
	IsExpired         bool            `db:"is_expired" json:"is_expired"`
	DaysRemaining     *int            `db:"days_remaining" json:"days_remaining"`
	Confidence        float64         `db:"confidence" json:"confidence"`
	ImageURL          *string         `db:"image_url" json:"image_url"`
	ScannedAt         time.Time       `db:"scanned_at" json:"scanned_at"`
	Medicine          *MedicineDetail `db:"-" json:"medicine,omitempty"`
}

// AnalyzeScanResponse is the unified response returned to mobile clients from POST /api/v1/scans/analyze.
type AnalyzeScanResponse struct {
	ScanID             int64             `json:"scan_id"`
	UserID             int64             `json:"user_id"`
	MedicineID         *int64            `json:"medicine_id"`
	Matched            bool              `json:"matched"`
	DetectedBrandName  string            `json:"detected_brand_name"`
	Confidence         float64           `json:"confidence"`
	Expiry             AIExpiryResult    `json:"expiry"`
	Medicine           *MedicineDetail   `json:"medicine,omitempty"`
	OCRDetected        []string          `json:"ocr_detected,omitempty"`
	ImageURL           *string           `json:"image_url"`
	TimingBreakdownSec AITimingBreakdown `json:"timing_breakdown_sec"`
	ScannedAt          time.Time         `json:"scanned_at"`
}

// ScanRepository defines persistence operations for user scan history and expiry alerts.
type ScanRepository interface {
	Create(ctx context.Context, scan *ScanHistory) error
	GetHistoryByUser(ctx context.Context, userID int64, limit, offset int) ([]ScanHistory, int64, error)
	GetExpiringSoonByUser(ctx context.Context, userID int64, withinDays int) ([]ScanHistory, error)
	GetByIDAndUser(ctx context.Context, id, userID int64) (*ScanHistory, error)
	DeleteByIDAndUser(ctx context.Context, id, userID int64) error
}

// AIClientService communicates with the Python AI inference microservice.
type AIClientService interface {
	Predict(ctx context.Context, frontImage *utils.ValidatedImage, sideImage *utils.ValidatedImage) (*AIPredictResponse, error)
	Health(ctx context.Context) error
}

// ScanService orchestrates image validation, AI inference, DB enrichment, and scan history storage.
type ScanService interface {
	Analyze(ctx context.Context, userID int64, frontImage *utils.ValidatedImage, sideImage *utils.ValidatedImage) (*AnalyzeScanResponse, error)
	GetHistory(ctx context.Context, userID int64, page, limit int) ([]ScanHistory, int64, error)
	GetExpiringSoon(ctx context.Context, userID int64, withinDays int) ([]ScanHistory, error)
	DeleteScan(ctx context.Context, id, userID int64) error
}

