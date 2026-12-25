package http_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/ahmed/medical-ai-backend/internal/config"
	httpdelivery "github.com/ahmed/medical-ai-backend/internal/delivery/http"
	"github.com/ahmed/medical-ai-backend/internal/delivery/http/handler"
	"github.com/ahmed/medical-ai-backend/internal/repository/sqlite"
	"github.com/ahmed/medical-ai-backend/internal/service"
	"github.com/gofiber/fiber/v2"
	"github.com/jmoiron/sqlx"
)

func setupTestServer(t *testing.T, aiServerURL string) (*fiber.App, *sqlx.DB) {
	t.Helper()

	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_medicines.db")

	rawDB, err := sqlx.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("failed opening raw sqlite db: %v", err)
	}

	seedSchema := `
	PRAGMA foreign_keys = ON;
	CREATE TABLE active_ingredients (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL UNIQUE,
		normalized_name TEXT NOT NULL UNIQUE
	);
	CREATE TABLE medicines (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		brand_name TEXT NOT NULL,
		search_key TEXT NOT NULL UNIQUE,
		dosage_form TEXT,
		route TEXT,
		manufacturer TEXT,
		indications TEXT,
		warnings TEXT,
		source TEXT DEFAULT 'OpenFDA',
		created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
	);
	CREATE TABLE medicine_ingredients (
		medicine_id INTEGER NOT NULL,
		ingredient_id INTEGER NOT NULL,
		strength TEXT,
		PRIMARY KEY (medicine_id, ingredient_id),
		FOREIGN KEY (medicine_id) REFERENCES medicines(id) ON DELETE CASCADE,
		FOREIGN KEY (ingredient_id) REFERENCES active_ingredients(id) ON DELETE CASCADE
	);
	CREATE TABLE dosages (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		medicine_id INTEGER NOT NULL,
		age_category TEXT NOT NULL,
		age_description TEXT,
		instruction TEXT NOT NULL,
		max_daily_dose TEXT,
		FOREIGN KEY (medicine_id) REFERENCES medicines(id) ON DELETE CASCADE
	);
	CREATE VIRTUAL TABLE medicines_fts USING fts5(
		medicine_id UNINDEXED,
		brand_name,
		ingredients_text
	);

	INSERT INTO active_ingredients (id, name, normalized_name) VALUES (1, 'Paracetamol', 'paracetamol');
	INSERT INTO medicines (id, brand_name, search_key, dosage_form, route, manufacturer, indications, warnings)
	VALUES
		(1, 'Panadol Extra', 'panadol extra', 'Tablet', 'Oral', 'GSK', 'Pain relief', 'Do not exceed 8 tablets'),
		(2, 'Adol 500mg', 'adol 500mg', 'Tablet', 'Oral', 'Julphar', 'Fever relief', 'Keep out of reach of children');
	INSERT INTO medicine_ingredients (medicine_id, ingredient_id, strength) VALUES (1, 1, '500mg'), (2, 1, '500mg');
	INSERT INTO dosages (medicine_id, age_category, age_description, instruction, max_daily_dose)
	VALUES (1, 'Adults', '12+ years', 'Take 1-2 tablets every 6 hours', '4000mg');
	INSERT INTO medicines_fts (medicine_id, brand_name, ingredients_text)
	VALUES (1, 'Panadol Extra', 'Paracetamol'), (2, 'Adol 500mg', 'Paracetamol');
	`
	if _, err := rawDB.Exec(seedSchema); err != nil {
		t.Fatalf("failed seeding test medicine schema: %v", err)
	}
	_ = rawDB.Close()

	db, err := sqlite.NewDB(dbPath)
	if err != nil {
		t.Fatalf("sqlite.NewDB failed: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	cfg := &config.Config{
		AppEnv:           "test",
		Port:             "8080",
		DBPath:           dbPath,
		JWTSecret:        "test-secret-key-at-least-32-chars-long",
		JWTAccessTTL:     time.Hour,
		JWTRefreshTTL:    24 * time.Hour,
		AIWorkerURL:      aiServerURL,
		AIWorkerTimeout:  5 * time.Second,
		UploadDir:        filepath.Join(tmpDir, "uploads"),
		RateLimitMax:     50,
		RateLimitWindow:  time.Minute,
		CORSAllowOrigins: "*",
	}

	userRepo := sqlite.NewUserRepository(db)
	medicineRepo := sqlite.NewMedicineRepository(db)
	scanRepo := sqlite.NewScanRepository(db)

	authService := service.NewAuthService(userRepo, cfg.JWTSecret, cfg.JWTAccessTTL, cfg.JWTRefreshTTL)
	medicineService := service.NewMedicineService(medicineRepo)
	aiClient := service.NewAIClientService(cfg.AIWorkerURL, cfg.AIWorkerTimeout)
	scanService := service.NewScanService(scanRepo, medicineRepo, aiClient, cfg.UploadDir)

	app := fiber.New()
	httpdelivery.SetupRouter(app, httpdelivery.RouterDeps{
		Config:          cfg,
		DB:              db,
		AIClient:        aiClient,
		AuthHandler:     handler.NewAuthHandler(authService),
		MedicineHandler: handler.NewMedicineHandler(medicineService),
		ScanHandler:     handler.NewScanHandler(scanService),
	})

	return app, db
}

