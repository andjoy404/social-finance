package backup_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

type accessDeniedDeleteStore struct {
	storage.MultiBucketService
}

func (a *accessDeniedDeleteStore) ListBucketObjects(ctx context.Context, bucket, prefix string) ([]storage.BucketObjectInfo, error) {
	if bucket == a.BackupBucketName() {
		return nil, errors.New("Access Denied (status code 403)")
	}
	return a.MultiBucketService.ListBucketObjects(ctx, bucket, prefix)
}

func (a *accessDeniedDeleteStore) RemoveBucketObject(ctx context.Context, bucket, key string) error {
	if bucket == a.BackupBucketName() {
		return errors.New("Access Denied (status code 403)")
	}
	return a.MultiBucketService.RemoveBucketObject(ctx, bucket, key)
}

type partialFailDeleteStore struct {
	storage.MultiBucketService
	failKeySuffix string
	failEnabled   bool
}

func (p *partialFailDeleteStore) RemoveBucketObject(ctx context.Context, bucket, key string) error {
	if p.failEnabled && bucket == p.BackupBucketName() && strings.HasSuffix(key, p.failKeySuffix) {
		return errors.New("transient internal storage I/O error")
	}
	return p.MultiBucketService.RemoveBucketObject(ctx, bucket, key)
}

