-- Migration 099: System backup configuration, backup catalog, components, import sessions, and backup activity logs

CREATE TABLE IF NOT EXISTS system_backup_configs (
    id                              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    scope                           TEXT NOT NULL UNIQUE CHECK (scope = 'global'),
    max_backup_sets                 INTEGER NULL CHECK (max_backup_sets IS NULL OR max_backup_sets >= 1),
    max_backup_storage_gb           INTEGER NULL CHECK (max_backup_storage_gb IS NULL OR max_backup_storage_gb >= 1),
    warning_threshold_percent       INTEGER NOT NULL DEFAULT 80 CHECK (warning_threshold_percent >= 50 AND warning_threshold_percent <= 99),
    min_free_disk_gb                INTEGER NOT NULL DEFAULT 8 CHECK (min_free_disk_gb >= 1),
    count_imported_toward_set_limit BOOLEAN NOT NULL DEFAULT false,
    auto_prune_enabled              BOOLEAN NOT NULL DEFAULT false CHECK (auto_prune_enabled = false),
    schedule_enabled                BOOLEAN NOT NULL DEFAULT false,
    schedule_interval_hours         INTEGER NOT NULL DEFAULT 24 CHECK (schedule_interval_hours >= 1 AND schedule_interval_hours <= 168),
    schedule_time_wib               TEXT NOT NULL DEFAULT '03:00' CHECK (schedule_time_wib ~ '^([01][0-9]|2[0-3]):[0-5][0-9]$'),
    last_scheduled_run_at           TIMESTAMPTZ NULL,
    updated_by                      UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    created_at                      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at                      TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Seed initial defaults (editable in UI, never hardcoded in Go logic)
INSERT INTO system_backup_configs (
    scope, max_backup_sets, max_backup_storage_gb, warning_threshold_percent,
    min_free_disk_gb, count_imported_toward_set_limit, auto_prune_enabled,
    schedule_enabled, schedule_interval_hours, schedule_time_wib
)
VALUES ('global', 10, 20, 80, 8, false, false, false, 24, '03:00')
ON CONFLICT (scope) DO NOTHING;

CREATE TABLE IF NOT EXISTS system_backups (
    id                         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    idempotency_key            TEXT NULL,
    backup_code                TEXT NOT NULL UNIQUE,
    source                     TEXT NOT NULL DEFAULT 'generated' CHECK (source IN ('generated', 'imported')),
    original_backup_id         UUID NOT NULL,
    duplicate_of_backup_id     UUID NULL REFERENCES system_backups(id) ON DELETE SET NULL,
    trigger_type               TEXT NOT NULL CHECK (trigger_type IN ('manual', 'scheduled', 'import')),
    triggered_by               UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    app_version                TEXT NOT NULL,
    db_schema_version          INTEGER NOT NULL DEFAULT 0,
    status                     TEXT NOT NULL CHECK (status IN ('queued', 'running', 'completed', 'failed', 'corrupted', 'deleting', 'deleted')),
    integrity_status           TEXT NOT NULL DEFAULT 'pending' CHECK (integrity_status IN ('pending', 'verified', 'failed')),
    hmac_status                TEXT NOT NULL DEFAULT 'verified' CHECK (hmac_status IN ('verified', 'key_rotated', 'unsigned', 'failed')),
    backup_bucket              TEXT NOT NULL,
    prefix_key                 TEXT NOT NULL,
    manifest_object_key        TEXT NULL,
    manifest_sha256            TEXT NULL,
    root_sha256                TEXT NULL,
    manifest_json              JSONB NULL,
    db_summary_json            JSONB NULL,
    db_size_bytes              BIGINT NOT NULL DEFAULT 0,
    active_storage_size_bytes  BIGINT NOT NULL DEFAULT 0,
    archive_storage_size_bytes BIGINT NOT NULL DEFAULT 0,
    total_size_bytes           BIGINT NOT NULL DEFAULT 0,
    is_same_host_warning       BOOLEAN NOT NULL DEFAULT true,
    download_count             INTEGER NOT NULL DEFAULT 0,
    last_downloaded_at         TIMESTAMPTZ NULL,
    offsite_synced_at          TIMESTAMPTZ NULL,
    error_message              TEXT NULL,
    original_backup_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    imported_at                TIMESTAMPTZ NULL,
    imported_by                UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    started_at                 TIMESTAMPTZ NULL,
    finished_at                TIMESTAMPTZ NULL,
    verified_at                TIMESTAMPTZ NULL,
    deleted_at                 TIMESTAMPTZ NULL,
    deleted_by                 UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    created_at                 TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at                 TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS uniq_system_backups_single_running
    ON system_backups ((1))
    WHERE status = 'running';

CREATE UNIQUE INDEX IF NOT EXISTS uniq_system_backups_idempotency
    ON system_backups (idempotency_key)
    WHERE idempotency_key IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_system_backups_created
    ON system_backups (created_at DESC);

CREATE INDEX IF NOT EXISTS idx_system_backups_status_source
    ON system_backups (status, source, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_system_backups_original_id
    ON system_backups (original_backup_id)
    WHERE deleted_at IS NULL;

CREATE TABLE IF NOT EXISTS system_backup_components (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    backup_id       UUID NOT NULL REFERENCES system_backups(id) ON DELETE CASCADE,
    component_type  TEXT NOT NULL CHECK (component_type IN ('postgres', 'rustfs_active', 'rustfs_archive', 'objects_index', 'db_summary', 'manifest', 'manifest_checksum')),
    object_key      TEXT NOT NULL,
    size_bytes      BIGINT NOT NULL DEFAULT 0 CHECK (size_bytes >= 0),
    object_count    INTEGER NULL,
    sha256_checksum TEXT NOT NULL CHECK (char_length(sha256_checksum) = 64),
    status          TEXT NOT NULL CHECK (status IN ('pending', 'running', 'completed', 'failed', 'verified', 'mismatch')),
    error_message   TEXT NULL,
    started_at      TIMESTAMPTZ NULL,
    finished_at     TIMESTAMPTZ NULL,
    UNIQUE (backup_id, component_type)
);

CREATE INDEX IF NOT EXISTS idx_system_backup_components_backup
    ON system_backup_components (backup_id);

-- Resumable chunked upload sessions for Import for Browsing (Tier 1)
CREATE TABLE IF NOT EXISTS backup_import_sessions (
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    uploaded_by          UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    original_filename    TEXT NOT NULL,
    expected_size_bytes  BIGINT NOT NULL CHECK (expected_size_bytes > 0),
    chunk_size_bytes     INTEGER NOT NULL CHECK (chunk_size_bytes > 0),
    total_chunks         INTEGER NOT NULL CHECK (total_chunks > 0),
    uploaded_chunks      JSONB NOT NULL DEFAULT '[]',
    staging_bucket       TEXT NOT NULL,
    staging_object_key   TEXT NOT NULL,
    s3_upload_id         TEXT NOT NULL DEFAULT '',
    detected_backup_id   UUID NULL,
    detected_backup_code TEXT NULL,
    detected_root_sha256 TEXT NULL,
    detected_manifest    JSONB NULL,
    conflict_backup_id   UUID NULL REFERENCES system_backups(id) ON DELETE SET NULL,
    conflict_same_hash   BOOLEAN NOT NULL DEFAULT false,
    conflict_resolution  TEXT NULL CHECK (conflict_resolution IN ('skip', 'import_as_new_copy')),
    result_backup_id     UUID NULL REFERENCES system_backups(id) ON DELETE SET NULL,
    status               TEXT NOT NULL CHECK (status IN ('uploading', 'validating', 'conflict', 'imported', 'failed', 'aborted', 'expired')),
    validation_errors    JSONB NOT NULL DEFAULT '[]',
    error_message        TEXT NULL,
    expires_at           TIMESTAMPTZ NOT NULL,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS uniq_import_sessions_single_active
    ON backup_import_sessions ((1))
    WHERE status IN ('uploading', 'validating');

CREATE INDEX IF NOT EXISTS idx_import_sessions_created
    ON backup_import_sessions (created_at DESC);

-- Recovery preflight plan tokens (separate workflow, SuperAdmin only)
CREATE TABLE IF NOT EXISTS system_recovery_plans (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    backup_id           UUID NOT NULL REFERENCES system_backups(id) ON DELETE RESTRICT,
    requested_by        UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    plan_token_hash     TEXT NOT NULL UNIQUE,
    status              TEXT NOT NULL CHECK (status IN ('preflight_passed', 'preflight_failed', 'executed', 'expired', 'cancelled')),
    preflight_report    JSONB NOT NULL DEFAULT '{}',
    cli_command         TEXT NOT NULL,
    expires_at          TIMESTAMPTZ NOT NULL,
    executed_at         TIMESTAMPTZ NULL,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_recovery_plans_backup
    ON system_recovery_plans (backup_id, created_at DESC);

-- Dedicated append-only activity log (supports global SuperAdmin, RW, and RT scopes without CASCADE loss)
CREATE TABLE IF NOT EXISTS backup_activity_logs (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    category      TEXT NOT NULL CHECK (category IN ('retention', 'archive', 'restore', 'system_backup', 'system_import', 'system_recovery', 'image_optimization', 'settings')),
    action        TEXT NOT NULL,
    actor_user_id UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    actor_name    TEXT NULL,
    actor_role    TEXT NULL,
    rt_id         UUID NULL REFERENCES rts(id) ON DELETE SET NULL,
    rw_id         UUID NULL REFERENCES rws(id) ON DELETE SET NULL,
    target_type   TEXT NOT NULL,
    target_id     TEXT NOT NULL,
    status        TEXT NOT NULL CHECK (status IN ('success', 'partial', 'failed', 'denied')),
    details       JSONB NULL,
    error_message TEXT NULL,
    ip_address    TEXT NULL,
    request_id    TEXT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_backup_activity_created
    ON backup_activity_logs (created_at DESC);

CREATE INDEX IF NOT EXISTS idx_backup_activity_rt_created
    ON backup_activity_logs (rt_id, created_at DESC)
    WHERE rt_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_backup_activity_cat_status
    ON backup_activity_logs (category, status, created_at DESC);
