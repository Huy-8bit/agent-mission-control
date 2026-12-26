package store_test

import (
	"context"
	"strings"
	"testing"

	"missioncontrol/internal/store"
	"missioncontrol/internal/testdb"
)

func TestMigrate(t *testing.T) {
	ctx := context.Background()
	pool := testdb.Open(t)
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM task_transitions`).Scan(&n); err != nil || n == 0 {
		t.Fatalf("%d transitions, %v", n, err)
	}
	if v, err := store.Migrate(ctx, pool); err != nil || v < 1 {
		t.Errorf("second run: %d %v", v, err)
	}
	var again int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM task_transitions`).Scan(&again)
	if again != n {
		t.Errorf("%d transitions after a second run, %d before", again, n)
	}
	if _, err := pool.Exec(ctx, `UPDATE schema_migrations SET hash = 'x' WHERE version = 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Migrate(ctx, pool); err == nil || !strings.Contains(err.Error(), "changed after") {
		t.Errorf("a changed migration is accepted: %v", err)
	}
}

func TestOneServer(t *testing.T) {
	ctx := context.Background()
	pool := testdb.Open(t)
	release, err := store.LockServer(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.LockServer(ctx, pool); err == nil {
		t.Error("two servers on one database")
	}
	release()
	release, err = store.LockServer(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	release()
}
