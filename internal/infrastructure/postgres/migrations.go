package postgres

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

const migrationAdvisoryLockKey int64 = 73040521

func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("acquire migration connection: %w", err)
	}
	defer conn.Release()

	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, migrationAdvisoryLockKey); err != nil {
		return fmt.Errorf("acquire migration lock: %w", err)
	}
	defer func() {
		_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock($1)`, migrationAdvisoryLockKey)
	}()

	if _, err := conn.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version TEXT PRIMARY KEY,
			checksum TEXT NOT NULL,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)
	`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	if err := rejectIncompatibleSchema(ctx, conn); err != nil {
		return err
	}

	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		return fmt.Errorf("read migrations: %w", err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}

		sqlBytes, err := migrationsFS.ReadFile("migrations/" + entry.Name())
		if err != nil {
			return fmt.Errorf("read migration %s: %w", entry.Name(), err)
		}
		checksum := sha256.Sum256(sqlBytes)
		checksumHex := hex.EncodeToString(checksum[:])

		var applied bool
		var appliedChecksum string
		err = conn.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version=$1), COALESCE((SELECT checksum FROM schema_migrations WHERE version=$1), '')`, entry.Name()).Scan(&applied, &appliedChecksum)
		if err != nil {
			return fmt.Errorf("check migration %s: %w", entry.Name(), err)
		}
		if applied {
			if appliedChecksum != checksumHex {
				return fmt.Errorf("migration %s checksum mismatch; refusing to mutate or bypass an existing database schema, recreate the database/volume for this breaking schema version", entry.Name())
			}
			continue
		}

		tx, err := conn.Begin(ctx)
		if err != nil {
			return fmt.Errorf("begin migration %s: %w", entry.Name(), err)
		}

		if _, err := tx.Exec(ctx, string(sqlBytes)); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("apply migration %s: %w", entry.Name(), err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations(version, checksum) VALUES($1, $2)`, entry.Name(), checksumHex); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("record migration %s: %w", entry.Name(), err)
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit migration %s: %w", entry.Name(), err)
		}
	}

	return nil
}

func rejectIncompatibleSchema(ctx context.Context, conn *pgxpool.Conn) error {
	var usersTableExists bool
	var usersIDType string
	var legacyDirectKey, legacyChatSeq, legacyIdleExpires bool
	var migrationRows int
	var checksumColumnExists bool

	if err := conn.QueryRow(ctx, `
		SELECT
			EXISTS(SELECT 1 FROM information_schema.tables WHERE table_schema='public' AND table_name='users'),
			COALESCE((SELECT data_type FROM information_schema.columns WHERE table_schema='public' AND table_name='users' AND column_name='id'), ''),
			EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema='public' AND table_name='chats' AND column_name='direct_key'),
			EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema='public' AND table_name='messages' AND column_name='chat_seq'),
			EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema='public' AND table_name='auth_sessions' AND column_name='idle_expires_at'),
			(SELECT COUNT(*) FROM schema_migrations),
			EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema='public' AND table_name='schema_migrations' AND column_name='checksum')
	`).Scan(&usersTableExists, &usersIDType, &legacyDirectKey, &legacyChatSeq, &legacyIdleExpires, &migrationRows, &checksumColumnExists); err != nil {
		return fmt.Errorf("inspect existing schema: %w", err)
	}

	if usersTableExists && (usersIDType != "uuid" || legacyDirectKey || legacyChatSeq || legacyIdleExpires) {
		return fmt.Errorf("incompatible pre-v1.1 database schema detected; refusing to migrate existing data automatically, recreate the database/volume before starting this version")
	}
	if usersTableExists && migrationRows == 0 {
		return fmt.Errorf("existing database has application tables but no valid schema_migrations record; refusing to guess its schema, recreate the database/volume")
	}
	if migrationRows > 0 && !checksumColumnExists {
		return fmt.Errorf("schema_migrations has no checksum metadata; refusing to continue with an incompatible migration registry, recreate the database/volume")
	}
	return nil
}
