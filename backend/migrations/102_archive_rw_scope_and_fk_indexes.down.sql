DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM archive_restore_sessions WHERE rw_id IS NOT NULL)
       OR EXISTS (SELECT 1 FROM archive_job_items WHERE rw_id IS NOT NULL) THEN
        RAISE EXCEPTION 'migration 102 rollback would discard stored RW scope';
    END IF;
END
$$;

DROP INDEX IF EXISTS idx_archive_job_items_rw;
DROP INDEX IF EXISTS idx_archive_restore_sessions_rw_created;
DROP INDEX IF EXISTS idx_system_backups_duplicate_of;
DROP INDEX IF EXISTS idx_backup_import_sessions_uploaded_by;
DROP INDEX IF EXISTS idx_backup_activity_logs_rw;
DROP INDEX IF EXISTS idx_archive_restore_items_rt;
DROP INDEX IF EXISTS idx_archive_restore_items_file_archive;
DROP INDEX IF EXISTS idx_storage_object_refs_rw;
DROP INDEX IF EXISTS idx_storage_object_refs_rt;

ALTER TABLE archive_job_items DROP CONSTRAINT IF EXISTS archive_job_items_rw_id_fkey;
ALTER TABLE archive_restore_sessions DROP CONSTRAINT IF EXISTS archive_restore_sessions_rw_id_fkey;
ALTER TABLE archive_job_items DROP COLUMN IF EXISTS rw_id;
ALTER TABLE archive_restore_sessions DROP COLUMN IF EXISTS rw_id;
