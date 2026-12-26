// Package testdb gives each test its own empty, migrated database.
package testdb

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"missioncontrol/internal/store"
)

const defaultURL = "postgres://amc:amc@127.0.0.1:55437/amc_test?sslmode=disable"

// URL makes a database and returns its address. The database name ends in _test, and the
// base database must too, so that a test never touches real data.
func URL(t testing.TB) string {
	t.Helper()
	base := os.Getenv("AMC_TEST_DATABASE_URL")
	if base == "" {
		base = defaultURL
	}
	u, err := url.Parse(base)
	if err != nil || !strings.HasSuffix(u.Path, "_test") {
		t.Fatal("AMC_TEST_DATABASE_URL must name a database that ends in _test")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		if os.Getenv("AMC_REQUIRE_DB") != "" {
			t.Fatalf("test database: %v", err)
		}
		t.Skip("no test database; run make test-db")
	}
	name := fmt.Sprintf("amc_%s_test", strings.ReplaceAll(uuid.NewString(), "-", "")[:16])
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
		admin.Close(ctx)
	})
	u.Path = "/" + name
	return u.String()
}

func Open(t testing.TB) *pgxpool.Pool {
	t.Helper()
	pool, err := store.Open(context.Background(), URL(t), 10)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := store.Migrate(context.Background(), pool); err != nil {
		t.Fatal(err)
	}
	return pool
}