func TestTenantBackupDelete_RBAC_Ownership_Guards_Artifacts_And_Audit(t *testing.T) {
	pool := testutil.GetTestPool(t)
	ctx := context.Background()
	repo := backup.NewRepository(pool)
	db := repo.DB()
	store := storage.NewMockStorage()
	reg := storage.NewRegistry(pool)

	_, rt1ID, rt2ID, ketua1ID, superAdminID := seedTenantTestFixtures(t, db)
	wargaID := uuid.NewString()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO users (id, email, full_name, password_hash, is_active)
		VALUES ($1::uuid, $2, 'Warga Biasa', '$argon2id$test', true)
	`, wargaID, "warga-del-"+wargaID[:6]+"@test.local"); err != nil {
		t.Fatalf("seed warga: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO user_rt_memberships (id, user_id, rt_id, role, jabatan, is_active)
		VALUES ($1::uuid, $2::uuid, $3::uuid, 'warga', NULL, true)
	`, uuid.NewString(), wargaID, rt1ID); err != nil {
		t.Fatalf("seed warga membership: %v", err)
	}

	cfg := config.Config{
		AppEnv:           "test",
		AppVersion:       "urena-test",
		BackupSigningKey: "0123456789abcdef0123456789abcdef0123456789abcdef",
	}
	tbSvc := backup.NewTenantBackupService(repo, store, cfg)
	h := backup.NewHandler(repo, nil, nil, nil, nil, nil, nil, nil, nil)
	h.SetTenantServices(tbSvc, nil)

	// Seed active, archived, and shared objects for RT1 & RT2.
	activeKey := "payments/" + rt1ID + "/keep-active-proof.jpg"
	archiveKey := "archive/rt/" + rt1ID + "/keep-archive-proof.jpg"
	sharedKey := "community/shared/keep-shared-banner.jpg"
	if err := store.PutBucketObject(ctx, store.ActiveBucketName(), activeKey, "image/jpeg", bytes.NewReader([]byte("active-bytes")), 12, nil); err != nil {
		t.Fatalf("put active: %v", err)
	}
	if err := store.PutBucketObject(ctx, store.ArchiveBucketName(), archiveKey, "image/jpeg", bytes.NewReader([]byte("archive-bytes")), 13, nil); err != nil {
		t.Fatalf("put archive: %v", err)
	}
	if err := store.PutBucketObject(ctx, store.ActiveBucketName(), sharedKey, "image/jpeg", bytes.NewReader([]byte("shared-bytes")), 12, nil); err != nil {
		t.Fatalf("put shared: %v", err)
	}
	if _, err := reg.RegisterObject(ctx, storage.ObjectRecord{
		OwnerScope: "rt", RTID: rt1ID, ModuleCode: "keuangan", SubmenuCode: "iuran", Category: "payment_proof",
		EntityType: "payment", EntityID: uuid.NewString(), ActiveBucket: store.ActiveBucketName(),
		ObjectKey: activeKey, OriginalFilename: "keep-active-proof.jpg", MimeType: "image/jpeg", IsImage: true,
		SizeBytes: 12, SHA256Checksum: storage.SHA256Hex([]byte("active-bytes")), StorageTier: "active", UploadedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("register active: %v", err)
	}

	// Create completed backups for RT1 and RT2.
	q1, err := tbSvc.QueueTenantBackup(ctx, rt1ID, ketua1ID, "Ketua RT1", "ketua", "manual", "del-rt1-"+rt1ID[:8], "127.0.0.1", "req-q1")
	if err != nil {
		t.Fatalf("queue RT1: %v", err)
	}
	b1, err := tbSvc.ExecuteTenantBackup(ctx, q1.ID)
	if err != nil || b1.Status != "completed" {
		t.Fatalf("execute RT1: %v %+v", err, b1)
	}

	q2, err := tbSvc.QueueTenantBackup(ctx, rt2ID, superAdminID, "Super Admin", "super_admin", "manual", "del-rt2-"+rt2ID[:8], "127.0.0.1", "req-q2")
	if err != nil {
		t.Fatalf("queue RT2: %v", err)
	}
	b2, err := tbSvc.ExecuteTenantBackup(ctx, q2.ID)
	if err != nil || b2.Status != "completed" {
		t.Fatalf("execute RT2: %v %+v", err, b2)
	}

	router := chi.NewRouter()
	router.Delete("/api/v1/backup/tenants/{backupId}", h.DeleteTenantBackup)

	doDelete := func(backupID string, ac *auth.AuthContext) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodDelete, "/api/v1/backup/tenants/"+backupID, nil)
		if ac != nil {
			req = req.WithContext(context.WithValue(req.Context(), auth.AuthContextKey, ac))
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	ketua1AC := &auth.AuthContext{UserID: ketua1ID, RTID: rt1ID}
	wargaAC := &auth.AuthContext{UserID: wargaID, RTID: rt1ID}
	superAC := &auth.AuthContext{UserID: superAdminID, SystemRole: auth.SystemRoleSuperAdmin}

	// 1. Invalid backup ID -> 400
	if rec := doDelete("not-a-valid-uuid", ketua1AC); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid backupId, got %d (%s)", rec.Code, rec.Body.String())
	}

	// 2. Unauthorized role (warga) -> 403
	if rec := doDelete(b1.ID, wargaAC); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for warga, got %d (%s)", rec.Code, rec.Body.String())
	}

	// 3. Cross-RT IDOR (Ketua RT1 attempting to delete RT2's backup) -> 403
	if rec := doDelete(b2.ID, ketua1AC); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-RT delete, got %d (%s)", rec.Code, rec.Body.String())
	}

	// 4. Running backup -> 409 Conflict
	qRunning, err := tbSvc.QueueTenantBackup(ctx, rt1ID, ketua1ID, "Ketua RT1", "ketua", "manual", "del-run-"+rt1ID[:8], "127.0.0.1", "req-run")
	if err != nil {
		t.Fatalf("queue running: %v", err)
	}
	if rec := doDelete(qRunning.ID, ketua1AC); rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 for pending/running backup, got %d (%s)", rec.Code, rec.Body.String())
	}
	// Clean up pending row so it doesn't interfere with later steps.
	_, _ = db.ExecContext(ctx, `UPDATE tenant_backups SET status = 'failed' WHERE id = $1::uuid`, qRunning.ID)

	// 5. Backup referenced by active restore journal -> 409 Conflict
	activeJournalID := uuid.NewString()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO tenant_restore_journals (id, tenant_backup_id, rt_id, actor_role, phase, status)
		VALUES ($1::uuid, $2::uuid, $3::uuid, 'ketua', 'indexing', 'running')
	`, activeJournalID, b1.ID, rt1ID); err != nil {
		t.Fatalf("seed active restore journal: %v", err)
	}
	if rec := doDelete(b1.ID, ketua1AC); rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 when active restore journal exists, got %d (%s)", rec.Code, rec.Body.String())
	}
	_, _ = db.ExecContext(ctx, `UPDATE tenant_restore_journals SET status = 'completed' WHERE id = $1::uuid`, activeJournalID)

	// 6. Backup with retention_hold = true -> 409 Conflict
	_, _ = db.ExecContext(ctx, `UPDATE tenant_backups SET retention_hold = true WHERE id = $1::uuid`, b1.ID)
	if rec := doDelete(b1.ID, ketua1AC); rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 when retention_hold=true, got %d (%s)", rec.Code, rec.Body.String())
	}
	_, _ = db.ExecContext(ctx, `UPDATE tenant_backups SET retention_hold = false WHERE id = $1::uuid`, b1.ID)

	// 7. Valid delete by Ketua RT1 -> 200 OK, artifacts removed, Active/Archive/Shared/RT2 untouched!
	rec := doDelete(b1.ID, ketua1AC)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for valid delete, got %d (%s)", rec.Code, rec.Body.String())
	}
	var delRes backup.TenantBackupDeleteResult
	if err := json.Unmarshal(rec.Body.Bytes(), &delRes); err != nil {
		t.Fatalf("unmarshal delete result: %v", err)
	}
	if delRes.Status != "deleted" || delRes.ArtifactsDeleted == 0 {
		t.Fatalf("unexpected delete result: %+v", delRes)
	}

	// Verify 0 artifacts remain for b1 in backup bucket.
	remB1, err := store.ListBucketObjects(ctx, b1.BackupBucket, b1.PrefixKey+"/")
	if err != nil {
		t.Fatalf("list b1 remaining: %v", err)
	}
	if len(remB1) != 0 {
		t.Fatalf("expected 0 artifacts remaining for b1, got %d", len(remB1))
	}

	// Verify RT2 backup artifacts are STILL intact!
	remB2, err := store.ListBucketObjects(ctx, b2.BackupBucket, b2.PrefixKey+"/")
	if err != nil || len(remB2) == 0 {
		t.Fatalf("expected RT2 backup artifacts intact, got len=%d err=%v", len(remB2), err)
	}

	// Verify Active Bucket, Archive Bucket, and Shared object are completely untouched!
	for _, check := range []struct {
		bucket, key string
	}{
		{store.ActiveBucketName(), activeKey},
		{store.ArchiveBucketName(), archiveKey},
		{store.ActiveBucketName(), sharedKey},
	} {
		rd, gErr := store.GetBucketObject(ctx, check.bucket, check.key)
		if gErr != nil {
			t.Fatalf("expected %s/%s untouched after backup delete, got %v", check.bucket, check.key, gErr)
		}
		_ = rd.Body.Close()
	}

	// 8. Repeated DELETE on already-deleted backup is idempotent (200 OK).
	if rec2 := doDelete(b1.ID, superAC); rec2.Code != http.StatusOK {
		t.Fatalf("expected idempotent 200 OK on repeated delete, got %d (%s)", rec2.Code, rec2.Body.String())
	}

	// 9. Audit log recorded tenant_backup.deleted with actor, rt_id, and target_id.
	var auditCount int
	if err := db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM backup_activity_logs
		WHERE action = 'tenant_backup.deleted'
		  AND target_id = $1
		  AND rt_id = $2::uuid
		  AND actor_user_id = $3::uuid
		  AND status = 'success'
	`, b1.ID, rt1ID, ketua1ID).Scan(&auditCount); err != nil {
		t.Fatalf("query audit log: %v", err)
	}
	if auditCount != 1 {
		t.Fatalf("expected 1 tenant_backup.deleted audit log row, got %d", auditCount)
	}
}

