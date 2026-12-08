package migration_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"social-finance/internal/testutil"
)

func TestBackupMigrationDownRefusesToDropRecordedData(t *testing.T) {
	pool := testutil.GetTestPool(t)
	tests := []struct {
		name        string
		migration   string
		seedSQL     string
		seedArgs    []any
		errorPhrase string
	}{
		{
			name:      "097 storage registry",
			migration: "097_storage_objects_and_references.down.sql",
			seedSQL: `
				INSERT INTO storage_objects (
					owner_scope, module_code, submenu_code, category, entity_type,
					active_bucket, object_key, original_filename, mime_type,
					size_bytes, sha256_checksum
				) VALUES (
					'system', 'sistem', 'migration-test', 'document', 'migration_test',
					'active', $1, 'guard.txt', 'text/plain', 0, repeat('0', 64)
				)
			`,
			seedArgs:    []any{"migration-down-guard-" + uuid.NewString()},
			errorPhrase: "refusing to drop migration 097",
		},
		{
			name:      "098 archive metadata",
			migration: "098_file_archive_and_retention.down.sql",
			seedSQL: `
				INSERT INTO archive_jobs (
					trigger_type, retention_days_snapshot, batch_size_snapshot, status
				) VALUES ('manual', 365, 100, 'completed')
			`,
			errorPhrase: "refusing to drop migration 098",
		},
		{
			name:      "099 backup metadata",
			migration: "099_system_backup_and_imports.down.sql",
			seedSQL: `
				INSERT INTO backup_activity_logs (
					category, action, target_type, target_id, status
				) VALUES ('system_recovery', 'migration_down_guard_test', 'test', 'test', 'success')
			`,
			errorPhrase: "refusing to drop migration 099",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tx, err := pool.Raw().BeginTx(context.Background(), nil)
			if err != nil {
				t.Fatalf("begin transaction: %v", err)
			}
			defer tx.Rollback()

			if _, err := tx.ExecContext(context.Background(), tt.seedSQL, tt.seedArgs...); err != nil {
				t.Fatalf("seed protected metadata: %v", err)
			}

			path := filepath.Join("..", "..", "migrations", tt.migration)
			downSQL, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read down migration %q: %v", path, err)
			}

			_, err = tx.ExecContext(context.Background(), string(downSQL))
			if err == nil || !strings.Contains(err.Error(), tt.errorPhrase) {
				t.Fatalf("expected migration guard error containing %q, got %v", tt.errorPhrase, err)
			}
		})
	}
}
