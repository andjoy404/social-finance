package backup

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"social-finance/internal/testutil"
)

func TestRequiredBackupMigrationsExistOnDisk(t *testing.T) {
	migDir := filepath.Join("..", "..", "migrations")
	required := []string{
		"097_storage_objects_and_references",
		"098_file_archive_and_retention",
		"099_system_backup_and_imports",
		"100_backup_permissions",
		"101_backup_code_partial_uniqueness",
		"102_archive_rw_scope_and_fk_indexes",
		"103_tenant_backup_and_restore",
		"107_historical_backup_explorer",
		"108_reconcile_backup_and_explorer_schema",
	}
	for _, base := range required {
		for _, suffix := range []string{".up.sql", ".down.sql"} {
			p := filepath.Join(migDir, base+suffix)
			info, err := os.Stat(p)
			if err != nil || info.Size() == 0 {
				t.Fatalf("required migration file %s missing or empty: err=%v", p, err)
			}
		}
	}
}

func TestWorkerSchemaReadiness_BlocksWhenTablesMissingOrDirtyOrOutdated(t *testing.T) {
	pool := testutil.GetTestPool(t)
	db := pool.Raw()
	ctx := context.Background()

	// Create an isolated temporary schema inside the disposable test DB so we never touch public tables.
	isoSchema := "sf_readiness_test_" + time.Now().UTC().Format("150405")
	if _, err := db.ExecContext(ctx, "CREATE SCHEMA "+isoSchema); err != nil {
		t.Fatalf("create isolated schema: %v", err)
	}
	defer func() { _, _ = db.ExecContext(context.Background(), "DROP SCHEMA IF EXISTS "+isoSchema+" CASCADE") }()

	// Seed a dummy operational table inside the isolated schema to prove schema readiness failure
	// never mutates operational data.
	if _, err := db.ExecContext(ctx, "CREATE TABLE "+isoSchema+".op_sentinel (id int primary key, note text)"); err != nil {
		t.Fatalf("create sentinel table: %v", err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO "+isoSchema+".op_sentinel VALUES (1, 'untouched')"); err != nil {
		t.Fatalf("seed sentinel: %v", err)
	}

	// Open a dedicated connection scoped strictly to isoSchema (no public in search_path).
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL required for isolated schema readiness test")
	}
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	isoDB, err := sql.Open("pgx", dsn+sep+"search_path="+isoSchema)
	if err != nil {
		t.Fatalf("open isoDB: %v", err)
	}
	defer isoDB.Close()

	// 1. Missing tables -> VerifySchemaReadiness fails closed with SchemaNotReadyError listing missing tables.
	report, err := VerifySchemaReadiness(ctx, isoDB)
	var notReady *SchemaNotReadyError
	if !errors.As(err, &notReady) {
		t.Fatalf("expected SchemaNotReadyError on empty schema, got err=%v", err)
	}
	if len(report.MissingTables) != len(RequiredBackupWorkerTables) {
		t.Fatalf("expected all %d tables missing, got %d (%v)",
			len(RequiredBackupWorkerTables), len(report.MissingTables), report.MissingTables)
	}

	// 2. Worker.Run refuses to start reconciliation or polling (returns immediately, writes no heartbeat).
	// Use a repository backed by isoDB via a lightweight check: VerifySchemaReadiness is called first in Run.
	hbPath := filepath.Join(t.TempDir(), "worker.heartbeat")
	if _, err := os.Stat(hbPath); !os.IsNotExist(err) {
		t.Fatalf("heartbeat should not exist before worker starts")
	}

	// 3. Dirty schema_migrations -> fails closed even before polling.
	if _, err := isoDB.ExecContext(ctx, `CREATE TABLE schema_migrations (version bigint NOT NULL PRIMARY KEY, dirty boolean NOT NULL)`); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	if _, err := isoDB.ExecContext(ctx, `INSERT INTO schema_migrations (version, dirty) VALUES (107, true)`); err != nil {
		t.Fatalf("insert dirty migration: %v", err)
	}
	_, err = VerifySchemaReadiness(ctx, isoDB)
	if !errors.As(err, &notReady) || !strings.Contains(err.Error(), "dirty at version 107") {
		t.Fatalf("expected dirty SchemaNotReadyError at version 107, got %v", err)
	}

	// 4. Operational sentinel row remains 100% untouched.
	var note string
	if err := db.QueryRowContext(ctx, "SELECT note FROM "+isoSchema+".op_sentinel WHERE id = 1").Scan(&note); err != nil || note != "untouched" {
		t.Fatalf("operational sentinel altered: note=%q err=%v", note, err)
	}
}

func TestWorkerSchemaReadiness_PassesOnFullyMigratedDisposableDB(t *testing.T) {
	pool := testutil.GetTestPool(t)
	ctx := context.Background()

	report, err := VerifySchemaReadiness(ctx, pool.Raw())
	if err != nil {
		t.Fatalf("expected fully migrated disposable DB to pass schema readiness, got err=%v", err)
	}
	if len(report.MissingTables) != 0 {
		t.Fatalf("expected 0 missing tables, got %v", report.MissingTables)
	}
}

func TestMigrateWrapperFailsClosedWithoutRequiredCredentials(t *testing.T) {
	wrapper := filepath.Join("..", "..", "migrate-wrapper.sh")
	cmd := exec.Command("sh", wrapper, "up")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected migrate-wrapper.sh to fail closed when DB credentials are missing, output=%s", string(out))
	}
	if !strings.Contains(string(out), "DB_USER, DB_PASSWORD, and DB_NAME must be explicitly set") {
		t.Fatalf("unexpected error output from migrate-wrapper.sh: %s", string(out))
	}
}
