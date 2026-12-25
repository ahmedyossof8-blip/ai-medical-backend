package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/ahmed/medical-ai-backend/internal/domain"
	"github.com/jmoiron/sqlx"
)

type scanRepository struct {
	db *sqlx.DB
}

// NewScanRepository creates a SQLite-backed ScanRepository.
func NewScanRepository(db *sqlx.DB) domain.ScanRepository {
	return &scanRepository{db: db}
}

func (r *scanRepository) Create(ctx context.Context, scan *domain.ScanHistory) error {
	query := `
		INSERT INTO scan_history (
			user_id, medicine_id, detected_brand_name, expiry_date,
			is_expired, days_remaining, confidence, image_url
		)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		RETURNING id, scanned_at`

	err := r.db.QueryRowxContext(
		ctx,
		query,
		scan.UserID,
		scan.MedicineID,
		scan.DetectedBrandName,
		scan.ExpiryDate,
		scan.IsExpired,
		scan.DaysRemaining,
		scan.Confidence,
		scan.ImageURL,
	).Scan(&scan.ID, &scan.ScannedAt)
	if err != nil {
		return fmt.Errorf("failed saving scan history: %w", err)
	}
	return nil
}

func (r *scanRepository) GetHistoryByUser(ctx context.Context, userID int64, limit, offset int) ([]domain.ScanHistory, int64, error) {
	var total int64
	if err := r.db.GetContext(ctx, &total, `SELECT COUNT(*) FROM scan_history WHERE user_id = ?`, userID); err != nil {
		return nil, 0, fmt.Errorf("failed counting scan history: %w", err)
	}
	if total == 0 {
		return []domain.ScanHistory{}, 0, nil
	}

	query := `
		SELECT id, user_id, medicine_id, detected_brand_name, expiry_date,
		       is_expired, days_remaining, confidence, image_url, scanned_at
		FROM scan_history
		WHERE user_id = ?
		ORDER BY scanned_at DESC, id DESC
		LIMIT ? OFFSET ?`

	items := make([]domain.ScanHistory, 0, limit)
	if err := r.db.SelectContext(ctx, &items, query, userID, limit, offset); err != nil {
		return nil, 0, fmt.Errorf("failed fetching scan history: %w", err)
	}
	return items, total, nil
}

func (r *scanRepository) GetExpiringSoonByUser(ctx context.Context, userID int64, withinDays int) ([]domain.ScanHistory, error) {
	query := `
		SELECT id, user_id, medicine_id, detected_brand_name, expiry_date,
		       is_expired, days_remaining, confidence, image_url, scanned_at
		FROM scan_history
		WHERE user_id = ?
		  AND (is_expired = 1 OR (days_remaining IS NOT NULL AND days_remaining <= ?))
		ORDER BY is_expired DESC, COALESCE(days_remaining, 0) ASC, scanned_at DESC`

	items := make([]domain.ScanHistory, 0)
	if err := r.db.SelectContext(ctx, &items, query, userID, withinDays); err != nil {
		return nil, fmt.Errorf("failed fetching expiring scans: %w", err)
	}
	return items, nil
}

func (r *scanRepository) GetByIDAndUser(ctx context.Context, id, userID int64) (*domain.ScanHistory, error) {
	var item domain.ScanHistory
	query := `
		SELECT id, user_id, medicine_id, detected_brand_name, expiry_date,
		       is_expired, days_remaining, confidence, image_url, scanned_at
		FROM scan_history
		WHERE id = ? AND user_id = ?
		LIMIT 1`
	if err := r.db.GetContext(ctx, &item, query, id, userID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrNotFound
		}
		return nil, fmt.Errorf("failed fetching scan record: %w", err)
	}
	return &item, nil
}

func (r *scanRepository) DeleteByIDAndUser(ctx context.Context, id, userID int64) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM scan_history WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return fmt.Errorf("failed deleting scan history: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed reading affected rows: %w", err)
	}
	if rows == 0 {
		return domain.ErrNotFound
	}
	return nil
}

