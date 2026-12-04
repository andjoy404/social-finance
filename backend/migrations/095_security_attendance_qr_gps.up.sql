-- 095_security_attendance_qr_gps.up.sql
-- Adds exclusive QR/GPS attendance method configuration per RT,
-- multiple GPS attendance locations per RT, and nullable attendance_method
-- on security_attendance_records without backfilling historical data.

-- 1. Nullable attendance_method on security_attendance_records (NO DEFAULT, NO BACKFILL)
ALTER TABLE security_attendance_records
    ADD COLUMN IF NOT EXISTS attendance_method text
    CHECK (attendance_method IS NULL OR attendance_method IN ('qr_code', 'gps'));

CREATE INDEX IF NOT EXISTS idx_security_attendance_rt_method
    ON security_attendance_records (rt_id, attendance_method);

-- 2. Single attendance method configuration per RT (rt_id is PRIMARY KEY)
-- Note: rts table has no created_by column in schema (001_initial.up.sql),
-- so created_by is nullable (ON DELETE SET NULL) to allow safe provisioning
-- of existing RTs without inventing a fake system actor.
CREATE TABLE IF NOT EXISTS attendance_method_configs (
    rt_id                   uuid        PRIMARY KEY REFERENCES rts(id) ON DELETE CASCADE,
    active_method           text        NOT NULL DEFAULT 'qr_code'
                                        CHECK (active_method IN ('qr_code', 'gps')),
    max_gps_accuracy_meters integer     NOT NULL DEFAULT 10
                                        CHECK (max_gps_accuracy_meters > 0),
    created_by              uuid        REFERENCES users(id) ON DELETE SET NULL,
    updated_by              uuid        REFERENCES users(id) ON DELETE SET NULL,
    created_at              timestamptz NOT NULL DEFAULT now(),
    updated_at              timestamptz NOT NULL DEFAULT now()
);

-- 3. Multiple GPS attendance locations per RT (no max_gps_accuracy_meters per location; no arbitrary max radius cap)
CREATE TABLE IF NOT EXISTS security_gps_locations (
    id            uuid             PRIMARY KEY DEFAULT gen_random_uuid(),
    rt_id         uuid             NOT NULL REFERENCES rts(id) ON DELETE CASCADE,
    name          text             NOT NULL CHECK (char_length(btrim(name)) > 0),
    latitude      double precision NOT NULL CHECK (
                                       latitude >= -90.0
                                       AND latitude <= 90.0
                                       AND latitude = latitude
                                       AND latitude <> 'Infinity'::double precision
                                       AND latitude <> '-Infinity'::double precision
                                   ),
    longitude     double precision NOT NULL CHECK (
                                       longitude >= -180.0
                                       AND longitude <= 180.0
                                       AND longitude = longitude
                                       AND longitude <> 'Infinity'::double precision
                                       AND longitude <> '-Infinity'::double precision
                                   ),
    radius_meters integer          NOT NULL CHECK (radius_meters > 0),
    is_active     boolean          NOT NULL DEFAULT true,
    created_by    uuid             NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    updated_by    uuid             REFERENCES users(id) ON DELETE SET NULL,
    created_at    timestamptz      NOT NULL DEFAULT now(),
    updated_at    timestamptz      NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_security_gps_locations_rt_id
    ON security_gps_locations (rt_id);

CREATE INDEX IF NOT EXISTS idx_security_gps_locations_rt_active
    ON security_gps_locations (rt_id, is_active);

CREATE UNIQUE INDEX IF NOT EXISTS uniq_security_gps_locations_rt_name_active
    ON security_gps_locations (rt_id, lower(btrim(name)))
    WHERE is_active = true;

-- 4. Idempotent provisioning of default QR configuration for all existing RTs
INSERT INTO attendance_method_configs (rt_id, active_method, max_gps_accuracy_meters)
SELECT id, 'qr_code', 10
FROM rts
ON CONFLICT (rt_id) DO NOTHING;
