DROP INDEX IF EXISTS uniq_system_backups_backup_code_active;
DROP INDEX IF EXISTS uniq_system_backups_idempotency_active;

DO $$
BEGIN
    IF EXISTS (
        SELECT 1
        FROM system_backups
        GROUP BY backup_code
        HAVING COUNT(*) > 1
    ) THEN
        RAISE EXCEPTION 'cannot restore global backup_code uniqueness while duplicate values exist';
    END IF;
    IF EXISTS (
        SELECT 1
        FROM system_backups
        WHERE idempotency_key IS NOT NULL
        GROUP BY idempotency_key
        HAVING COUNT(*) > 1
    ) THEN
        RAISE EXCEPTION 'cannot restore global idempotency_key uniqueness while duplicate values exist';
    END IF;
END $$;

ALTER TABLE system_backups
    ADD CONSTRAINT system_backups_backup_code_key UNIQUE (backup_code);

CREATE UNIQUE INDEX IF NOT EXISTS uniq_system_backups_idempotency
    ON system_backups (idempotency_key)
    WHERE idempotency_key IS NOT NULL;
