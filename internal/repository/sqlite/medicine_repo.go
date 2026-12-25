package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/ahmed/medical-ai-backend/internal/domain"
	"github.com/jmoiron/sqlx"
)

type medicineRepository struct {
	db *sqlx.DB
}

// NewMedicineRepository creates a SQLite-backed MedicineRepository.
func NewMedicineRepository(db *sqlx.DB) domain.MedicineRepository {
	return &medicineRepository{db: db}
}

func (r *medicineRepository) Search(ctx context.Context, query string, limit, offset int) ([]domain.MedicineSearchItem, int64, error) {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return []domain.MedicineSearchItem{}, 0, nil
	}

	if ftsQuery := buildFTSQuery(trimmed); ftsQuery != "" {
		items, total, err := r.searchFTS(ctx, ftsQuery, limit, offset)
		if err == nil && total > 0 {
			return items, total, nil
		}
	}

	return r.searchLikeFallback(ctx, trimmed, limit, offset)
}

func (r *medicineRepository) searchFTS(ctx context.Context, ftsQuery string, limit, offset int) ([]domain.MedicineSearchItem, int64, error) {
	var total int64
	countSQL := `
		SELECT COUNT(*)
		FROM medicines_fts
		WHERE medicines_fts MATCH ?`
	if err := r.db.GetContext(ctx, &total, countSQL, ftsQuery); err != nil {
		return nil, 0, err
	}
	if total == 0 {
		return []domain.MedicineSearchItem{}, 0, nil
	}

	querySQL := `
		SELECT m.id, m.brand_name, COALESCE(m.dosage_form, '') AS dosage_form,
		       COALESCE(m.route, '') AS route, COALESCE(m.manufacturer, '') AS manufacturer,
		       COALESCE(f.ingredients_text, '') AS ingredients_text
		FROM medicines_fts f
		JOIN medicines m ON m.id = f.medicine_id
		WHERE medicines_fts MATCH ?
		ORDER BY rank
		LIMIT ? OFFSET ?`

	items := make([]domain.MedicineSearchItem, 0, limit)
	if err := r.db.SelectContext(ctx, &items, querySQL, ftsQuery, limit, offset); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func (r *medicineRepository) searchLikeFallback(ctx context.Context, query string, limit, offset int) ([]domain.MedicineSearchItem, int64, error) {
	norm := normalizeSearchKey(query)
	if norm == "" {
		return []domain.MedicineSearchItem{}, 0, nil
	}
	containsPattern := "%" + norm + "%"
	prefixPattern := norm + "%"

	var total int64
	countSQL := `SELECT COUNT(*) FROM medicines WHERE search_key LIKE ?`
	if err := r.db.GetContext(ctx, &total, countSQL, containsPattern); err != nil {
		return nil, 0, fmt.Errorf("failed counting medicine search results: %w", err)
	}
	if total == 0 {
		return []domain.MedicineSearchItem{}, 0, nil
	}

	querySQL := `
		SELECT m.id, m.brand_name, COALESCE(m.dosage_form, '') AS dosage_form,
		       COALESCE(m.route, '') AS route, COALESCE(m.manufacturer, '') AS manufacturer,
		       COALESCE((
		           SELECT GROUP_CONCAT(ai.name, ', ')
		           FROM active_ingredients ai
		           JOIN medicine_ingredients mi ON ai.id = mi.ingredient_id
		           WHERE mi.medicine_id = m.id
		       ), '') AS ingredients_text
		FROM medicines m
		WHERE m.search_key LIKE ?
		ORDER BY CASE WHEN m.search_key LIKE ? THEN 0 ELSE 1 END, LENGTH(m.brand_name) ASC
		LIMIT ? OFFSET ?`

	items := make([]domain.MedicineSearchItem, 0, limit)
	if err := r.db.SelectContext(ctx, &items, querySQL, containsPattern, prefixPattern, limit, offset); err != nil {
		return nil, 0, fmt.Errorf("failed searching medicines with LIKE fallback: %w", err)
	}
	return items, total, nil
}

func (r *medicineRepository) GetByID(ctx context.Context, id int64) (*domain.MedicineDetail, error) {
	var med domain.Medicine
	medSQL := `
		SELECT id, brand_name, search_key,
		       COALESCE(dosage_form, '') AS dosage_form,
		       COALESCE(route, '') AS route,
		       COALESCE(manufacturer, '') AS manufacturer,
		       COALESCE(indications, '') AS indications,
		       COALESCE(warnings, '') AS warnings,
		       COALESCE(source, '') AS source,
		       COALESCE(created_at, '') AS created_at
		FROM medicines
		WHERE id = ?`
	if err := r.db.GetContext(ctx, &med, medSQL, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrNotFound
		}
		return nil, fmt.Errorf("failed fetching medicine by id: %w", err)
	}

	ingredients := make([]domain.ActiveIngredient, 0)
	ingSQL := `
		SELECT ai.id, ai.name, ai.normalized_name, COALESCE(mi.strength, '') AS strength
		FROM active_ingredients ai
		JOIN medicine_ingredients mi ON ai.id = mi.ingredient_id
		WHERE mi.medicine_id = ?
		ORDER BY ai.id ASC`
	if err := r.db.SelectContext(ctx, &ingredients, ingSQL, id); err != nil {
		return nil, fmt.Errorf("failed fetching active ingredients: %w", err)
	}

	dosages := make([]domain.Dosage, 0)
	dosageSQL := `
		SELECT id, medicine_id, age_category, COALESCE(age_description, '') AS age_description,
		       instruction, COALESCE(max_daily_dose, '') AS max_daily_dose
		FROM dosages
		WHERE medicine_id = ?
		ORDER BY id ASC`
	if err := r.db.SelectContext(ctx, &dosages, dosageSQL, id); err != nil {
		return nil, fmt.Errorf("failed fetching dosages: %w", err)
	}

	alternatives := make([]domain.MedicineAlternative, 0)
	if len(ingredients) > 0 {
		ingIDs := make([]int64, len(ingredients))
		for i, ing := range ingredients {
			ingIDs[i] = ing.ID
		}
		altBaseSQL := `
			SELECT DISTINCT m.id, m.brand_name, COALESCE(m.dosage_form, '') AS dosage_form,
			       COALESCE(m.route, '') AS route, COALESCE(m.manufacturer, '') AS manufacturer
			FROM medicines m
			JOIN medicine_ingredients mi ON m.id = mi.medicine_id
			WHERE mi.ingredient_id IN (?) AND m.id != ?
			LIMIT 5`
		altQuery, args, err := sqlx.In(altBaseSQL, ingIDs, id)
		if err != nil {
			return nil, fmt.Errorf("failed building alternatives query: %w", err)
		}
		altQuery = r.db.Rebind(altQuery)
		if err := r.db.SelectContext(ctx, &alternatives, altQuery, args...); err != nil {
			return nil, fmt.Errorf("failed fetching alternatives: %w", err)
		}
	}

	return &domain.MedicineDetail{
		Medicine:          med,
		ActiveIngredients: ingredients,
		DosagesByAge:      dosages,
		Alternatives:      alternatives,
	}, nil
}

