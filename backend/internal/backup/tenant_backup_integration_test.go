package backup_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"social-finance/internal/auth"
	"social-finance/internal/backup"
	"social-finance/internal/config"
	"social-finance/internal/storage"
	"social-finance/internal/testutil"
)

// accessDeniedBackupStore wraps a MultiBucketService and simulates sf-api's IAM policy:
// full access to active/archive buckets, 403 AccessDenied on the backup bucket.
type accessDeniedBackupStore struct {
	storage.MultiBucketService
}

func (a *accessDeniedBackupStore) GetBucketObject(ctx context.Context, bucket, key string) (*storage.ObjectReader, error) {
	if bucket == a.BackupBucketName() {
		return nil, errors.New("Access Denied (status code 403)")
	}
	return a.MultiBucketService.GetBucketObject(ctx, bucket, key)
}

var testRTCounter int

func seedTenantTestFixtures(t *testing.T, db *sql.DB) (rwID, rt1ID, rt2ID, ketua1ID, superAdminID string) {
	t.Helper()
	testRTCounter++
	rt1ID = uuid.NewString()
	rt2ID = uuid.NewString()
	ketua1ID = uuid.NewString()
	superAdminID = uuid.NewString()

	suffix := rt1ID[:6]
	rwNum := 900 + testRTCounter
	if _, err := db.Exec(`
		INSERT INTO rts (id, name, rt, rw, is_active) VALUES
			($1::uuid, '001-' || $3, '901', $4, true),
			($2::uuid, '002-' || $3, '902', $4, true)
	`, rt1ID, rt2ID, suffix, rwNum); err != nil {
		t.Fatalf("seed rts: %v", err)
	}
	if _, err := db.Exec(`
		INSERT INTO users (id, email, full_name, password_hash, system_role, is_active)
		VALUES
			($1::uuid, $2, 'Ketua RT 001', '$argon2id$test-hash-never-exported', NULL, true),
			($3::uuid, $4, 'Super Admin', '$argon2id$test-hash-superadmin', 'super_admin', true)
	`, ketua1ID, "ketua1-"+ketua1ID[:6]+"@test.local", superAdminID, "sa-"+superAdminID[:6]+"@test.local"); err != nil {
		t.Fatalf("seed users: %v", err)
	}
	if _, err := db.Exec(`
		INSERT INTO user_rt_memberships (id, user_id, rt_id, role, jabatan, is_active)
		VALUES ($1::uuid, $2::uuid, $3::uuid, 'pengurus', 'ketua', true)
	`, uuid.NewString(), ketua1ID, rt1ID); err != nil {
		t.Fatalf("seed ketua1 membership: %v", err)
	}
	return rwID, rt1ID, rt2ID, ketua1ID, superAdminID
}

