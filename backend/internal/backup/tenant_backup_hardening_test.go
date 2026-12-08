package backup_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"social-finance/internal/auth"
	"social-finance/internal/backup"
	"social-finance/internal/config"
	"social-finance/internal/storage"
	"social-finance/internal/testutil"
)

// failingBackupStore injects transient transport/timeout errors on the backup bucket.
type failingBackupStore struct {
	storage.MultiBucketService
	err error
}

func (f *failingBackupStore) GetBucketObject(ctx context.Context, bucket, key string) (*storage.ObjectReader, error) {
	if bucket == f.BackupBucketName() && f.err != nil {
		return nil, f.err
	}
	return f.MultiBucketService.GetBucketObject(ctx, bucket, key)
}

func TestTenantOwnershipRegistry_CoversAllPublicTables(t *testing.T) {
	pool := testutil.GetTestPool(t)
	db := backup.NewRepository(pool).DB()

	reg := backup.TenantOwnershipRegistry()
	seen := make(map[string]backup.OwnershipClass, len(reg))
	for _, spec := range reg {
		if _, dup := seen[spec.Table]; dup {
			t.Fatalf("duplicate table in TenantOwnershipRegistry: %s", spec.Table)
		}
		if spec.Class == "" {
			t.Fatalf("table %s missing ownership classification", spec.Table)
		}
		seen[spec.Table] = spec.Class
	}

	rows, err := db.Query(`
		SELECT table_name
		FROM information_schema.tables
		WHERE table_schema = 'public' AND table_type = 'BASE TABLE'
		ORDER BY table_name
	`)
	if err != nil {
		t.Fatalf("query public tables: %v", err)
	}
	defer rows.Close()

	var unclassified []string
	totalActual := 0
	for rows.Next() {
		var tbl string
		if err := rows.Scan(&tbl); err != nil {
			t.Fatalf("scan table_name: %v", err)
		}
		// Exclude disposable test harness marker tables only.
		if tbl == "phase4g_disposable_marker" || tbl == "phase4d_disposable_marker" {
			continue
		}
		totalActual++
		if _, ok := seen[tbl]; !ok {
			unclassified = append(unclassified, tbl)
		}
	}
	if len(unclassified) > 0 {
		t.Fatalf("unclassified public tables missing from TenantOwnershipRegistry (%d/%d): %v",
			len(unclassified), totalActual, unclassified)
	}
	t.Logf("Verified all %d actual application tables are uniquely classified in TenantOwnershipRegistry (%d entries)", totalActual, len(reg))
}

