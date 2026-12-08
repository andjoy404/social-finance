package testutil

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"social-finance/internal/config"
	"social-finance/internal/database"
)

const (
	// DefaultTestDBName is the canonical disposable Go test database.
	DefaultTestDBName = "social_finance_test"

	// ForbiddenDBName is the production / real development database that automated tests must never touch.
	ForbiddenDBName = "social_finance"
)

// TB is a minimal interface matching *testing.T.
type TB interface {
	Helper()
	Fatalf(format string, args ...any)
}

// EnsureTestDBName enforces the hard safety guard:
// tests are strictly forbidden from targeting the development database 'social_finance'.
// The target DB name must not be 'social_finance' and must contain 'test'.
func EnsureTestDBName(t TB, dbName string) {
	t.Helper()
	trimmed := strings.TrimSpace(strings.ToLower(dbName))
	if trimmed == ForbiddenDBName || !strings.Contains(trimmed, "test") {
		t.Fatalf("HARD SAFETY GUARD BLOCKED: automated tests cannot run against development database %q. Target database must be an isolated test database (e.g., %s).", dbName, DefaultTestDBName)
	}
}

// GetTestDBName requires an explicit isolated database name. It never falls back
// to the developer database, .env defaults, or a shared social_finance_test DB.
func GetTestDBName(t *testing.T) string {
	t.Helper()
	dbName := strings.TrimSpace(os.Getenv("TEST_DB_NAME"))
	if dbName == "" {
		t.Fatalf("HARD SAFETY GUARD BLOCKED: TEST_DB_NAME must explicitly name a disposable test database")
	}
	EnsureTestDBName(t, dbName)
	return dbName
}

func testDatabaseConfig(t *testing.T) (host, port, dbName, user, password, sslMode string) {
	t.Helper()
	if os.Getenv("TEST_DB_DISPOSABLE") != "1" {
		t.Fatalf("HARD SAFETY GUARD BLOCKED: set TEST_DB_DISPOSABLE=1 using make test-go-disposable")
	}
	dbName = strings.TrimSpace(os.Getenv("TEST_DB_NAME"))
	host = strings.TrimSpace(os.Getenv("TEST_DB_HOST"))
	port = strings.TrimSpace(os.Getenv("TEST_DB_PORT"))
	user = strings.TrimSpace(os.Getenv("TEST_DB_USER"))
	password = os.Getenv("TEST_DB_PASSWORD")
	sslMode = strings.TrimSpace(os.Getenv("TEST_DB_SSLMODE"))
	if dbName == "" || user == "" || password == "" || sslMode == "" || host == "" || port == "" {
		t.Fatalf("HARD SAFETY GUARD BLOCKED: incomplete disposable test DB configuration")
	}
	if host != "127.0.0.1" || port == "5432" {
		t.Fatalf("HARD SAFETY GUARD BLOCKED: unsafe disposable DB endpoint %s:%s (must be 127.0.0.1 on non-5432 port)", host, port)
	}
	if strings.EqualFold(user, "social_finance") {
		t.Fatalf("HARD SAFETY GUARD BLOCKED: disposable tests must use a dedicated test role, not persistent role %q", user)
	}
	EnsureTestDBName(t, dbName)
	return
}

// ConfigureApplicationDBEnv binds config.Load callers to the explicit test target.
func ConfigureApplicationDBEnv(t *testing.T) {
	t.Helper()
	t.Setenv("APP_ENV", "test")
	for _, pair := range [][2]string{{"DB_HOST", "TEST_DB_HOST"}, {"DB_PORT", "TEST_DB_PORT"}, {"DB_USER", "TEST_DB_USER"}, {"DB_PASSWORD", "TEST_DB_PASSWORD"}, {"DB_NAME", "TEST_DB_NAME"}, {"DB_SSLMODE", "TEST_DB_SSLMODE"}} {
		value := strings.TrimSpace(os.Getenv(pair[1]))
		if value == "" {
			t.Fatalf("HARD SAFETY GUARD BLOCKED: %s required for application test", pair[1])
		}
		t.Setenv(pair[0], value)
	}
	if os.Getenv("TEST_DB_DISPOSABLE") != "1" || os.Getenv("TEST_DB_PORT") == "5432" {
		t.Fatal("HARD SAFETY GUARD BLOCKED: application test must use disposable PostgreSQL")
	}
}

