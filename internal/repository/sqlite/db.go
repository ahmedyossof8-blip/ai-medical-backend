package sqlite

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/jmoiron/sqlx"
	_ "modernc.org/sqlite"
)

// NewDB opens a SQLite connection to medicines_pro.db with WAL mode and foreign keys enabled,
// and runs auto-migrations for user and scan history tables without modifying medicine tables.
func NewDB(dbPath string) (*sqlx.DB, error) {
	dsn := buildSQLiteDSN(dbPath)
	db, err := sqlx.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to open sqlite database: %w", err)
	}

	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(4)

	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("failed to ping sqlite database: %w", err)
	}

	if _, err := db.Exec(`PRAGMA journal_mode=WAL;`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("failed to enable WAL mode: %w", err)
	}
	if _, err := db.Exec(`PRAGMA foreign_keys=ON;`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("failed to enable foreign keys: %w", err)
	}

	if err := migrate(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("failed to run database migrations: %w", err)
	}

	return db, nil
}

func buildSQLiteDSN(dbPath string) string {
	params := url.Values{}
	params.Add("_pragma", "journal_mode(WAL)")
	params.Add("_pragma", "foreign_keys(ON)")
	params.Add("_pragma", "busy_timeout(5000)")

	if strings.Contains(dbPath, "?") {
		return dbPath + "&" + params.Encode()
	}
	return dbPath + "?" + params.Encode()
}

func migrate(db *sqlx.DB) error {
	schema := `
	CREATE TABLE IF NOT EXISTS users (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		full_name TEXT NOT NULL,
		email TEXT NOT NULL UNIQUE,
		password_hash TEXT NOT NULL,
		age_group TEXT NOT NULL DEFAULT 'Adults',
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS scan_history (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL,
		medicine_id INTEGER,
		detected_brand_name TEXT NOT NULL,
		expiry_date TEXT,
		is_expired BOOLEAN NOT NULL DEFAULT 0,
		days_remaining INTEGER,
		confidence REAL NOT NULL DEFAULT 0,
		image_url TEXT,
		scanned_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
		FOREIGN KEY (medicine_id) REFERENCES medicines(id) ON DELETE SET NULL
	);

	CREATE INDEX IF NOT EXISTS idx_scan_history_user_id ON scan_history(user_id);
	CREATE INDEX IF NOT EXISTS idx_scan_history_scanned_at ON scan_history(scanned_at DESC);
	`
	if _, err := db.Exec(schema); err != nil {
		return err
	}
	return nil
}

