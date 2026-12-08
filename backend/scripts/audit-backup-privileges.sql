-- Read-only PostgreSQL privilege inventory for a human operator.
-- Invoke psql with -v api_role=... -v worker_role=... -v recovery_role=...
-- This file contains catalog SELECTs only; do not add GRANT/REVOKE/ALTER.

WITH audit_roles(role_kind, role_name) AS (
    VALUES
        ('api', :'api_role'::name),
        ('backup_worker', :'worker_role'::name),
        ('recovery', :'recovery_role'::name)
)
SELECT ar.role_kind, r.rolname, r.rolsuper, r.rolcreatedb, r.rolcreaterole,
       r.rolreplication, r.rolbypassrls, r.rolinherit
FROM audit_roles ar
LEFT JOIN pg_roles r ON r.rolname = ar.role_name
ORDER BY ar.role_kind;

WITH audit_roles(role_kind, role_name) AS (
    VALUES
        ('api', :'api_role'::name),
        ('backup_worker', :'worker_role'::name),
        ('recovery', :'recovery_role'::name)
)
SELECT ar.role_kind, ar.role_name, d.datname,
       has_database_privilege(ar.role_name, d.datname, 'CONNECT') AS can_connect,
       has_database_privilege(ar.role_name, d.datname, 'CREATE') AS can_create,
       has_database_privilege(ar.role_name, d.datname, 'TEMP') AS can_temp
FROM audit_roles ar
CROSS JOIN pg_database d
ORDER BY ar.role_kind, d.datname;

WITH audit_roles(role_kind, role_name) AS (
    VALUES
        ('api', :'api_role'::name),
        ('backup_worker', :'worker_role'::name),
        ('recovery', :'recovery_role'::name)
)
SELECT ar.role_kind, ar.role_name, n.nspname,
       has_schema_privilege(ar.role_name, n.oid, 'USAGE') AS can_use,
       has_schema_privilege(ar.role_name, n.oid, 'CREATE') AS can_create
FROM audit_roles ar
CROSS JOIN pg_namespace n
WHERE n.nspname NOT LIKE 'pg_%'
  AND n.nspname <> 'information_schema'
ORDER BY ar.role_kind, n.nspname;

WITH audit_roles(role_kind, role_name) AS (
    VALUES
        ('api', :'api_role'::name),
        ('backup_worker', :'worker_role'::name),
        ('recovery', :'recovery_role'::name)
)
SELECT ar.role_kind, ar.role_name, n.nspname, c.relname,
       pg_get_userbyid(c.relowner) AS object_owner,
       has_table_privilege(ar.role_name, c.oid, 'SELECT') AS can_select,
       has_table_privilege(ar.role_name, c.oid, 'INSERT') AS can_insert,
       has_table_privilege(ar.role_name, c.oid, 'UPDATE') AS can_update,
       has_table_privilege(ar.role_name, c.oid, 'DELETE') AS can_delete,
       has_table_privilege(ar.role_name, c.oid, 'TRUNCATE') AS can_truncate,
       has_table_privilege(ar.role_name, c.oid, 'REFERENCES') AS can_reference,
       has_table_privilege(ar.role_name, c.oid, 'TRIGGER') AS can_trigger
FROM audit_roles ar
CROSS JOIN pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE c.relkind IN ('r', 'p', 'v', 'm', 'f')
  AND n.nspname NOT LIKE 'pg_%'
  AND n.nspname <> 'information_schema'
ORDER BY ar.role_kind, n.nspname, c.relname;

WITH audit_roles(role_kind, role_name) AS (
    VALUES
        ('api', :'api_role'::name),
        ('backup_worker', :'worker_role'::name),
        ('recovery', :'recovery_role'::name)
)
SELECT ar.role_kind, ar.role_name, n.nspname, c.relname,
       has_sequence_privilege(ar.role_name, c.oid, 'USAGE') AS can_use,
       has_sequence_privilege(ar.role_name, c.oid, 'SELECT') AS can_select,
       has_sequence_privilege(ar.role_name, c.oid, 'UPDATE') AS can_update
FROM audit_roles ar
CROSS JOIN pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE c.relkind = 'S'
  AND n.nspname NOT LIKE 'pg_%'
  AND n.nspname <> 'information_schema'
ORDER BY ar.role_kind, n.nspname, c.relname;
