package community_test

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/google/uuid"

	"social-finance/internal/community"
	"social-finance/internal/testutil"
)

func ptrFloat64(v float64) *float64 { return &v }
func ptrString(v string) *string    { return &v }

func TestValidateAndNormalizeCoordinates(t *testing.T) {
	t.Run("both nil clears location", func(t *testing.T) {
		lat, lng, addr, err := community.ValidateAndNormalizeCoordinates(nil, nil, ptrString("Ignored"))
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if lat != nil || lng != nil || addr != nil {
			t.Fatalf("expected all nil, got lat=%v lng=%v addr=%v", lat, lng, addr)
		}
	})

	t.Run("valid coordinates and trimmed address", func(t *testing.T) {
		lat, lng, addr, err := community.ValidateAndNormalizeCoordinates(ptrFloat64(-6.2088), ptrFloat64(106.8456), ptrString("  Balai Warga RT 01  "))
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if *lat != -6.2088 || *lng != 106.8456 || addr == nil || *addr != "Balai Warga RT 01" {
			t.Fatalf("unexpected result: lat=%v lng=%v addr=%v", lat, lng, addr)
		}
	})

	t.Run("partial coordinates rejected", func(t *testing.T) {
		if _, _, _, err := community.ValidateAndNormalizeCoordinates(ptrFloat64(-6.2), nil, nil); !errors.Is(err, community.ErrValidation) {
			t.Fatalf("expected ErrValidation for missing lng, got %v", err)
		}
		if _, _, _, err := community.ValidateAndNormalizeCoordinates(nil, ptrFloat64(106.8), nil); !errors.Is(err, community.ErrValidation) {
			t.Fatalf("expected ErrValidation for missing lat, got %v", err)
		}
	})

	t.Run("out of range or NaN coordinates rejected", func(t *testing.T) {
		cases := [][2]float64{
			{-90.1, 106.8},
			{90.1, 106.8},
			{-6.2, -180.1},
			{-6.2, 180.1},
			{math.NaN(), 106.8},
			{-6.2, math.Inf(1)},
		}
		for _, tc := range cases {
			if _, _, _, err := community.ValidateAndNormalizeCoordinates(ptrFloat64(tc[0]), ptrFloat64(tc[1]), nil); !errors.Is(err, community.ErrValidation) {
				t.Fatalf("expected ErrValidation for (%v, %v), got %v", tc[0], tc[1], err)
			}
		}
	})
}

func TestValidateAndNormalizeAdditionalLinks(t *testing.T) {
	t.Run("valid multiple links and blank items skipped", func(t *testing.T) {
		out, err := community.ValidateAndNormalizeAdditionalLinks([]community.AdditionalLink{
			{Title: "  Pendaftaran Peserta ", URL: " https://example.com/daftar "},
			{Title: "   ", URL: "   "},
			{Title: "Panduan Kegiatan", URL: "http://example.com/panduan?id=1"},
		})
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if len(out) != 2 {
			t.Fatalf("expected 2 links, got %d", len(out))
		}
		if out[0].Title != "Pendaftaran Peserta" || out[0].URL != "https://example.com/daftar" {
			t.Fatalf("unexpected link[0]: %+v", out[0])
		}
		if out[1].Title != "Panduan Kegiatan" || out[1].URL != "http://example.com/panduan?id=1" {
			t.Fatalf("unexpected link[1]: %+v", out[1])
		}
	})

	t.Run("missing title or url rejected", func(t *testing.T) {
		if _, err := community.ValidateAndNormalizeAdditionalLinks([]community.AdditionalLink{
			{Title: "", URL: "https://example.com/daftar"},
		}); !errors.Is(err, community.ErrValidation) {
			t.Fatalf("expected ErrValidation for missing title, got %v", err)
		}
		if _, err := community.ValidateAndNormalizeAdditionalLinks([]community.AdditionalLink{
			{Title: "Pendaftaran", URL: ""},
		}); !errors.Is(err, community.ErrValidation) {
			t.Fatalf("expected ErrValidation for missing url, got %v", err)
		}
	})

	t.Run("unsafe or invalid url schemes rejected", func(t *testing.T) {
		badURLs := []string{
			"javascript:alert(1)",
			"data:text/html,<h1>x</h1>",
			"ftp://example.com/file",
			"not-a-url",
			"https://",
		}
		for _, bad := range badURLs {
			if _, err := community.ValidateAndNormalizeAdditionalLinks([]community.AdditionalLink{
				{Title: "Link", URL: bad},
			}); !errors.Is(err, community.ErrValidation) {
				t.Fatalf("expected ErrValidation for url %q, got %v", bad, err)
			}
		}
	})
}

