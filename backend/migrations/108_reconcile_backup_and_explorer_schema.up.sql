-- Migration 108: Idempotent, strictly additive reconciliation of Backup, Archive,
-- Storage Registry, Tenant Backup/Restore, and Historical Backup Explorer schema.
--
-- Why this exists:
--   Production databases that reached schema_migrations.version = 106 (migrations
--   104-106) before migrations 097-103 were committed had golang-migrate skip
--   versions <= 106. This migration idempotently ensures every table, column,
--   index, constraint, and backup RBAC permission from 097-103 and 107 exists
--   without ever dropping, truncating, or mutating any operational data.

-- ==================== Reconcile from 097_storage_objects_and_references.up.sql ====================
-- Migration 097: Centralized storage object registry, multi-reference tracking, and deferred deletes
-- Additive only: does NOT alter or mutate any existing domain or ledger tables.

CREATE TABLE IF NOT EXISTS storage_objects (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_scope         TEXT NOT NULL CHECK (owner_scope IN ('rt', 'rw', 'system')),
    rt_id               UUID NULL REFERENCES rts(id) ON DELETE RESTRICT,
    rw_id               UUID NULL REFERENCES rws(id) ON DELETE RESTRICT,
    module_code         TEXT NOT NULL CHECK (module_code IN ('keuangan', 'warga', 'keamanan', 'komunikasi', 'operasional', 'rw', 'sistem')),
    submenu_code        TEXT NOT NULL CHECK (char_length(submenu_code) > 0),
    category            TEXT NOT NULL CHECK (category IN (
        'profile', 'profile_thumb', 'payment_proof', 'rw_kas_proof',
        'activity', 'announcement', 'banner', 'banner_template',
        'notification', 'waste_truck', 'patrol', 'paket', 'guest_book',
        'general', 'document'
    )),
    entity_type         TEXT NOT NULL CHECK (char_length(entity_type) > 0),
    entity_id           UUID NULL,
    entity_label        TEXT NULL,
    active_bucket       TEXT NOT NULL CHECK (char_length(active_bucket) > 0),
    object_key          TEXT NOT NULL UNIQUE CHECK (char_length(object_key) > 0),
    original_filename   TEXT NOT NULL CHECK (char_length(original_filename) > 0),
    mime_type           TEXT NOT NULL CHECK (char_length(mime_type) > 0),
    is_image            BOOLEAN NOT NULL DEFAULT true,
    width               INTEGER NULL CHECK (width IS NULL OR width > 0),
    height              INTEGER NULL CHECK (height IS NULL OR height > 0),
    has_alpha           BOOLEAN NOT NULL DEFAULT false,
    size_bytes          BIGINT NOT NULL CHECK (size_bytes >= 0),
    original_size_bytes BIGINT NULL CHECK (original_size_bytes IS NULL OR original_size_bytes >= 0),
    sha256_checksum     TEXT NOT NULL CHECK (char_length(sha256_checksum) = 64),
    is_optimized        BOOLEAN NOT NULL DEFAULT false,
    storage_tier        TEXT NOT NULL DEFAULT 'active' CHECK (storage_tier IN ('active', 'archiving', 'archived', 'missing', 'deleted')),
    is_archive_exempt   BOOLEAN NOT NULL DEFAULT false,
    exempt_reason       TEXT NULL,
    uploaded_by         UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    uploaded_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    archived_at         TIMESTAMPTZ NULL,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT chk_storage_objects_owner CHECK (
        (owner_scope = 'rt' AND rt_id IS NOT NULL AND rw_id IS NULL) OR
        (owner_scope = 'rw' AND rw_id IS NOT NULL AND rt_id IS NULL) OR
        (owner_scope = 'system' AND rt_id IS NULL AND rw_id IS NULL)
    )
);

CREATE INDEX IF NOT EXISTS idx_storage_objects_rt_tier_uploaded
    ON storage_objects (rt_id, storage_tier, uploaded_at)
    WHERE rt_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_storage_objects_rw_tier_uploaded
    ON storage_objects (rw_id, storage_tier, uploaded_at)
    WHERE rw_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_storage_objects_retention_scan
    ON storage_objects (storage_tier, is_archive_exempt, uploaded_at)
    WHERE storage_tier = 'active' AND is_archive_exempt = false;

CREATE INDEX IF NOT EXISTS idx_storage_objects_entity
    ON storage_objects (entity_type, entity_id)
    WHERE entity_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_storage_objects_module_submenu
    ON storage_objects (module_code, submenu_code, category);