func TestSystemBackup_HardeningScenarios_RecoveryAndTransportErrors(t *testing.T) {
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
	workerSvc := backup.NewSystemBackupService(repo, store, reg, capSvc, cfg)
	workerSvc.PGDump = func(_ context.Context, w io.Writer) error {
		_, err := w.Write([]byte("PGDMP-hardening-test-dump"))
		return err
	}

	bkp, err := workerSvc.QueueBackup(ctx, "", "SA", "manual", "idem-hard-"+uuid.NewString(), "127.0.0.1", "req-h1")
	if err != nil {
		t.Fatalf("QueueBackup: %v", err)
	}
	completed, err := workerSvc.ExecuteBackup(ctx, bkp.ID)
	if err != nil || completed.Status != "completed" {
		t.Fatalf("ExecuteBackup: status=%v err=%v", completed, err)
	}

	// Scenario 2 & 3: Network error & Timeout MUST NOT corrupt a healthy backup.
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"network_refused", errors.New("dial tcp 10.0.0.2:9000: connection refused")},
		{"timeout", errors.New("context deadline exceeded")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			flakySvc := backup.NewSystemBackupService(repo, &failingBackupStore{MultiBucketService: store, err: tc.err}, reg, capSvc, cfg)
			got, err := flakySvc.VerifyBackupIntegrity(ctx, completed.ID, "", "SA", "127.0.0.1", "req-"+tc.name)
			if err != nil {
				t.Fatalf("unexpected error on %s: %v", tc.name, err)
			}
			if got.Status != "completed" || got.IntegrityStatus != "verified" {
				t.Fatalf("%s mutated healthy backup to status=%s integrity=%s", tc.name, got.Status, got.IntegrityStatus)
			}
		})
	}

	// Scenario 11 (MANDATORY): Falsely corrupted backup (like sf-bkp-20261207-072125-2afac7)
	// MUST recover back to completed/verified when worker verifies all 7 intact objects!
	if _, err := db.ExecContext(ctx, `
		UPDATE system_backups
		SET status = 'corrupted', integrity_status = 'failed', hmac_status = 'failed',
		    error_message = 'simulated false corruption from sf-api 403'
		WHERE id = $1::uuid
	`, completed.ID); err != nil {
		t.Fatalf("simulate false corruption: %v", err)
	}
	recovered, err := workerSvc.VerifyBackupIntegrity(ctx, completed.ID, "", "Backup Worker", "", "req-recover")
	if err != nil {
		t.Fatalf("VerifyBackupIntegrity recovery: %v", err)
	}
	if recovered.Status != "completed" || recovered.IntegrityStatus != "verified" || recovered.HMACStatus != "verified" {
		t.Fatalf("expected falsely corrupted backup to recover to completed/verified/verified, got %s/%s/%s",
			recovered.Status, recovered.IntegrityStatus, recovered.HMACStatus)
	}

	// Scenario 6: Wrong HMAC signing key -> corrupted.
	wrongKeyCfg := cfg
	wrongKeyCfg.BackupSigningKey = "fedcba9876543210fedcba9876543210fedcba9876543210"
	wrongKeySvc := backup.NewSystemBackupService(repo, store, reg, capSvc, wrongKeyCfg)
	hmacFail, err := wrongKeySvc.VerifyBackupIntegrity(ctx, completed.ID, "", "Backup Worker", "", "req-hmac")
	if err != nil {
		t.Fatalf("VerifyBackupIntegrity wrong HMAC key: %v", err)
	}
	if hmacFail.Status != "corrupted" || hmacFail.HMACStatus != "failed" {
		t.Fatalf("expected HMAC mismatch to mark corrupted/failed, got %s/%s", hmacFail.Status, hmacFail.HMACStatus)
	}

	// Scenario 5 & 12 (MANDATORY): Genuinely tampered object (checksum mismatch) MUST stay corrupted and CANNOT recover!
	_ = store.PutBucketObject(ctx, completed.BackupBucket, completed.PrefixKey+"/postgres.dump", "application/octet-stream", bytes.NewReader([]byte("CORRUPTED-BYTES")), 15, nil)
	stillCorrupt, err := workerSvc.VerifyBackupIntegrity(ctx, completed.ID, "", "Backup Worker", "", "req-tamper")
	if err != nil {
		t.Fatalf("VerifyBackupIntegrity tampered object: %v", err)
	}
	if stillCorrupt.Status != "corrupted" || stillCorrupt.IntegrityStatus != "failed" {
		t.Fatalf("expected genuinely corrupted backup to stay corrupted/failed, got %s/%s", stillCorrupt.Status, stillCorrupt.IntegrityStatus)
	}
}

