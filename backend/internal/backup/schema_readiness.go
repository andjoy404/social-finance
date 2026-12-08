package backup

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// RequiredBackupWorkerSchemaVersion is the minimum schema_migrations version
// required before backup-worker may start reconciliation or polling.
// Version 108 idempotently reconciles 097-103 and 107 for both fresh DBs and
// production DBs upgraded from v106.
const RequiredBackupWorkerSchemaVersion = 108

// RequiredBackupWorkerTables enumerates all tables required by backup-worker
// for archive, system backup, tenant backup/restore, and historical explorer.
var RequiredBackupWorkerTables = []string{
	"storage_objects",
	"storage_object_references",
	"storage_deferred_deletes",
	"storage_retention_configs",
	"archive_jobs",
	"file_archives",
	"archive_job_items",
	"archive_restore_sessions",
	"archive_restore_items",
	"system_backup_configs",
	"system_backups",
	"system_backup_components",
	"backup_import_sessions",
	"system_recovery_plans",
	"backup_activity_logs",
	"tenant_backups",
	"tenant_restore_journals",
	"tenant_retention_configs",
	"historical_explorer_snapshots",
	"historical_explorer_objects",
}

// SchemaReadinessReport summarizes the verified database, search_path,
// migration version, and required table availability.
type SchemaReadinessReport struct {
	Database         string
	CurrentSchema    string
	SearchPath       string
	HasTrackingTable bool
	MigrationVersion int
	MigrationDirty   bool
	MissingTables    []string
}

// SchemaNotReadyError is returned when backup-worker must fail closed because
// PostgreSQL migrations are missing, dirty, or required tables do not exist.
type SchemaNotReadyError struct {
	Report *SchemaReadinessReport
	Reason string
}

func (e *SchemaNotReadyError) Error() string {
	var parts []string
	parts = append(parts, fmt.Sprintf("backup-worker schema not ready (%s)", e.Reason))
	if e.Report != nil {
		parts = append(parts, fmt.Sprintf("db=%s schema=%s search_path=%q",
			e.Report.Database, e.Report.CurrentSchema, e.Report.SearchPath))
		if e.Report.HasTrackingTable {
			parts = append(parts, fmt.Sprintf("schema_migrations=(version=%d,dirty=%t,required>=%d)",
				e.Report.MigrationVersion, e.Report.MigrationDirty, RequiredBackupWorkerSchemaVersion))
		} else {
			parts = append(parts, "schema_migrations=missing")
		}
		if len(e.Report.MissingTables) > 0 {
			parts = append(parts, fmt.Sprintf("missing_tables=[%s]", strings.Join(e.Report.MissingTables, ",")))
		}
	}
	parts = append(parts, "remediation='run: docker compose -f docker-compose.yml --profile migrate run --rm migrate up'")
	return strings.Join(parts, " ")
}

// VerifySchemaReadiness performs strictly read-only catalog and migration checks
// before backup-worker starts reconciliation, polling, or object storage operations.
func VerifySchemaReadiness(ctx context.Context, db *sql.DB) (*SchemaReadinessReport, error) {
	if db == nil {
		return nil, &SchemaNotReadyError{Reason: "database handle is nil"}
	}
	checkCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	if err := db.PingContext(checkCtx); err != nil {
		return nil, fmt.Errorf("backup-worker database ping failed: %w", err)
	}

	report := &SchemaReadinessReport{}
	if err := db.QueryRowContext(checkCtx, `SELECT current_database(), COALESCE(current_schema(), ''), current_setting('search_path')`).
		Scan(&report.Database, &report.CurrentSchema, &report.SearchPath); err != nil {
		return nil, fmt.Errorf("backup-worker database identity probe failed: %w", err)
	}

	// 1. Check schema_migrations tracking table if present (read-only).
	var trackingReg sql.NullString
	if err := db.QueryRowContext(checkCtx, `SELECT to_regclass('schema_migrations')::text`).Scan(&trackingReg); err != nil {
		return nil, fmt.Errorf("backup-worker schema_migrations probe failed: %w", err)
	}
	if trackingReg.Valid && trackingReg.String != "" {
		report.HasTrackingTable = true
		var ver int
		var dirty bool
		err := db.QueryRowContext(checkCtx, `SELECT version, dirty FROM schema_migrations LIMIT 1`).Scan(&ver, &dirty)
		if err != nil && err != sql.ErrNoRows {
			return nil, fmt.Errorf("backup-worker read schema_migrations failed: %w", err)
		}
		if err == nil {
			report.MigrationVersion = ver
			report.MigrationDirty = dirty
		}
	}

	// 2. Check all required tables via to_regclass() (never triggers SQLSTATE 42P01).
	for _, tbl := range RequiredBackupWorkerTables {
		var reg sql.NullString
		if err := db.QueryRowContext(checkCtx, `SELECT to_regclass($1)::text`, tbl).Scan(&reg); err != nil {
			return nil, fmt.Errorf("backup-worker table readiness probe failed for %q: %w", tbl, err)
		}
		if !reg.Valid || reg.String == "" {
			report.MissingTables = append(report.MissingTables, tbl)
		}
	}

	// 3. Evaluate fail-closed readiness conditions.
	if report.HasTrackingTable && report.MigrationDirty {
		return report, &SchemaNotReadyError{
			Report: report,
			Reason: fmt.Sprintf("schema_migrations is dirty at version %d", report.MigrationVersion),
		}
	}
	if len(report.MissingTables) > 0 {
		return report, &SchemaNotReadyError{
			Report: report,
			Reason: fmt.Sprintf("%d required backup/explorer table(s) missing", len(report.MissingTables)),
		}
	}
	if report.HasTrackingTable && report.MigrationVersion < RequiredBackupWorkerSchemaVersion {
		return report, &SchemaNotReadyError{
			Report: report,
			Reason: fmt.Sprintf("migration version %d is older than required version %d",
				report.MigrationVersion, RequiredBackupWorkerSchemaVersion),
		}
	}

	return report, nil
}