func TestEndToEndBackendFlows(t *testing.T) {
	mockAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/internal/health":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case "/internal/predict":
			if err := r.ParseMultipartForm(10 << 20); err != nil {
				http.Error(w, "bad multipart", http.StatusBadRequest)
				return
			}
			if _, _, err := r.FormFile("front_image"); err != nil {
				http.Error(w, "missing front_image", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"timing_breakdown_sec": {"yolo_detection": 0.1, "ocr_reading": 0.2, "db_matching": 0.05, "total": 0.35},
				"expiry": {"parsed_date": "12/2026", "is_expired": false, "days_remaining": 15, "status": "expiring soon"},
				"medicine": {"status": "matched", "matched_from": "Panadol", "confidence": 96.5, "brand_name": "Panadol Extra", "dosage_form": "Tablet"}
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockAI.Close()

	app, _ := setupTestServer(t, mockAI.URL)

	// 1. Register user
	regBody := `{"full_name":"Dr. Test","email":"test@example.com","password":"password123","age_group":"Adults"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/register", bytes.NewBufferString(regBody))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("register request failed: %v", err)
	}
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d", resp.StatusCode)
	}

	var regEnvelope struct {
		Success bool `json:"success"`
		Data    struct {
			Tokens struct {
				AccessToken string `json:"access_token"`
			} `json:"tokens"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&regEnvelope); err != nil {
		t.Fatalf("decode register failed: %v", err)
	}
	token := regEnvelope.Data.Tokens.AccessToken
	if token == "" {
		t.Fatal("expected non-empty access token")
	}

	// 2. GET /auth/me
	meReq := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	meReq.Header.Set("Authorization", "Bearer "+token)
	meResp, err := app.Test(meReq)
	if err != nil || meResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /auth/me, got %v / %d", err, meResp.StatusCode)
	}

	// 3. Medicine Search (FTS5) + LIKE fallback + GetByID
	searchReq := httptest.NewRequest(http.MethodGet, "/api/v1/medicines/search?q=panad", nil)
	searchResp, err := app.Test(searchReq)
	if err != nil || searchResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on search, got %v / %d", err, searchResp.StatusCode)
	}
	var searchEnv struct {
		Data []struct {
			ID int64 `json:"id"`
		} `json:"data"`
	}
	_ = json.NewDecoder(searchResp.Body).Decode(&searchEnv)
	if len(searchEnv.Data) == 0 || searchEnv.Data[0].ID != 1 {
		t.Fatalf("expected Panadol Extra (id 1) from FTS5 search, got %+v", searchEnv.Data)
	}

	// Substring fallback test ("nadol" won't match FTS prefix, triggers LIKE %nadol%)
	likeReq := httptest.NewRequest(http.MethodGet, "/api/v1/medicines/search?q=nadol", nil)
	likeResp, err := app.Test(likeReq)
	if err != nil || likeResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on LIKE fallback search, got %v / %d", err, likeResp.StatusCode)
	}
	var likeEnv struct {
		Data []struct {
			ID int64 `json:"id"`
		} `json:"data"`
	}
	_ = json.NewDecoder(likeResp.Body).Decode(&likeEnv)
	if len(likeEnv.Data) == 0 || likeEnv.Data[0].ID != 1 {
		t.Fatalf("expected Panadol Extra (id 1) from LIKE fallback, got %+v", likeEnv.Data)
	}

	// GetByID with alternatives
	detailReq := httptest.NewRequest(http.MethodGet, "/api/v1/medicines/1", nil)
	detailResp, err := app.Test(detailReq)
	if err != nil || detailResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on medicine detail, got %v / %d", err, detailResp.StatusCode)
	}
	var detailEnv struct {
		Data struct {
			Alternatives []struct {
				ID int64 `json:"id"`
			} `json:"alternatives"`
		} `json:"data"`
	}
	_ = json.NewDecoder(detailResp.Body).Decode(&detailEnv)
	if len(detailEnv.Data.Alternatives) != 1 || detailEnv.Data.Alternatives[0].ID != 2 {
		t.Fatalf("expected alternative id 2, got %+v", detailEnv.Data.Alternatives)
	}

	// 4. POST /scans/analyze with minimal valid PNG bytes
	pngBytes := []byte{
		0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
		0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1F, 0x15, 0xC4, 0x89,
	}
	var mpBuf bytes.Buffer
	mpWriter := multipart.NewWriter(&mpBuf)
	part, err := mpWriter.CreateFormFile("front_image", "box.png")
	if err != nil {
		t.Fatalf("failed creating form file: %v", err)
	}
	_, _ = part.Write(pngBytes)
	_ = mpWriter.Close()

	scanReq := httptest.NewRequest(http.MethodPost, "/api/v1/scans/analyze", &mpBuf)
	scanReq.Header.Set("Authorization", "Bearer "+token)
	scanReq.Header.Set("Content-Type", mpWriter.FormDataContentType())
	scanResp, err := app.Test(scanReq, 10000)
	if err != nil {
		t.Fatalf("analyze request failed: %v", err)
	}
	if scanResp.StatusCode != http.StatusCreated {
		bodyBytes, _ := io.ReadAll(scanResp.Body)
		t.Fatalf("expected 201 Created on analyze, got %d: %s", scanResp.StatusCode, string(bodyBytes))
	}

	var scanEnv struct {
		Data struct {
			ScanID  int64 `json:"scan_id"`
			Matched bool  `json:"matched"`
		} `json:"data"`
	}
	_ = json.NewDecoder(scanResp.Body).Decode(&scanEnv)
	if !scanEnv.Data.Matched || scanEnv.Data.ScanID == 0 {
		t.Fatalf("expected matched scan with id, got %+v", scanEnv.Data)
	}

	// 5. GET /scans/history & GET /scans/expiring-soon & DELETE /scans/history/:id
	histReq := httptest.NewRequest(http.MethodGet, "/api/v1/scans/history", nil)
	histReq.Header.Set("Authorization", "Bearer "+token)
	histResp, _ := app.Test(histReq)
	if histResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on history, got %d", histResp.StatusCode)
	}

	expReq := httptest.NewRequest(http.MethodGet, "/api/v1/scans/expiring-soon", nil)
	expReq.Header.Set("Authorization", "Bearer "+token)
	expResp, _ := app.Test(expReq)
	if expResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on expiring-soon, got %d", expResp.StatusCode)
	}
	var expEnv struct {
		Data []struct {
			ID int64 `json:"id"`
		} `json:"data"`
	}
	_ = json.NewDecoder(expResp.Body).Decode(&expEnv)
	if len(expEnv.Data) != 1 {
		t.Fatalf("expected 1 expiring scan, got %d", len(expEnv.Data))
	}

	delReq := httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/api/v1/scans/history/%d", scanEnv.Data.ScanID), nil)
	delReq.Header.Set("Authorization", "Bearer "+token)
	delResp, _ := app.Test(delReq)
	if delResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on delete history, got %d", delResp.StatusCode)
	}
}