-- Multi-reference tracking so shared keys (templates -> logs, activities/announcements -> banners)
-- are never duplicated or archived while any active reference remains.
CREATE TABLE IF NOT EXISTS storage_object_references (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    storage_object_id UUID NOT NULL REFERENCES storage_objects(id) ON DELETE CASCADE,
    owner_scope       TEXT NOT NULL CHECK (owner_scope IN ('rt', 'rw', 'system')),
    rt_id             UUID NULL REFERENCES rts(id) ON DELETE RESTRICT,
    rw_id             UUID NULL REFERENCES rws(id) ON DELETE RESTRICT,
    entity_type       TEXT NOT NULL CHECK (char_length(entity_type) > 0),
    entity_id         UUID NOT NULL,
    ref_role          TEXT NOT NULL DEFAULT 'primary',
    is_active_ref     BOOLEAN NOT NULL DEFAULT true,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (storage_object_id, entity_type, entity_id, ref_role)
);

CREATE INDEX IF NOT EXISTS idx_storage_object_refs_obj_active
    ON storage_object_references (storage_object_id, is_active_ref);

CREATE INDEX IF NOT EXISTS idx_storage_object_refs_entity
    ON storage_object_references (entity_type, entity_id);

-- Deferred physical object deletions queued during coordinated System Backup windows
-- so PostgreSQL snapshots and RustFS snapshots remain referentially consistent.
CREATE TABLE IF NOT EXISTS storage_deferred_deletes (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    bucket_name  TEXT NOT NULL CHECK (char_length(bucket_name) > 0),
    object_key   TEXT NOT NULL CHECK (char_length(object_key) > 0),
    reason       TEXT NOT NULL DEFAULT 'backup_in_progress',
    status       TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'completed', 'failed')),
    attempts     INTEGER NOT NULL DEFAULT 0,
    last_error   TEXT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    processed_at TIMESTAMPTZ NULL
);

CREATE INDEX IF NOT EXISTS idx_storage_deferred_deletes_pending
    ON storage_deferred_deletes (status, created_at)
    WHERE status = 'pending';

-- ==================== Reconcile from 098_file_archive_and_retention.up.sql ====================
-- Migration 098: File retention configuration, permanent archive metadata, archive jobs, and read-only restore sessions

