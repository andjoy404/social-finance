-- Migration 103: Additive Tenant Backup, Restore Journals, Per-RT Retention,
-- and Explicit System Backup Status & Verification Delegation.
-- Strictly additive & backward-compatible; does NOT drop or mutate existing rows.

-- 1. Expand system_backups status constraint & add worker verification delegation + retention hold.
ALTER TABLE system_backups
    DROP CONSTRAINT IF EXISTS system_backups_status_check;

ALTER TABLE system_backups
    ADD CONSTRAINT system_backups_status_check
    CHECK (status IN (
        'pending', 'queued', 'running', 'completed', 'failed',
        'corrupted', 'restoring', 'restored', 'deleting', 'deleted'
    ));

ALTER TABLE system_backups
    ADD COLUMN IF NOT EXISTS verify_requested_at TIMESTAMPTZ NULL,
    ADD COLUMN IF NOT EXISTS verify_requested_by UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS retention_hold BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS retention_hold_reason TEXT NULL;

CREATE INDEX IF NOT EXISTS idx_system_backups_verify_requested
    ON system_backups (verify_requested_at ASC)
    WHERE verify_requested_at IS NOT NULL AND deleted_at IS NULL;

-- 2. Expand backup_activity_logs categories for tenant backup & restore audit trail.
ALTER TABLE backup_activity_logs
    DROP CONSTRAINT IF EXISTS backup_activity_logs_category_check;

ALTER TABLE backup_activity_logs
    ADD CONSTRAINT backup_activity_logs_category_check
    CHECK (category IN (
        'retention', 'archive', 'restore',
        'system_backup', 'system_import', 'system_recovery',
        'tenant_backup', 'tenant_restore',
        'image_optimization', 'settings'
    ));

