package storage_test

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"social-finance/internal/storage"
	"social-finance/internal/testutil"
)

func TestNormalizeObjectKey(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "canonical payment proof key",
			raw:  "payments/rt-001/2026/proof.jpg",
			want: "payments/rt-001/2026/proof.jpg",
		},
		{
			name: "leading slash stripped",
			raw:  "/residents/rt-001/avatar.png",
			want: "residents/rt-001/avatar.png",
		},
		{
			name: "community api v1 prefix",
			raw:  "/api/v1/community/images/community/rt-001/activities/poster.jpg",
			want: "community/rt-001/activities/poster.jpg",
		},
		{
			name: "community api v1 prefix without leading slash and with query",
			raw:  "api/v1/community/images/community/rt-001/banners/b1.png?exp=1700000000&sig=abcdef",
			want: "community/rt-001/banners/b1.png",
		},
		{
			name: "community api unversioned prefix",
			raw:  "/api/community/images/community/rt-001/announcements/a1.webp#top",
			want: "community/rt-001/announcements/a1.webp",
		},
		{
			name: "notifications api v1 prefix",
			raw:  "/api/v1/notifications/images/notifications/manual/rt-001/n1.png",
			want: "notifications/manual/rt-001/n1.png",
		},
		{
			name: "notifications api unversioned prefix",
			raw:  "/api/notifications/images/notifications/waste_truck/rt-001/truck.jpg",
			want: "notifications/waste_truck/rt-001/truck.jpg",
		},
		{
			name: "security device api v1 prefix",
			raw:  "/api/v1/security-device/images/patrol/rt-001/photo.jpg?v=2",
			want: "patrol/rt-001/photo.jpg",
		},
		{
			name: "external https url rejected",
			raw:  "https://cdn.example.com/images/banner.jpg",
			want: "",
		},
		{
			name: "external http url rejected",
			raw:  "http://example.com/photo.png",
			want: "",
		},
		{
			name: "protocol relative url rejected",
			raw:  "//cdn.example.com/photo.png",
			want: "",
		},
		{
			name: "data uri rejected",
			raw:  "data:image/png;base64,iVBORw0KGgo=",
			want: "",
		},
		{
			name: "javascript uri rejected",
			raw:  "javascript:alert(1)",
			want: "",
		},
		{
			name: "unknown api route rejected",
			raw:  "/api/v1/users/12345",
			want: "",
		},
		{
			name: "path traversal rejected",
			raw:  "/api/v1/community/images/../../etc/passwd",
			want: "",
		},
		{
			name: "backslash rejected",
			raw:  `payments\rt-001\proof.jpg`,
			want: "",
		},
		{
			name: "empty and whitespace rejected",
			raw:  "   \t\n  ",
			want: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := storage.NormalizeObjectKey(tc.raw)
			if got != tc.want {
				t.Fatalf("NormalizeObjectKey(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestBackfillExistingMetadata_IdempotentAndPreservesArchived(t *testing.T) {
	pool := testutil.GetTestPool(t)
	ctx := context.Background()
	db := pool.Raw()

	rtID := uuid.NewString()
	userID := uuid.NewString()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO rts (id, name, rt, rw, is_active) VALUES ($1::uuid, 'RT Backfill-' || $2, $2, 811, true)
	`, rtID, rtID[:6]); err != nil {
		t.Fatalf("seed rt: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO users (id, email, full_name, password_hash, is_active)
		VALUES ($1::uuid, $2, 'Backfill User', '$argon2id$test', true)
	`, userID, "bf-"+userID[:8]+"@test.local"); err != nil {
		t.Fatalf("seed user: %v", err)
	}

	// Seed an activity with an API-prefixed poster_url (present in active bucket)
	// and a resident with an already-archived avatar (must stay archived).
	activePosterKey := "community/" + rtID + "/activities/backfill-poster.jpg"
	archivedAvatarKey := "residents/" + rtID + "/archived-avatar.jpg"
	archivedArchiveKey := "archive/rt/" + rtID + "/residents/archived-avatar.jpg"

	if _, err := db.ExecContext(ctx, `
		INSERT INTO activities (id, rt_id, title, description, starts_at, status, publication_status, poster_url, created_by)
		VALUES ($1::uuid, $2::uuid, 'Kerja Bakti', 'Desc', now(), 'upcoming', 'published', $3, $4::uuid)
	`, uuid.NewString(), rtID, "/api/v1/community/images/"+activePosterKey+"?exp=999&sig=abc", userID); err != nil {
		t.Fatalf("seed activity: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO residents (id, rt_id, full_name, avatar_path, is_active)
		VALUES ($1::uuid, $2::uuid, 'Warga Arsip', $3, true)
	`, uuid.NewString(), rtID, archivedAvatarKey); err != nil {
		t.Fatalf("seed resident: %v", err)
	}
	// Seed an announcement with an external URL (must be counted as Unmapped and never registered).
	if _, err := db.ExecContext(ctx, `
		INSERT INTO announcements (id, rt_id, title, body, status, image_url, created_by)
		VALUES ($1::uuid, $2::uuid, 'External Img', 'Body', 'active', 'https://external.example.com/private.png?token=secret', $3::uuid)
	`, uuid.NewString(), rtID, userID); err != nil {
		t.Fatalf("seed unmapped announcement: %v", err)
	}

	store := storage.NewMockStorage()
	posterData := []byte("synthetic-poster-bytes")
	if err := store.PutBucketObject(ctx, store.ActiveBucketName(), activePosterKey, "image/jpeg", bytes.NewReader(posterData), int64(len(posterData)), nil); err != nil {
		t.Fatalf("put active poster: %v", err)
	}

	reg := storage.NewRegistry(pool)
	// Pre-register the archived avatar + verified file_archives row.
	archivedObjID, err := reg.RegisterObject(ctx, storage.ObjectRecord{
		OwnerScope:       "rt",
		RTID:             rtID,
		ModuleCode:       "warga",
		SubmenuCode:      "profil_warga",
		Category:         "profile",
		EntityType:       "resident",
		EntityID:         uuid.NewString(),
		EntityLabel:      "Profil Warga Arsip",
		ActiveBucket:     store.ActiveBucketName(),
		ObjectKey:        archivedAvatarKey,
		OriginalFilename: "archived-avatar.jpg",
		MimeType:         "image/jpeg",
		IsImage:          true,
		SizeBytes:        128,
		SHA256Checksum:   storage.SHA256Hex([]byte("archived-avatar")),
		StorageTier:      "archived",
		UploadedAt:       time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("register archived object: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO file_archives (
			id, storage_object_id, owner_scope, rt_id,
			module_code, submenu_code, category, entity_type,
			original_bucket, original_object_key, archive_bucket, archive_object_key,
			original_filename, mime_type, size_bytes, sha256_checksum, uploaded_at, verification_status
		) VALUES (
			$1::uuid, $2::uuid, 'rt', $3::uuid,
			'warga', 'profil_warga', 'profile', 'resident',
			$4, $5, $6, $7,
			'archived-avatar.jpg', 'image/jpeg', 128, $8, now(), 'verified'
		)
	`, uuid.NewString(), archivedObjID, rtID,
		store.ActiveBucketName(), archivedAvatarKey, store.ArchiveBucketName(), archivedArchiveKey,
		storage.SHA256Hex([]byte("archived-avatar"))); err != nil {
		t.Fatalf("seed file_archives: %v", err)
	}

	// Run backfill twice to verify idempotency and non-mutation.
	stats1, err := reg.BackfillExistingMetadata(ctx, store)
	if err != nil {
		t.Fatalf("BackfillExistingMetadata #1 failed: %v", err)
	}
	if stats1.Scanned == 0 {
		t.Fatalf("expected scanned > 0, got %+v", stats1)
	}
	if stats1.Unmapped == 0 {
		t.Fatalf("expected unmapped >= 1 for external URL, got %+v", stats1)
	}

	// Verify unmapped external URL was NEVER inserted into storage_objects.
	var unmappedCount int
	if err := db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM storage_objects WHERE object_key LIKE '%external.example.com%'
	`).Scan(&unmappedCount); err != nil {
		t.Fatalf("check unmapped not registered: %v", err)
	}
	if unmappedCount != 0 {
		t.Fatalf("unmapped external URL should never be registered in storage_objects, got %d", unmappedCount)
	}

	stats2, err := reg.BackfillExistingMetadata(ctx, store)
	if err != nil {
		t.Fatalf("BackfillExistingMetadata #2 failed: %v", err)
	}
	if stats2.Errors != 0 {
		t.Fatalf("expected 0 errors on second run, got %+v", stats2)
	}

	// Verify activePosterKey is registered as active under rtID.
	var posterTier string
	var posterRT string
	if err := db.QueryRowContext(ctx, `
		SELECT storage_tier, rt_id::text FROM storage_objects WHERE object_key = $1
	`, activePosterKey).Scan(&posterTier, &posterRT); err != nil {
		t.Fatalf("query backfilled poster: %v", err)
	}
	if posterTier != "active" || posterRT != rtID {
		t.Fatalf("unexpected backfilled poster metadata: tier=%s rt=%s", posterTier, posterRT)
	}

	// Verify archivedAvatarKey stayed 'archived' (not overwritten to 'missing').
	var archTier string
	if err := db.QueryRowContext(ctx, `
		SELECT storage_tier FROM storage_objects WHERE object_key = $1
	`, archivedAvatarKey).Scan(&archTier); err != nil {
		t.Fatalf("query archived avatar: %v", err)
	}
	if archTier != "archived" {
		t.Fatalf("expected archived tier preserved, got %q", archTier)
	}

	// Verify active bucket object was untouched.
	rd, err := store.GetBucketObject(ctx, store.ActiveBucketName(), activePosterKey)
	if err != nil {
		t.Fatalf("active poster should still exist unchanged: %v", err)
	}
	_ = rd.Body.Close()
}
