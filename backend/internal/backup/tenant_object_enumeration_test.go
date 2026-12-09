package backup_test

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"social-finance/internal/backup"
	"social-finance/internal/config"
	"social-finance/internal/storage"
	"social-finance/internal/testutil"
)

// TestTenantOwnershipRegistry_ObjectURLColumnsExistInSchema verifies that EVERY
// ObjectURLColumns entry in TenantOwnershipRegistry() corresponds to a real
// column in the actual PostgreSQL schema (preventing silent column-name drift).
func TestTenantOwnershipRegistry_ObjectURLColumnsExistInSchema(t *testing.T) {
	pool := testutil.GetTestPool(t)
	ctx := context.Background()
	db := pool.Raw()

	checked := 0
	for _, spec := range backup.TenantOwnershipRegistry() {
		for _, col := range spec.ObjectURLColumns {
			var exists bool
			err := db.QueryRowContext(ctx, `
				SELECT EXISTS(
					SELECT 1
					FROM information_schema.columns
					WHERE table_schema = 'public'
					  AND table_name = $1
					  AND column_name = $2
				)
			`, spec.Table, col).Scan(&exists)
			if err != nil {
				t.Fatalf("check column %s.%s: %v", spec.Table, col, err)
			}
			if !exists {
				t.Errorf("TenantOwnershipRegistry references non-existent column %s.%s", spec.Table, col)
			}
			checked++
		}
	}
	if checked == 0 {
		t.Fatal("expected at least one ObjectURLColumns entry to be verified")
	}
	t.Logf("Verified all %d ObjectURLColumns entries exist in PostgreSQL information_schema.columns", checked)
}