func TestSystemBackup_AccessDeniedNeverCorruptsAndMissingObjectDoes(t *testing.T) {
	pool := testutil.GetTestPool(t)
	ctx := context.Background()

	store := storage.NewMockStorage()
	reg := storage.NewRegistry(pool)
	repo := backup.NewRepository(pool)
	db := repo.DB()
	_, _ = db.ExecContext(ctx, `
		UPDATE system_backup_configs
		SET max_backup_sets = 20, max_backup_storage_gb = 20, warning_threshold_percent = 80,
		    min_free_disk_gb = 1, count_imported_toward_set_limit = false, auto_prune_enabled = false
		WHERE scope = 'global'
	`)
	_, _ = db.ExecContext(ctx, `UPDATE system_backups SET status = 'failed' WHERE status = 'running'`)
	capSvc := backup.NewCapacityService(repo, "/")
	cfg := config.Config{
		AppEnv:           "test",
		AppVersion:       "urena-test",
		BackupSigningKey: "0123456789abcdef0123456789abcdef0123456789abcdef",
	}

	// Worker service (has full backup-bucket access, like sf-backup).
	workerSvc := backup.NewSystemBackupService(repo, store, reg, capSvc, cfg)
	workerSvc.PGDump = func(_ context.Context, w io.Writer) error {
		_, err := w.Write([]byte("PGDMP-synthetic-test-dump"))
		return err
	}

	bkp, err := workerSvc.QueueBackup(ctx, "", "Test SA", "manual", "idem-"+uuid.NewString(), "127.0.0.1", "req-1")
	if err != nil {
		t.Fatalf("QueueBackup: %v", err)
	}
	completed, err := workerSvc.ExecuteBackup(ctx, bkp.ID)
	if err != nil {
		t.Fatalf("ExecuteBackup: %v", err)
	}
	if completed.Status != "completed" || completed.IntegrityStatus != "verified" {
		t.Fatalf("expected completed/verified after post-upload readback, got status=%s integrity=%s err=%v",
			completed.Status, completed.IntegrityStatus, completed.ErrorMessage)
	}

	// Simulate backend (sf-api) calling VerifyBackupIntegrity with AccessDenied on backup bucket:
	// MUST NOT mark healthy backup as corrupted!
	apiStore := &accessDeniedBackupStore{MultiBucketService: store}
	apiSvc := backup.NewSystemBackupService(repo, apiStore, reg, capSvc, cfg)
	afterAPI, err := apiSvc.VerifyBackupIntegrity(ctx, completed.ID, "", "Test SA", "127.0.0.1", "req-2")
	if err != nil {
		t.Fatalf("VerifyBackupIntegrity with AccessDenied should delegate cleanly, got error: %v", err)
	}
	if afterAPI.Status != "completed" || afterAPI.IntegrityStatus != "verified" {
		t.Fatalf("REGRESSION: AccessDenied mutated healthy backup to status=%s integrity=%s!", afterAPI.Status, afterAPI.IntegrityStatus)
	}
	var verifyReq sql.NullTime
	if err := db.QueryRowContext(ctx, `SELECT verify_requested_at FROM system_backups WHERE id = $1::uuid`, completed.ID).Scan(&verifyReq); err != nil || !verifyReq.Valid {
		t.Fatalf("expected verify_requested_at to be set for backup-worker delegation, valid=%t err=%v", verifyReq.Valid, err)
	}

	// Worker picks up delegated verify -> still completed/verified and clears verify_requested_at.
	afterWorker, err := workerSvc.VerifyBackupIntegrity(ctx, completed.ID, "", "Backup Worker", "", "")
	if err != nil {
		t.Fatalf("worker VerifyBackupIntegrity: %v", err)
	}
	if afterWorker.Status != "completed" || afterWorker.IntegrityStatus != "verified" {
		t.Fatalf("expected worker verification to keep completed/verified, got %s/%s", afterWorker.Status, afterWorker.IntegrityStatus)
	}

	// Genuine missing artifact -> MUST mark corrupted!
	if err := store.RemoveBucketObject(ctx, completed.BackupBucket, completed.PrefixKey+"/postgres.dump"); err != nil {
		t.Fatalf("remove postgres.dump: %v", err)
	}
	afterTamper, err := workerSvc.VerifyBackupIntegrity(ctx, completed.ID, "", "Backup Worker", "", "")
	if err != nil {
		t.Fatalf("VerifyBackupIntegrity after missing object: %v", err)
	}
	if afterTamper.Status != "corrupted" || afterTamper.IntegrityStatus != "failed" {
		t.Fatalf("expected corrupted/failed when postgres.dump is genuinely missing, got %s/%s", afterTamper.Status, afterTamper.IntegrityStatus)
	}
}

