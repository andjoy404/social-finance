package community_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"social-finance/internal/community"
	"social-finance/internal/testutil"
)

func hasBannerForSource(banners []community.Banner, sourceID string) bool {
	for _, b := range banners {
		if b.SourceID != nil && *b.SourceID == sourceID {
			return true
		}
	}
	return false
}

func TestPublishSchedule_BannerBoundaries_And_DataPreservation(t *testing.T) {
	pool := testutil.GetTestPool(t)
	ctx := context.Background()
	db := pool.Raw()

	rtID := uuid.NewString()
	userID := uuid.NewString()
	suffix := rtID[:6]
	if _, err := db.ExecContext(ctx, `
		INSERT INTO rts (id, name, rt, rw, is_active) VALUES ($1::uuid, 'RT Pub ' || $2, '851', '851', true)
	`, rtID, suffix); err != nil {
		t.Fatalf("seed rt: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO users (id, email, full_name, password_hash, system_role, is_active)
		VALUES ($1::uuid, $2, 'Ketua Pub', '$argon2id$test', NULL, true)
	`, userID, "ketua-pub-"+suffix+"@test.local"); err != nil {
		t.Fatalf("seed user: %v", err)
	}

	repo := community.NewRepository(pool)
	svc := community.NewService(repo, nil)

	// Jakarta timezone (+07:00)
	wib := time.FixedZone("WIB", 7*3600)
	eventStart := time.Date(2027, 1, 20, 9, 0, 0, 0, wib)
	eventEnd := time.Date(2027, 1, 20, 15, 0, 0, 0, wib)
	pubStart := time.Date(2026, 12, 8, 15, 0, 0, 0, wib)
	pubEnd := time.Date(2027, 1, 20, 15, 0, 0, 0, wib)

	// 1. Validation: publish_ends_at <= publish_starts_at rejected
	if _, err := svc.CreateActivity(ctx, rtID, userID, community.CreateActivityRequest{
		Title:           "Invalid Pub Window",
		StartsAt:        eventStart.Format(time.RFC3339),
		PublishStartsAt: ptrString(pubEnd.Format(time.RFC3339)),
		PublishEndsAt:   ptrString(pubStart.Format(time.RFC3339)),
		ShowOnBanner:    true,
		PublishNow:      true,
	}); !errors.Is(err, community.ErrValidation) {
		t.Fatalf("expected ErrValidation when publish_ends_at <= publish_starts_at, got %v", err)
	}

	// 2. Create Activity with independent future Event Schedule and earlier Publication Schedule
	act, err := svc.CreateActivity(ctx, rtID, userID, community.CreateActivityRequest{
		Title:           "Kerja Bakti 2027",
		StartsAt:        eventStart.Format(time.RFC3339),
		EndsAt:          ptrString(eventEnd.Format(time.RFC3339)),
		PublishStartsAt: ptrString(pubStart.Format(time.RFC3339)),
		PublishEndsAt:   ptrString(pubEnd.Format(time.RFC3339)),
		ShowOnBanner:    true,
		PublishNow:      true,
	})
	if err != nil {
		t.Fatalf("CreateActivity: %v", err)
	}

	// 3. Create Announcement with independent Publication Schedule
	ann, err := svc.CreateAnnouncement(ctx, rtID, userID, community.CreateAnnouncementRequest{
		Title:           "Pengumuman 2027",
		Body:            "Detail pengumuman",
		PublishStartsAt: ptrString(pubStart.Format(time.RFC3339)),
		PublishEndsAt:   ptrString(pubEnd.Format(time.RFC3339)),
		PublishNow:      true,
	})
	if err != nil {
		t.Fatalf("CreateAnnouncement: %v", err)
	}

	// 4. Deterministic time-boundary checks: publish_starts_at <= now < publish_ends_at
	// A. 1 second BEFORE publish_starts_at -> NOT visible
	svc.WithClock(func() time.Time { return pubStart.Add(-1 * time.Second) })
	banners, err := svc.ListActiveBanners(ctx, rtID)
	if err != nil {
		t.Fatalf("ListActiveBanners before start: %v", err)
	}
	if hasBannerForSource(banners, act.ID) || hasBannerForSource(banners, ann.ID) {
		t.Fatalf("banners must NOT be visible before publish_starts_at")
	}

	// B. EXACT publish_starts_at -> VISIBLE (even though eventStart is 43 days away!)
	svc.WithClock(func() time.Time { return pubStart })
	banners, err = svc.ListActiveBanners(ctx, rtID)
	if err != nil {
		t.Fatalf("ListActiveBanners exact start: %v", err)
	}
	if !hasBannerForSource(banners, act.ID) || !hasBannerForSource(banners, ann.ID) {
		t.Fatalf("both activity and announcement banners MUST be visible at exact publish_starts_at")
	}

	// C. DURING publication window -> VISIBLE
	svc.WithClock(func() time.Time { return pubStart.Add(10 * 24 * time.Hour) })
	banners, err = svc.ListActiveBanners(ctx, rtID)
	if err != nil {
		t.Fatalf("ListActiveBanners during window: %v", err)
	}
	if !hasBannerForSource(banners, act.ID) || !hasBannerForSource(banners, ann.ID) {
		t.Fatalf("both banners MUST remain visible during publication window")
	}

	// D. EXACT publish_ends_at -> NOT visible (strict half-open interval < publish_ends_at)
	svc.WithClock(func() time.Time { return pubEnd })
	banners, err = svc.ListActiveBanners(ctx, rtID)
	if err != nil {
		t.Fatalf("ListActiveBanners exact end: %v", err)
	}
	if hasBannerForSource(banners, act.ID) || hasBannerForSource(banners, ann.ID) {
		t.Fatalf("banners MUST disappear at exact publish_ends_at")
	}

	// E. AFTER publish_ends_at -> NOT visible, AND source records MUST remain intact (never auto-deleted)
	svc.WithClock(func() time.Time { return pubEnd.Add(24 * time.Hour) })
	banners, err = svc.ListActiveBanners(ctx, rtID)
	if err != nil {
		t.Fatalf("ListActiveBanners after end: %v", err)
	}
	if hasBannerForSource(banners, act.ID) || hasBannerForSource(banners, ann.ID) {
		t.Fatalf("banners MUST stay hidden after publish_ends_at")
	}
	stillAct, err := svc.GetActivityByID(ctx, rtID, act.ID, true)
	if err != nil || stillAct == nil {
		t.Fatalf("activity MUST NOT be deleted after publish_ends_at: %v", err)
	}
	stillAnn, err := svc.GetAnnouncementByID(ctx, rtID, ann.ID, true)
	if err != nil || stillAnn == nil {
		t.Fatalf("announcement MUST NOT be deleted after publish_ends_at: %v", err)
	}

	// 5. Manual cancel / archive immediately hides active banner during publication window
	svc.WithClock(func() time.Time { return pubStart.Add(2 * time.Hour) })
	if err := svc.CancelActivity(ctx, rtID, act.ID, userID); err != nil {
		t.Fatalf("CancelActivity: %v", err)
	}
	if err := svc.ArchiveAnnouncement(ctx, rtID, ann.ID, userID); err != nil {
		t.Fatalf("ArchiveAnnouncement: %v", err)
	}
	banners, err = svc.ListActiveBanners(ctx, rtID)
	if err != nil {
		t.Fatalf("ListActiveBanners after cancel/archive: %v", err)
	}
	if hasBannerForSource(banners, act.ID) || hasBannerForSource(banners, ann.ID) {
		t.Fatalf("cancelled activity and archived announcement banners MUST be hidden immediately")
	}

	// 6. Legacy activity without publish_starts_at / publish_ends_at stays visible when published
	legacyAct, err := svc.CreateActivity(ctx, rtID, userID, community.CreateActivityRequest{
		Title:        "Kegiatan Legacy Tanpa Publish Window",
		StartsAt:     eventStart.Format(time.RFC3339),
		ShowOnBanner: true,
		PublishNow:   true,
	})
	if err != nil {
		t.Fatalf("CreateActivity legacy: %v", err)
	}
	banners, err = svc.ListActiveBanners(ctx, rtID)
	if err != nil {
		t.Fatalf("ListActiveBanners legacy: %v", err)
	}
	if !hasBannerForSource(banners, legacyAct.ID) {
		t.Fatalf("legacy published activity without publish_starts_at/publish_ends_at MUST remain visible on banner")
	}
}