func TestTenantBackup_EnumeratesDomainRegistryActiveAndArchivedWithIsolation(t *testing.T) {
	pool := testutil.GetTestPool(t)
	ctx := context.Background()
	repo := backup.NewRepository(pool)
	db := repo.DB()
	store := storage.NewMockStorage()
	reg := storage.NewRegistry(pool)

	_, rt1ID, rt2ID, ketua1ID, superAdminID := seedTenantTestFixtures(t, db)

	cfg := config.Config{
		AppEnv:           "test",
		AppVersion:       "urena-test",
		BackupSigningKey: "0123456789abcdef0123456789abcdef0123456789abcdef",
	}
	tbSvc := backup.NewTenantBackupService(repo, store, cfg)

	putActive := func(key, payload string) {
		t.Helper()
		if err := store.PutBucketObject(ctx, store.ActiveBucketName(), key, "image/jpeg", bytes.NewReader([]byte(payload)), int64(len(payload)), nil); err != nil {
			t.Fatalf("put active %s: %v", key, err)
		}
	}
	putArchive := func(key, payload string) {
		t.Helper()
		if err := store.PutBucketObject(ctx, store.ArchiveBucketName(), key, "image/jpeg", bytes.NewReader([]byte(payload)), int64(len(payload)), nil); err != nil {
			t.Fatalf("put archive %s: %v", key, err)
		}
	}

	// Keys belonging to RT1 across domain tables, JSONB fields, storage_objects, and file_archives:
	kPayProof := "payments/" + rt1ID + "/proof-01.jpg"
	kActivityPoster := "community/" + rt1ID + "/activities/poster-01.jpg"
	kAnnouncementImg := "community/" + rt1ID + "/announcements/ann-01.png"
	kBannerStyleImg := "community/" + rt1ID + "/banners/style-01.webp"
	kNotifTplImg := "notifications/templates/" + rt1ID + "/tpl-01.png"
	kNotifLogPayloadImg := "notifications/manual/" + rt1ID + "/log-01.png"
	kPatrolPhoto := "patrol/" + rt1ID + "/patrol-01.jpg"
	kPaketPhoto := "paket/" + rt1ID + "/paket-01.jpg"
	kGuestPhoto := "guest_book/" + rt1ID + "/guest-01.jpg"
	kResidentAvatar := "residents/" + rt1ID + "/avatar-01.jpg"
	kResidentThumb := "residents/" + rt1ID + "/avatar-01-thumb.jpg"
	kRegistryOnlyActive := "payments/" + rt1ID + "/registry-only-01.jpg"
	kArchivedOrig := "payments/" + rt1ID + "/archived-proof-01.jpg"
	kArchivedPhysical := "archive/rt/" + rt1ID + "/2025/archived-proof-01.jpg"

	// Key belonging to RT2 (MUST NEVER leak into RT1 backup):
	kRT2Secret := "payments/" + rt2ID + "/rt2-only-proof.jpg"

	for _, pair := range [][2]string{
		{kPayProof, "pay-proof-bytes"},
		{kActivityPoster, "activity-poster-bytes"},
		{kAnnouncementImg, "announcement-img-bytes"},
		{kBannerStyleImg, "banner-style-bytes"},
		{kNotifTplImg, "notif-tpl-bytes"},
		{kNotifLogPayloadImg, "notif-log-bytes"},
		{kPatrolPhoto, "patrol-photo-bytes"},
		{kPaketPhoto, "paket-photo-bytes"},
		{kGuestPhoto, "guest-photo-bytes"},
		{kResidentAvatar, "resident-avatar-bytes"},
		{kResidentThumb, "resident-thumb-bytes"},
		{kRegistryOnlyActive, "registry-only-bytes"},
		{kRT2Secret, "rt2-secret-bytes"},
	} {
		putActive(pair[0], pair[1])
	}
	// Archived object exists ONLY in archive bucket under a distinct archive_object_key!
	putArchive(kArchivedPhysical, "archived-proof-bytes")

	// Seed RT1 domain rows:
	// 1. Resident (avatar_path + avatar_thumb_path)
	res1ID := uuid.NewString()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO residents (id, rt_id, full_name, avatar_path, avatar_thumb_path, is_active)
		VALUES ($1::uuid, $2::uuid, 'Warga Satu', $3, $4, true)
	`, res1ID, rt1ID, kResidentAvatar, kResidentThumb); err != nil {
		t.Fatalf("seed resident: %v", err)
	}

	// 2. Payment (proof_path) — also register same key in storage_objects to verify deduplication!
	due1ID := uuid.NewString()
	due2ID := uuid.NewString()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO dues (id, rt_id, name, amount, period_type, is_active)
		VALUES
			($1::uuid, $2::uuid, 'Iuran Bulanan RT1', 150000, 'monthly', true),
			($3::uuid, $4::uuid, 'Iuran Bulanan RT2', 250000, 'monthly', true)
	`, due1ID, rt1ID, due2ID, rt2ID); err != nil {
		t.Fatalf("seed dues: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO payments (id, rt_id, due_id, amount, method, origin, status, paid_at, proof_path)
		VALUES ($1::uuid, $2::uuid, $3::uuid, 150000, 'TRANSFER', 'SELF_SUBMITTED', 'APPROVED', now(), $4)
	`, uuid.NewString(), rt1ID, due1ID, kPayProof); err != nil {
		t.Fatalf("seed payment RT1: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO payments (id, rt_id, due_id, amount, method, origin, status, paid_at, proof_path)
		VALUES ($1::uuid, $2::uuid, $3::uuid, 250000, 'TRANSFER', 'SELF_SUBMITTED', 'APPROVED', now(), $4)
	`, uuid.NewString(), rt2ID, due2ID, kRT2Secret); err != nil {
		t.Fatalf("seed payment RT2: %v", err)
	}

	// 3. Activity (poster_url with /api/v1/community/images/ + signed query)
	if _, err := db.ExecContext(ctx, `
		INSERT INTO activities (id, rt_id, title, description, starts_at, status, publication_status, poster_url, created_by)
		VALUES ($1::uuid, $2::uuid, 'Rapat Warga', 'Agenda', now(), 'upcoming', 'published', $3, $4::uuid)
	`, uuid.NewString(), rt1ID, "/api/v1/community/images/"+kActivityPoster+"?exp=1799999999&sig=deadbeef", ketua1ID); err != nil {
		t.Fatalf("seed activity: %v", err)
	}

	// 4. Announcement (image_url with /api/v1/community/images/) + another announcement with external URL (must be ignored)
	if _, err := db.ExecContext(ctx, `
		INSERT INTO announcements (id, rt_id, title, body, status, image_url, created_by)
		VALUES
			($1::uuid, $2::uuid, 'Pengumuman 1', 'Isi 1', 'active', $3, $4::uuid),
			($5::uuid, $2::uuid, 'Pengumuman External', 'Isi 2', 'active', 'https://external.example.com/should-be-ignored.png', $4::uuid)
	`, uuid.NewString(), rt1ID, "/api/v1/community/images/"+kAnnouncementImg, ketua1ID, uuid.NewString()); err != nil {
		t.Fatalf("seed announcements: %v", err)
	}

	// 5. Banner (style_config->'image'->>'url')
	if _, err := db.ExecContext(ctx, `
		INSERT INTO banners (id, rt_id, source_type, title, style_config, is_active, created_by)
		VALUES ($1::uuid, $2::uuid, 'custom', 'Banner Style', $3::jsonb, true, $4::uuid)
	`, uuid.NewString(), rt1ID, `{"image":{"url":"/api/v1/community/images/`+kBannerStyleImg+`"}}`, ketua1ID); err != nil {
		t.Fatalf("seed banner: %v", err)
	}

	// 6. Notification template (image_url) & notification log (payload->>'image_url')
	if _, err := db.ExecContext(ctx, `
		INSERT INTO notification_templates (id, rt_id, name, event_type, title, body, image_url, is_active)
		VALUES ($1::uuid, $2::uuid, 'Tpl 1', 'manual', 'Hi', 'Body', $3, true)
	`, uuid.NewString(), rt1ID, "/api/v1/notifications/images/"+kNotifTplImg); err != nil {
		t.Fatalf("seed notification_template: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO notification_logs (id, rt_id, user_id, event_type, dedup_key, title, body, payload)
		VALUES ($1::uuid, $2::uuid, $3::uuid, 'manual', $4, 'Log 1', 'Body', $5::jsonb)
	`, uuid.NewString(), rt1ID, ketua1ID, "dedup-"+uuid.NewString(), `{"image_url":"/api/v1/notifications/images/`+kNotifLogPayloadImg+`"}`); err != nil {
		t.Fatalf("seed notification_log: %v", err)
	}

	// 7. Patrol photo (child of patrol_bundles + patrol_templates)
	patrolTplID := uuid.NewString()
	patrolBundleID := uuid.NewString()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO patrol_templates (id, rt_id, name, location_label, created_by)
		VALUES ($1::uuid, $2::uuid, 'Pos 1', 'Gerbang Utama', $3::uuid)
	`, patrolTplID, rt1ID, ketua1ID); err != nil {
		t.Fatalf("seed patrol_template: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO patrol_bundles (id, rt_id, created_by)
		VALUES ($1::uuid, $2::uuid, $3::uuid)
	`, patrolBundleID, rt1ID, ketua1ID); err != nil {
		t.Fatalf("seed patrol_bundle: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO patrol_photos (id, patrol_bundle_id, patrol_template_id, image_key)
		VALUES ($1::uuid, $2::uuid, $3::uuid, $4)
	`, uuid.NewString(), patrolBundleID, patrolTplID, kPatrolPhoto); err != nil {
		t.Fatalf("seed patrol_photo: %v", err)
	}

	// 8. Paket photo (child of paket_reports + paket_items)
	paketReportID := uuid.NewString()
	paketItemID := uuid.NewString()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO paket_reports (id, rt_id, receiver_warga_id, created_by)
		VALUES ($1::uuid, $2::uuid, $3::uuid, $4::uuid)
	`, paketReportID, rt1ID, res1ID, ketua1ID); err != nil {
		t.Fatalf("seed paket_report: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO paket_items (id, paket_report_id, description, status)
		VALUES ($1::uuid, $2::uuid, 'Paket JNE', 'dititipkan')
	`, paketItemID, paketReportID); err != nil {
		t.Fatalf("seed paket_item: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO paket_photos (id, paket_report_id, paket_item_id, photo_type, image_key)
		VALUES ($1::uuid, $2::uuid, $3::uuid, 'paket', $4)
	`, uuid.NewString(), paketReportID, paketItemID, kPaketPhoto); err != nil {
		t.Fatalf("seed paket_photo: %v", err)
	}

	// 9. Security guest book (photo_key)
	secDeviceID := uuid.NewString()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO security_devices (id, rt_id, device_name, location_label, is_active, created_by)
		VALUES ($1::uuid, $2::uuid, 'Pos Utama', 'Gerbang', true, $3::uuid)
	`, secDeviceID, rt1ID, ketua1ID); err != nil {
		t.Fatalf("seed security_device: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO security_guest_books (id, rt_id, device_id, guest_name, purpose, destination_label, photo_key)
		VALUES ($1::uuid, $2::uuid, $3::uuid, 'Tamu A', 'Bertamu', 'Blok A1', $4)
	`, uuid.NewString(), rt1ID, secDeviceID, kGuestPhoto); err != nil {
		t.Fatalf("seed security_guest_book: %v", err)
	}

	// 10. storage_objects: duplicate of kPayProof + registry-only active + archived + RT2 object
	for _, rec := range []storage.ObjectRecord{
		{
			OwnerScope: "rt", RTID: rt1ID, ModuleCode: "keuangan", SubmenuCode: "iuran", Category: "payment_proof",
			EntityType: "payment", EntityID: uuid.NewString(), ActiveBucket: store.ActiveBucketName(),
			ObjectKey: kPayProof, OriginalFilename: "proof-01.jpg", MimeType: "image/jpeg", IsImage: true,
			SizeBytes: int64(len("pay-proof-bytes")), SHA256Checksum: storage.SHA256Hex([]byte("pay-proof-bytes")),
			StorageTier: "active", UploadedAt: time.Now().UTC(),
		},
		{
			OwnerScope: "rt", RTID: rt1ID, ModuleCode: "keuangan", SubmenuCode: "iuran", Category: "payment_proof",
			EntityType: "payment", EntityID: uuid.NewString(), ActiveBucket: store.ActiveBucketName(),
			ObjectKey: kRegistryOnlyActive, OriginalFilename: "registry-only-01.jpg", MimeType: "image/jpeg", IsImage: true,
			SizeBytes: int64(len("registry-only-bytes")), SHA256Checksum: storage.SHA256Hex([]byte("registry-only-bytes")),
			StorageTier: "active", UploadedAt: time.Now().UTC(),
		},
		{
			OwnerScope: "rt", RTID: rt2ID, ModuleCode: "keuangan", SubmenuCode: "iuran", Category: "payment_proof",
			EntityType: "payment", EntityID: uuid.NewString(), ActiveBucket: store.ActiveBucketName(),
			ObjectKey: kRT2Secret, OriginalFilename: "rt2-only-proof.jpg", MimeType: "image/jpeg", IsImage: true,
			SizeBytes: int64(len("rt2-secret-bytes")), SHA256Checksum: storage.SHA256Hex([]byte("rt2-secret-bytes")),
			StorageTier: "active", UploadedAt: time.Now().UTC(),
		},
	} {
		if _, err := reg.RegisterObject(ctx, rec); err != nil {
			t.Fatalf("register storage_object %s: %v", rec.ObjectKey, err)
		}
	}

	archObjID, err := reg.RegisterObject(ctx, storage.ObjectRecord{
		OwnerScope: "rt", RTID: rt1ID, ModuleCode: "keuangan", SubmenuCode: "iuran", Category: "payment_proof",
		EntityType: "payment", EntityID: uuid.NewString(), ActiveBucket: store.ActiveBucketName(),
		ObjectKey: kArchivedOrig, OriginalFilename: "archived-proof-01.jpg", MimeType: "image/jpeg", IsImage: true,
		SizeBytes: int64(len("archived-proof-bytes")), SHA256Checksum: storage.SHA256Hex([]byte("archived-proof-bytes")),
		StorageTier: "archived", UploadedAt: time.Now().UTC(),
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
			'keuangan', 'iuran', 'payment_proof', 'payment',
			$4, $5, $6, $7,
			'archived-proof-01.jpg', 'image/jpeg', $8, $9, now(), 'verified'
		)
	`, uuid.NewString(), archObjID, rt1ID,
		store.ActiveBucketName(), kArchivedOrig, store.ArchiveBucketName(), kArchivedPhysical,
		int64(len("archived-proof-bytes")), storage.SHA256Hex([]byte("archived-proof-bytes"))); err != nil {
		t.Fatalf("seed file_archives: %v", err)
	}

	// Execute RT1 backup!
	qBkp, err := tbSvc.QueueTenantBackup(ctx, rt1ID, superAdminID, "Super Admin", "super_admin", "manual", "enum-test-"+rt1ID[:8], "127.0.0.1", "req-enum")
	if err != nil {
		t.Fatalf("QueueTenantBackup: %v", err)
	}
	done, err := tbSvc.ExecuteTenantBackup(ctx, qBkp.ID)
	if err != nil {
		t.Fatalf("ExecuteTenantBackup: %v", err)
	}
	if done.Status != "completed" || done.IntegrityStatus != "verified" || done.HMACStatus != "verified" {
		t.Fatalf("expected completed+verified backup, got status=%s integrity=%s hmac=%s err=%v", done.Status, done.IntegrityStatus, done.HMACStatus, done.ErrorMessage)
	}

	// Expected unique keys for RT1: 11 domain + 1 registry-only + 1 archived = 13 total (kPayProof deduplicated!).
	expectedKeys := map[string]bool{
		kPayProof:           true,
		kActivityPoster:     true,
		kAnnouncementImg:    true,
		kBannerStyleImg:     true,
		kNotifTplImg:        true,
		kNotifLogPayloadImg: true,
		kPatrolPhoto:        true,
		kPaketPhoto:         true,
		kGuestPhoto:         true,
		kResidentAvatar:     true,
		kResidentThumb:      true,
		kRegistryOnlyActive: true,
		kArchivedOrig:       true,
	}
	if done.ObjectCount != len(expectedKeys) {
		t.Fatalf("expected ObjectCount=%d, got %d", len(expectedKeys), done.ObjectCount)
	}

	var manifest backup.TenantBackupManifest
	if err := json.Unmarshal(done.ManifestJSON, &manifest); err != nil {
		t.Fatalf("unmarshal manifest: %v", err)
	}
	if manifest.ComponentStatuses["objects"] != "verified" {
		t.Fatalf("expected ComponentStatuses[objects]=verified, got %q", manifest.ComponentStatuses["objects"])
	}
	if manifest.ObjectCompleteness == nil {
		t.Fatal("expected ObjectCompleteness to be populated")
	}
	oc := manifest.ObjectCompleteness
	if oc.CompletenessStatus != "complete" ||
		oc.DomainDiscoveredCount != 11 ||
		oc.RegistryDiscoveredCount != 3 ||
		oc.ArchiveDiscoveredCount != 1 ||
		oc.ExpectedUniqueCount != len(expectedKeys) ||
		oc.BackedUpCount != len(expectedKeys) ||
		oc.MissingCount != 0 ||
		oc.VerifiedCount != len(expectedKeys) {
		t.Fatalf("unexpected ObjectCompleteness: %+v", oc)
	}

	seen := make(map[string]backup.TenantObjectArtifact)
	for _, obj := range manifest.ObjectInventory {
		if _, dup := seen[obj.OriginalKey]; dup {
			t.Fatalf("duplicate object key in manifest: %s", obj.OriginalKey)
		}
		if obj.OriginalKey == kRT2Secret {
			t.Fatalf("TENANT LEAK: RT2 object %s found in RT1 backup!", kRT2Secret)
		}
		seen[obj.OriginalKey] = obj
	}
	for wantKey := range expectedKeys {
		if _, ok := seen[wantKey]; !ok {
			t.Errorf("expected key missing from ObjectInventory: %s", wantKey)
		}
	}
	if seen[kArchivedOrig].Tier != "archive" || seen[kArchivedOrig].SourceBucket != store.ArchiveBucketName() {
		t.Fatalf("expected archived object sourced from archive bucket, got %+v", seen[kArchivedOrig])
	}

	// VerifyTenantBackup must pass cleanly.
	verified, err := tbSvc.VerifyTenantBackup(ctx, done.ID, superAdminID, "Super Admin", "super_admin", "127.0.0.1", "req-ver")
	if err != nil {
		t.Fatalf("VerifyTenantBackup: %v", err)
	}
	if verified.IntegrityStatus != "verified" || verified.HMACStatus != "verified" {
		t.Fatalf("expected verified after VerifyTenantBackup, got %+v", verified)
	}
}

func TestTenantBackup_MissingObjectFailsClosed(t *testing.T) {
	pool := testutil.GetTestPool(t)
	ctx := context.Background()
	repo := backup.NewRepository(pool)
	db := repo.DB()
	store := storage.NewMockStorage()

	_, rt1ID, _, _, superAdminID := seedTenantTestFixtures(t, db)
	cfg := config.Config{
		AppEnv:           "test",
		AppVersion:       "urena-test",
		BackupSigningKey: "0123456789abcdef0123456789abcdef0123456789abcdef",
	}
	tbSvc := backup.NewTenantBackupService(repo, store, cfg)

	dueID := uuid.NewString()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO dues (id, rt_id, name, amount, period_type, is_active)
		VALUES ($1::uuid, $2::uuid, 'Iuran Missing Proof', 100000, 'monthly', true)
	`, dueID, rt1ID); err != nil {
		t.Fatalf("seed due: %v", err)
	}
	missingKey := "payments/" + rt1ID + "/does-not-exist-in-rustfs.jpg"
	if _, err := db.ExecContext(ctx, `
		INSERT INTO payments (id, rt_id, due_id, amount, method, origin, status, paid_at, proof_path)
		VALUES ($1::uuid, $2::uuid, $3::uuid, 100000, 'TRANSFER', 'SELF_SUBMITTED', 'APPROVED', now(), $4)
	`, uuid.NewString(), rt1ID, dueID, missingKey); err != nil {
		t.Fatalf("seed payment with missing proof: %v", err)
	}

	qBkp, err := tbSvc.QueueTenantBackup(ctx, rt1ID, superAdminID, "Super Admin", "super_admin", "manual", "missing-obj-"+rt1ID[:8], "127.0.0.1", "req-miss")
	if err != nil {
		t.Fatalf("QueueTenantBackup: %v", err)
	}
	res, err := tbSvc.ExecuteTenantBackup(ctx, qBkp.ID)
	if err != nil {
		t.Fatalf("ExecuteTenantBackup returned unexpected Go error: %v", err)
	}
	if res.Status != "failed" || res.IntegrityStatus != "failed" {
		t.Fatalf("expected status=failed & integrity_status=failed when object is missing, got status=%s integrity=%s", res.Status, res.IntegrityStatus)
	}
	if res.ErrorMessage == nil || !strings.Contains(*res.ErrorMessage, "incomplete") || !strings.Contains(*res.ErrorMessage, missingKey) {
		t.Fatalf("expected error_message to report incomplete backup and missing key %s, got %v", missingKey, res.ErrorMessage)
	}
}

func TestTenantBackup_EmptyRTAndLegacyFormat20Compatibility(t *testing.T) {
	pool := testutil.GetTestPool(t)
	ctx := context.Background()
	repo := backup.NewRepository(pool)
	db := repo.DB()
	store := storage.NewMockStorage()

	_, rt1ID, _, _, superAdminID := seedTenantTestFixtures(t, db)
	cfg := config.Config{
		AppEnv:           "test",
		AppVersion:       "urena-test",
		BackupSigningKey: "0123456789abcdef0123456789abcdef0123456789abcdef",
	}
	tbSvc := backup.NewTenantBackupService(repo, store, cfg)

	qBkp, err := tbSvc.QueueTenantBackup(ctx, rt1ID, superAdminID, "Super Admin", "super_admin", "manual", "empty-rt-"+rt1ID[:8], "127.0.0.1", "req-empty")
	if err != nil {
		t.Fatalf("QueueTenantBackup: %v", err)
	}
	done, err := tbSvc.ExecuteTenantBackup(ctx, qBkp.ID)
	if err != nil {
		t.Fatalf("ExecuteTenantBackup: %v", err)
	}
	if done.Status != "completed" || done.IntegrityStatus != "verified" || done.ObjectCount != 0 {
		t.Fatalf("expected completed empty backup, got status=%s integrity=%s objects=%d", done.Status, done.IntegrityStatus, done.ObjectCount)
	}

	var manifest backup.TenantBackupManifest
	if err := json.Unmarshal(done.ManifestJSON, &manifest); err != nil {
		t.Fatalf("unmarshal manifest: %v", err)
	}
	if manifest.ComponentStatuses["objects"] != "empty" {
		t.Fatalf("expected ComponentStatuses[objects]=empty for genuinely empty RT, got %q", manifest.ComponentStatuses["objects"])
	}
	if manifest.ObjectCompleteness == nil || manifest.ObjectCompleteness.CompletenessStatus != "empty" || manifest.ObjectCompleteness.ExpectedUniqueCount != 0 {
		t.Fatalf("expected empty ObjectCompleteness, got %+v", manifest.ObjectCompleteness)
	}

	// Simulate a legacy format 2.0 backup where ObjectCompleteness is nil and ComponentStatuses["objects"] == "verified".
	manifest.ObjectCompleteness = nil
	manifest.ComponentStatuses["objects"] = "verified"
	legacyBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatalf("marshal legacy manifest: %v", err)
	}
	if err := store.PutBucketObject(ctx, done.BackupBucket, *done.ManifestObjectKey, "application/json", bytes.NewReader(legacyBytes), int64(len(legacyBytes)), nil); err != nil {
		t.Fatalf("overwrite manifest with legacy format: %v", err)
	}
	legacySHA := storage.SHA256Hex(legacyBytes)
	if _, err := db.ExecContext(ctx, `
		UPDATE tenant_backups SET manifest_sha256 = $2, manifest_json = $3 WHERE id = $1::uuid
	`, done.ID, legacySHA, legacyBytes); err != nil {
		t.Fatalf("update legacy manifest sha: %v", err)
	}

	verified, err := tbSvc.VerifyTenantBackup(ctx, done.ID, superAdminID, "Super Admin", "super_admin", "127.0.0.1", "req-legacy")
	if err != nil {
		t.Fatalf("VerifyTenantBackup on legacy format 2.0 failed: %v", err)
	}
	if verified.IntegrityStatus != "verified" || verified.HMACStatus != "verified" {
		t.Fatalf("legacy format 2.0 backup should remain verifiable, got status=%s integrity=%s err=%v", verified.Status, verified.IntegrityStatus, verified.ErrorMessage)
	}
}

func TestTenantBackup_ArchivedChecksumMismatchFailsClosed(t *testing.T) {
	pool := testutil.GetTestPool(t)
	ctx := context.Background()
	repo := backup.NewRepository(pool)
	db := repo.DB()
	store := storage.NewMockStorage()
	reg := storage.NewRegistry(pool)

	_, rt1ID, _, _, superAdminID := seedTenantTestFixtures(t, db)
	cfg := config.Config{
		AppEnv:           "test",
		AppVersion:       "urena-test",
		BackupSigningKey: "0123456789abcdef0123456789abcdef0123456789abcdef",
	}
	tbSvc := backup.NewTenantBackupService(repo, store, cfg)

	origKey := "payments/" + rt1ID + "/corrupt-archived.jpg"
	archKey := "archive/rt/" + rt1ID + "/2025/corrupt-archived.jpg"
	expectedBytes := []byte("original-verified-archive-bytes")
	corruptBytes := []byte("corrupted-archive-bytes-on-disk")

	if err := store.PutBucketObject(ctx, store.ArchiveBucketName(), archKey, "image/jpeg", bytes.NewReader(corruptBytes), int64(len(corruptBytes)), nil); err != nil {
		t.Fatalf("put corrupt archive: %v", err)
	}
	objID, err := reg.RegisterObject(ctx, storage.ObjectRecord{
		OwnerScope: "rt", RTID: rt1ID, ModuleCode: "keuangan", SubmenuCode: "iuran", Category: "payment_proof",
		EntityType: "payment", EntityID: uuid.NewString(), ActiveBucket: store.ActiveBucketName(),
		ObjectKey: origKey, OriginalFilename: "corrupt-archived.jpg", MimeType: "image/jpeg", IsImage: true,
		SizeBytes: int64(len(expectedBytes)), SHA256Checksum: storage.SHA256Hex(expectedBytes),
		StorageTier: "archived", UploadedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("register archived object: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO file_archives (
			id, storage_object_id, owner_scope, rt_id,
			module_code, submenu_code, category, entity_type,
			original_bucket, original_object_key, archive_bucket, archive_object_key,
			original_filename, mime_type, size_bytes, sha256_checksum, uploaded_at, active_deleted_at, verification_status
		) VALUES (
			$1::uuid, $2::uuid, 'rt', $3::uuid,
			'keuangan', 'iuran', 'payment_proof', 'payment',
			$4, $5, $6, $7,
			'corrupt-archived.jpg', 'image/jpeg', $8, $9, now(), now(), 'verified'
		)
	`, uuid.NewString(), objID, rt1ID,
		store.ActiveBucketName(), origKey, store.ArchiveBucketName(), archKey,
		int64(len(expectedBytes)), storage.SHA256Hex(expectedBytes)); err != nil {
		t.Fatalf("seed file_archives: %v", err)
	}

	qBkp, err := tbSvc.QueueTenantBackup(ctx, rt1ID, superAdminID, "Super Admin", "super_admin", "manual", "arch-corrupt-"+rt1ID[:8], "127.0.0.1", "req-corrupt")
	if err != nil {
		t.Fatalf("QueueTenantBackup: %v", err)
	}
	res, err := tbSvc.ExecuteTenantBackup(ctx, qBkp.ID)
	if err != nil {
		t.Fatalf("ExecuteTenantBackup returned unexpected Go error: %v", err)
	}
	if res.Status != "failed" || res.IntegrityStatus != "failed" {
		t.Fatalf("expected failed backup on archived checksum mismatch, got status=%s integrity=%s", res.Status, res.IntegrityStatus)
	}
	if res.ErrorMessage == nil || !strings.Contains(*res.ErrorMessage, "checksum mismatch") {
		t.Fatalf("expected checksum mismatch error message, got %v", res.ErrorMessage)
	}
}

func TestTenantBackup_ArchivedFallbackAndContentPrecedence(t *testing.T) {
	pool := testutil.GetTestPool(t)
	ctx := context.Background()
	repo := backup.NewRepository(pool)
	db := repo.DB()
	store := storage.NewMockStorage()
	reg := storage.NewRegistry(pool)

	cfg := config.Config{
		AppEnv:           "test",
		AppVersion:       "urena-test",
		BackupSigningKey: "0123456789abcdef0123456789abcdef0123456789abcdef",
	}
	tbSvc := backup.NewTenantBackupService(repo, store, cfg)

	// Subtest 1: Archived object missing in archive bucket AND active_deleted_at IS NOT NULL -> MUST fail closed (no fallback even if active has stale copy).
	t.Run("missing_archive_with_active_deleted_fails_closed", func(t *testing.T) {
		_, rtID, _, _, superAdminID := seedTenantTestFixtures(t, db)
		origKey := "payments/" + rtID + "/deleted-active.jpg"
		archKey := "archive/rt/" + rtID + "/deleted-active.jpg"
		staleActive := []byte("stale-active-copy-must-not-be-used")
		if err := store.PutBucketObject(ctx, store.ActiveBucketName(), origKey, "image/jpeg", bytes.NewReader(staleActive), int64(len(staleActive)), nil); err != nil {
			t.Fatalf("put stale active: %v", err)
		}
		objID, err := reg.RegisterObject(ctx, storage.ObjectRecord{
			OwnerScope: "rt", RTID: rtID, ModuleCode: "keuangan", SubmenuCode: "iuran", Category: "payment_proof",
			EntityType: "payment", EntityID: uuid.NewString(), ActiveBucket: store.ActiveBucketName(),
			ObjectKey: origKey, OriginalFilename: "deleted-active.jpg", MimeType: "image/jpeg", IsImage: true,
			SizeBytes: 32, SHA256Checksum: storage.SHA256Hex([]byte("missing-archive-bytes")),
			StorageTier: "archived", UploadedAt: time.Now().UTC(),
		})
		if err != nil {
			t.Fatalf("register: %v", err)
		}
		if _, err := db.ExecContext(ctx, `
			INSERT INTO file_archives (
				id, storage_object_id, owner_scope, rt_id,
				module_code, submenu_code, category, entity_type,
				original_bucket, original_object_key, archive_bucket, archive_object_key,
				original_filename, mime_type, size_bytes, sha256_checksum, uploaded_at, active_deleted_at, verification_status
			) VALUES (
				$1::uuid, $2::uuid, 'rt', $3::uuid,
				'keuangan', 'iuran', 'payment_proof', 'payment',
				$4, $5, $6, $7,
				'deleted-active.jpg', 'image/jpeg', 32, $8, now(), now(), 'verified'
			)
		`, uuid.NewString(), objID, rtID,
			store.ActiveBucketName(), origKey, store.ArchiveBucketName(), archKey,
			storage.SHA256Hex([]byte("missing-archive-bytes"))); err != nil {
			t.Fatalf("seed file_archives: %v", err)
		}
		q, err := tbSvc.QueueTenantBackup(ctx, rtID, superAdminID, "Super Admin", "super_admin", "manual", "arch-del-"+rtID[:8], "127.0.0.1", "req-del")
		if err != nil {
			t.Fatalf("queue: %v", err)
		}
		res, err := tbSvc.ExecuteTenantBackup(ctx, q.ID)
		if err != nil {
			t.Fatalf("execute: %v", err)
		}
		if res.Status != "failed" || res.IntegrityStatus != "failed" {
			t.Fatalf("expected fail-closed when archive missing and active_deleted_at is set, got status=%s integrity=%s", res.Status, res.IntegrityStatus)
		}
	})

	// Subtest 2: Archived object missing in archive bucket BUT active_deleted_at IS NULL and active copy exists -> fallback allowed.
	t.Run("missing_archive_with_active_not_deleted_allows_fallback", func(t *testing.T) {
		_, rtID, _, _, superAdminID := seedTenantTestFixtures(t, db)
		origKey := "payments/" + rtID + "/still-active.jpg"
		archKey := "archive/rt/" + rtID + "/still-active.jpg"
		activeBytes := []byte("valid-active-copy-before-purge")
		if err := store.PutBucketObject(ctx, store.ActiveBucketName(), origKey, "image/jpeg", bytes.NewReader(activeBytes), int64(len(activeBytes)), nil); err != nil {
			t.Fatalf("put active: %v", err)
		}
		objID, err := reg.RegisterObject(ctx, storage.ObjectRecord{
			OwnerScope: "rt", RTID: rtID, ModuleCode: "keuangan", SubmenuCode: "iuran", Category: "payment_proof",
			EntityType: "payment", EntityID: uuid.NewString(), ActiveBucket: store.ActiveBucketName(),
			ObjectKey: origKey, OriginalFilename: "still-active.jpg", MimeType: "image/jpeg", IsImage: true,
			SizeBytes: int64(len(activeBytes)), SHA256Checksum: storage.SHA256Hex(activeBytes),
			StorageTier: "archived", UploadedAt: time.Now().UTC(),
		})
		if err != nil {
			t.Fatalf("register: %v", err)
		}
		if _, err := db.ExecContext(ctx, `
			INSERT INTO file_archives (
				id, storage_object_id, owner_scope, rt_id,
				module_code, submenu_code, category, entity_type,
				original_bucket, original_object_key, archive_bucket, archive_object_key,
				original_filename, mime_type, size_bytes, sha256_checksum, uploaded_at, active_deleted_at, verification_status
			) VALUES (
				$1::uuid, $2::uuid, 'rt', $3::uuid,
				'keuangan', 'iuran', 'payment_proof', 'payment',
				$4, $5, $6, $7,
				'still-active.jpg', 'image/jpeg', $8, $9, now(), NULL, 'verified'
			)
		`, uuid.NewString(), objID, rtID,
			store.ActiveBucketName(), origKey, store.ArchiveBucketName(), archKey,
			int64(len(activeBytes)), storage.SHA256Hex(activeBytes)); err != nil {
			t.Fatalf("seed file_archives: %v", err)
		}
		q, err := tbSvc.QueueTenantBackup(ctx, rtID, superAdminID, "Super Admin", "super_admin", "manual", "arch-fb-"+rtID[:8], "127.0.0.1", "req-fb")
		if err != nil {
			t.Fatalf("queue: %v", err)
		}
		res, err := tbSvc.ExecuteTenantBackup(ctx, q.ID)
		if err != nil {
			t.Fatalf("execute: %v", err)
		}
		if res.Status != "completed" || res.IntegrityStatus != "verified" || res.ObjectCount != 1 {
			t.Fatalf("expected completed fallback backup, got status=%s integrity=%s count=%d err=%v", res.Status, res.IntegrityStatus, res.ObjectCount, res.ErrorMessage)
		}
		var m backup.TenantBackupManifest
		if err := json.Unmarshal(res.ManifestJSON, &m); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if m.ObjectInventory[0].Tier != "active" || m.ObjectInventory[0].SourceBucket != store.ActiveBucketName() {
			t.Fatalf("expected fallback source active bucket, got %+v", m.ObjectInventory[0])
		}
	})

	// Subtest 3: Same key exists in both active and archive with different bytes -> archived tier reads verified archive bytes.
	t.Run("archived_tier_prefers_archive_bucket_over_different_active_bytes", func(t *testing.T) {
		_, rtID, _, _, superAdminID := seedTenantTestFixtures(t, db)
		origKey := "payments/" + rtID + "/dual-copy.jpg"
		archKey := "archive/rt/" + rtID + "/dual-copy.jpg"
		activeBytes := []byte("active-version-bytes")
		archiveBytes := []byte("archive-immutable-version-bytes")
		if err := store.PutBucketObject(ctx, store.ActiveBucketName(), origKey, "image/jpeg", bytes.NewReader(activeBytes), int64(len(activeBytes)), nil); err != nil {
			t.Fatalf("put active: %v", err)
		}
		if err := store.PutBucketObject(ctx, store.ArchiveBucketName(), archKey, "image/jpeg", bytes.NewReader(archiveBytes), int64(len(archiveBytes)), nil); err != nil {
			t.Fatalf("put archive: %v", err)
		}
		objID, err := reg.RegisterObject(ctx, storage.ObjectRecord{
			OwnerScope: "rt", RTID: rtID, ModuleCode: "keuangan", SubmenuCode: "iuran", Category: "payment_proof",
			EntityType: "payment", EntityID: uuid.NewString(), ActiveBucket: store.ActiveBucketName(),
			ObjectKey: origKey, OriginalFilename: "dual-copy.jpg", MimeType: "image/jpeg", IsImage: true,
			SizeBytes: int64(len(archiveBytes)), SHA256Checksum: storage.SHA256Hex(archiveBytes),
			StorageTier: "archived", UploadedAt: time.Now().UTC(),
		})
		if err != nil {
			t.Fatalf("register: %v", err)
		}
		if _, err := db.ExecContext(ctx, `
			INSERT INTO file_archives (
				id, storage_object_id, owner_scope, rt_id,
				module_code, submenu_code, category, entity_type,
				original_bucket, original_object_key, archive_bucket, archive_object_key,
				original_filename, mime_type, size_bytes, sha256_checksum, uploaded_at, verification_status
			) VALUES (
				$1::uuid, $2::uuid, 'rt', $3::uuid,
				'keuangan', 'iuran', 'payment_proof', 'payment',
				$4, $5, $6, $7,
				'dual-copy.jpg', 'image/jpeg', $8, $9, now(), 'verified'
			)
		`, uuid.NewString(), objID, rtID,
			store.ActiveBucketName(), origKey, store.ArchiveBucketName(), archKey,
			int64(len(archiveBytes)), storage.SHA256Hex(archiveBytes)); err != nil {
			t.Fatalf("seed file_archives: %v", err)
		}
		q, err := tbSvc.QueueTenantBackup(ctx, rtID, superAdminID, "Super Admin", "super_admin", "manual", "arch-dual-"+rtID[:8], "127.0.0.1", "req-dual")
		if err != nil {
			t.Fatalf("queue: %v", err)
		}
		res, err := tbSvc.ExecuteTenantBackup(ctx, q.ID)
		if err != nil {
			t.Fatalf("execute: %v", err)
		}
		if res.Status != "completed" || res.ObjectCount != 1 {
			t.Fatalf("expected completed backup with 1 object, got status=%s count=%d err=%v", res.Status, res.ObjectCount, res.ErrorMessage)
		}
		var m backup.TenantBackupManifest
		if err := json.Unmarshal(res.ManifestJSON, &m); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if m.ObjectInventory[0].Tier != "archive" || m.ObjectInventory[0].SHA256 != storage.SHA256Hex(archiveBytes) {
			t.Fatalf("expected archived bytes from archive bucket, got %+v", m.ObjectInventory[0])
		}
	})
}