func TestTenantRestore_EmptyRT_RWCrossRefFailClosed_PostCommitResume_AndConcurrency(t *testing.T) {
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

	// 1. Empty RT backup & restore succeeds cleanly.
	bEmpty, err := tbSvc.QueueTenantBackup(ctx, rt1ID, ketua1ID, "Ketua RT1", "ketua", "manual", "", "", "")
	if err != nil {
		t.Fatalf("QueueTenantBackup empty RT: %v", err)
	}
	bEmptyDone, err := tbSvc.ExecuteTenantBackup(ctx, bEmpty.ID)
	if err != nil || bEmptyDone.Status != "completed" {
		t.Fatalf("ExecuteTenantBackup empty RT failed: %v %v", bEmptyDone, err)
	}
	jEmpty, err := trSvc.RequestTenantRestore(ctx, bEmptyDone.ID, rt1ID, ketua1ID, "Ketua RT1", "ketua", "", "")
	if err != nil {
		t.Fatalf("RequestTenantRestore empty RT: %v", err)
	}
	jEmptyDone, err := trSvc.ExecuteTenantRestore(ctx, jEmpty.ID)
	if err != nil || jEmptyDone.Status != "completed" {
		t.Fatalf("ExecuteTenantRestore empty RT failed: status=%v err=%v", jEmptyDone, err)
	}

	// 2. Non-Destructive Historical Restore with RW Cross-Reference:
	// Because Historical Restore NEVER deletes or overwrites operational tables,
	// indexing bEmptyDone into Backup Explorer succeeds safely while leaving BOTH
	// rw_transactions AND RT1's catAfterID 100% untouched!
	commID := uuid.NewString()
	rwID := uuid.NewString()
	catAfterID := uuid.NewString()
	rwTxID := uuid.NewString()
	if _, err := db.Exec(`INSERT INTO communities (id, name, code) VALUES ($1::uuid, 'RW Test', $2)`, commID, "rwt-"+commID[:6]); err != nil {
		t.Fatalf("seed community: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO rws (id, community_id, rw_number, name, is_active) VALUES ($1::uuid, $2::uuid, 888, 'RW 888', true)`, rwID, commID); err != nil {
		t.Fatalf("seed rw: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO financial_categories (id, rt_id, name, type) VALUES ($1::uuid, $2::uuid, 'Cat Linked To RW', 'income')`, catAfterID, rt1ID); err != nil {
		t.Fatalf("seed category: %v", err)
	}
	if _, err := db.Exec(`
		INSERT INTO rw_transactions (id, rw_id, type, amount, status, occurred_at, description, category_id, created_by)
		VALUES ($1::uuid, $2::uuid, 'income', 50000, 'posted', now(), 'RW linked tx', $3::uuid, $4::uuid)
	`, rwTxID, rwID, catAfterID, superAdminID); err != nil {
		t.Fatalf("seed rw_transaction referencing RT1 category: %v", err)
	}
	jRW, err := trSvc.RequestTenantRestore(ctx, bEmptyDone.ID, rt1ID, superAdminID, "SA", "super_admin", "", "")
	if err != nil {
		t.Fatalf("RequestTenantRestore with RW ref: %v", err)
	}
	jRWDone, err := trSvc.ExecuteTenantRestore(ctx, jRW.ID)
	if err != nil || jRWDone.Status != "completed" || jRWDone.Phase != "ready" {
		t.Fatalf("expected non-destructive historical restore to complete cleanly, got status=%s phase=%s err=%v", jRWDone.Status, jRWDone.Phase, err)
	}
	// Verify BOTH rw_transactions AND RT1's live category are 100% untouched!
	var rwTxExists, catExists bool
	_ = db.QueryRow(`SELECT EXISTS(SELECT 1 FROM rw_transactions WHERE id = $1::uuid)`, rwTxID).Scan(&rwTxExists)
	_ = db.QueryRow(`SELECT EXISTS(SELECT 1 FROM financial_categories WHERE id = $1::uuid)`, catAfterID).Scan(&catExists)
	if !rwTxExists || !catExists {
		t.Fatalf("NON-DESTRUCTIVE VIOLATION: operational RW/RT data mutated during historical restore! rw=%v cat=%v", rwTxExists, catExists)
	}
	// Clean up rw_transactions fixture before next sub-scenarios.
	_, _ = db.Exec(`DELETE FROM rw_transactions WHERE id = $1::uuid`, rwTxID)

	// 3. Legacy 'needs_recovery' Journal Safety Guard + Non-Destructive Explorer Recovery:
	// Unacknowledged retry MUST be rejected; explicit acknowledgement transitions to Backup Explorer
	// WITHOUT ever overwriting Active operational storage!
	resID := uuid.NewString()
	origPhoto := []byte("rt1-post-commit-recovery-photo")
	_ = store.PutBucketObject(ctx, store.ActiveBucketName(), "rt1/recover.jpg", "image/jpeg", bytes.NewReader(origPhoto), int64(len(origPhoto)), nil)
	_, _ = db.Exec(`INSERT INTO residents (id, rt_id, full_name, avatar_path) VALUES ($1::uuid, $2::uuid, 'Warga Recovery', 'rt1/recover.jpg')`, resID, rt1ID)

	bRec, _ := tbSvc.QueueTenantBackup(ctx, rt1ID, ketua1ID, "Ketua RT1", "ketua", "manual", "", "", "")
	bRecDone, _ := tbSvc.ExecuteTenantBackup(ctx, bRec.ID)
	// Modify active object after backup, then insert a legacy journal in 'needs_recovery'.
	liveUpdated := []byte("live-active-object-must-remain-untouched")
	_ = store.PutBucketObject(ctx, store.ActiveBucketName(), "rt1/recover.jpg", "image/jpeg", bytes.NewReader(liveUpdated), int64(len(liveUpdated)), nil)
	jRecID := uuid.NewString()
	_, _ = db.Exec(`
		INSERT INTO tenant_restore_journals (id, tenant_backup_id, rt_id, actor_role, phase, status)
		VALUES ($1::uuid, $2::uuid, $3::uuid, 'ketua', 'needs_recovery', 'needs_recovery')
	`, jRecID, bRecDone.ID, rt1ID)

	// 3a. Blind retry without acknowledging legacy destructive journal MUST fail with ErrConflict.
	if _, unackErr := trSvc.ResumeOrRetryTenantRestore(ctx, jRecID, rt1ID, ketua1ID, "Ketua RT1", "ketua", "127.0.0.1", "corr-unack"); !errors.Is(unackErr, backup.ErrConflict) {
		t.Fatalf("expected ErrConflict when retrying legacy needs_recovery without acknowledgment, got %v", unackErr)
	}
	// 3b. With explicit acknowledgment, journal queues and indexes read-only into Backup Explorer.
	if _, ackErr := trSvc.QueueRetryTenantRestore(ctx, jRecID, rt1ID, ketua1ID, "Ketua RT1", "ketua", "127.0.0.1", "corr-resume", true); ackErr != nil {
		t.Fatalf("QueueRetryTenantRestore with ack: %v", ackErr)
	}
	resumed, err := trSvc.ExecuteTenantRestore(ctx, jRecID)
	if err != nil {
		t.Fatalf("ExecuteTenantRestore after ack: %v", err)
	}
	if resumed.Status != "completed" || resumed.Phase != "ready" || resumed.ObjectsRestored != 1 {
		t.Fatalf("expected completed non-destructive explorer indexing with 1 object, got status=%s phase=%s obj=%d err=%v",
			resumed.Status, resumed.Phase, resumed.ObjectsRestored, resumed.ErrorMessage)
	}
	// Active bucket MUST remain 100% untouched (still holds liveUpdated)!
	_, activeSHA, _ := storage.StreamBucketObjectSHA256(ctx, store, store.ActiveBucketName(), "rt1/recover.jpg")
	if activeSHA != storage.SHA256Hex(liveUpdated) {
		t.Fatalf("NON-DESTRUCTIVE VIOLATION: active bucket object was overwritten during historical restore!")
	}
	// Original historical object MUST exist byte-for-byte in archiveBucket/explorer/...
	explorerKey := "explorer/tenant/" + bRecDone.ID + "/rt1/recover.jpg"
	_, explorerSHA, err := storage.StreamBucketObjectSHA256(ctx, store, store.ArchiveBucketName(), explorerKey)
	if err != nil || explorerSHA != storage.SHA256Hex(origPhoto) {
		t.Fatalf("historical explorer object checksum mismatch: sha=%s want=%s err=%v", explorerSHA, storage.SHA256Hex(origPhoto), err)
	}

	// 4. Concurrent restore of RT001 & RT002 simultaneously -> BOTH succeed without blocking each other!
	b2, _ := tbSvc.QueueTenantBackup(ctx, rt2ID, superAdminID, "SA", "super_admin", "manual", "", "", "")
	b2Done, _ := tbSvc.ExecuteTenantBackup(ctx, b2.ID)
	j1, err := trSvc.RequestTenantRestore(ctx, bRecDone.ID, rt1ID, superAdminID, "SA", "super_admin", "", "")
	if err != nil {
		t.Fatalf("RequestTenantRestore RT1: %v", err)
	}
	// Duplicate concurrent restore on SAME RT1 MUST be rejected!
	if _, dupErr := trSvc.RequestTenantRestore(ctx, bRecDone.ID, rt1ID, superAdminID, "SA", "super_admin", "", ""); !errors.Is(dupErr, backup.ErrJobAlreadyRunning) {
		t.Fatalf("expected ErrJobAlreadyRunning for duplicate RT1 restore, got %v", dupErr)
	}
	j2, err := trSvc.RequestTenantRestore(ctx, b2Done.ID, rt2ID, superAdminID, "SA", "super_admin", "", "")
	if err != nil {
		t.Fatalf("RequestTenantRestore RT2 while RT1 pending: %v", err)
	}
	var wg sync.WaitGroup
	var res1, res2 *backup.TenantRestoreJournal
	var err1, err2 error
	wg.Add(2)
	go func() { defer wg.Done(); res1, err1 = trSvc.ExecuteTenantRestore(ctx, j1.ID) }()
	go func() { defer wg.Done(); res2, err2 = trSvc.ExecuteTenantRestore(ctx, j2.ID) }()
	wg.Wait()
	if err1 != nil || res1.Status != "completed" || err2 != nil || res2.Status != "completed" {
		t.Fatalf("concurrent RT1/RT2 restore failed: r1=(%v,%v) r2=(%v,%v)", res1, err1, res2, err2)
	}
}

func TestTenantBackupRBAC_CompleteRoleMatrixAndRetryIDOR(t *testing.T) {
	pool := testutil.GetTestPool(t)
	repo := backup.NewRepository(pool)
	db := repo.DB()
	ctx := context.Background()
	_, rt1ID, rt2ID, ketua1ID, superAdminID := seedTenantTestFixtures(t, db)

	// Add bendahara (non-ketua pengurus) and warga users in RT1.
	bendaharaID := uuid.NewString()
	wargaID := uuid.NewString()
	_, _ = db.Exec(`
		INSERT INTO users (id, email, full_name, password_hash, system_role, is_active) VALUES
			($1::uuid, $2, 'Bendahara RT1', '$argon2id$h', NULL, true),
			($3::uuid, $4, 'Warga RT1', '$argon2id$h', NULL, true)
	`, bendaharaID, "bend-"+bendaharaID[:6]+"@test.local", wargaID, "warga-"+wargaID[:6]+"@test.local")
	_, _ = db.Exec(`
		INSERT INTO user_rt_memberships (id, user_id, rt_id, role, jabatan, is_active) VALUES
			($1::uuid, $2::uuid, $3::uuid, 'bendahara', 'bendahara', true),
			($4::uuid, $5::uuid, $3::uuid, 'warga', NULL, true)
	`, uuid.NewString(), bendaharaID, rt1ID, uuid.NewString(), wargaID)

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

	// Anonymous, warga, and bendahara (non-ketua) MUST all receive 403!
	for _, tc := range []struct {
		name string
		ac   *auth.AuthContext
	}{
		{"anonymous", nil},
		{"warga", &auth.AuthContext{UserID: wargaID, RTID: rt1ID}},
		{"bendahara_non_ketua", &auth.AuthContext{UserID: bendaharaID, RTID: rt1ID}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/backup/tenants", nil)
			if tc.ac != nil {
				req = req.WithContext(context.WithValue(req.Context(), auth.AuthContextKey, tc.ac))
			}
			rec := httptest.NewRecorder()
			h.ListTenantBackups(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("expected 403 for %s, got %d", tc.name, rec.Code)
			}
		})
	}

	// RetryTenantRestore IDOR: Ketua RT1 CANNOT retry RT2's restore journal (403 + audit log).
	b2, _ := tbSvc.QueueTenantBackup(ctx, rt2ID, superAdminID, "SA", "super_admin", "manual", "", "", "")
	j2ID := uuid.NewString()
	_, _ = db.Exec(`INSERT INTO tenant_restore_journals (id, tenant_backup_id, rt_id, actor_role, phase, status) VALUES ($1::uuid, $2::uuid, $3::uuid, 'super_admin', 'needs_recovery', 'needs_recovery')`, j2ID, b2.ID, rt2ID)

	r := chi.NewRouter()
	r.Post("/api/v1/backup/tenants/restores/{journalId}/retry", h.RetryTenantRestore)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/backup/tenants/restores/"+j2ID+"/retry", nil)
	req = req.WithContext(context.WithValue(req.Context(), auth.AuthContextKey, &auth.AuthContext{UserID: ketua1ID, RTID: rt1ID}))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when Ketua RT1 retries RT2 journal, got %d", rec.Code)
	}
}

