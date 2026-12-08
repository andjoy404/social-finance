-- Rollback Migration 104: Remove optional GPS location and additional links columns from activities and announcements.
-- Existing activity/announcement rows and legacy columns are preserved untouched.

ALTER TABLE activities
    DROP CONSTRAINT IF EXISTS chk_activities_additional_links_array,
    DROP CONSTRAINT IF EXISTS chk_activities_location_pair,
    DROP CONSTRAINT IF EXISTS chk_activities_location_lng_range,
    DROP CONSTRAINT IF EXISTS chk_activities_location_lat_range,
    DROP COLUMN IF EXISTS additional_links,
    DROP COLUMN IF EXISTS location_address,
    DROP COLUMN IF EXISTS location_longitude,
    DROP COLUMN IF EXISTS location_latitude;

ALTER TABLE announcements
    DROP CONSTRAINT IF EXISTS chk_announcements_additional_links_array,
    DROP CONSTRAINT IF EXISTS chk_announcements_location_pair,
    DROP CONSTRAINT IF EXISTS chk_announcements_location_lng_range,
    DROP CONSTRAINT IF EXISTS chk_announcements_location_lat_range,
    DROP COLUMN IF EXISTS additional_links,
    DROP COLUMN IF EXISTS location_address,
    DROP COLUMN IF EXISTS location_longitude,
    DROP COLUMN IF EXISTS location_latitude;
