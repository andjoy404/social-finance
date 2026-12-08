-- Migration 105: Add optional multiple organizer_contacts JSONB array to activities and announcements.
-- Additive only: fully backward-compatible with existing rows (defaults to empty '[]').

ALTER TABLE activities
    ADD COLUMN IF NOT EXISTS organizer_contacts JSONB NOT NULL DEFAULT '[]'::jsonb;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'chk_activities_organizer_contacts_array'
    ) THEN
        ALTER TABLE activities
            ADD CONSTRAINT chk_activities_organizer_contacts_array
            CHECK (jsonb_typeof(organizer_contacts) = 'array');
    END IF;
END $$;

ALTER TABLE announcements
    ADD COLUMN IF NOT EXISTS organizer_contacts JSONB NOT NULL DEFAULT '[]'::jsonb;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'chk_announcements_organizer_contacts_array'
    ) THEN
        ALTER TABLE announcements
            ADD CONSTRAINT chk_announcements_organizer_contacts_array
            CHECK (jsonb_typeof(organizer_contacts) = 'array');
    END IF;
END $$;
