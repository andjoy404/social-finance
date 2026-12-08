-- Migration 106: Add independent publication schedule (publish_starts_at, publish_ends_at)
-- to activities and announcements so Beranda Banner visibility is decoupled from event schedule.
-- Additive only: fully backward-compatible with existing rows (NULL = open-ended / legacy fallback).

ALTER TABLE activities
    ADD COLUMN IF NOT EXISTS publish_starts_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS publish_ends_at TIMESTAMPTZ;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'chk_activities_publish_schedule_order'
    ) THEN
        ALTER TABLE activities
            ADD CONSTRAINT chk_activities_publish_schedule_order
            CHECK (publish_starts_at IS NULL OR publish_ends_at IS NULL OR publish_ends_at > publish_starts_at);
    END IF;
END $$;

ALTER TABLE announcements
    ADD COLUMN IF NOT EXISTS publish_starts_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS publish_ends_at TIMESTAMPTZ;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'chk_announcements_publish_schedule_order'
    ) THEN
        ALTER TABLE announcements
            ADD CONSTRAINT chk_announcements_publish_schedule_order
            CHECK (publish_starts_at IS NULL OR publish_ends_at IS NULL OR publish_ends_at > publish_starts_at);
    END IF;
END $$;