func TestSystemBackup_DetailSucceedsWhenBrowseObjectsIsAccessDenied(t *testing.T) {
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
	workerSvc := backup.NewSystemBackupService(repo, store, reg, capSvc, cfg)
	workerSvc.PGDump = func(_ context.Context, w io.Writer) error {
		_, err := w.Write([]byte("PGDMP-detail-test"))
		return err
	}
	bkp, err := workerSvc.QueueBackup(ctx, "", "SA", "manual", "idem-det-"+uuid.NewString(), "127.0.0.1", "req-d1")
	if err != nil {
		t.Fatalf("QueueBackup: %v", err)
	}
	completed, err := workerSvc.ExecuteBackup(ctx, bkp.ID)
	if err != nil || completed.Status != "completed" {
		t.Fatalf("ExecuteBackup failed: %v %v", completed, err)
	}

	// API handler using sf-api store (403 AccessDenied on backup bucket).
	apiStore := &accessDeniedBackupStore{MultiBucketService: store}
	apiSysSvc := backup.NewSystemBackupService(repo, apiStore, reg, capSvc, cfg)
	apiImpSvc := backup.NewImportService(repo, apiStore, capSvc, apiSysSvc)
	h := backup.NewHandler(repo, apiStore, nil, nil, capSvc, apiSysSvc, apiImpSvc, nil, nil)

	r := chi.NewRouter()
	r.Get("/api/v1/backup/system/backups/{backupId}", h.GetSystemBackupDetail)
	r.Get("/api/v1/backup/system/backups/{backupId}/browse/objects", h.BrowseBackupObjects)

	// 1. GetSystemBackupDetail MUST return 200 OK with full metadata & components!
	req := httptest.NewRequest(http.MethodGet, "/api/v1/backup/system/backups/"+completed.ID, nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for GetSystemBackupDetail, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), completed.BackupCode) || !strings.Contains(rec.Body.String(), `"integrity_status":"verified"`) {
		t.Fatalf("unexpected GetSystemBackupDetail body: %s", rec.Body.String())
	}

	// 2. BrowseBackupObjects MUST return 403 Forbidden (sanitized, not raw 500) when sf-api lacks backup bucket read!
	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/backup/system/backups/"+completed.ID+"/browse/objects", nil)
	rec2 := httptest.NewRecorder()
	r.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for BrowseBackupObjects on sf-api AccessDenied, got %d: %s", rec2.Code, rec2.Body.String())
	}
}

