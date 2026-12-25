# Medical AI Mobile App Backend

Production-grade **Go (Fiber v2)** REST API + **Python FastAPI** AI inference microservice built with Clean Architecture (`Handler -> Service -> Repository`) over the existing `medicines_pro.db` (36,514 medicines) and YOLOv11 + RapidOCR + RapidFuzz pipeline (`pipeline.py`).

## Architecture Overview

```text
backend/
├── cmd/api/main.go                 # Entrypoint, slog JSON logging, graceful shutdown, DI
├── internal/
│   ├── config/config.go            # Environment configuration loader
│   ├── domain/                     # Entities, DTOs, sentinel errors, repository/service interfaces
│   ├── repository/sqlite/          # Pure-Go SQLite3 (WAL + FKs + FTS5) & auto-migrations
│   ├── service/                    # Auth, Medicine, AI HTTP client, and Scan orchestration
│   └── delivery/http/              # Fiber v2 router, JWT & rate-limit middlewares, handlers
├── ai_worker/
│   ├── server.py                   # FastAPI wrapper around scan_medicine_turbo (pipeline.py)
│   ├── requirements.txt
│   └── Dockerfile
├── pkg/
│   ├── response/response.go        # Standardized JSON envelope
│   └── utils/image.go              # Multipart image MIME & 10MB validation
├── .env.example
├── Dockerfile
├── docker-compose.yml
└── go.mod
```

## Prerequisites (Local Development)

- **Go** 1.25+ (pure-Go SQLite via `modernc.org/sqlite`, no CGO/gcc required)
- **Python** 3.10+ (with `pipeline.py`, `best.onnx`, and `medicines_pro.db` in the parent directory `../`)

## Running Locally

### 1. Start the Python AI Microservice (Port `8001`)

From `backend/`:

```bash
pip install -r ai_worker/requirements.txt
uvicorn server:app --app-dir ai_worker --host 0.0.0.0 --port 8001
```

Or on Windows PowerShell:

```powershell
python -m uvicorn server:app --app-dir ai_worker --host 0.0.0.0 --port 8001
```

Verify the worker is ready:

```bash
curl http://localhost:8001/internal/health
```

### 2. Configure & Start the Go Backend (Port `8080`)

From `backend/`:

```bash
cp .env.example .env
# Edit .env and set a secure JWT_SECRET
go mod tidy
go run ./cmd/api
```

Verify health:

```bash
curl http://localhost:8080/health
```

## Running with Docker Compose

From `backend/`:

```bash
# Set JWT_SECRET in your shell or .env file
docker compose up --build -d
```

Both `ai_worker` (`8001`) and `api` (`8080`) share the parent directory (`../`) mounted at `/data` so `best.onnx`, `pipeline.py`, and `medicines_pro.db` (including SQLite WAL `-wal`/`-shm` files) work seamlessly.

## API Endpoints

All endpoints return a standardized JSON envelope:
`{ "success": bool, "message": string, "data": ..., "meta": ... }`

### Health
- `GET /health` — Checks SQLite connectivity and Python AI Worker availability.

### Authentication (`/api/v1/auth`)
- `POST /api/v1/auth/register` — Register a new user (`full_name`, `email`, `password`, optional `age_group`). Returns user + JWT access & refresh tokens.
- `POST /api/v1/auth/login` — Authenticate with `email` & `password`. Returns user + JWT tokens.
- `POST /api/v1/auth/refresh` — Exchange a `refresh_token` for a new token pair.
- `GET /api/v1/auth/me` *(Protected: `Authorization: Bearer <token>`)* — Fetch authenticated user profile.

### Medicines & Search (`/api/v1/medicines`)
- `GET /api/v1/medicines/search?q=panadol&page=1&limit=20` — Full-text search via `medicines_fts` (FTS5) with automatic `LIKE` fallback on `search_key`.
- `GET /api/v1/medicines/:id` — Full medicine details including `active_ingredients`, `dosages_by_age`, `warnings`, and top 5 `alternatives`.

### AI Scan & Cabinet (`/api/v1/scans` — Protected)
- `POST /api/v1/scans/analyze` *(Rate-limited)* — Accepts `multipart/form-data` with `front_image` (required, max 10MB JPEG/PNG/WEBP) and optional `side_image`. Runs inference via AI worker, enriches matched medicines from `medicines_pro.db`, persists to `scan_history`, and returns unified scan result.
- `GET /api/v1/scans/history?page=1&limit=20` — Paginated list of the user's scanned medicines.
- `GET /api/v1/scans/expiring-soon?days=30` — Returns user's scanned medicines that are expired or expiring within 30 days.
- `DELETE /api/v1/scans/history/:id` — Deletes a scan record owned by the authenticated user.

