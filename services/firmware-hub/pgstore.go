package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// PGStore is the Postgres-backed Store.
type PGStore struct{ db *pgxpool.Pool }

func NewPGStore(ctx context.Context, url string) (*PGStore, error) {
	db, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, err
	}
	return &PGStore{db: db}, nil
}

func (s *PGStore) Close() { s.db.Close() }

// Migrate applies every migrations/*.sql file not yet recorded in schema_migrations, in
// name order, each in its own transaction. An advisory lock stops two pods (or the
// pre-deploy Job and a pod) from migrating at the same time.
func (s *PGStore) Migrate(ctx context.Context) ([]string, error) {
	conn, err := s.db.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(424242)`); err != nil {
		return nil, err
	}
	defer conn.Exec(context.Background(), `SELECT pg_advisory_unlock(424242)`)

	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
		return nil, err
	}
	names, err := fs.Glob(migrationFS, "migrations/*.sql")
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	var applied []string
	for _, name := range names {
		version := strings.TrimSuffix(strings.TrimPrefix(name, "migrations/"), ".sql")
		var done bool
		if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version=$1)`, version).Scan(&done); err != nil {
			return applied, err
		}
		if done {
			continue
		}
		sql, _ := migrationFS.ReadFile(name)
		err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, string(sql)); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, version)
			return err
		})
		if err != nil {
			return applied, fmt.Errorf("migration %s: %w", version, err)
		}
		applied = append(applied, version)
	}
	return applied, nil
}

func (s *PGStore) AddBuild(ctx context.Context, source string, m Manifest, fw []byte) (int64, error) {
	mj, err := json.Marshal(m)
	if err != nil {
		return 0, err
	}
	var id int64
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO builds (source, branch, commit_sha, sha256, manifest)
			VALUES ($1,$2,$3,$4,$5) RETURNING id`,
			source, m.Branch, m.Commit, m.Firmware.SHA256, mj).Scan(&id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO firmware_blobs (build_id, data) VALUES ($1,$2)`, id, fw)
		return err
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" { // unique_violation
		return 0, ErrDuplicate
	}
	return id, err
}

func (s *PGStore) ListBuilds(ctx context.Context, branch string, limit int) ([]Build, error) {
	rows, err := s.db.Query(ctx, `SELECT id, source, manifest FROM builds
		WHERE ($1 = '' OR branch = $1) ORDER BY id DESC LIMIT $2`, branch, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Build
	for rows.Next() {
		var b Build
		if err := rows.Scan(&b.ID, &b.Source, &b.Manifest); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *PGStore) GetBuild(ctx context.Context, id int64) (Build, error) {
	b := Build{ID: id}
	err := s.db.QueryRow(ctx, `SELECT source, manifest FROM builds WHERE id=$1`, id).Scan(&b.Source, &b.Manifest)
	if errors.Is(err, pgx.ErrNoRows) {
		return b, ErrNotFound
	}
	return b, err
}

func (s *PGStore) Firmware(ctx context.Context, id int64) ([]byte, error) {
	var fw []byte
	err := s.db.QueryRow(ctx, `SELECT data FROM firmware_blobs WHERE build_id=$1`, id).Scan(&fw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return fw, err
}

func (s *PGStore) HasSource(ctx context.Context, source string) (bool, error) {
	var ok bool
	err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM builds WHERE source=$1)`, source).Scan(&ok)
	return ok, err
}

func (s *PGStore) Branches(ctx context.Context) ([]string, error) {
	rows, err := s.db.Query(ctx, `SELECT DISTINCT branch FROM builds ORDER BY branch`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (s *PGStore) Ping(ctx context.Context) error { return s.db.Ping(ctx) }
