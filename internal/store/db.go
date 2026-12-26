// Package store opens the database and applies migrations.
package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"missioncontrol/internal/task"
	"missioncontrol/migrations"
)

var (
	DefaultOrg = uuid.MustParse("00000000-0000-4000-8000-000000000001")
	Inbox      = uuid.MustParse("00000000-0000-4000-8000-000000000002")
)

const (
	migrateLock = 7410001
	serverLock  = 7410002
)

// Open connects, waiting up to 30 seconds for the database to accept connections.
func Open(ctx context.Context, url string, maxConns int32) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, errors.New("AMC_DATABASE_URL is not a valid PostgreSQL URL") // the error text may hold the password
	}
	cfg.MaxConns = maxConns
	cfg.ConnConfig.RuntimeParams["application_name"] = "amc-server"
	cfg.ConnConfig.RuntimeParams["timezone"] = "UTC"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		if err = pool.Ping(ctx); err == nil {
			return pool, nil
		}
		if ctx.Err() != nil || time.Now().After(deadline) {
			pool.Close()
			return nil, fmt.Errorf("database is not reachable: %w", err)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// Migrate applies missing migrations, each in its own transaction, and returns the version.
func Migrate(ctx context.Context, pool *pgxpool.Pool) (int, error) {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return 0, err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, migrateLock); err != nil {
		return 0, err
	}
	defer conn.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock($1)`, migrateLock)
	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version int PRIMARY KEY, name text NOT NULL, hash text NOT NULL, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return 0, err
	}
	names, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		return 0, err
	}
	sort.Strings(names)
	version := 0
	for _, name := range names {
		v, err := strconv.Atoi(strings.SplitN(name, "_", 2)[0])
		if err != nil {
			return 0, fmt.Errorf("migration %s: the name must start with a number", name)
		}
		body, err := migrations.FS.ReadFile(name)
		if err != nil {
			return 0, err
		}
		sum := sha256.Sum256(body)
		hash := hex.EncodeToString(sum[:])
		var have string
		err = conn.QueryRow(ctx, `SELECT hash FROM schema_migrations WHERE version = $1`, v).Scan(&have)
		switch {
		case err == nil && have != hash:
			return 0, fmt.Errorf("migration %s was changed after it was applied", name)
		case err == nil:
		case errors.Is(err, pgx.ErrNoRows):
			if err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
				if _, err := tx.Exec(ctx, string(body)); err != nil {
					return err
				}
				_, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version, name, hash) VALUES ($1, $2, $3)`, v, name, hash)
				return err
			}); err != nil {
				return 0, fmt.Errorf("migration %s: %w", name, err)
			}
		default:
			return 0, err
		}
		version = v
	}
	return version, syncTransitions(ctx, conn.Conn())
}

func syncTransitions(ctx context.Context, conn *pgx.Conn) error {
	return pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM task_transitions`); err != nil {
			return err
		}
		var rows [][]any
		for _, from := range task.All {
			for i, to := range task.UserTransitions(from) {
				rows = append(rows, []any{string(from), string(to), i})
			}
		}
		_, err := tx.CopyFrom(ctx, pgx.Identifier{"task_transitions"}, []string{"from_status", "to_status", "ord"}, pgx.CopyFromRows(rows))
		return err
	})
}

// LockServer makes sure only one server or replay uses the database. The lock lives
// as long as the returned connection; call release at the end.
func LockServer(ctx context.Context, pool *pgxpool.Pool) (release func(), err error) {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	var ok bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, serverLock).Scan(&ok); err != nil {
		conn.Release()
		return nil, err
	}
	if !ok {
		conn.Release()
		return nil, errors.New("another server or replay is using this database")
	}
	return func() {
		_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock($1)`, serverLock)
		conn.Release()
	}, nil
}