func (r *medicineRepository) FindByBrandAndForm(ctx context.Context, brandName, dosageForm string) (*domain.MedicineDetail, error) {
	brand := strings.TrimSpace(brandName)
	if brand == "" {
		return nil, domain.ErrNotFound
	}

	var medID int64
	if strings.TrimSpace(dosageForm) != "" {
		err := r.db.GetContext(
			ctx,
			&medID,
			`SELECT id FROM medicines WHERE LOWER(brand_name) = LOWER(?) AND LOWER(dosage_form) = LOWER(?) LIMIT 1`,
			brand,
			strings.TrimSpace(dosageForm),
		)
		if err == nil {
			return r.GetByID(ctx, medID)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("failed querying medicine by brand and form: %w", err)
		}
	}

	err := r.db.GetContext(
		ctx,
		&medID,
		`SELECT id FROM medicines WHERE LOWER(brand_name) = LOWER(?) LIMIT 1`,
		brand,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrNotFound
		}
		return nil, fmt.Errorf("failed querying medicine by brand: %w", err)
	}
	return r.GetByID(ctx, medID)
}

// buildFTSQuery sanitizes user input into safe FTS5 prefix tokens (e.g., "panadol"* "500"*).
func buildFTSQuery(input string) string {
	fields := strings.FieldsFunc(strings.ToLower(input), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	if len(fields) == 0 {
		return ""
	}
	tokens := make([]string, 0, len(fields))
	for _, f := range fields {
		if f != "" {
			tokens = append(tokens, `"`+f+`"*`)
		}
	}
	return strings.Join(tokens, " ")
}

func normalizeSearchKey(input string) string {
	var b strings.Builder
	lastSpace := true
	for _, r := range strings.ToLower(strings.TrimSpace(input)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastSpace = false
		} else if unicode.IsSpace(r) && !lastSpace {
			b.WriteRune(' ')
			lastSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

