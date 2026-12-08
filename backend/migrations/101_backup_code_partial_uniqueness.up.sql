ALTER TABLE system_backups
    DROP CONSTRAINT IF EXISTS system_backups_backup_code_key;

CREATE UNIQUE INDEX IF NOT EXISTS uniq_system_backups_backup_code_active
    ON system_backups (backup_code)
    WHERE deleted_at IS NULL;

DROP INDEX IF EXISTS uniq_system_backups_idempotency;

CREATE UNIQUE INDEX IF NOT EXISTS uniq_system_backups_idempotency_active
    ON system_backups (idempotency_key)
    WHERE idempotency_key IS NOT NULL AND deleted_at IS NULL;