-- 3. Tenant Backups catalog (isolated per RT, stored under social-finance-backups/tenants/{rt_id}/{backup_id}/).
CREATE TABLE IF NOT EXISTS tenant_backups (
    id                    UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    idempotency_key       TEXT NULL,
    backup_code           TEXT NOT NULL,
    scope                 TEXT NOT NULL DEFAULT 'tenant' CHECK (scope IN ('tenant')),
    tenant_type           TEXT NOT NULL DEFAULT 'rt' CHECK (tenant_type IN ('rt')),
    rt_id                 UUID NOT NULL REFERENCES rts(id) ON DELETE RESTRICT,
    trigger_type          TEXT NOT NULL DEFAULT 'manual' CHECK (trigger_type IN ('manual', 'scheduled')),
    triggered_by          UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    app_version           TEXT NOT NULL,
    db_schema_version     INTEGER NOT NULL,
    format_version        TEXT NOT NULL DEFAULT '2.0',
    status                TEXT NOT NULL DEFAULT 'pending' CHECK (status IN (
        'pending', 'running', 'completed', 'failed',
        'corrupted', 'restoring', 'restored', 'deleting', 'deleted'
    )),
    integrity_status      TEXT NOT NULL DEFAULT 'pending' CHECK (integrity_status IN ('pending', 'verified', 'failed')),
    hmac_status           TEXT NOT NULL DEFAULT 'pending' CHECK (hmac_status IN ('pending', 'verified', 'key_rotated', 'unsigned', 'failed')),
    backup_bucket         TEXT NOT NULL,
    prefix_key            TEXT NOT NULL,
    manifest_object_key   TEXT NULL,
    checksums_object_key  TEXT NULL,
    manifest_sha256       TEXT NULL,
    root_sha256           TEXT NULL,
    manifest_json         JSONB NULL,
    table_counts_json     JSONB NOT NULL DEFAULT '{}',
    object_count          INTEGER NOT NULL DEFAULT 0,
    shared_object_count   INTEGER NOT NULL DEFAULT 0,
    db_size_bytes         BIGINT NOT NULL DEFAULT 0,
    objects_size_bytes    BIGINT NOT NULL DEFAULT 0,
    total_size_bytes      BIGINT NOT NULL DEFAULT 0,
    retention_hold        BOOLEAN NOT NULL DEFAULT false,
    retention_hold_reason TEXT NULL,
    error_message         TEXT NULL,
    verify_requested_at   TIMESTAMPTZ NULL,
    started_at            TIMESTAMPTZ NULL,
    finished_at           TIMESTAMPTZ NULL,
    verified_at           TIMESTAMPTZ NULL,
    deleted_at            TIMESTAMPTZ NULL,
    deleted_by            UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS uniq_tenant_backups_code_active
    ON tenant_backups (backup_code)
    WHERE deleted_at IS NULL;

CREATE UNIQUE INDEX IF NOT EXISTS uniq_tenant_backups_idempotency_active
    ON tenant_backups (idempotency_key)
    WHERE idempotency_key IS NOT NULL AND deleted_at IS NULL;

CREATE UNIQUE INDEX IF NOT EXISTS uniq_tenant_backups_single_running_per_rt
    ON tenant_backups (rt_id)
    WHERE status = 'running';

CREATE INDEX IF NOT EXISTS idx_tenant_backups_rt_created
    ON tenant_backups (rt_id, created_at DESC)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_tenant_backups_status
    ON tenant_backups (status, created_at ASC)
    WHERE deleted_at IS NULL;

-- 4. Tenant Restore Journals (staging, crash recovery, idempotent recovery, tenant-level lock).
CREATE TABLE IF NOT EXISTS tenant_restore_journals (
    id                     UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_backup_id       UUID NOT NULL REFERENCES tenant_backups(id) ON DELETE RESTRICT,
    rt_id                  UUID NOT NULL REFERENCES rts(id) ON DELETE RESTRICT,
    requested_by           UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    actor_role             TEXT NOT NULL,
    phase                  TEXT NOT NULL DEFAULT 'pending' CHECK (phase IN (
        'pending', 'validating', 'staging', 'db_committing',
        'objects_restoring', 'verifying', 'completed',
        'failed', 'rolled_back', 'needs_recovery'
    )),
    status                 TEXT NOT NULL DEFAULT 'pending' CHECK (status IN (
        'pending', 'running', 'completed', 'failed', 'rolled_back', 'needs_recovery'
    )),
    validation_report      JSONB NOT NULL DEFAULT '{}',
    staging_summary        JSONB NOT NULL DEFAULT '{}',
    objects_restored       INTEGER NOT NULL DEFAULT 0,
    objects_skipped_shared INTEGER NOT NULL DEFAULT 0,
    rows_restored          JSONB NOT NULL DEFAULT '{}',
    error_message          TEXT NULL,
    correlation_id         TEXT NULL,
    started_at             TIMESTAMPTZ NULL,
    finished_at            TIMESTAMPTZ NULL,
    created_at             TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS uniq_tenant_restore_active_per_rt
    ON tenant_restore_journals (rt_id)
    WHERE status IN ('pending', 'running');

CREATE INDEX IF NOT EXISTS idx_tenant_restore_journals_rt_created
    ON tenant_restore_journals (rt_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_tenant_restore_journals_backup
    ON tenant_restore_journals (tenant_backup_id, created_at DESC);

-- 5. Per-RT Tenant Retention Config (independent from global System Backup retention).
CREATE TABLE IF NOT EXISTS tenant_retention_configs (
    rt_id                   UUID PRIMARY KEY REFERENCES rts(id) ON DELETE CASCADE,
    max_backup_sets         INTEGER NOT NULL DEFAULT 7 CHECK (max_backup_sets BETWEEN 1 AND 100),
    retention_days          INTEGER NOT NULL DEFAULT 90 CHECK (retention_days BETWEEN 7 AND 3650),
    auto_prune_enabled      BOOLEAN NOT NULL DEFAULT false,
    schedule_enabled        BOOLEAN NOT NULL DEFAULT false,
    schedule_interval_hours INTEGER NOT NULL DEFAULT 24 CHECK (schedule_interval_hours BETWEEN 1 AND 720),
    schedule_time_wib       TEXT NOT NULL DEFAULT '03:00',
    last_scheduled_run_at   TIMESTAMPTZ NULL,
    updated_by              UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now()
);
