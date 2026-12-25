# Go Backend Architecture & Engineering Rules (Medical AI App)

## 1. Tech Stack & Core Libraries
- **Language:** Go 1.25+
- **Web Framework:** Fiber v2 (`github.com/gofiber/fiber/v2`)
- **Database:** SQLite3 (for local/embedded) & PostgreSQL-ready via `database/sql` + `sqlx` or `pgx/v5` (support reading existing `medicines_pro.db` seamlessly).
- **Auth:** JWT (Access + Refresh Tokens) with `golang-jwt/jwt/v5` and `bcrypt` password hashing.
- **Validation:** `github.com/go-playground/validator/v10` for strict struct validation.
- **Logging:** Structured JSON logging using Go standard `log/slog`.
- **Config:** Environment variables loaded via `github.com/spf13/viper` or `godotenv`.

## 2. Clean Architecture & Folder Structure
Strictly follow the Standard Go Project Layout with Clean Architecture separation (`Handler -> Service -> Repository`):
```text
backend/
├── cmd/
│   └── api/
│       └── main.go                 # Entry point, graceful shutdown, dependency injection
├── internal/
│   ├── config/
│   │   └── config.go               # Env configuration loader
│   ├── domain/
│   │   ├── user.go                 # User & Auth entities
│   │   ├── medicine.go             # Medicine, Ingredient, Dosage, Alternative entities
│   │   └── scan.go                 # ScanHistory & AI Inference response models
│   ├── repository/
│   │   ├── sqlite/
│   │   │   ├── db.go               # DB connection pool & PRAGMA WAL setup
│   │   │   ├── medicine_repo.go    # Queries for medicines_pro.db (FTS5 + Alternatives)
│   │   │   ├── user_repo.go        # User CRUD
│   │   │   └── scan_repo.go        # User scan history & expiry alerts CRUD
│   ├── service/
│   │   ├── auth_service.go         # Registration, login, token generation
│   │   ├── medicine_service.go     # Medicine search, details, alternatives logic
│   │   ├── ai_client_service.go    # HTTP client communicating with Python AI Worker
│   │   └── scan_service.go         # Orchestrates image upload -> AI -> DB match -> Save history
│   └── delivery/
│       └── http/
│           ├── middleware/
│           │   ├── auth.go         # JWT verification middleware
│           │   └── rate_limit.go   # Rate limiting for scan endpoints
│           ├── handler/
│           │   ├── auth_handler.go
│           │   ├── medicine_handler.go
│           │   └── scan_handler.go
│           └── router.go           # Route grouping (/api/v1/...)
├── ai_worker/                      # Python FastAPI wrapper around existing pipeline.py
│   ├── server.py
│   └── requirements.txt
├── pkg/
│   ├── response/
│   │   └── response.go             # Standardized JSON API response wrapper
│   └── utils/
│       └── image.go                # File validation (MIME type, max size 10MB)
├── .env.example
├── docker-compose.yml
└── go.mod