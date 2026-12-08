-- Down Migration 098: Drop file archive, retention config, and restore tables
DO $migration_guard$
BEGIN
    IF EXISTS (SELECT 1 FROM file_archives)
       OR EXISTS (SELECT 1 FROM archive_jobs)
       OR EXISTS (SELECT 1 FROM archive_job_items)
       OR EXISTS (SELECT 1 FROM archive_restore_sessions)
       OR EXISTS (SELECT 1 FROM archive_restore_items) THEN
        RAISE EXCEPTION 'refusing to drop migration 098 tables while archive or restore metadata exists';
    END IF;
END
$migration_guard$;

DROP TABLE IF EXISTS archive_restore_items;
DROP TABLE IF EXISTS archive_restore_sessions;
DROP TABLE IF EXISTS archive_job_items;
DROP TABLE IF EXISTS file_archives;
DROP TABLE IF EXISTS archive_jobs;
DROP TABLE IF EXISTS storage_retention_configs;
