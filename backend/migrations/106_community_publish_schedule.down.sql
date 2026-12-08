-- Rollback Migration 106: Remove publish_starts_at and publish_ends_at columns from activities and announcements.
-- Existing rows and legacy columns are preserved untouched.

ALTER TABLE activities
    DROP CONSTRAINT IF EXISTS chk_activities_publish_schedule_order,
    DROP COLUMN IF EXISTS publish_ends_at,
    DROP COLUMN IF EXISTS publish_starts_at;

ALTER TABLE announcements
    DROP CONSTRAINT IF EXISTS chk_announcements_publish_schedule_order,
    DROP COLUMN IF EXISTS publish_ends_at,
    DROP COLUMN IF EXISTS publish_starts_at;
