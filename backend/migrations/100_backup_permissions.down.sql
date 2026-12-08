-- Down Migration 100: Remove Backup & File Archive permissions
DELETE FROM position_permissions
WHERE permission_id IN (
    SELECT id FROM permission_types WHERE domain = 'backup'
);

DELETE FROM permission_types
WHERE domain = 'backup';