func TestTenantBackupAndIsolatedRestore_EndToEnd_Disposable(t *testing.T) {
	pool := testutil.GetTestPool(t)
	repo := backup.NewRepository(pool)
	db := repo.DB()
	ctx := context.Background()
	_, rt1ID, rt2ID, ketua1ID, superAdminID := seedTenantTestFixtures(t, db)

	// Seed isolated RT001 & RT002 data + RustFS objects (including one shared object).
	hh1ID := uuid.NewString()
	hh2ID := uuid.NewString()
	ph1ID := uuid.NewString()
	ph2ID := uuid.NewString()
	res1ID := uuid.NewString()
	res2ID := uuid.NewString()
	cat1ID := uuid.NewString()
	cat2ID := uuid.NewString()

	if _, err := db.Exec(`INSERT INTO physical_houses (id, rt_id, house_number) VALUES ($1::uuid, $2::uuid, 'A-01'), ($3::uuid, $4::uuid, 'B-01')`, ph1ID, rt1ID, ph2ID, rt2ID); err != nil {
		t.Fatalf("seed physical_houses: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO households (id, rt_id, head_name) VALUES ($1::uuid, $2::uuid, 'Keluarga RT1 Original'), ($3::uuid, $4::uuid, 'Keluarga RT2 Original')`, hh1ID, rt1ID, hh2ID, rt2ID); err != nil {
		t.Fatalf("seed households: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO residents (id, rt_id, full_name, avatar_path) VALUES ($1::uuid, $2::uuid, 'Warga RT1', 'rt1/photo1.jpg'), ($3::uuid, $4::uuid, 'Warga RT2', 'rt2/photo2.jpg')`, res1ID, rt1ID, res2ID, rt2ID); err != nil {
		t.Fatalf("seed residents: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO financial_categories (id, rt_id, name, type) VALUES ($1::uuid, $2::uuid, 'Iuran RT1', 'income'), ($3::uuid, $4::uuid, 'Iuran RT2', 'income')`, cat1ID, rt1ID, cat2ID, rt2ID); err != nil {
		t.Fatalf("seed financial_categories: %v", err)
	}

	store := storage.NewMockStorage()
	rt1Bytes := []byte("rt1-original-photo-bytes")
	rt2Bytes := []byte("rt2-original-photo-bytes")
	sharedBytes := []byte("shared-banner-across-rts")
	_ = store.PutBucketObject(ctx, store.ActiveBucketName(), "rt1/photo1.jpg", "image/jpeg", bytes.NewReader(rt1Bytes), int64(len(rt1Bytes)), nil)
	_ = store.PutBucketObject(ctx, store.ActiveBucketName(), "rt2/photo2.jpg", "image/jpeg", bytes.NewReader(rt2Bytes), int64(len(rt2Bytes)), nil)
	_ = store.PutBucketObject(ctx, store.ActiveBucketName(), "shared/common.png", "image/png", bytes.NewReader(sharedBytes), int64(len(sharedBytes)), nil)

	// Register shared/common.png in storage_objects (owned by RT1) with a reference from RT2 so it's detected as shared!
	sharedSOID := uuid.NewString()
	if _, err := db.Exec(`
		INSERT INTO storage_objects (id, owner_scope, rt_id, module_code, submenu_code, category, entity_type, active_bucket, object_key, original_filename, mime_type, size_bytes, sha256_checksum, storage_tier)
		VALUES ($1::uuid, 'rt', $2::uuid, 'komunikasi', 'banners', 'banner', 'banner', $3, 'shared/common.png', 'common.png', 'image/png', $4, $5, 'active')
	`, sharedSOID, rt1ID, store.ActiveBucketName(), len(sharedBytes), storage.SHA256Hex(sharedBytes)); err != nil {
		t.Fatalf("seed shared storage_object: %v", err)
	}
	if _, err := db.Exec(`
		INSERT INTO storage_object_references (id, storage_object_id, owner_scope, rt_id, entity_type, entity_id)
		VALUES ($1::uuid, $2::uuid, 'rt', $3::uuid, 'banner', $4::uuid)
	`, uuid.NewString(), sharedSOID, rt2ID, uuid.NewString()); err != nil {
		t.Fatalf("seed cross-RT storage_object_reference: %v", err)
	}

	cfg := config.Config{
		AppEnv:           "test",
		AppVersion:       "urena-test",
		BackupSigningKey: "0123456789abcdef0123456789abcdef0123456789abcdef",
	}
	tbSvc := backup.NewTenantBackupService(repo, store, cfg)
	trSvc := backup.NewTenantRestoreService(repo, store, tbSvc)

	// 1. Backup RT001 & RT002 independently.
	b1, err := tbSvc.QueueTenantBackup(ctx, rt1ID, ketua1ID, "Ketua RT1", "ketua", "manual", "idem-rt1", "127.0.0.1", "req-rt1")
	if err != nil {
		t.Fatalf("QueueTenantBackup RT1: %v", err)
	}
	b1Done, err := tbSvc.ExecuteTenantBackup(ctx, b1.ID)
	if err != nil {
		t.Fatalf("ExecuteTenantBackup RT1: %v", err)
	}
	if b1Done.Status != "completed" || b1Done.IntegrityStatus != "verified" || b1Done.HMACStatus != "verified" {
		t.Fatalf("RT1 backup not completed/verified: status=%s integrity=%s hmac=%s err=%v", b1Done.Status, b1Done.IntegrityStatus, b1Done.HMACStatus, b1Done.ErrorMessage)
	}
	if !strings.HasPrefix(b1Done.PrefixKey, "tenants/"+rt1ID+"/"+b1.ID) {
		t.Fatalf("unexpected tenant backup prefix: %s", b1Done.PrefixKey)
	}
	if b1Done.SharedObjectCount != 1 {
		t.Fatalf("expected 1 shared object detected for RT1, got %d", b1Done.SharedObjectCount)
	}

	// Verify manifest contains ZERO password hashes and ZERO RT2 rows.
	if bytes.Contains(b1Done.ManifestJSON, []byte("password_hash")) || bytes.Contains(b1Done.ManifestJSON, []byte("$argon2id$")) {
		t.Fatalf("SECURITY VIOLATION: password hash found in tenant backup manifest")
	}

	b2, err := tbSvc.QueueTenantBackup(ctx, rt2ID, superAdminID, "SuperAdmin", "super_admin", "manual", "idem-rt2", "127.0.0.1", "req-rt2")
	if err != nil {
		t.Fatalf("QueueTenantBackup RT2: %v", err)
	}
	b2Done, err := tbSvc.ExecuteTenantBackup(ctx, b2.ID)
	if err != nil || b2Done.Status != "completed" {
		t.Fatalf("ExecuteTenantBackup RT2 failed: status=%v err=%v", b2Done, err)
	}

	// 2. Mutate RT001 (corrupt/add/modify) AND mutate RT002 (new legitimate data) + update shared object.
	if _, err := db.Exec(`UPDATE households SET head_name = 'Keluarga RT1 CORRUPTED' WHERE id = $1::uuid`, hh1ID); err != nil {
		t.Fatalf("mutate RT1 household: %v", err)
	}
	extraRT1HH := uuid.NewString()
	if _, err := db.Exec(`INSERT INTO households (id, rt_id, head_name) VALUES ($1::uuid, $2::uuid, 'Extra RT1 After Snapshot')`, extraRT1HH, rt1ID); err != nil {
		t.Fatalf("insert extra RT1 household: %v", err)
	}
	newRT2HH := uuid.NewString()
	if _, err := db.Exec(`INSERT INTO households (id, rt_id, head_name) VALUES ($1::uuid, $2::uuid, 'RT2 New Legit Household')`, newRT2HH, rt2ID); err != nil {
		t.Fatalf("insert new RT2 household: %v", err)
	}
	corruptedRT1Obj := []byte("corrupted-rt1-photo")
	updatedSharedObj := []byte("shared-banner-updated-by-rt2")
	_ = store.PutBucketObject(ctx, store.ActiveBucketName(), "rt1/photo1.jpg", "image/jpeg", bytes.NewReader(corruptedRT1Obj), int64(len(corruptedRT1Obj)), nil)
	_ = store.PutBucketObject(ctx, store.ActiveBucketName(), "shared/common.png", "image/png", bytes.NewReader(updatedSharedObj), int64(len(updatedSharedObj)), nil)

	// 3. Restore RT001 ONLY (Non-Destructive Historical Explorer Indexing)!
	j, err := trSvc.RequestTenantRestore(ctx, b1Done.ID, rt1ID, ketua1ID, "Ketua RT1", "ketua", "127.0.0.1", "corr-1")
	if err != nil {
		t.Fatalf("RequestTenantRestore RT1: %v", err)
	}
	jDone, err := trSvc.ExecuteTenantRestore(ctx, j.ID)
	if err != nil {
		t.Fatalf("ExecuteTenantRestore RT1: %v", err)
	}
	if jDone.Status != "completed" || jDone.Phase != "ready" {
		t.Fatalf("RT1 historical restore did not reach ready/completed: status=%s phase=%s err=%v", jDone.Status, jDone.Phase, jDone.ErrorMessage)
	}

	// Verify LIVE operational RT001 data is 100% UNTOUCHED (NON-DESTRUCTIVE GUARANTEE)!
	var hh1Name string
	if err := db.QueryRow(`SELECT head_name FROM households WHERE id = $1::uuid`, hh1ID).Scan(&hh1Name); err != nil || hh1Name != "Keluarga RT1 CORRUPTED" {
		t.Fatalf("NON-DESTRUCTIVE VIOLATION: RT1 live household was overwritten! got %q err=%v", hh1Name, err)
	}
	var extraExists bool
	_ = db.QueryRow(`SELECT EXISTS(SELECT 1 FROM households WHERE id = $1::uuid)`, extraRT1HH).Scan(&extraExists)
	if !extraExists {
		t.Fatalf("NON-DESTRUCTIVE VIOLATION: post-snapshot RT1 live household was deleted by restore!")
	}

	// Verify LIVE operational RT002 is 100% UNTOUCHED!
	var rt2NewExists bool
	_ = db.QueryRow(`SELECT EXISTS(SELECT 1 FROM households WHERE id = $1::uuid AND head_name = 'RT2 New Legit Household')`, newRT2HH).Scan(&rt2NewExists)
	if !rt2NewExists {
		t.Fatalf("ISOLATION VIOLATION: RT1 restore modified or deleted RT2 data!")
	}

	// Verify ACTIVE bucket objects were NEVER overwritten!
	_, rt1ActiveSHA, err := storage.StreamBucketObjectSHA256(ctx, store, store.ActiveBucketName(), "rt1/photo1.jpg")
	if err != nil || rt1ActiveSHA != storage.SHA256Hex(corruptedRT1Obj) {
		t.Fatalf("NON-DESTRUCTIVE VIOLATION: RT1 active bucket object was overwritten! sha=%s want=%s err=%v", rt1ActiveSHA, storage.SHA256Hex(corruptedRT1Obj), err)
	}
	_, sharedAfterSHA, err := storage.StreamBucketObjectSHA256(ctx, store, store.ActiveBucketName(), "shared/common.png")
	if err != nil || sharedAfterSHA != storage.SHA256Hex(updatedSharedObj) {
		t.Fatalf("SHARED OBJECT VIOLATION: RT1 restore overwrote shared object! got=%s want=%s", sharedAfterSHA, storage.SHA256Hex(updatedSharedObj))
	}

	// Verify HISTORICAL Explorer snapshot in archiveBucket contains the original byte-for-byte RT1 object!
	explorerKey := "explorer/tenant/" + b1Done.ID + "/rt1/photo1.jpg"
	_, rt1ExplorerSHA, err := storage.StreamBucketObjectSHA256(ctx, store, store.ArchiveBucketName(), explorerKey)
	if err != nil || rt1ExplorerSHA != storage.SHA256Hex(rt1Bytes) {
		t.Fatalf("RT1 historical explorer object mismatch: sha=%s want=%s err=%v", rt1ExplorerSHA, storage.SHA256Hex(rt1Bytes), err)
	}

	// 4. Crash Recovery test: interrupted non-destructive indexing journals reconcile safely to 'failed'
	// (never producing 'needs_recovery' because operational data is never mutated).
	jPre := uuid.NewString()
	jPost := uuid.NewString()
	_, _ = db.Exec(`INSERT INTO tenant_restore_journals (id, tenant_backup_id, rt_id, actor_role, phase, status) VALUES ($1::uuid, $2::uuid, $3::uuid, 'ketua', 'validating', 'running')`, jPre, b1Done.ID, rt1ID)
	_, _ = db.Exec(`INSERT INTO tenant_restore_journals (id, tenant_backup_id, rt_id, actor_role, phase, status) VALUES ($1::uuid, $2::uuid, $3::uuid, 'super_admin', 'indexing', 'running')`, jPost, b2Done.ID, rt2ID)
	if err := trSvc.ReconcileTenantRestoresOnStartup(ctx); err != nil {
		t.Fatalf("ReconcileTenantRestoresOnStartup: %v", err)
	}
	jPreAfter, _ := trSvc.GetRestoreJournal(ctx, jPre)
	jPostAfter, _ := trSvc.GetRestoreJournal(ctx, jPost)
	if jPreAfter.Status != "failed" || jPostAfter.Status != "failed" {
		t.Fatalf("crash recovery reconciliation mismatch: pre=%s post=%s", jPreAfter.Status, jPostAfter.Status)
	}

	// 5. Tampered artifact -> restore MUST fail with explicit error!
	_ = store.PutBucketObject(ctx, store.BackupBucketName(), b2Done.PrefixKey+"/database/households.json.gz", "application/gzip", bytes.NewReader([]byte("tampered")), 8, nil)
	jTamper, err := trSvc.RequestTenantRestore(ctx, b2Done.ID, rt2ID, superAdminID, "SuperAdmin", "super_admin", "127.0.0.1", "corr-tamper")
	if err != nil {
		t.Fatalf("RequestTenantRestore tampered: %v", err)
	}
	jTamperDone, _ := trSvc.ExecuteTenantRestore(ctx, jTamper.ID)
	if jTamperDone.Status != "failed" {
		t.Fatalf("expected tampered backup restore to fail, got status=%s", jTamperDone.Status)
	}
}

func TestTenantBackupRBAC_KetuaAndSuperAdmin_IDORProtection(t *testing.T) {
	pool := testutil.GetTestPool(t)
	repo := backup.NewRepository(pool)
	db := repo.DB()
	ctx := context.Background()
	_, rt1ID, rt2ID, ketua1ID, superAdminID := seedTenantTestFixtures(t, db)

	store := storage.NewMockStorage()
	cfg := config.Config{
		AppEnv:           "test",
		AppVersion:       "urena-test",
		BackupSigningKey: "0123456789abcdef0123456789abcdef0123456789abcdef",
	}
	tbSvc := backup.NewTenantBackupService(repo, store, cfg)
	trSvc := backup.NewTenantRestoreService(repo, store, tbSvc)
	h := backup.NewHandler(repo, store, nil, nil, nil, nil, nil, nil, nil)
	h.SetTenantServices(tbSvc, trSvc)

	// Seed a backup for RT2 to test IDOR from Ketua RT1.
	b2, err := tbSvc.QueueTenantBackup(ctx, rt2ID, superAdminID, "SA", "super_admin", "manual", "", "", "")
	if err != nil {
		t.Fatalf("seed RT2 backup: %v", err)
	}

	withAuth := func(req *http.Request, ac *auth.AuthContext) *http.Request {
		return req.WithContext(context.WithValue(req.Context(), auth.AuthContextKey, ac))
	}

	ketua1AC := &auth.AuthContext{UserID: ketua1ID, SystemRole: "", RTID: rt1ID}
	superAdminAC := &auth.AuthContext{UserID: superAdminID, SystemRole: auth.SystemRoleSuperAdmin}

	// 1. Ketua RT1 can create backup for own RT1 (201).
	req := withAuth(httptest.NewRequest(http.MethodPost, "/api/v1/backup/tenants", strings.NewReader(`{}`)), ketua1AC)
	rec := httptest.NewRecorder()
	h.CreateTenantBackup(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for Ketua RT1 own backup, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Ketua RT1 CANNOT create backup for RT2 (403 IDOR blocked).
	req = withAuth(httptest.NewRequest(http.MethodPost, "/api/v1/backup/tenants", strings.NewReader(`{"rt_id":"`+rt2ID+`"}`)), ketua1AC)
	rec = httptest.NewRecorder()
	h.CreateTenantBackup(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when Ketua RT1 tries to backup RT2, got %d", rec.Code)
	}

	// 3. Ketua RT1 CANNOT list RT2 backups via query param (403 IDOR blocked).
	req = withAuth(httptest.NewRequest(http.MethodGet, "/api/v1/backup/tenants?rt_id="+rt2ID, nil), ketua1AC)
	rec = httptest.NewRecorder()
	h.ListTenantBackups(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when Ketua RT1 queries rt_id=RT2, got %d", rec.Code)
	}

	// 4. Ketua RT1 CANNOT view RT2 backup detail by ID (403 IDOR blocked).
	r := chi.NewRouter()
	r.Get("/api/v1/backup/tenants/{backupId}", h.GetTenantBackupDetail)
	r.Post("/api/v1/backup/tenants/{backupId}/restore", h.RequestTenantRestore)
	req = withAuth(httptest.NewRequest(http.MethodGet, "/api/v1/backup/tenants/"+b2.ID, nil), ketua1AC)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when Ketua RT1 requests RT2 backup detail, got %d", rec.Code)
	}

	// 5. Ketua RT1 CANNOT restore RT2 backup (403 IDOR blocked).
	req = withAuth(httptest.NewRequest(http.MethodPost, "/api/v1/backup/tenants/"+b2.ID+"/restore", strings.NewReader(`{"rt_id":"`+rt2ID+`","confirm":true}`)), ketua1AC)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when Ketua RT1 tries to restore RT2 backup, got %d", rec.Code)
	}

	// 6. SuperAdmin MUST explicitly pass rt_id when creating tenant backup (400 if empty, 201 if explicit).
	req = withAuth(httptest.NewRequest(http.MethodPost, "/api/v1/backup/tenants", strings.NewReader(`{}`)), superAdminAC)
	rec = httptest.NewRecorder()
	h.CreateTenantBackup(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when SuperAdmin omits rt_id, got %d", rec.Code)
	}
	req = withAuth(httptest.NewRequest(http.MethodPost, "/api/v1/backup/tenants", strings.NewReader(`{"rt_id":"`+rt2ID+`"}`)), superAdminAC)
	rec = httptest.NewRecorder()
	h.CreateTenantBackup(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 when SuperAdmin explicitly picks RT2, got %d: %s", rec.Code, rec.Body.String())
	}

	// 7. Revoked Ketua RT1 membership is immediately rejected (403).
	if _, err := db.Exec(`UPDATE user_rt_memberships SET is_active = false WHERE user_id = $1::uuid AND rt_id = $2::uuid`, ketua1ID, rt1ID); err != nil {
		t.Fatalf("revoke ketua1 membership: %v", err)
	}
	req = withAuth(httptest.NewRequest(http.MethodGet, "/api/v1/backup/tenants", nil), ketua1AC)
	rec = httptest.NewRecorder()
	h.ListTenantBackups(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for revoked Ketua RT1 membership, got %d", rec.Code)
	}

	// 8. Verify ownership registry returns all classified tables.
	req = withAuth(httptest.NewRequest(http.MethodGet, "/api/v1/backup/tenants/ownership-registry", nil), superAdminAC)
	rec = httptest.NewRecorder()
	h.GetTenantOwnershipRegistry(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for ownership registry, got %d", rec.Code)
	}
	var regResp struct {
		Data []backup.TableOwnershipSpec `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &regResp); err != nil || len(regResp.Data) < 70 {
		t.Fatalf("expected >=70 classified tables in registry, got %d err=%v", len(regResp.Data), err)
	}
	_ = time.Now()
}