func TestTenantBackupDelete_AccessDeniedDelegationAndPartialFailureReconciliation(t *testing.T) {
	pool := testutil.GetTestPool(t)
	ctx := context.Background()
	repo := backup.NewRepository(pool)
	db := repo.DB()
	baseStore := storage.NewMockStorage()

	_, rt1ID, _, ketua1ID, superAdminID := seedTenantTestFixtures(t, db)
	cfg := config.Config{
		AppEnv:           "test",
		AppVersion:       "urena-test",
		BackupSigningKey: "0123456789abcdef0123456789abcdef0123456789abcdef",
	}

	workerSvc := backup.NewTenantBackupService(repo, baseStore, cfg)
	apiSvc := backup.NewTenantBackupService(repo, &accessDeniedDeleteStore{MultiBucketService: baseStore}, cfg)

	// 1. AccessDenied delegation (sf-api -> 202 deleting -> backup-worker completes -> deleted).
	q1, err := workerSvc.QueueTenantBackup(ctx, rt1ID, superAdminID, "Super Admin", "super_admin", "manual", "del-deleg-"+rt1ID[:8], "127.0.0.1", "req-del-1")
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	b1, err := workerSvc.ExecuteTenantBackup(ctx, q1.ID)
	if err != nil || b1.Status != "completed" {
		t.Fatalf("execute: %v %+v", err, b1)
	}

	delegRes, err := apiSvc.DeleteTenantBackup(ctx, b1.ID, ketua1ID, "Ketua", "ketua", "127.0.0.1", "req-api-del")
	if err != nil {
		t.Fatalf("apiSvc.DeleteTenantBackup should queue without Go error, got: %v", err)
	}
	if delegRes.Status != "deleting" {
		t.Fatalf("expected status=deleting when sf-api gets AccessDenied, got %+v", delegRes)
	}

	// Worker reconciles with sf-backup store -> status='deleted'.
	doneRes, err := workerSvc.ExecuteDeleteTenantBackup(ctx, b1.ID, "", "Backup Worker", "backup_worker", "", "")
	if err != nil {
		t.Fatalf("worker ExecuteDeleteTenantBackup: %v", err)
	}
	if doneRes.Status != "deleted" {
		t.Fatalf("expected status=deleted after worker reconciliation, got %+v", doneRes)
	}

	// 2. Partial storage deletion failure keeps status='deleting' (NEVER deleted) and succeeds on retry!
	q2, err := workerSvc.QueueTenantBackup(ctx, rt1ID, superAdminID, "Super Admin", "super_admin", "manual", "del-part-"+rt1ID[:8], "127.0.0.1", "req-del-2")
	if err != nil {
		t.Fatalf("queue2: %v", err)
	}
	b2, err := workerSvc.ExecuteTenantBackup(ctx, q2.ID)
	if err != nil || b2.Status != "completed" {
		t.Fatalf("execute2: %v %+v", err, b2)
	}

	partialStore := &partialFailDeleteStore{
		MultiBucketService: baseStore,
		failKeySuffix:      "manifest.json",
		failEnabled:        true,
	}
	partialSvc := backup.NewTenantBackupService(repo, partialStore, cfg)

	partRes, partErr := partialSvc.DeleteTenantBackup(ctx, b2.ID, ketua1ID, "Ketua", "ketua", "127.0.0.1", "req-part")
	if partErr == nil {
		t.Fatal("expected error on partial artifact deletion failure")
	}
	if partRes == nil || partRes.Status != "deleting" {
		t.Fatalf("expected status=deleting on partial failure, got %+v", partRes)
	}
	var dbStatus string
	if err := db.QueryRowContext(ctx, `SELECT status FROM tenant_backups WHERE id = $1::uuid`, b2.ID).Scan(&dbStatus); err != nil {
		t.Fatalf("query status: %v", err)
	}
	if dbStatus != "deleting" {
		t.Fatalf("DB status must stay 'deleting' on partial failure (never 'deleted'), got %q", dbStatus)
	}

	// Retry once transient storage error clears -> completes cleanly!
	partialStore.failEnabled = false
	retryRes, retryErr := partialSvc.ExecuteDeleteTenantBackup(ctx, b2.ID, "", "Backup Worker", "backup_worker", "", "")
	if retryErr != nil {
		t.Fatalf("retry ExecuteDeleteTenantBackup failed: %v", retryErr)
	}
	if retryRes.Status != "deleted" {
		t.Fatalf("expected status=deleted after retry, got %+v", retryRes)
	}
}