type testIdentityQuerier interface{ QueryRow(string, ...any) *sql.Row }

func verifyTestIdentity(db testIdentityQuerier, expectedDB, expectedUser string, requireMarker bool) error {
	var actualDB, actualUser string
	if err := db.QueryRow("SELECT current_database(), current_user").Scan(&actualDB, &actualUser); err != nil {
		return fmt.Errorf("test DB identity probe failed: %w", err)
	}
	trimmed := strings.TrimSpace(strings.ToLower(actualDB))
	if trimmed == ForbiddenDBName || !strings.Contains(trimmed, "test") || actualDB != expectedDB || actualUser != expectedUser {
		return fmt.Errorf("HARD SAFETY GUARD BLOCKED: connected database/user %s/%s differs from expected disposable %s/%s", actualDB, actualUser, expectedDB, expectedUser)
	}
	if requireMarker {
		var marker string
		if err := db.QueryRow(`SELECT marker_value FROM phase4g_disposable_marker WHERE marker_key='fixture_target'`).Scan(&marker); err != nil || marker != "DISPOSABLE_FIXTURE_DB" {
			return fmt.Errorf("HARD SAFETY GUARD BLOCKED: disposable DB marker invalid: %q err=%v", marker, err)
		}
	}
	return nil
}

func testDatabaseIdentity(t *testing.T, db testIdentityQuerier, expectedDB, expectedUser string) {
	t.Helper()
	if err := verifyTestIdentity(db, expectedDB, expectedUser, os.Getenv("TEST_DB_DISPOSABLE") == "1"); err != nil {
		t.Fatal(err)
	}
}

// GetTestPool creates a connection pool connected exclusively to the test database,
// verifying via current_database() at runtime that it is connected to the test database.
func GetTestPool(t *testing.T) *database.Pool {
	t.Helper()
	dbHost, dbPort, dbName, dbUser, dbPass, dbSSLMode := testDatabaseConfig(t)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	pool, err := database.NewPool(ctx, config.Config{
		DBHost:     dbHost,
		DBPort:     dbPort,
		DBName:     dbName,
		DBUser:     dbUser,
		DBPassword: dbPass,
		DBSSLMode:  dbSSLMode,
	})
	if err != nil {
		t.Fatalf("failed to create test DB pool for %s: %v", dbName, err)
	}

	// Runtime safety check validates database, role, and disposable marker.
	if err := verifyTestIdentity(pool.Raw(), dbName, dbUser, os.Getenv("TEST_DB_DISPOSABLE") == "1"); err != nil {
		pool.Close()
		t.Fatal(err)
	}

	t.Cleanup(func() {
		pool.Close()
	})

	return pool
}

// GetTestSQLDB returns a standard *sql.DB connection to the test database.
func GetTestSQLDB(t *testing.T) *sql.DB {
	t.Helper()
	dbHost, dbPort, dbName, dbUser, dbPass, dbSSLMode := testDatabaseConfig(t)

	dsn := fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=%s",
		dbUser, dbPass, dbHost, dbPort, dbName, dbSSLMode)
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open test db %s: %v", dbName, err)
	}

	// Runtime safety check validates database, role, and disposable marker.
	if err := verifyTestIdentity(db, dbName, dbUser, os.Getenv("TEST_DB_DISPOSABLE") == "1"); err != nil {
		db.Close()
		t.Fatal(err)
	}

	t.Cleanup(func() {
		db.Close()
	})
	return db
}
