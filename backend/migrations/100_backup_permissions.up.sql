-- Migration 100: Granular permissions for Backup & File Archive module
-- Strictly grants RT-scoped archive/overview/restore/activity permissions ONLY to 'ketua'.
-- Does NOT auto-grant to wakil_ketua, bendahara, sekretaris, warga, or ketua RW.

INSERT INTO permission_types (code, domain, operation) VALUES
    ('backup.overview.read',    'backup', 'read'),
    ('backup.archive.read',     'backup', 'read'),
    ('backup.archive.restore',  'backup', 'manage'),
    ('backup.activity.read',    'backup', 'read'),
    ('backup.retention.manage', 'backup', 'manage'),
    ('backup.system.manage',    'backup', 'manage'),
    ('backup.recovery.execute', 'backup', 'execute')
ON CONFLICT (code) DO NOTHING;

-- Ketua RT receives ONLY RT-scoped overview, archive read, read-only restore, and RT activity log.
INSERT INTO position_permissions (position, permission_id)
SELECT 'ketua', id
FROM permission_types
WHERE code IN (
    'backup.overview.read',
    'backup.archive.read',
    'backup.archive.restore',
    'backup.activity.read'
)
ON CONFLICT (position, permission_id) DO NOTHING;
