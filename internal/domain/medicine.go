package domain

import "context"

// Medicine represents a record in the medicines table.
type Medicine struct {
	ID           int64  `db:"id" json:"id"`
	BrandName    string `db:"brand_name" json:"brand_name"`
	SearchKey    string `db:"search_key" json:"search_key"`
	DosageForm   string `db:"dosage_form" json:"dosage_form"`
	Route        string `db:"route" json:"route"`
	Manufacturer string `db:"manufacturer" json:"manufacturer"`
	Indications  string `db:"indications" json:"indications"`
	Warnings     string `db:"warnings" json:"warnings"`
	Source       string `db:"source" json:"source"`
	CreatedAt    string `db:"created_at" json:"created_at"`
}

// ActiveIngredient represents an active pharmaceutical ingredient and its strength.
type ActiveIngredient struct {
	ID             int64  `db:"id" json:"id,omitempty"`
	Name           string `db:"name" json:"name"`
	NormalizedName string `db:"normalized_name" json:"normalized_name,omitempty"`
	Strength       string `db:"strength" json:"strength"`
}

// Dosage represents age-specific dosage instructions for a medicine.
type Dosage struct {
	ID             int64  `db:"id" json:"id,omitempty"`
	MedicineID     int64  `db:"medicine_id" json:"medicine_id,omitempty"`
	AgeCategory    string `db:"age_category" json:"age_category"`
	AgeDescription string `db:"age_description" json:"age_description"`
	Instruction    string `db:"instruction" json:"instruction"`
	MaxDailyDose   string `db:"max_daily_dose" json:"max_daily_dose"`
}

// MedicineAlternative represents an alternative medicine sharing an active ingredient.
type MedicineAlternative struct {
	ID           int64  `db:"id" json:"id,omitempty"`
	BrandName    string `db:"brand_name" json:"brand_name"`
	DosageForm   string `db:"dosage_form" json:"dosage_form"`
	Route        string `db:"route" json:"route,omitempty"`
	Manufacturer string `db:"manufacturer" json:"manufacturer,omitempty"`
}

// MedicineSearchItem represents a compact medicine record returned in search results.
type MedicineSearchItem struct {
	ID              int64  `db:"id" json:"id"`
	BrandName       string `db:"brand_name" json:"brand_name"`
	DosageForm      string `db:"dosage_form" json:"dosage_form"`
	Route           string `db:"route" json:"route"`
	Manufacturer    string `db:"manufacturer" json:"manufacturer"`
	IngredientsText string `db:"ingredients_text" json:"ingredients_text"`
}

// EgyptianAlternative represents an Egyptian drug sharing the same active ingredient(s).
type EgyptianAlternative struct {
	TradeNameEN      string   `json:"trade_name_en"`
	TradeNameAR      string   `json:"trade_name_ar,omitempty"`
	Manufacturer     string   `json:"manufacturer,omitempty"`
	PriceEGP         *float64 `json:"price_egp"`
	ActiveIngredient string   `json:"active_ingredient,omitempty"`
}

// DosageAR holds an Arabic-translated dosage entry.
type DosageAR struct {
	AgeCategory      string `json:"age_category"`
	AgeGroupAR       string `json:"age_group_ar"`
	AgeDescription   string `json:"age_description,omitempty"`
	AgeDescriptionAR string `json:"age_description_ar,omitempty"`
	InstructionsAR   string `json:"instructions_ar"`
	MaxDailyAR       string `json:"max_daily_ar,omitempty"`
}

// MedicineDetail holds complete medicine information including ingredients, dosages, and alternatives.
type MedicineDetail struct {
	Medicine
	BrandNameAR             string                `json:"brand_name_ar,omitempty"`
	DrugClass               string                `json:"drug_class,omitempty"`
	PriceEGP                *float64              `json:"price_egp,omitempty"`
	UsesAR                  string                `json:"uses_ar,omitempty"`
	IndicationsAR           string                `json:"indications_ar,omitempty"`
	WarningsAR              string                `json:"warnings_ar,omitempty"`
	ClinicalReferenceSource string                `json:"clinical_reference_source,omitempty"`
	ActiveIngredients       []ActiveIngredient    `json:"active_ingredients"`
	DosagesByAge            []Dosage              `json:"dosages_by_age"`
	Dosages                 []Dosage              `json:"dosages,omitempty"`
	DosagesAR               []DosageAR            `json:"dosages_ar,omitempty"`
	Alternatives            []MedicineAlternative `json:"alternatives"`
	EgAlternatives          []EgyptianAlternative `json:"eg_alternatives,omitempty"`
	TranslationNote         string                `json:"translation_note,omitempty"`
	Disclaimer              string                `json:"disclaimer,omitempty"`
}

// MedicineRepository defines read-only queries against medicines_pro.db.
type MedicineRepository interface {
	Search(ctx context.Context, query string, limit, offset int) ([]MedicineSearchItem, int64, error)
	GetByID(ctx context.Context, id int64) (*MedicineDetail, error)
	FindByBrandAndForm(ctx context.Context, brandName, dosageForm string) (*MedicineDetail, error)
}

// MedicineService defines medicine search and detail retrieval operations.
type MedicineService interface {
	Search(ctx context.Context, query string, page, limit int) ([]MedicineSearchItem, int64, error)
	GetByID(ctx context.Context, id int64) (*MedicineDetail, error)
}

