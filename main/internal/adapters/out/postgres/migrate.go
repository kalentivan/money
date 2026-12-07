package postgres

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

func (s *Store) Migrate(ctx context.Context, dir string) error {
	files, e := filepath.Glob(filepath.Join(dir, "*.sql"))
	if e != nil {
		return e
	}
	if len(files) == 0 {
		return fmt.Errorf("no migrations in %s", dir)
	}
	sort.Strings(files)
	return s.tx(ctx, func(t *sql.Tx) error {
		if _, e := t.ExecContext(ctx, `SELECT pg_advisory_xact_lock(6721804)`); e != nil {
			return e
		}
		if _, e := t.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations(name TEXT PRIMARY KEY, checksum TEXT NOT NULL, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`); e != nil {
			return e
		}
		for _, file := range files {
			raw, e := os.ReadFile(file)
			if e != nil {
				return e
			}
			sum := sha256.Sum256(raw)
			checksum := hex.EncodeToString(sum[:])
			name := filepath.Base(file)
			var old string
			e = t.QueryRowContext(ctx, `SELECT checksum FROM schema_migrations WHERE name=$1`, name).Scan(&old)
			if e == nil {
				if old != checksum {
					return fmt.Errorf("migration %s checksum changed", name)
				}
				continue
			}
			if e != sql.ErrNoRows {
				return e
			}
			// Adopt old volumes initialized by docker-entrypoint-initdb.d, without rerunning DDL.
			baseline := false
			switch name {
			case "0001_schema.sql":
				e = t.QueryRowContext(ctx, `SELECT to_regclass('public.orders') IS NOT NULL`).Scan(&baseline)
			case "0003_booking_payments.sql":
				e = t.QueryRowContext(ctx, `SELECT to_regclass('public.booking_payments') IS NOT NULL`).Scan(&baseline)
			}
			if e != nil && e != sql.ErrNoRows {
				return e
			}
			if !baseline {
				if _, e = t.ExecContext(ctx, string(raw)); e != nil {
					return fmt.Errorf("migration %s: %w", name, e)
				}
			}
			if _, e = t.ExecContext(ctx, `INSERT INTO schema_migrations(name,checksum) VALUES($1,$2)`, name, checksum); e != nil {
				return e
			}
		}
		return nil
	})
}
