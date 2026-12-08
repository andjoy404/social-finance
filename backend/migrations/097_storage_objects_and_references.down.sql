-- Down Migration 097: Drop storage object registry tables
DO $migration_guard$
BEGIN
    IF EXISTS (SELECT 1 FROM storage_objects)
       OR EXISTS (SELECT 1 FROM storage_object_references)
       OR EXISTS (SELECT 1 FROM storage_deferred_deletes) THEN
        RAISE EXCEPTION 'refusing to drop migration 097 tables while storage registry data exists';
    END IF;
END
$migration_guard$;

DROP TABLE IF EXISTS storage_deferred_deletes;
DROP TABLE IF EXISTS storage_object_references;
DROP TABLE IF EXISTS storage_objects;
