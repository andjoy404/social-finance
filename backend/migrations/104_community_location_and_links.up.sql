-- Migration 104: Add optional GPS location coordinates and additional links to activities and announcements.
-- Additive only: fully backward-compatible with existing rows (NULL coordinates, empty '[]' links).

ALTER TABLE activities
    ADD COLUMN IF NOT EXISTS location_latitude DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS location_longitude DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS location_address TEXT,
    ADD COLUMN IF NOT EXISTS additional_links JSONB NOT NULL DEFAULT '[]'::jsonb;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'chk_activities_location_lat_range'
    ) THEN
        ALTER TABLE activities
            ADD CONSTRAINT chk_activities_location_lat_range
            CHECK (location_latitude IS NULL OR (location_latitude >= -90 AND location_latitude <= 90));
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'chk_activities_location_lng_range'
    ) THEN
        ALTER TABLE activities
            ADD CONSTRAINT chk_activities_location_lng_range
            CHECK (location_longitude IS NULL OR (location_longitude >= -180 AND location_longitude <= 180));
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'chk_activities_location_pair'
    ) THEN
        ALTER TABLE activities
            ADD CONSTRAINT chk_activities_location_pair
            CHECK ((location_latitude IS NULL) = (location_longitude IS NULL));
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'chk_activities_additional_links_array'
    ) THEN
        ALTER TABLE activities
            ADD CONSTRAINT chk_activities_additional_links_array
            CHECK (jsonb_typeof(additional_links) = 'array');
    END IF;
END $$;

ALTER TABLE announcements
    ADD COLUMN IF NOT EXISTS location_latitude DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS location_longitude DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS location_address TEXT,
    ADD COLUMN IF NOT EXISTS additional_links JSONB NOT NULL DEFAULT '[]'::jsonb;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'chk_announcements_location_lat_range'
    ) THEN
        ALTER TABLE announcements
            ADD CONSTRAINT chk_announcements_location_lat_range
            CHECK (location_latitude IS NULL OR (location_latitude >= -90 AND location_latitude <= 90));
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'chk_announcements_location_lng_range'
    ) THEN
        ALTER TABLE announcements
            ADD CONSTRAINT chk_announcements_location_lng_range
            CHECK (location_longitude IS NULL OR (location_longitude >= -180 AND location_longitude <= 180));
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'chk_announcements_location_pair'
    ) THEN
        ALTER TABLE announcements
            ADD CONSTRAINT chk_announcements_location_pair
            CHECK ((location_latitude IS NULL) = (location_longitude IS NULL));
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'chk_announcements_additional_links_array'
    ) THEN
        ALTER TABLE announcements
            ADD CONSTRAINT chk_announcements_additional_links_array
            CHECK (jsonb_typeof(additional_links) = 'array');
    END IF;
END $$;
