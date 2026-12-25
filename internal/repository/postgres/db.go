package postgres

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
)

type PoolConfig struct {
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
	ConnMaxIdleTime time.Duration
}

func DefaultPoolConfig() PoolConfig {
	return PoolConfig{
		MaxOpenConns:    10,
		MaxIdleConns:    5,
		ConnMaxLifetime: 30 * time.Minute,
		ConnMaxIdleTime: 5 * time.Minute,
	}
}

func NewDB(databaseURL string, pool PoolConfig) (*sqlx.DB, error) {
	trimmed := strings.TrimSpace(databaseURL)
	if trimmed == "" {
		return nil, fmt.Errorf("DATABASE_URL is required to connect to Supabase PostgreSQL")
	}

	dsn := ensureSSLMode(trimmed)
	connCfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("failed parsing DATABASE_URL: %w", err)
	}

	// Simple protocol avoids prepared-statement conflicts with Supabase Transaction Pooler (PgBouncer :6543).
	connCfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol

	sqlDB := stdlib.OpenDB(*connCfg)
	sqlDB.SetMaxOpenConns(pool.MaxOpenConns)
	sqlDB.SetMaxIdleConns(pool.MaxIdleConns)
	sqlDB.SetConnMaxLifetime(pool.ConnMaxLifetime)
	sqlDB.SetConnMaxIdleTime(pool.ConnMaxIdleTime)

	db := sqlx.NewDb(sqlDB, "pgx")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("failed pinging Supabase PostgreSQL: %w", err)
	}

	return db, nil
}

func ensureSSLMode(rawDSN string) string {
	lower := strings.ToLower(rawDSN)
	if strings.Contains(lower, "localhost") || strings.Contains(lower, "127.0.0.1") || strings.Contains(lower, "sslmode=") {
		return rawDSN
	}

	parsed, err := url.Parse(rawDSN)
	if err != nil {
		sep := "&"
		if !strings.Contains(rawDSN, "?") {
			sep = "?"
		}
		return rawDSN + sep + "sslmode=require"
	}
	q := parsed.Query()
	q.Set("sslmode", "require")
	parsed.RawQuery = q.Encode()
	return parsed.String()
}

