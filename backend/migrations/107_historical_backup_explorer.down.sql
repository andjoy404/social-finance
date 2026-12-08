-- Rollback Migration 107: Remove additive Historical Backup Explorer tables & columns.
-- Note: Operational tables are untouched.

DROP TABLE IF EXISTS historical_explorer_objects;
DROP TABLE IF EXISTS historical_explorer_snapshots;

ALTER TABLE tenant_backups
    DROP COLUMN IF EXISTS archived_at,
    DROP COLUMN IF EXISTS archive_bucket,
    DROP COLUMN IF EXISTS archive_prefix,
    DROP COLUMN IF EXISTS archive_requested_at,
    DROP COLUMN IF EXISTS archive_requested_by;

ALTER TABLE system_backups
    DROP COLUMN IF EXISTS archived_at,
    DROP COLUMN IF EXISTS archive_bucket,
    DROP COLUMN IF EXISTS archive_prefix;