func TestTenantBackupDelete_PrefixCollisionIsolation(t *testing.T) {
	pool := testutil.GetTestPool(t)
	ctx := context.Background()
	repo := backup.NewRepository(pool)
	db := repo.DB()
	store := storage.NewMockStorage()

	_, rt1ID, rt2ID, ketua1ID, superAdminID := seedTenantTestFixtures(t, db)
	cfg := config.Config{
		AppEnv:           "test",
		AppVersion:       "urena-test",
		BackupSigningKey: "0123456789abcdef0123456789abcdef0123456789abcdef",
	}
	tbSvc := backup.NewTenantBackupService(repo, store, cfg)

	q1, err := tbSvc.QueueTenantBackup(ctx, rt1ID, superAdminID, "Super Admin", "super_admin", "manual", "pfx-col-"+rt1ID[:8], "127.0.0.1", "req-pfx")
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	b1, err := tbSvc.ExecuteTenantBackup(ctx, q1.ID)
	if err != nil || b1.Status != "completed" {
		t.Fatalf("execute: %v %+v", err, b1)
	}

	// Plant sibling objects with colliding prefix (missing slash boundary) and another RT's prefix.
	collidingKey := "tenants/" + rt1ID + "/" + b1.ID + "-extra/manifest.json"
	otherRTKey := "tenants/" + rt2ID + "/" + b1.ID + "/manifest.json"
	for _, k := range []string{collidingKey, otherRTKey} {
		if err := store.PutBucketObject(ctx, b1.BackupBucket, k, "application/json", bytes.NewReader([]byte(`{"keep":true}`)), 13, nil); err != nil {
			t.Fatalf("put %s: %v", k, err)
		}
	}

	res, err := tbSvc.DeleteTenantBackup(ctx, b1.ID, ketua1ID, "Ketua", "ketua", "127.0.0.1", "req-pfx-del")
	if err != nil || res.Status != "deleted" {
		t.Fatalf("DeleteTenantBackup: res=%+v err=%v", res, err)
	}

	// b1's own prefix must be empty, while colliding sibling & other RT must remain 100% intact.
	rem, err := store.ListBucketObjects(ctx, b1.BackupBucket, "tenants/"+rt1ID+"/"+b1.ID+"/")
	if err != nil || len(rem) != 0 {
		t.Fatalf("expected 0 artifacts under exact prefix, got len=%d err=%v", len(rem), err)
	}
	for _, k := range []string{collidingKey, otherRTKey} {
		rd, gErr := store.GetBucketObject(ctx, b1.BackupBucket, k)
		if gErr != nil {
			t.Fatalf("PREFIX COLLISION BUG: sibling object %s was deleted or inaccessible: %v", k, gErr)
		}
		_ = rd.Body.Close()
	}
}

