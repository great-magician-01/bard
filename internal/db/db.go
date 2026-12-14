// Package db owns the PostgreSQL pool, schema checks and goose migrations.
package db

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/great-magician-01/bard/internal/config"
	"github.com/great-magician-01/bard/internal/migrations"
)

// DB provides access to the PostgreSQL-backed workspace.
type DB struct {
	pool *pgxpool.Pool
}

// Counts is the startup row count summary.
type Counts struct {
	Users     int64
	Projects  int64
	Documents int64
}

// Open connects, verifies the configured schema exists, applies migrations and
// returns a ready store. Bard never creates the schema itself.
func Open(ctx context.Context, cfg config.Config) (*DB, error) {
	poolCfg, err := pgxpool.ParseConfig(connectionURL(cfg.DB))
	if err != nil {
		return nil, fmt.Errorf("db: parse database config: %w", err)
	}
	poolCfg.MaxConns = cfg.DBMaxConns
	poolCfg.ConnConfig.RuntimeParams["search_path"] = quoteIdent(cfg.DB.Schema)

	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, fmt.Errorf("db: create pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("db: ping database: %w", err)
	}

	if err := verifySchema(ctx, pool, cfg.DB.Schema); err != nil {
		pool.Close()
		return nil, err
	}
	if err := runMigrations(ctx, poolCfg); err != nil {
		pool.Close()
		return nil, err
	}
	return &DB{pool: pool}, nil
}

func verifySchema(ctx context.Context, pool *pgxpool.Pool, schema string) error {
	var exists bool
	if err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_namespace WHERE nspname = $1)", schema).Scan(&exists); err != nil {
		return fmt.Errorf("db: check schema %q: %w", schema, err)
	}
	if !exists {
		return fmt.Errorf("db: schema %q does not exist; create it before starting bard", schema)
	}
	var usage, create bool
	if err := pool.QueryRow(ctx,
		"SELECT has_schema_privilege(current_user, $1, 'USAGE'), has_schema_privilege(current_user, $1, 'CREATE')", schema,
	).Scan(&usage, &create); err != nil {
		return fmt.Errorf("db: check schema privileges: %w", err)
	}
	if !usage || !create {
		return fmt.Errorf("db: current user lacks USAGE or CREATE privilege on schema %q", schema)
	}
	return nil
}

func runMigrations(ctx context.Context, poolCfg *pgxpool.Config) error {
	sqlDB := stdlib.OpenDB(*poolCfg.ConnConfig)
	defer sqlDB.Close()

	goose.SetLogger(goose.NopLogger())
	if err := goose.SetDialect("postgres"); err != nil {
		return fmt.Errorf("db: set goose dialect: %w", err)
	}
	goose.SetTableName("bard_migrations")
	goose.SetBaseFS(migrations.FS)
	if err := goose.UpContext(ctx, sqlDB, "."); err != nil {
		return fmt.Errorf("db: migrate: %w", err)
	}
	return nil
}

// Ping verifies that the database is reachable.
func (s *DB) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}

// Close releases all pooled connections.
func (s *DB) Close() {
	s.pool.Close()
}

// Pool returns the shared connection pool used by business stores.
func (s *DB) Pool() *pgxpool.Pool {
	return s.pool
}

// Counts reports current users/projects/documents row counts. It is a startup
// diagnostic, not a request-path aggregate.
func (s *DB) Counts(ctx context.Context) (Counts, error) {
	var c Counts
	err := s.pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM users),
		(SELECT count(*) FROM projects WHERE deleted_at IS NULL),
		(SELECT count(*) FROM documents WHERE deleted_at IS NULL)`).Scan(&c.Users, &c.Projects, &c.Documents)
	if err != nil {
		return Counts{}, fmt.Errorf("db: count rows: %w", err)
	}
	return c, nil
}

func connectionURL(db config.DB) string {
	u := &url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(db.User, db.Password),
		Host:   net.JoinHostPort(db.Host, db.Port),
		Path:   "/" + db.Name,
	}
	q := url.Values{}
	q.Set("sslmode", db.SSLMode)
	u.RawQuery = q.Encode()
	return u.String()
}

func quoteIdent(name string) string {
	return "\"" + strings.ReplaceAll(name, "\"", "\"\"") + "\""
}
