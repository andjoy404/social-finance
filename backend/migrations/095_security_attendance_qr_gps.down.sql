-- 095_security_attendance_qr_gps.down.sql
-- WARNING: Never execute destructive down migrations in production without
-- an explicit database backup and operator approval.
-- Historical rows in security_attendance_records are NOT deleted.

DROP INDEX IF EXISTS uniq_security_gps_locations_rt_name_active;
DROP INDEX IF EXISTS idx_security_gps_locations_rt_active;
DROP INDEX IF EXISTS idx_security_gps_locations_rt_id;
DROP TABLE IF EXISTS security_gps_locations;

DROP TABLE IF EXISTS attendance_method_configs;

DROP INDEX IF EXISTS idx_security_attendance_rt_method;
ALTER TABLE security_attendance_records
    DROP COLUMN IF EXISTS attendance_method;