CREATE TABLE IF NOT EXISTS storage_retention_configs (
    id                          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    scope                       TEXT NOT NULL UNIQUE CHECK (scope = 'global'),
    retention_days              INTEGER NOT NULL DEFAULT 365 CHECK (retention_days >= 1 AND retention_days <= 3650),
    scheduler_enabled           BOOLEAN NOT NULL DEFAULT true,
    scheduler_interval_hours    INTEGER NOT NULL DEFAULT 24 CHECK (scheduler_interval_hours >= 1 AND scheduler_interval_hours <= 168),
    schedule_time_wib           TEXT NOT NULL DEFAULT '02:00' CHECK (schedule_time_wib ~ '^([01][0-9]|2[0-3]):[0-5][0-9]$'),
    batch_size                  INTEGER NOT NULL DEFAULT 100 CHECK (batch_size >= 1 AND batch_size <= 500),
    permanent_archive_enabled   BOOLEAN NOT NULL DEFAULT true CHECK (permanent_archive_enabled = true),
    image_optimization_enabled  BOOLEAN NOT NULL DEFAULT true,
    exempt_active_profiles      BOOLEAN NOT NULL DEFAULT true,
    exempt_active_templates     BOOLEAN NOT NULL DEFAULT true,
    exempt_active_banners       BOOLEAN NOT NULL DEFAULT true,
    exempt_active_activities    BOOLEAN NOT NULL DEFAULT true,
    exempt_pending_transactions BOOLEAN NOT NULL DEFAULT true,
    exempt_active_packages      BOOLEAN NOT NULL DEFAULT true,
    last_scheduled_run_at       TIMESTAMPTZ NULL,
    updated_by                  UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    created_at                  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at                  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Seed default global retention configuration (idempotent)
INSERT INTO storage_retention_configs (
    scope, retention_days, scheduler_enabled, scheduler_interval_hours,
    schedule_time_wib, batch_size, permanent_archive_enabled, image_optimization_enabled
)
VALUES ('global', 365, true, 24, '02:00', 100, true, true)
ON CONFLICT (scope) DO NOTHING;

CREATE TABLE IF NOT EXISTS archive_jobs (
    id                      UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    idempotency_key         TEXT NULL,
    trigger_type            TEXT NOT NULL CHECK (trigger_type IN ('scheduled', 'manual')),
    triggered_by            UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    scope_rt_id             UUID NULL REFERENCES rts(id) ON DELETE SET NULL,
    dry_run                 BOOLEAN NOT NULL DEFAULT false,
    retention_days_snapshot INTEGER NOT NULL,
    batch_size_snapshot     INTEGER NOT NULL,
    status                  TEXT NOT NULL CHECK (status IN ('queued', 'running', 'completed', 'partial_failed', 'failed', 'cancelled')),
    total_candidates        INTEGER NOT NULL DEFAULT 0,
    succeeded_count         INTEGER NOT NULL DEFAULT 0,
    failed_count            INTEGER NOT NULL DEFAULT 0,
    skipped_count           INTEGER NOT NULL DEFAULT 0,
    bytes_freed             BIGINT NOT NULL DEFAULT 0,
    error_summary           TEXT NULL,
    started_at              TIMESTAMPTZ NULL,
    finished_at             TIMESTAMPTZ NULL,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS uniq_archive_jobs_single_running
    ON archive_jobs ((1))
    WHERE status = 'running';

CREATE UNIQUE INDEX IF NOT EXISTS uniq_archive_jobs_idempotency
    ON archive_jobs (idempotency_key)
    WHERE idempotency_key IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_archive_jobs_status_created
    ON archive_jobs (status, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_archive_jobs_scope_rt
    ON archive_jobs (scope_rt_id, created_at DESC)
    WHERE scope_rt_id IS NOT NULL;

-- Permanent archive catalog (no auto-expiration, never auto-deleted)
CREATE TABLE IF NOT EXISTS file_archives (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    storage_object_id   UUID NOT NULL UNIQUE REFERENCES storage_objects(id) ON DELETE RESTRICT,
    owner_scope         TEXT NOT NULL CHECK (owner_scope IN ('rt', 'rw', 'system')),
    rt_id               UUID NULL REFERENCES rts(id) ON DELETE RESTRICT,
    rw_id               UUID NULL REFERENCES rws(id) ON DELETE RESTRICT,
    module_code         TEXT NOT NULL,
    submenu_code        TEXT NOT NULL,
    category            TEXT NOT NULL,
    entity_type         TEXT NOT NULL,
    entity_id           UUID NULL,
    entity_label        TEXT NULL,
    original_bucket     TEXT NOT NULL,
    original_object_key TEXT NOT NULL,
    archive_bucket      TEXT NOT NULL,
    archive_object_key  TEXT NOT NULL UNIQUE,
    original_filename   TEXT NOT NULL,
    mime_type           TEXT NOT NULL,
    size_bytes          BIGINT NOT NULL CHECK (size_bytes >= 0),
    sha256_checksum     TEXT NOT NULL CHECK (char_length(sha256_checksum) = 64),
    uploaded_at         TIMESTAMPTZ NOT NULL,
    archived_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    archived_by_job_id  UUID NULL REFERENCES archive_jobs(id) ON DELETE SET NULL,
    active_deleted_at   TIMESTAMPTZ NULL,
    verification_status TEXT NOT NULL DEFAULT 'verified' CHECK (verification_status IN ('verified', 'mismatch', 'unverified')),
    last_verified_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT chk_file_archives_owner CHECK (
        (owner_scope = 'rt' AND rt_id IS NOT NULL AND rw_id IS NULL) OR
        (owner_scope = 'rw' AND rw_id IS NOT NULL AND rt_id IS NULL) OR
        (owner_scope = 'system' AND rt_id IS NULL AND rw_id IS NULL)
    )
);

CREATE INDEX IF NOT EXISTS idx_file_archives_rt_archived
    ON file_archives (rt_id, archived_at DESC)
    WHERE rt_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_file_archives_rw_archived
    ON file_archives (rw_id, archived_at DESC)
    WHERE rw_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_file_archives_module_submenu
    ON file_archives (module_code, submenu_code, category);

CREATE INDEX IF NOT EXISTS idx_file_archives_original_key
    ON file_archives (original_object_key);

CREATE INDEX IF NOT EXISTS idx_file_archives_pending_active_delete
    ON file_archives (verification_status, active_deleted_at)
    WHERE active_deleted_at IS NULL AND verification_status = 'verified';

CREATE TABLE IF NOT EXISTS archive_job_items (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    job_id              UUID NOT NULL REFERENCES archive_jobs(id) ON DELETE CASCADE,
    storage_object_id   UUID NOT NULL REFERENCES storage_objects(id) ON DELETE RESTRICT,
    rt_id               UUID NULL REFERENCES rts(id) ON DELETE SET NULL,
    original_object_key TEXT NOT NULL,
    archive_object_key  TEXT NULL,
    step_reached        TEXT NOT NULL DEFAULT 'pending' CHECK (step_reached IN ('pending', 'copied', 'verified', 'metadata_recorded', 'active_deleted')),
    status              TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'succeeded', 'failed', 'skipped')),
    size_bytes          BIGINT NOT NULL DEFAULT 0,
    checksum_verified   BOOLEAN NOT NULL DEFAULT false,
    skip_reason         TEXT NULL,
    error_message       TEXT NULL,
    attempts            INTEGER NOT NULL DEFAULT 1,
    processed_at        TIMESTAMPTZ NULL,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (job_id, storage_object_id)
);

CREATE INDEX IF NOT EXISTS idx_archive_job_items_job_status
    ON archive_job_items (job_id, status);

-- Read-Only Restore sessions (file remains in archive bucket; never copied back to active bucket)
CREATE TABLE IF NOT EXISTS archive_restore_sessions (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    idempotency_key TEXT NULL,
    requested_by    UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    owner_scope     TEXT NOT NULL CHECK (owner_scope IN ('rt', 'rw', 'system', 'mixed')),
    rt_id           UUID NULL REFERENCES rts(id) ON DELETE RESTRICT,
    reason          TEXT NULL,
    access_mode     TEXT NOT NULL DEFAULT 'read_only' CHECK (access_mode = 'read_only'),
    status          TEXT NOT NULL CHECK (status IN ('pending', 'ready', 'partial_ready', 'failed', 'expired', 'revoked')),
    total_requested INTEGER NOT NULL CHECK (total_requested > 0),
    restored_count  INTEGER NOT NULL DEFAULT 0,
    failed_count    INTEGER NOT NULL DEFAULT 0,
    expires_at      TIMESTAMPTZ NOT NULL,
    revoked_at      TIMESTAMPTZ NULL,
    revoked_by      UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS uniq_restore_sessions_user_idempotency
    ON archive_restore_sessions (requested_by, idempotency_key)
    WHERE idempotency_key IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_restore_sessions_rt_created
    ON archive_restore_sessions (rt_id, created_at DESC)
    WHERE rt_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_restore_sessions_user_created
    ON archive_restore_sessions (requested_by, created_at DESC);

CREATE TABLE IF NOT EXISTS archive_restore_items (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    session_id        UUID NOT NULL REFERENCES archive_restore_sessions(id) ON DELETE CASCADE,
    file_archive_id   UUID NULL REFERENCES file_archives(id) ON DELETE RESTRICT,
    requested_ref_id  TEXT NOT NULL,
    rt_id             UUID NULL REFERENCES rts(id) ON DELETE RESTRICT,
    status            TEXT NOT NULL CHECK (status IN ('ready', 'failed', 'denied')),
    checksum_verified BOOLEAN NOT NULL DEFAULT false,
    error_code        TEXT NULL,
    error_message     TEXT NULL,
    view_count        INTEGER NOT NULL DEFAULT 0,
    download_count    INTEGER NOT NULL DEFAULT 0,
    last_accessed_at  TIMESTAMPTZ NULL,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (session_id, requested_ref_id)
);

CREATE INDEX IF NOT EXISTS idx_restore_items_session
    ON archive_restore_items (session_id);

-- ==================== Reconcile from 099_system_backup_and_imports.up.sql ====================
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

-- ==================== Reconcile from 100_backup_permissions.up.sql ====================
-- Migration 100: Granular permissions for Backup & File Archive module
-- Strictly grants RT-scoped archive/overview/restore/activity permissions ONLY to 'ketua'.
-- Does NOT auto-grant to wakil_ketua, bendahara, sekretaris, warga, or ketua RW.

INSERT INTO permission_types (code, domain, operation) VALUES
    ('backup.overview.read',    'backup', 'read'),
    ('backup.archive.read',     'backup', 'read'),
    ('backup.archive.restore',  'backup', 'manage'),
    ('backup.activity.read',    'backup', 'read'),
    ('backup.retention.manage', 'backup', 'manage'),
    ('backup.system.manage',    'backup', 'manage'),
    ('backup.recovery.execute', 'backup', 'execute')
ON CONFLICT (code) DO NOTHING;

-- Ketua RT receives ONLY RT-scoped overview, archive read, read-only restore, and RT activity log.
INSERT INTO position_permissions (position, permission_id)
SELECT 'ketua', id
FROM permission_types
WHERE code IN (
    'backup.overview.read',
    'backup.archive.read',
    'backup.archive.restore',
    'backup.activity.read'
)
ON CONFLICT (position, permission_id) DO NOTHING;

-- ==================== Reconcile from 101_backup_code_partial_uniqueness.up.sql ====================
ALTER TABLE system_backups
    DROP CONSTRAINT IF EXISTS system_backups_backup_code_key;

CREATE UNIQUE INDEX IF NOT EXISTS uniq_system_backups_backup_code_active
    ON system_backups (backup_code)
    WHERE deleted_at IS NULL;

DROP INDEX IF EXISTS uniq_system_backups_idempotency;

CREATE UNIQUE INDEX IF NOT EXISTS uniq_system_backups_idempotency_active
    ON system_backups (idempotency_key)
    WHERE idempotency_key IS NOT NULL AND deleted_at IS NULL;

-- ==================== Reconcile from 102_archive_rw_scope_and_fk_indexes.up.sql ====================
-- Add RW scope columns and complete missing foreign-key indexes without
-- modifying previously deployed migrations.
ALTER TABLE archive_restore_sessions
    ADD COLUMN IF NOT EXISTS rw_id UUID NULL;

ALTER TABLE archive_job_items
    ADD COLUMN IF NOT EXISTS rw_id UUID NULL;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'archive_restore_sessions_rw_id_fkey'
    ) THEN
        ALTER TABLE archive_restore_sessions
            ADD CONSTRAINT archive_restore_sessions_rw_id_fkey
            FOREIGN KEY (rw_id) REFERENCES rws(id) ON DELETE RESTRICT;
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'archive_job_items_rw_id_fkey'
    ) THEN
        ALTER TABLE archive_job_items
            ADD CONSTRAINT archive_job_items_rw_id_fkey
            FOREIGN KEY (rw_id) REFERENCES rws(id) ON DELETE SET NULL;
    END IF;
