-- Guarded down migration 103: refuses to drop tenant backup tables if operational rows exist.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM tenant_backups LIMIT 1)
       OR EXISTS (SELECT 1 FROM tenant_restore_journals LIMIT 1) THEN
        RAISE EXCEPTION 'Refusing to roll back migration 103 while tenant_backups or tenant_restore_journals contain operational records';
    END IF;
END $$;

DROP TABLE IF EXISTS tenant_retention_configs;
DROP TABLE IF EXISTS tenant_restore_journals;
DROP TABLE IF EXISTS tenant_backups;

DROP INDEX IF EXISTS idx_system_backups_verify_requested;

ALTER TABLE system_backups
    DROP COLUMN IF EXISTS verify_requested_at,
    DROP COLUMN IF EXISTS verify_requested_by,
    DROP COLUMN IF EXISTS retention_hold,
    DROP COLUMN IF EXISTS retention_hold_reason;
