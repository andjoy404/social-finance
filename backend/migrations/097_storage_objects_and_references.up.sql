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
