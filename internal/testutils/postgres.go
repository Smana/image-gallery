package testutils

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	"image-gallery/internal/platform/database"
)

// databaseURLEnv is the environment variable that, when set, makes
// SetupPostgresSuite connect to an existing PostgreSQL server instead of
// starting a test container.
const databaseURLEnv = "DATABASE_URL"

// pingRetries and pingInterval control how long connectPostgres waits for a
// freshly started server to accept connections before giving up.
const (
	pingRetries  = 10
	pingInterval = time.Second
)

// PostgresSuite is a PostgreSQL-only integration test setup: it never starts
// MinIO or Valkey/Redis containers and never shells out to the atlas CLI, so
// database-only tests run wherever a PostgreSQL server is reachable.
//
// When DATABASE_URL is set, the suite connects to that server directly,
// resets the schema to a clean state, and applies the SQL migrations itself.
// Otherwise it falls back to the testcontainers PostgreSQL container, keeping
// the local Docker workflow working (still without needing atlas).
type PostgresSuite struct {
	// DB is the connection to the suite's PostgreSQL instance.
	DB *sql.DB
	// Repos aggregates the repositories bound to DB.
	Repos *database.Repositories

	// databaseURL is the URL the suite connected to.
	databaseURL string
	// container is non-nil only in the testcontainers fallback; the suite
	// owns it and terminates it in Cleanup.
	container *postgres.PostgresContainer
}

// SetupPostgresSuite initializes a PostgreSQL-only test suite with a migrated
// schema and repositories. See PostgresSuite for how the server is chosen.
func SetupPostgresSuite(ctx context.Context) (*PostgresSuite, error) {
	if url := os.Getenv(databaseURLEnv); url != "" {
		return setupPostgresSuiteFromURL(ctx, url)
	}
	return setupPostgresSuiteFromContainer(ctx)
}

// setupPostgresSuiteFromURL builds the suite around an existing server named
// by DATABASE_URL: connect, reset the schema to a clean state, migrate.
func setupPostgresSuiteFromURL(ctx context.Context, url string) (*PostgresSuite, error) {
	db, err := connectPostgres(ctx, url)
	if err != nil {
		return nil, err
	}

	suite := &PostgresSuite{DB: db, Repos: newRepositories(db), databaseURL: url}
	if err := resetPostgresSchema(ctx, db); err != nil {
		_ = suite.Cleanup(ctx) //nolint:errcheck // Test cleanup on error
		return nil, err
	}
	if err := applySQLMigrations(ctx, db); err != nil {
		_ = suite.Cleanup(ctx) //nolint:errcheck // Test cleanup on error
		return nil, err
	}

	return suite, nil
}

// setupPostgresSuiteFromContainer builds the suite around a throwaway
// testcontainers PostgreSQL container; a fresh container needs no reset.
func setupPostgresSuiteFromContainer(ctx context.Context) (*PostgresSuite, error) {
	container, connStr, err := startPostgresContainer(ctx)
	if err != nil {
		return nil, err
	}

	db, err := connectPostgres(ctx, connStr)
	if err != nil {
		_ = container.Terminate(ctx) //nolint:errcheck // Test cleanup on error
		return nil, err
	}

	suite := &PostgresSuite{
		DB:          db,
		Repos:       newRepositories(db),
		databaseURL: connStr,
		container:   container,
	}
	if err := applySQLMigrations(ctx, db); err != nil {
		_ = suite.Cleanup(ctx) //nolint:errcheck // Test cleanup on error
		return nil, err
	}

	return suite, nil
}

