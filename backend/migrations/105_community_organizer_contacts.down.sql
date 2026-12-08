-- Rollback Migration 105: Remove optional organizer_contacts column from activities and announcements.
-- Existing rows and legacy columns are preserved untouched.

ALTER TABLE activities
    DROP CONSTRAINT IF EXISTS chk_activities_organizer_contacts_array,
    DROP COLUMN IF EXISTS organizer_contacts;

ALTER TABLE announcements
    DROP CONSTRAINT IF EXISTS chk_announcements_organizer_contacts_array,
    DROP COLUMN IF EXISTS organizer_contacts;
