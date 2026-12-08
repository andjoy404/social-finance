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
