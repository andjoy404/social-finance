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