// Cleanup closes the suite's database connection and, in the testcontainers
// fallback, terminates the container the suite started.
func (ps *PostgresSuite) Cleanup(ctx context.Context) error {
	var errs []error

	if ps.DB != nil {
		if err := ps.DB.Close(); err != nil {
			errs = append(errs, fmt.Errorf("failed to close database: %w", err))
		}
	}
	if ps.container != nil {
		if err := ps.container.Terminate(ctx); err != nil {
			errs = append(errs, fmt.Errorf("failed to terminate postgres container: %w", err))
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("cleanup errors: %v", errs)
	}
	return nil
}

// GetDatabaseURL returns the URL the suite connected to.
func (ps *PostgresSuite) GetDatabaseURL() string {
	return ps.databaseURL
}

// CreateTestImage creates a test image record in the suite's database.
func (ps *PostgresSuite) CreateTestImage(ctx context.Context, filename string) (*database.Image, error) {
	return createTestImage(ctx, ps.Repos, filename)
}

// CreateTestTag creates a test tag record in the suite's database.
func (ps *PostgresSuite) CreateTestTag(ctx context.Context, name string) (*database.Tag, error) {
	return createTestTag(ctx, ps.Repos, name)
}

// resetPostgresSchema drops and recreates the public schema so every run
// starts from a clean state, keeping tests isolated and repeatable even
// against a shared DATABASE_URL server. This also wipes any
// atlas_schema_revisions bookkeeping from earlier atlas runs.
func resetPostgresSchema(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, "DROP SCHEMA public CASCADE; CREATE SCHEMA public;"); err != nil {
		return fmt.Errorf("failed to reset public schema: %w", err)
	}
	return nil
}

// applySQLMigrations applies every file matching *.sql in
// internal/platform/database/migrations in lexical order, directly via SQL,
// without requiring the atlas CLI. Each migration is a plain SQL script, so
// one Exec per file is enough.
func applySQLMigrations(ctx context.Context, db *sql.DB) error {
	migrationsDir, err := postgresMigrationsDir()
	if err != nil {
		return err
	}

	entries, err := os.ReadDir(migrationsDir) //nolint:gosec // path derived from the source tree
	if err != nil {
		return fmt.Errorf("failed to read migrations directory: %w", err)
	}

	var names []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".sql") {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)

	for _, name := range names {
		content, err := os.ReadFile(filepath.Join(migrationsDir, name)) //nolint:gosec // path derived from the source tree
		if err != nil {
			return fmt.Errorf("failed to read migration %s: %w", name, err)
		}
		if _, err := db.ExecContext(ctx, string(content)); err != nil {
			return fmt.Errorf("failed to apply migration %s: %w", name, err)
		}
	}

	return nil
}

// postgresMigrationsDir locates internal/platform/database/migrations
// relative to this file, so the helper works regardless of the test's
// working directory.
func postgresMigrationsDir() (string, error) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		return "", fmt.Errorf("failed to locate migrations directory")
	}
	return filepath.Join(filepath.Dir(filename), "..", "platform", "database", "migrations"), nil
}

// startPostgresContainer starts the shared testcontainers PostgreSQL
// container and returns it together with its connection URL.
func startPostgresContainer(ctx context.Context) (*postgres.PostgresContainer, string, error) {
	postgresContainer, err := postgres.Run(ctx,
		"postgres:15-alpine",
		postgres.WithDatabase("testdb"),
		postgres.WithUsername("testuser"),
		postgres.WithPassword("testpass"),
		postgres.WithSQLDriver("postgres"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(30*time.Second),
		),
	)
	if err != nil {
		return nil, "", fmt.Errorf("failed to start postgres container: %w", err)
	}

	connStr, err := postgresContainer.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		_ = postgresContainer.Terminate(ctx) //nolint:errcheck // Cleanup on error
		return nil, "", fmt.Errorf("failed to get postgres connection string: %w", err)
	}

	return postgresContainer, connStr, nil
}

// connectPostgres opens a connection pool and pings it, retrying briefly
// while the server finishes starting up.
func connectPostgres(ctx context.Context, connStr string) (*sql.DB, error) {
	db, err := sql.Open("postgres", connStr)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to postgres: %w", err)
	}

	err = db.PingContext(ctx)
	for attempt := 1; err != nil && attempt < pingRetries; attempt++ {
		time.Sleep(pingInterval)
		err = db.PingContext(ctx)
	}
	if err != nil {
		_ = db.Close() //nolint:errcheck // Cleanup on error
		return nil, fmt.Errorf("failed to ping postgres after %d attempts: %w", pingRetries, err)
	}

	return db, nil
}