func TestValidateAndNormalizeOrganizerContacts(t *testing.T) {
	t.Run("valid phone (leading zero and +62) and email, blank rows skipped", func(t *testing.T) {
		out, err := community.ValidateAndNormalizeOrganizerContacts([]community.OrganizerContact{
			{Name: "  Ketua Panitia ", Type: "phone", Value: " 081234567890 "},
			{Name: "   ", Type: "phone", Value: "   "},
			{Name: "Sekretariat", Type: "email", Value: "panitia@email.com"},
			{Name: "Koordinator", Type: "phone", Value: "+62 856-7890-1234"},
		})
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if len(out) != 3 {
			t.Fatalf("expected 3 contacts, got %d", len(out))
		}
		if out[0].Value != "081234567890" {
			t.Fatalf("leading zero must be preserved, got %q", out[0].Value)
		}
		if out[1].Type != "email" || out[1].Value != "panitia@email.com" {
			t.Fatalf("unexpected email contact: %+v", out[1])
		}
		if out[2].Value != "+62 856-7890-1234" {
			t.Fatalf("international phone mismatch: %+v", out[2])
		}
	})

	t.Run("invalid types, missing fields, and malformed values rejected", func(t *testing.T) {
		badCases := []community.OrganizerContact{
			{Name: "", Type: "phone", Value: "081234567890"},
			{Name: "Ketua", Type: "phone", Value: ""},
			{Name: "Ketua", Type: "whatsapp", Value: "081234567890"},
			{Name: "Ketua", Type: "phone", Value: "123"},
			{Name: "Ketua", Type: "phone", Value: "abc-not-phone"},
			{Name: "Sekretariat", Type: "email", Value: "not-an-email"},
			{Name: "Sekretariat", Type: "email", Value: "<script>@evil.com"},
		}
		for _, tc := range badCases {
			if _, err := community.ValidateAndNormalizeOrganizerContacts([]community.OrganizerContact{tc}); !errors.Is(err, community.ErrValidation) {
				t.Fatalf("expected ErrValidation for %+v, got %v", tc, err)
			}
		}
	})
}

