package postgres

import (
	"strings"
	"testing"
)

func TestNewDBFailsFastWithoutURL(t *testing.T) {
	_, err := NewDB("", DefaultPoolConfig())
	if err == nil {
		t.Fatal("expected error when DATABASE_URL is empty, got nil")
	}
	if !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Fatalf("expected error mentioning DATABASE_URL, got: %v", err)
	}
}

func TestEnsureSSLMode(t *testing.T) {
	remote := "postgresql://postgres.ref:pass@aws-0-eu-central-1.pooler.supabase.com:6543/postgres"
	got := ensureSSLMode(remote)
	if !strings.Contains(got, "sslmode=require") {
		t.Fatalf("expected sslmode=require for remote Supabase URI, got: %s", got)
	}

	withSSL := remote + "?sslmode=verify-full"
	if got := ensureSSLMode(withSSL); got != withSSL {
		t.Fatalf("expected existing sslmode preserved, got: %s", got)
	}

	local := "postgresql://postgres:pass@localhost:5432/postgres"
	if got := ensureSSLMode(local); got != local {
		t.Fatalf("expected localhost URI unchanged, got: %s", got)
	}
}

func TestNormalizeSearchKey(t *testing.T) {
	got := normalizeSearchKey("  Panadol-Extra  500mg! ")
	if got != "panadolextra 500mg" {
		t.Fatalf("unexpected normalized search key: %q", got)
	}
}