END
$$;

UPDATE archive_job_items aji
SET rw_id = so.rw_id
FROM storage_objects so
WHERE aji.storage_object_id = so.id
  AND aji.rw_id IS NULL
  AND so.rw_id IS NOT NULL;

WITH session_rw AS (
    SELECT ari.session_id, MIN(fa.rw_id::text)::uuid AS rw_id
    FROM archive_restore_items ari
    JOIN file_archives fa ON fa.id = ari.file_archive_id
    WHERE fa.owner_scope = 'rw' AND fa.rw_id IS NOT NULL
    GROUP BY ari.session_id
    HAVING COUNT(DISTINCT fa.rw_id) = 1
)
UPDATE archive_restore_sessions ars
SET rw_id = session_rw.rw_id
FROM session_rw
WHERE ars.id = session_rw.session_id
  AND ars.owner_scope = 'rw'
  AND ars.rw_id IS NULL;

CREATE INDEX IF NOT EXISTS idx_storage_object_refs_rt
    ON storage_object_references (rt_id)
    WHERE rt_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_storage_object_refs_rw
    ON storage_object_references (rw_id)
    WHERE rw_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_archive_restore_items_file_archive
    ON archive_restore_items (file_archive_id)
    WHERE file_archive_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_archive_restore_items_rt
    ON archive_restore_items (rt_id)
    WHERE rt_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_backup_activity_logs_rw
    ON backup_activity_logs (rw_id)
    WHERE rw_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_backup_import_sessions_uploaded_by
    ON backup_import_sessions (uploaded_by);

CREATE INDEX IF NOT EXISTS idx_system_backups_duplicate_of
    ON system_backups (duplicate_of_backup_id)
    WHERE duplicate_of_backup_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_archive_restore_sessions_rw_created
    ON archive_restore_sessions (rw_id, created_at DESC)
    WHERE rw_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_archive_job_items_rw
    ON archive_job_items (rw_id)
    WHERE rw_id IS NOT NULL;

-- ==================== Reconcile from 103_tenant_backup_and_restore.up.sql ====================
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

-- ==================== Reconcile from 107_historical_backup_explorer.up.sql ====================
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