func TestCommunityLocationAndLinks_CRUD_Legacy_And_TenantIsolation(t *testing.T) {
	pool := testutil.GetTestPool(t)
	ctx := context.Background()
	db := pool.Raw()

	rtA := uuid.NewString()
	rtB := uuid.NewString()
	userA := uuid.NewString()
	suffix := rtA[:6]
	if _, err := db.ExecContext(ctx, `
		INSERT INTO rts (id, name, rt, rw, is_active) VALUES
			($1::uuid, 'RT A ' || $3, '801', '801', true),
			($2::uuid, 'RT B ' || $3, '802', '802', true)
	`, rtA, rtB, suffix); err != nil {
		t.Fatalf("seed rts: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO users (id, email, full_name, password_hash, system_role, is_active)
		VALUES ($1::uuid, $2, 'Ketua RT A', '$argon2id$test', NULL, true)
	`, userA, "ketua-"+suffix+"@test.local"); err != nil {
		t.Fatalf("seed user: %v", err)
	}

	repo := community.NewRepository(pool)
	svc := community.NewService(repo, nil)
	startsAt := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)

	// 1. Create Activity with GPS location + multiple links
	act, err := svc.CreateActivity(ctx, rtA, userA, community.CreateActivityRequest{
		Title:             "Kerja Bakti GPS",
		Description:       ptrString("Baris 1\nBaris 2\nBaris 3"),
		StartsAt:          startsAt,
		Location:          ptrString("Lapangan RW"),
		LocationLatitude:  ptrFloat64(-6.21462),
		LocationLongitude: ptrFloat64(106.84513),
		LocationAddress:   ptrString("Lapangan Utama RT 01"),
		AdditionalLinks: []community.AdditionalLink{
			{Title: "Pendaftaran Peserta", URL: "https://example.com/daftar"},
			{Title: "Panduan Kegiatan", URL: "https://example.com/panduan"},
			{Title: "Informasi Tambahan", URL: "https://example.com/info"},
		},
		OrganizerContacts: []community.OrganizerContact{
			{Name: "Ketua Panitia", Type: "phone", Value: "081234567890"},
			{Name: "Sekretariat", Type: "email", Value: "panitia@email.com"},
		},
		PublishNow: true,
	})
	if err != nil {
		t.Fatalf("CreateActivity: %v", err)
	}
	if len(act.OrganizerContacts) != 2 || act.OrganizerContacts[0].Value != "081234567890" {
		t.Fatalf("activity organizer_contacts mismatch: %+v", act.OrganizerContacts)
	}
	if act.LocationLatitude == nil || *act.LocationLatitude != -6.21462 || act.LocationLongitude == nil || *act.LocationLongitude != 106.84513 {
		t.Fatalf("activity coords mismatch: %+v", act)
	}
	if len(act.AdditionalLinks) != 3 || act.AdditionalLinks[0].Title != "Pendaftaran Peserta" {
		t.Fatalf("activity links mismatch: %+v", act.AdditionalLinks)
	}

	// Verify GetActivityByID & ListActivities return location & links
	fetchedAct, err := svc.GetActivityByID(ctx, rtA, act.ID, false)
	if err != nil {
		t.Fatalf("GetActivityByID: %v", err)
	}
	if len(fetchedAct.AdditionalLinks) != 3 || fetchedAct.LocationAddress == nil || *fetchedAct.LocationAddress != "Lapangan Utama RT 01" {
		t.Fatalf("fetched activity mismatch: %+v", fetchedAct)
	}

	// Cross-RT isolation: RT B cannot read or update RT A activity
	if _, err := svc.GetActivityByID(ctx, rtB, act.ID, true); !errors.Is(err, community.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for cross-RT GetActivityByID, got %v", err)
	}
	if _, err := svc.UpdateActivity(ctx, rtB, act.ID, userA, community.UpdateActivityRequest{
		Title:    "Hijack",
		StartsAt: startsAt,
	}); !errors.Is(err, community.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for cross-RT UpdateActivity, got %v", err)
	}

	// 2. Update Activity: delete one link, edit one link
	updatedAct, err := svc.UpdateActivity(ctx, rtA, act.ID, userA, community.UpdateActivityRequest{
		Title:             "Kerja Bakti GPS Updated",
		Description:       ptrString("Deskripsi diperbarui"),
		StartsAt:          startsAt,
		LocationLatitude:  ptrFloat64(-6.22),
		LocationLongitude: ptrFloat64(106.85),
		LocationAddress:   ptrString("Pos Warga Baru"),
		AdditionalLinks: []community.AdditionalLink{
			{Title: "Form Baru", URL: "https://example.com/form-baru"},
			{Title: "Informasi Tambahan", URL: "https://example.com/info"},
		},
	})
	if err != nil {
		t.Fatalf("UpdateActivity (edit/delete one link): %v", err)
	}
	if len(updatedAct.AdditionalLinks) != 2 || updatedAct.AdditionalLinks[0].Title != "Form Baru" {
		t.Fatalf("expected 2 updated links, got %+v", updatedAct.AdditionalLinks)
	}

	// 3. Update Activity: delete all links & clear GPS location
	clearedAct, err := svc.UpdateActivity(ctx, rtA, act.ID, userA, community.UpdateActivityRequest{
		Title:             "Kerja Bakti Tanpa GPS & Link",
		StartsAt:          startsAt,
		LocationLatitude:  nil,
		LocationLongitude: nil,
		AdditionalLinks:   []community.AdditionalLink{},
	})
	if err != nil {
		t.Fatalf("UpdateActivity (clear): %v", err)
	}
	if clearedAct.LocationLatitude != nil || clearedAct.LocationLongitude != nil || clearedAct.LocationAddress != nil || len(clearedAct.AdditionalLinks) != 0 {
		t.Fatalf("expected cleared location & links, got %+v", clearedAct)
	}

	// 4. Create Announcement with GPS location + multiple links (draft -> RBAC warga check)
	ann, err := svc.CreateAnnouncement(ctx, rtA, userA, community.CreateAnnouncementRequest{
		Title:             "Pengumuman Vaksinasi",
		Body:              "Isi pengumuman\nMulti baris",
		LocationLatitude:  ptrFloat64(-6.17539),
		LocationLongitude: ptrFloat64(106.82715),
		LocationAddress:   ptrString("Posyandu Melati"),
		AdditionalLinks: []community.AdditionalLink{
			{Title: "Daftar Antrean", URL: "https://example.com/antrean"},
			{Title: "Syarat & Ketentuan", URL: "https://example.com/syarat"},
		},
		OrganizerContacts: []community.OrganizerContact{
			{Name: "Koordinator", Type: "phone", Value: "+6285678901234"},
			{Name: "Admin RT", Type: "email", Value: "admin@rt01.id"},
		},
		PublishNow: false,
	})
	if err != nil {
		t.Fatalf("CreateAnnouncement: %v", err)
	}
	if len(ann.OrganizerContacts) != 2 || ann.OrganizerContacts[1].Value != "admin@rt01.id" {
		t.Fatalf("announcement organizer_contacts mismatch: %+v", ann.OrganizerContacts)
	}
	// RBAC: warga (canManage=false) cannot see draft announcement
	if _, err := svc.GetAnnouncementByID(ctx, rtA, ann.ID, false); !errors.Is(err, community.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for warga reading draft announcement, got %v", err)
	}
	// Cross-RT isolation: RT B cannot read RT A announcement
	if _, err := svc.GetAnnouncementByID(ctx, rtB, ann.ID, true); !errors.Is(err, community.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for cross-RT GetAnnouncementByID, got %v", err)
	}

	// 5. Update Announcement: remove one link, then clear all & location
	updatedAnn, err := svc.UpdateAnnouncement(ctx, rtA, ann.ID, userA, community.UpdateAnnouncementRequest{
		Title:             "Pengumuman Vaksinasi Rev",
		Body:              "Isi pengumuman revisi",
		LocationLatitude:  ptrFloat64(-6.17539),
		LocationLongitude: ptrFloat64(106.82715),
		AdditionalLinks: []community.AdditionalLink{
			{Title: "Daftar Antrean", URL: "https://example.com/antrean"},
		},
	})
	if err != nil {
		t.Fatalf("UpdateAnnouncement (1 link): %v", err)
	}
	if len(updatedAnn.AdditionalLinks) != 1 {
		t.Fatalf("expected 1 link, got %+v", updatedAnn.AdditionalLinks)
	}

	clearedAnn, err := svc.UpdateAnnouncement(ctx, rtA, ann.ID, userA, community.UpdateAnnouncementRequest{
		Title:             "Pengumuman Tanpa Lokasi & Link",
		Body:              "Isi pengumuman final",
		LocationLatitude:  nil,
		LocationLongitude: nil,
		AdditionalLinks:   []community.AdditionalLink{},
	})
	if err != nil {
		t.Fatalf("UpdateAnnouncement (clear): %v", err)
	}
	if clearedAnn.LocationLatitude != nil || clearedAnn.LocationLongitude != nil || len(clearedAnn.AdditionalLinks) != 0 {
		t.Fatalf("expected cleared announcement location & links, got %+v", clearedAnn)
	}

	// 6. Legacy row compatibility (NULL coordinates, default '[]' links)
	legacyActID := uuid.NewString()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO activities (id, rt_id, title, starts_at, status, publication_status, show_on_banner)
		VALUES ($1::uuid, $2::uuid, 'Kegiatan Lama', NOW() + interval '2 days', 'upcoming', 'published', false)
	`, legacyActID, rtA); err != nil {
		t.Fatalf("seed legacy activity: %v", err)
	}
	legacyAct, err := svc.GetActivityByID(ctx, rtA, legacyActID, false)
	if err != nil {
		t.Fatalf("GetActivityByID legacy: %v", err)
	}
	if legacyAct.LocationLatitude != nil || legacyAct.LocationLongitude != nil || len(legacyAct.AdditionalLinks) != 0 {
		t.Fatalf("unexpected legacy activity fields: %+v", legacyAct)
	}

	legacyAnnID := uuid.NewString()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO announcements (id, rt_id, title, body, status)
		VALUES ($1::uuid, $2::uuid, 'Pengumuman Lama', 'Isi lama', 'active')
	`, legacyAnnID, rtA); err != nil {
		t.Fatalf("seed legacy announcement: %v", err)
	}
	legacyAnn, err := svc.GetAnnouncementByID(ctx, rtA, legacyAnnID, false)
	if err != nil {
		t.Fatalf("GetAnnouncementByID legacy: %v", err)
	}
	if legacyAnn.LocationLatitude != nil || legacyAnn.LocationLongitude != nil || len(legacyAnn.AdditionalLinks) != 0 {
		t.Fatalf("unexpected legacy announcement fields: %+v", legacyAnn)
	}
}
