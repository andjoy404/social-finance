-- Migration 107: Historical Backup Explorer & Non-Destructive Restore Metadata.
-- Strictly additive & isolated inside the Historical Backup Domain.
-- Does NOT modify any operational table or mutate existing historical rows.

-- 1. Historical Explorer Snapshots (read-only snapshot index for RT & System backups).
CREATE TABLE IF NOT EXISTS historical_explorer_snapshots (
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    backup_type          TEXT NOT NULL CHECK (backup_type IN ('tenant', 'system')),
    backup_id            UUID NOT NULL,
    backup_code          TEXT NOT NULL,
    scope                TEXT NOT NULL CHECK (scope IN ('rt', 'system')),
    rt_id                UUID NULL REFERENCES rts(id) ON DELETE RESTRICT,
    rt_name              TEXT NULL,
    snapshot_at          TIMESTAMPTZ NOT NULL,
    status               TEXT NOT NULL DEFAULT 'indexing' CHECK (status IN (
        'queued', 'validating', 'indexing', 'ready', 'failed', 'cancelled'
    )),
    is_archived          BOOLEAN NOT NULL DEFAULT false,
    archive_bucket       TEXT NULL,
    archive_prefix       TEXT NULL,
    archived_at          TIMESTAMPTZ NULL,
    pinned_in_explorer   BOOLEAN NOT NULL DEFAULT false,
    financial_summary    JSONB NOT NULL DEFAULT '{}',
    module_summary       JSONB NOT NULL DEFAULT '{}',
    module_records       JSONB NOT NULL DEFAULT '{}',
    indexed_object_count INTEGER NOT NULL DEFAULT 0,
    indexed_bytes        BIGINT NOT NULL DEFAULT 0,
    manifest_sha256      TEXT NULL,
    root_sha256          TEXT NULL,
    error_message        TEXT NULL,
    restored_by          UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    restored_by_role     TEXT NULL,
    last_indexed_at      TIMESTAMPTZ NULL,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT uniq_historical_explorer_snapshot_backup UNIQUE (backup_type, backup_id)
);

CREATE INDEX IF NOT EXISTS idx_historical_explorer_snapshots_rt
    ON historical_explorer_snapshots (rt_id, snapshot_at DESC)
    WHERE rt_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_historical_explorer_snapshots_type_status
    ON historical_explorer_snapshots (backup_type, status, snapshot_at DESC);

-- 2. Historical Explorer Objects (strictly pointing to historical/archive bucket, NEVER active bucket).
CREATE TABLE IF NOT EXISTS historical_explorer_objects (
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    snapshot_id          UUID NOT NULL REFERENCES historical_explorer_snapshots(id) ON DELETE CASCADE,
    backup_type          TEXT NOT NULL CHECK (backup_type IN ('tenant', 'system')),
    backup_id            UUID NOT NULL,
    rt_id                UUID NULL,
    module               TEXT NOT NULL DEFAULT 'other',
    original_key         TEXT NOT NULL,
    source_backup_bucket TEXT NOT NULL,
    source_backup_key    TEXT NOT NULL,
    explorer_bucket      TEXT NOT NULL,
    explorer_key         TEXT NOT NULL,
    content_type         TEXT NOT NULL DEFAULT 'application/octet-stream',
    size_bytes           BIGINT NOT NULL DEFAULT 0,
    sha256               TEXT NOT NULL,
    is_shared            BOOLEAN NOT NULL DEFAULT false,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT uniq_historical_explorer_object_key UNIQUE (snapshot_id, original_key)
);

CREATE INDEX IF NOT EXISTS idx_historical_explorer_objects_snapshot_mod
    ON historical_explorer_objects (snapshot_id, module, original_key);

-- 3. Additive archive metadata on tenant_backups & system_backups (historical domain only).
-- Guarded with to_regclass() so databases upgrading from v106 (where 097-103 were added
-- retroactively) proceed cleanly to migration 108_reconcile_backup_and_explorer_schema.
DO $$
BEGIN
    IF to_regclass('public.tenant_backups') IS NOT NULL THEN
        ALTER TABLE tenant_backups
            ADD COLUMN IF NOT EXISTS archived_at TIMESTAMPTZ NULL,
            ADD COLUMN IF NOT EXISTS archive_bucket TEXT NULL,
            ADD COLUMN IF NOT EXISTS archive_prefix TEXT NULL,
            ADD COLUMN IF NOT EXISTS archive_requested_at TIMESTAMPTZ NULL,
            ADD COLUMN IF NOT EXISTS archive_requested_by UUID NULL;
    END IF;

    IF to_regclass('public.system_backups') IS NOT NULL THEN
        ALTER TABLE system_backups
            ADD COLUMN IF NOT EXISTS archived_at TIMESTAMPTZ NULL,
            ADD COLUMN IF NOT EXISTS archive_bucket TEXT NULL,
            ADD COLUMN IF NOT EXISTS archive_prefix TEXT NULL;
    END IF;

    IF to_regclass('public.tenant_restore_journals') IS NOT NULL THEN
        ALTER TABLE tenant_restore_journals
            DROP CONSTRAINT IF EXISTS tenant_restore_journals_phase_check;

        ALTER TABLE tenant_restore_journals
            ADD CONSTRAINT tenant_restore_journals_phase_check
            CHECK (phase IN (
                'pending', 'queued', 'validating', 'staging', 'indexing',
                'db_committing', 'objects_restoring', 'verifying',
                'ready', 'completed', 'failed', 'cancelled', 'rolled_back', 'needs_recovery'
            ));

        ALTER TABLE tenant_restore_journals
            DROP CONSTRAINT IF EXISTS tenant_restore_journals_status_check;

        ALTER TABLE tenant_restore_journals
            ADD CONSTRAINT tenant_restore_journals_status_check
            CHECK (status IN (
                'pending', 'queued', 'running', 'validating', 'indexing',
                'ready', 'completed', 'failed', 'cancelled', 'rolled_back', 'needs_recovery'
            ));
    END IF;

    IF to_regclass('public.backup_activity_logs') IS NOT NULL THEN
        ALTER TABLE backup_activity_logs
            DROP CONSTRAINT IF EXISTS backup_activity_logs_category_check;

        ALTER TABLE backup_activity_logs
            ADD CONSTRAINT backup_activity_logs_category_check
            CHECK (category IN (
                'retention', 'archive', 'restore',
                'system_backup', 'system_import', 'system_recovery',
                'tenant_backup', 'tenant_restore',
                'historical_restore', 'explorer',
                'image_optimization', 'settings'
            ));
    END IF;
END
$$;
