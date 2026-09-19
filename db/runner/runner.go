package runner

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "github.com/lib/pq"
	"github.com/mrjvadi/antispamV2/shared/logger"
)

// Runner applies SQL migration files in order, tracking applied versions.
type Runner struct {
	db  *sql.DB
	dir string
	log *logger.Logger
}

func New(dsn, migrationsDir string, log *logger.Logger) (*Runner, error) {
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}
	db.SetMaxOpenConns(3)
	db.SetConnMaxLifetime(30 * time.Minute)
	return &Runner{db: db, dir: migrationsDir, log: log}, nil
}

// migrationLockKey is an arbitrary but fixed application-chosen id for the
// Postgres advisory lock guarding migrations. Any constant works as long as
// every process uses the same one; it lives in this package so there is only
// ever one definition of it.
const migrationLockKey int64 = 0x616e7469_7370616d // "anti""spam"

// Run applies all unapplied migrations in order.
//
// Serialized across processes by a Postgres advisory lock. Every service
// runs this on startup, and `docker compose up -d` starts them all at once,
// so without the lock they each read the same pending list and each try to
// apply it. One wins; the losers hit "duplicate key value violates unique
// constraint pg_type_typname_nsp_index" (a CREATE TYPE that already exists —
// Postgres has no CREATE TYPE IF NOT EXISTS) and treat it as a fatal startup
// error.
//
// Observed in production 2026-08-21: a full-stack redeploy applied 024/025/
// 026 successfully at 07:19:19.03, and gateway logged "[FATAL] migrations
// failed: apply 025_learning.sql" at 07:19:19.07 — 40ms later, losing the
// race to a migration that had just succeeded. It self-healed on restart
// (each apply is its own transaction, so a loser rolls back cleanly and
// finds nothing pending the second time), but a service crash-looping
// through someone else's successful migration is not a startup path worth
// keeping. The window widens with every migration that takes real time.
//
// pg_advisory_lock is session-scoped, so it must be held on ONE pinned
// connection rather than the pool — a lock taken on one pooled connection
// and released on another silently does nothing.
func (r *Runner) Run(ctx context.Context) error {
	conn, err := r.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire migration lock connection: %w", err)
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, migrationLockKey); err != nil {
		return fmt.Errorf("acquire migration lock: %w", err)
	}
	defer func() {
		// Best-effort: closing the connection releases the lock anyway,
		// and so does the session ending if the process dies here.
		if _, err := conn.ExecContext(context.WithoutCancel(ctx),
			`SELECT pg_advisory_unlock($1)`, migrationLockKey); err != nil {
			r.log.Warn("release migration lock failed", logger.Error(err))
		}
	}()

	if err := r.ensureTable(ctx); err != nil {
		return fmt.Errorf("ensure migrations table: %w", err)
	}

	files, err := r.pendingFiles(ctx)
	if err != nil {
		return fmt.Errorf("list pending: %w", err)
	}

	if len(files) == 0 {
		r.log.Info("no pending migrations")
		return nil
	}

	for _, f := range files {
		if err := r.apply(ctx, f); err != nil {
			return fmt.Errorf("apply %s: %w", f, err)
		}
	}
	return nil
}

func (r *Runner) ensureTable(ctx context.Context) error {
	_, err := r.db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version    TEXT        PRIMARY KEY,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)
	`)
	return err
}

// pendingFiles returns migration filenames not yet in schema_migrations, sorted.
func (r *Runner) pendingFiles(ctx context.Context) ([]string, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	applied := map[string]struct{}{}
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		applied[v] = struct{}{}
	}
	// Not pedantic here: an iteration cut short by a connection error would
	// otherwise return a partial applied-set, silently making already-applied
	// migrations look pending. Re-running them produces exactly the fatal
	// "already exists" failure the advisory lock in Run() exists to prevent.
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("scan applied migrations: %w", err)
	}

	entries, err := os.ReadDir(r.dir)
	if err != nil {
		return nil, fmt.Errorf("readdir %s: %w", r.dir, err)
	}

	var pending []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		if _, done := applied[e.Name()]; !done {
			pending = append(pending, e.Name())
		}
	}
	sort.Strings(pending) // lexicographic = 001_ before 002_
	return pending, nil
}

func (r *Runner) apply(ctx context.Context, filename string) error {
	path := filepath.Join(r.dir, filename)
	content, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read file: %w", err)
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, string(content)); err != nil {
		return fmt.Errorf("exec SQL: %w", err)
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO schema_migrations (version) VALUES ($1)`, filename,
	); err != nil {
		return fmt.Errorf("record version: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return err
	}

	r.log.Info("migration applied", logger.String("file", filename))
	return nil
}

func (r *Runner) Close() error { return r.db.Close() }
