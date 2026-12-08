-- Down Migration 099: Drop system backup, import, recovery plan, and activity log tables
DO $migration_guard$
BEGIN
    IF EXISTS (SELECT 1 FROM system_backups)
       OR EXISTS (SELECT 1 FROM system_backup_components)
       OR EXISTS (SELECT 1 FROM backup_import_sessions)
       OR EXISTS (SELECT 1 FROM system_recovery_plans)
       OR EXISTS (SELECT 1 FROM backup_activity_logs) THEN
        RAISE EXCEPTION 'refusing to drop migration 099 tables while backup, import, recovery, or audit data exists';
    END IF;
END
$migration_guard$;

DROP TABLE IF EXISTS backup_activity_logs;
DROP TABLE IF EXISTS system_recovery_plans;
DROP TABLE IF EXISTS backup_import_sessions;
DROP TABLE IF EXISTS system_backup_components;
DROP TABLE IF EXISTS system_backups;
DROP TABLE IF EXISTS system_backup_configs;