func TestTenantBackupDelete_RestoreConcurrencyAndWorkerMutualExclusion(t *testing.T) {
	pool := testutil.GetTestPool(t)
	ctx := context.Background()
	repo := backup.NewRepository(pool)
	db := repo.DB()
	store := storage.NewMockStorage()

	_, rt1ID, _, ketua1ID, superAdminID := seedTenantTestFixtures(t, db)
	cfg := config.Config{
		AppEnv:           "test",
		AppVersion:       "urena-test",
		BackupSigningKey: "0123456789abcdef0123456789abcdef0123456789abcdef",
	}
	tbSvc := backup.NewTenantBackupService(repo, store, cfg)
	apiSvc := backup.NewTenantBackupService(repo, &accessDeniedDeleteStore{MultiBucketService: store}, cfg)
	trSvc := backup.NewTenantRestoreService(repo, store, tbSvc)

	// 1. Restore cannot start once backup enters status='deleting'.
	q1, err := tbSvc.QueueTenantBackup(ctx, rt1ID, superAdminID, "Super Admin", "super_admin", "manual", "conc-1-"+rt1ID[:8], "127.0.0.1", "req-c1")
	if err != nil {
		t.Fatalf("queue1: %v", err)
	}
	b1, err := tbSvc.ExecuteTenantBackup(ctx, q1.ID)
	if err != nil || b1.Status != "completed" {
		t.Fatalf("exec1: %v %+v", err, b1)
	}

	delRes, err := apiSvc.DeleteTenantBackup(ctx, b1.ID, ketua1ID, "Ketua", "ketua", "127.0.0.1", "req-c1-del")
	if err != nil || delRes.Status != "deleting" {
		t.Fatalf("expected status=deleting, got res=%+v err=%v", delRes, err)
	}
	if _, rErr := trSvc.RequestTenantRestore(ctx, b1.ID, rt1ID, ketua1ID, "Ketua", "ketua", "127.0.0.1", "req-c1-res"); !errors.Is(rErr, backup.ErrConflict) {
		t.Fatalf("expected ErrConflict when requesting restore on deleting backup, got %v", rErr)
	}

	// 2. Worker ExecuteDeleteTenantBackup MUST refuse to delete if an active restore journal ('indexing') exists.
	jID := uuid.NewString()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO tenant_restore_journals (id, tenant_backup_id, rt_id, actor_role, phase, status)
		VALUES ($1::uuid, $2::uuid, $3::uuid, 'ketua', 'indexing', 'indexing')
	`, jID, b1.ID, rt1ID); err != nil {
		t.Fatalf("seed indexing journal: %v", err)
	}
	if _, wErr := tbSvc.ExecuteDeleteTenantBackup(ctx, b1.ID, "", "Backup Worker", "backup_worker", "", ""); !errors.Is(wErr, backup.ErrConflict) {
		t.Fatalf("expected worker ErrConflict when indexing journal is active, got %v", wErr)
	}
	// Finish journal, then worker completes deletion cleanly.
	_, _ = db.ExecContext(ctx, `UPDATE tenant_restore_journals SET status = 'completed' WHERE id = $1::uuid`, jID)
	if doneRes, wErr := tbSvc.ExecuteDeleteTenantBackup(ctx, b1.ID, "", "Backup Worker", "backup_worker", "", ""); wErr != nil || doneRes.Status != "deleted" {
		t.Fatalf("expected worker delete success after journal completed, got res=%+v err=%v", doneRes, wErr)
	}

	// 3. Concurrent RequestTenantRestore vs DeleteTenantBackup on the same backup: strictly ONE wins, zero deadlock!
	q2, err := tbSvc.QueueTenantBackup(ctx, rt1ID, superAdminID, "Super Admin", "super_admin", "manual", "conc-2-"+rt1ID[:8], "127.0.0.1", "req-c2")
	if err != nil {
		t.Fatalf("queue2: %v", err)
	}
	b2, err := tbSvc.ExecuteTenantBackup(ctx, q2.ID)
	if err != nil || b2.Status != "completed" {
		t.Fatalf("exec2: %v %+v", err, b2)
	}

	delErrCh := make(chan error, 1)
	resErrCh := make(chan error, 1)
	go func() {
		_, err := tbSvc.DeleteTenantBackup(ctx, b2.ID, ketua1ID, "Ketua", "ketua", "127.0.0.1", "req-race-del")
		delErrCh <- err
	}()
	go func() {
		_, err := trSvc.RequestTenantRestore(ctx, b2.ID, rt1ID, ketua1ID, "Ketua", "ketua", "127.0.0.1", "req-race-res")
		resErrCh <- err
	}()
	delErr := <-delErrCh
	resErr := <-resErrCh

	// Exactly one must succeed and the other must fail with ErrConflict (or ErrNotFound if deleted already).
	if delErr == nil && resErr == nil {
		t.Fatal("CONCURRENCY BUG: both DeleteTenantBackup and RequestTenantRestore succeeded simultaneously!")
	}
	if delErr != nil && resErr != nil {
		t.Fatalf("expected one of DELETE or RESTORE to win, got delErr=%v resErr=%v", delErr, resErr)
	}
}