func TestArchiveCopyOnly_ExplorerMetadata_DirectPreview_And_TenantRBAC(t *testing.T) {
	pool := testutil.GetTestPool(t)
	ctx := context.Background()
	repo := backup.NewRepository(pool)
	db := repo.DB()
	_, rt1ID, rt2ID, ketua1ID, superAdminID := seedTenantTestFixtures(t, db)

	// Seed a second Ketua for RT2 to verify cross-tenant isolation on archive detail & content preview.
	ketua2ID := uuid.NewString()
	_, _ = db.Exec(`INSERT INTO users (id, email, full_name, password_hash, system_role, is_active) VALUES ($1::uuid, $2, 'Ketua RT2', '$argon2id$h', NULL, true)`, ketua2ID, "ketua2-"+ketua2ID[:6]+"@test.local")
	_, _ = db.Exec(`INSERT INTO user_rt_memberships (id, user_id, rt_id, role, jabatan, is_active) VALUES ($1::uuid, $2::uuid, $3::uuid, 'pengurus', 'ketua', true)`, uuid.NewString(), ketua2ID, rt2ID)

	// Seed a real RT1 financial category & posted transaction (must remain 100% untouched!).
	catID := uuid.NewString()
	txID := uuid.NewString()
	if _, err := db.Exec(`INSERT INTO financial_categories (id, rt_id, name, type) VALUES ($1::uuid, $2::uuid, 'Kas RT1', 'income')`, catID, rt1ID); err != nil {
		t.Fatalf("seed category: %v", err)
	}
	if _, err := db.Exec(`
		INSERT INTO transactions (id, rt_id, category_id, type, amount, status, description, occurred_at, created_by)
		VALUES ($1::uuid, $2::uuid, $3::uuid, 'income', 150000.00, 'posted', 'Bukti Kas RT001', now(), $4::uuid)
	`, txID, rt1ID, catID, ketua1ID); err != nil {
		t.Fatalf("seed transaction: %v", err)
	}

	// Minimal valid 1x1 transparent PNG (alpha channel preserved) in Active Storage.
	pngBytes := []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d,
		0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4, 0x89, 0x00, 0x00, 0x00,
		0x0a, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
		0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00, 0x00, 0x00, 0x00, 0x49,
		0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82,
	}
	pngSHA := storage.SHA256Hex(pngBytes)

	store := storage.NewMockStorage()
	activeKey := "proofs/" + rt1ID + "/bukti-kas-001.png"
	if err := store.PutBucketObject(ctx, store.ActiveBucketName(), activeKey, "image/png", bytes.NewReader(pngBytes), int64(len(pngBytes)), nil); err != nil {
		t.Fatalf("seed active PNG: %v", err)
	}

	soID := uuid.NewString()
	if _, err := db.Exec(`
		INSERT INTO storage_objects (id, owner_scope, rt_id, module_code, submenu_code, category, entity_type, entity_id, entity_label, active_bucket, object_key, original_filename, mime_type, size_bytes, sha256_checksum, storage_tier)
		VALUES ($1::uuid, 'rt', $2::uuid, 'keuangan', 'kas', 'payment_proof', 'transaction', $3::uuid, 'Bukti Kas RT001', $4, $5, 'bukti-kas-001.png', 'image/png', $6, $7, 'active')
	`, soID, rt1ID, txID, store.ActiveBucketName(), activeKey, len(pngBytes), pngSHA); err != nil {
		t.Fatalf("seed storage_object: %v", err)
	}

	archWorker := backup.NewArchiveWorker(repo, store)
	archWorker.CopyOnly = true

	// 1. Run non-destructive COPY-ONLY archive.
	fa, err := archWorker.CopyOnlyArchiveObject(ctx, soID)
	if err != nil {
		t.Fatalf("CopyOnlyArchiveObject: %v", err)
	}
	if fa.VerificationStatus != "verified" || fa.ActiveDeletedAt != nil || fa.SHA256Checksum != pngSHA {
		t.Fatalf("unexpected COPY-ONLY archive result: status=%s activeDeleted=%v sha=%s", fa.VerificationStatus, fa.ActiveDeletedAt, fa.SHA256Checksum)
	}

	// 2. Verify NON-DESTRUCTIVE invariant: Active Storage object STILL EXISTS with identical SHA-256!
	actSize, actSHA, err := storage.StreamBucketObjectSHA256(ctx, store, store.ActiveBucketName(), activeKey)
	if err != nil || actSize != int64(len(pngBytes)) || actSHA != pngSHA {
		t.Fatalf("NON-DESTRUCTIVE VIOLATION: active object missing or modified! size=%d sha=%s err=%v", actSize, actSHA, err)
	}

	// 3. Verify idempotency: running CopyOnlyArchiveObject again returns same ID (no duplicate).
	fa2, err := archWorker.CopyOnlyArchiveObject(ctx, soID)
	if err != nil || fa2.ID != fa.ID {
		t.Fatalf("expected idempotent archive ID %s, got %v err=%v", fa.ID, fa2, err)
	}

	// 4. Verify SweepPendingActiveDeletes is a strict no-op when CopyOnly=true!
	if err := archWorker.SweepPendingActiveDeletes(ctx); err != nil {
		t.Fatalf("SweepPendingActiveDeletes in CopyOnly mode: %v", err)
	}
	if _, stillSHA, err := storage.StreamBucketObjectSHA256(ctx, store, store.ActiveBucketName(), activeKey); err != nil || stillSHA != pngSHA {
		t.Fatalf("CopyOnly SweepPendingActiveDeletes deleted active object!")
	}

	// 5. Verify Explorer Detail & Direct Preview endpoints + RBAC isolation!
	restoreSvc := backup.NewRestoreService(repo, store, &auth.ScopingConfig{RTIDs: []string{rt1ID, rt2ID}})
	h := backup.NewHandler(repo, store, archWorker, restoreSvc, nil, nil, nil, nil, &auth.ScopingConfig{RTIDs: []string{rt1ID, rt2ID}})
	r := chi.NewRouter()
	r.Get("/api/v1/backup/archives/{archiveId}", h.GetArchiveDetail)
	r.Get("/api/v1/backup/archives/{archiveId}/content", h.StreamArchiveContent(false))

	ketua1AC := &auth.AuthContext{UserID: ketua1ID, RTID: rt1ID, Jabatan: auth.JabatanKetua}
	ketua2AC := &auth.AuthContext{UserID: ketua2ID, RTID: rt2ID, Jabatan: auth.JabatanKetua}
	superAC := &auth.AuthContext{UserID: superAdminID, SystemRole: auth.SystemRoleSuperAdmin}

	// 5a. Ketua RT1 gets enriched Detail with transaction metadata & previewable=true.
	reqDet := httptest.NewRequest(http.MethodGet, "/api/v1/backup/archives/"+fa.ID, nil)
	reqDet = reqDet.WithContext(context.WithValue(reqDet.Context(), auth.AuthContextKey, ketua1AC))
	recDet := httptest.NewRecorder()
	r.ServeHTTP(recDet, reqDet)
	if recDet.Code != http.StatusOK {
		t.Fatalf("Ketua RT1 GetArchiveDetail status=%d body=%s", recDet.Code, recDet.Body.String())
	}
	bodyStr := recDet.Body.String()
	if !strings.Contains(bodyStr, `"previewable":true`) || !strings.Contains(bodyStr, `"found":true`) || !strings.Contains(bodyStr, `"150000.00"`) {
		t.Fatalf("expected enriched transaction metadata & previewable=true, got: %s", bodyStr)
	}

	// 5b. Ketua RT1 gets exact PNG bytes via direct content preview endpoint.
	reqPrev := httptest.NewRequest(http.MethodGet, "/api/v1/backup/archives/"+fa.ID+"/content", nil)
	reqPrev = reqPrev.WithContext(context.WithValue(reqPrev.Context(), auth.AuthContextKey, ketua1AC))
	recPrev := httptest.NewRecorder()
	r.ServeHTTP(recPrev, reqPrev)
	if recPrev.Code != http.StatusOK || recPrev.Header().Get("Content-Type") != "image/png" || !bytes.Equal(recPrev.Body.Bytes(), pngBytes) {
		t.Fatalf("Ketua RT1 preview failed: status=%d ct=%s len=%d", recPrev.Code, recPrev.Header().Get("Content-Type"), recPrev.Body.Len())
	}

	// 5c. SuperAdmin can also preview within scope (200 OK).
	reqSA := httptest.NewRequest(http.MethodGet, "/api/v1/backup/archives/"+fa.ID+"/content", nil)
	reqSA = reqSA.WithContext(context.WithValue(reqSA.Context(), auth.AuthContextKey, superAC))
	recSA := httptest.NewRecorder()
	r.ServeHTTP(recSA, reqSA)
	if recSA.Code != http.StatusOK {
		t.Fatalf("SuperAdmin preview expected 200, got %d", recSA.Code)
	}

	// 5d. Ketua RT2 CANNOT access RT1 archive detail OR content preview (403 Forbidden!).
	for _, path := range []string{"/api/v1/backup/archives/" + fa.ID, "/api/v1/backup/archives/" + fa.ID + "/content"} {
		reqCross := httptest.NewRequest(http.MethodGet, path, nil)
		reqCross = reqCross.WithContext(context.WithValue(reqCross.Context(), auth.AuthContextKey, ketua2AC))
		recCross := httptest.NewRecorder()
		r.ServeHTTP(recCross, reqCross)
		if recCross.Code != http.StatusForbidden {
			t.Fatalf("ISOLATION VIOLATION: Ketua RT2 got %d on %s (expected 403)", recCross.Code, path)
		}
	}

	// 6. Verify PostgreSQL transaction row is 100% UNCHANGED!
	var txAmt, txDesc string
	if err := db.QueryRow(`SELECT amount::text, description FROM transactions WHERE id = $1::uuid`, txID).Scan(&txAmt, &txDesc); err != nil || txAmt != "150000.00" || txDesc != "Bukti Kas RT001" {
		t.Fatalf("PostgreSQL transaction modified unexpectedly: amt=%s desc=%s err=%v", txAmt, txDesc, err)
	}
}
