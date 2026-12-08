package backup

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"social-finance/internal/auth"
	"social-finance/internal/config"
	"social-finance/internal/storage"
	"social-finance/internal/testutil"
)

type tamperOnReadStorage struct {
	storage.MultiBucketService
	bucket string
	key    string
}

func (s *tamperOnReadStorage) GetBucketObject(ctx context.Context, bucket, key string) (*storage.ObjectReader, error) {
	rd, err := s.MultiBucketService.GetBucketObject(ctx, bucket, key)
	if err != nil || bucket != s.bucket || key != s.key {
		return rd, err
	}
	data, readErr := io.ReadAll(rd.Body)
	_ = rd.Body.Close()
	if readErr != nil {
		return nil, readErr
	}
	if len(data) == 0 {
		return nil, errors.New("cannot tamper with empty component")
	}
	data[len(data)-1] ^= 0xff
	return &storage.ObjectReader{
		Body:        io.NopCloser(bytes.NewReader(data)),
		ContentType: rd.ContentType,
		Size:        int64(len(data)),
	}, nil
}

func setupBackupTestEnv(t *testing.T) (*Repository, *storage.MockStorage, *storage.Registry, string, string, string, string) {
	t.Helper()
	pool := testutil.GetTestPool(t)
	ctx := context.Background()
	migration101, err := os.ReadFile(filepath.Join("..", "..", "migrations", "101_backup_code_partial_uniqueness.up.sql"))
	if err != nil {
		t.Fatalf("read migration 101: %v", err)
	}
	if _, err := pool.Raw().ExecContext(ctx, string(migration101)); err != nil {
		t.Fatalf("apply migration 101 to isolated test database: %v", err)
	}
	migration102, err := os.ReadFile(filepath.Join("..", "..", "migrations", "102_archive_rw_scope_and_fk_indexes.up.sql"))
	if err != nil {
		t.Fatalf("read migration 102: %v", err)
	}
	if _, err := pool.Raw().ExecContext(ctx, string(migration102)); err != nil {
		t.Fatalf("apply migration 102 to isolated test database: %v", err)
	}

	// Clean backup test tables cleanly in reverse FK order
	_, _ = pool.Raw().ExecContext(ctx, `
		TRUNCATE TABLE
			backup_activity_logs,
			system_recovery_plans,
			backup_import_sessions,
			system_backup_components,
			system_backups,
			archive_restore_items,
			archive_restore_sessions,
			archive_job_items,
			file_archives,
			archive_jobs,
			storage_deferred_deletes,
			storage_object_references,
			storage_objects
		CASCADE
	`)
	_, _ = pool.Raw().ExecContext(ctx, `
		UPDATE storage_retention_configs
		SET retention_days = 365, scheduler_enabled = true, scheduler_interval_hours = 24,
		    batch_size = 100, exempt_active_profiles = true, exempt_active_templates = true,
		    exempt_active_banners = true, exempt_active_activities = true,
		    exempt_pending_transactions = true, exempt_active_packages = true
		WHERE scope = 'global'
	`)
	_, _ = pool.Raw().ExecContext(ctx, `
		UPDATE system_backup_configs
		SET max_backup_sets = 10, max_backup_storage_gb = 20, warning_threshold_percent = 80,
		    min_free_disk_gb = 1, count_imported_toward_set_limit = false, auto_prune_enabled = false
		WHERE scope = 'global'
	`)

	// Ensure 2 active RTs and 2 active users exist for tenant isolation tests
	rtA := uuid.NewString()
	rtB := uuid.NewString()
	userA := uuid.NewString()
	userB := uuid.NewString()

	suffix := rtA[:6]
	var createdRTs bool
	_, err = pool.Raw().ExecContext(ctx, `
		INSERT INTO rts (id, name, rt, rw, is_active) VALUES
			($1::uuid, 'RT Test A ' || $3, '911', 991, true),
			($2::uuid, 'RT Test B ' || $3, '912', 992, true)
	`, rtA, rtB, suffix)
	if err == nil {
		createdRTs = true
	} else {
		rows, qErr := pool.Raw().QueryContext(ctx, `SELECT id::text FROM rts WHERE is_active = true LIMIT 2`)
		if qErr != nil {
			t.Fatalf("seed/query rts: %v / %v", err, qErr)
		}

		var ids []string
		for rows.Next() {
			var id string
			_ = rows.Scan(&id)
			ids = append(ids, id)
		}
		rows.Close()
		if len(ids) < 2 {
			t.Fatalf("need at least 2 active RTs in social_finance_test: %v", err)
		}
		rtA, rtB = ids[0], ids[1]
	}

	_, err = pool.Raw().ExecContext(ctx, `
		INSERT INTO users (id, email, password_hash, full_name, is_active) VALUES
			($1::uuid, $3, 'hash', 'Ketua RT A', true),
			($2::uuid, $4, 'hash', 'Ketua RT B', true)
	`, userA, userB, "bkp_a_"+suffix+"@test.local", "bkp_b_"+suffix+"@test.local")
	if err != nil {
		t.Fatalf("seed test users: %v", err)
	}

	t.Cleanup(func() {
		_, _ = pool.Raw().ExecContext(context.Background(), `
			TRUNCATE TABLE
				backup_activity_logs, system_recovery_plans, backup_import_sessions,
				system_backup_components, system_backups, archive_restore_items,
				archive_restore_sessions, archive_job_items, file_archives, archive_jobs,
				storage_deferred_deletes, storage_object_references, storage_objects
			CASCADE
		`)
		_, _ = pool.Raw().ExecContext(context.Background(), `DELETE FROM users WHERE id IN ($1::uuid, $2::uuid)`, userA, userB)
		if createdRTs {
			_, _ = pool.Raw().ExecContext(context.Background(), `DELETE FROM rts WHERE id IN ($1::uuid, $2::uuid)`, rtA, rtB)
		}
	})

	repo := NewRepository(pool)
	mockStore := storage.NewMockStorage()
	reg := storage.NewRegistry(pool)
	return repo, mockStore, reg, rtA, rtB, userA, userB
}

func TestSystemBackupReconcileRemovesOnlyFailedBackupPrefix(t *testing.T) {
	repo, store, registry, _, _, _, _ := setupBackupTestEnv(t)
	ctx := context.Background()
	id := uuid.NewString()
	code := "sf-bkp-reconcile-" + id[:8]
	prefix := "backups/2026/12/" + code
	if _, err := repo.DB().ExecContext(ctx, `
		INSERT INTO system_backups (
			id, backup_code, original_backup_id, trigger_type, app_version,
			status, backup_bucket, prefix_key
		) VALUES ($1::uuid, $2, $1::uuid, 'manual', 'test', 'running', $3, $4)
	`, id, code, store.BackupBucketName(), prefix); err != nil {
		t.Fatalf("insert interrupted backup: %v", err)
	}
	for _, key := range []string{prefix + "/postgres.dump", prefix + "-neighbor/object"} {
		if err := store.PutBucketObject(ctx, store.BackupBucketName(), key, "application/octet-stream", strings.NewReader("partial"), 7, nil); err != nil {
			t.Fatalf("seed object %s: %v", key, err)
		}
	}

	service := NewSystemBackupService(repo, store, registry, nil, config.Config{})
	if err := service.ReconcileOnStartup(ctx); err != nil {
		t.Fatalf("reconcile interrupted backup: %v", err)
	}
	var status string
	if err := repo.DB().QueryRowContext(ctx, `SELECT status FROM system_backups WHERE id = $1::uuid`, id).Scan(&status); err != nil {
		t.Fatalf("read reconciled backup status: %v", err)
	}
	if status != "failed" {
		t.Fatalf("status = %q, want failed", status)
	}
	objects, err := store.ListBucketObjects(ctx, store.BackupBucketName(), "backups/2026/12/")
	if err != nil {
		t.Fatalf("list backup objects: %v", err)
	}
	if len(objects) != 1 || objects[0].Key != prefix+"-neighbor/object" {
		t.Fatalf("reconciliation removed unexpected objects or left partials: %+v", objects)
	}

	if err := service.ReconcileOnStartup(ctx); err != nil {
		t.Fatalf("repeat reconciliation: %v", err)
	}
	objects, err = store.ListBucketObjects(ctx, store.BackupBucketName(), "backups/2026/12/")
	if err != nil || len(objects) != 1 {
		t.Fatalf("reconciliation is not idempotent: objects=%+v err=%v", objects, err)
	}
}

func TestMigration102AddsRWColumnsAndMissingForeignKeyIndexes(t *testing.T) {
	repo, _, _, _, _, _, _ := setupBackupTestEnv(t)
	ctx := context.Background()

	var rwColumnCount int
	if err := repo.DB().QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM information_schema.columns
		WHERE table_schema = current_schema()
		  AND column_name = 'rw_id'
		  AND table_name IN ('archive_restore_sessions', 'archive_job_items')
	`).Scan(&rwColumnCount); err != nil {
		t.Fatalf("count migration 102 RW columns: %v", err)
	}
	if rwColumnCount != 2 {
		t.Fatalf("migration 102 RW columns = %d, want 2", rwColumnCount)
	}

	var indexCount int
	if err := repo.DB().QueryRowContext(ctx, `
		SELECT COUNT(*) FROM pg_indexes
		WHERE schemaname = current_schema()
		  AND indexname IN (
		    'idx_storage_object_refs_rt',
		    'idx_storage_object_refs_rw',
		    'idx_archive_restore_items_file_archive',
		    'idx_archive_restore_items_rt',
		    'idx_backup_activity_logs_rw',
		    'idx_backup_import_sessions_uploaded_by',
		    'idx_system_backups_duplicate_of',
		    'idx_archive_restore_sessions_rw_created',
		    'idx_archive_job_items_rw'
		  )
	`).Scan(&indexCount); err != nil {
		t.Fatalf("count migration 102 indexes: %v", err)
	}
	if indexCount != 9 {
		t.Fatalf("migration 102 indexes = %d, want 9", indexCount)
	}
}

func TestBackupSigningRequiresIndependentKey(t *testing.T) {
	for _, key := range []string{"", "short"} {
		svc := &SystemBackupService{cfg: config.Config{
			JWTSecret: "jwt-secret-that-is-at-least-thirty-two-bytes", BackupSigningKey: key,
		}}
		if signature := svc.signRoot("backup-id", "backup-code", "root"); signature != "" {
			t.Fatalf("backup signing key %q must not sign/fall back to JWT_SECRET, got signature %q", key, signature)
		}
		if _, err := svc.QueueBackup(context.Background(), "actor", "admin", "manual", "", "", ""); err == nil ||
			!strings.Contains(err.Error(), "BACKUP_SIGNING_KEY") {
			t.Fatalf("backup creation with invalid independent signing key %q must fail, got %v", key, err)
		}
	}
}

func TestRecoveryTargetValidationRequiresConfiguredDedicatedTargets(t *testing.T) {
	target := RecoveryTarget{
		DBName:        "social_finance_recovery_test",
		ActiveBucket:  "social-finance-recovery-active",
		ArchiveBucket: "social-finance-recovery-archive",
	}
	store := storage.NewMockStorage()
	if err := validateRecoveryTarget(target, config.Config{DBName: "social_finance_test"}, store); !errors.Is(err, ErrValidation) {
		t.Fatalf("recovery must fail closed when dedicated targets are not configured, got %v", err)
	}
	if err := validateRecoveryTarget(target, config.Config{
		DBName:               "social_finance_test",
		RecoveryTargetDBName: target.DBName, RecoveryTargetActiveBucket: target.ActiveBucket,
		RecoveryTargetArchiveBucket: target.ArchiveBucket,
	}, nil); !errors.Is(err, ErrValidation) {
		t.Fatalf("recovery must fail closed when live storage configuration is unavailable, got %v", err)
	}
}

func TestBuildRecoveryCLICommandUsesWorkerEntrypointAndRejectsShellInput(t *testing.T) {
	target := RecoveryTarget{
		DBName:        "social_finance_recovery_test",
		ActiveBucket:  "social-finance-recovery-active",
		ArchiveBucket: "social-finance-recovery-archive",
	}
	command, err := buildRecoveryCLICommand("sf-bkp-20261206-123456", uuid.NewString(), uuid.NewString(), target)
	if err != nil {
		t.Fatalf("build recovery CLI command: %v", err)
	}
	if !strings.HasPrefix(command, "docker compose run --rm --entrypoint server backup-worker ") ||
		!strings.Contains(command, "--restore-backup=sf-bkp-") ||
		strings.Contains(command, "confirm-token=") {
		t.Fatalf("unexpected recovery CLI command: %q", command)
	}
	if _, err := buildRecoveryCLICommand("backup;touch", uuid.NewString(), uuid.NewString(), target); !errors.Is(err, ErrValidation) {
		t.Fatalf("shell metacharacters in recovery CLI values must be rejected, got %v", err)
	}
}

func TestArchiveWorker_Safe4StepStateMachineAndFaultInjection(t *testing.T) {
	repo, mockStore, reg, rtA, _, userA, _ := setupBackupTestEnv(t)
	ctx := context.Background()

	oldTime := time.Now().UTC().AddDate(0, 0, -400) // > 365 days
	payload := []byte("verified payment receipt bytes for archive state machine test")
	key := "proofs/" + rtA + "/pay_old_400d.jpg"
	if err := mockStore.PutBucketObject(ctx, mockStore.ActiveBucketName(), key, "image/jpeg", bytes.NewReader(payload), int64(len(payload)), nil); err != nil {
		t.Fatalf("put active object: %v", err)
	}
	objID, err := reg.RegisterObject(ctx, storage.ObjectRecord{
		OwnerScope:       "rt",
		RTID:             rtA,
		ModuleCode:       "keuangan",
		SubmenuCode:      "iuran",
		Category:         "payment_proof",
		EntityType:       "payment",
		EntityLabel:      "Pembayaran #PAY-400",
		ActiveBucket:     mockStore.ActiveBucketName(),
		ObjectKey:        key,
		OriginalFilename: "struk.jpg",
		MimeType:         "image/jpeg",
		IsImage:          true,
		SizeBytes:        int64(len(payload)),
		SHA256Checksum:   storage.SHA256Hex(payload),
		IsOptimized:      true,
		StorageTier:      "active",
		UploadedBy:       userA,
		UploadedAt:       oldTime,
	})
	if err != nil {
		t.Fatalf("register object: %v", err)
	}

	// Also register an ACTIVE-EXEMPT file (must NEVER be archived even if > 400 days old)
	exemptKey := "community/" + rtA + "/profile/active_avatar.jpg"
	_ = mockStore.PutBucketObject(ctx, mockStore.ActiveBucketName(), exemptKey, "image/jpeg", bytes.NewReader(payload), int64(len(payload)), nil)
	_, err = reg.RegisterObject(ctx, storage.ObjectRecord{
		OwnerScope:       "rt",
		RTID:             rtA,
		ModuleCode:       "warga",
		SubmenuCode:      "profil_warga",
		Category:         "profile",
		EntityType:       "resident",
		ActiveBucket:     mockStore.ActiveBucketName(),
		ObjectKey:        exemptKey,
		OriginalFilename: "avatar.jpg",
		MimeType:         "image/jpeg",
		IsImage:          true,
		SizeBytes:        int64(len(payload)),
		SHA256Checksum:   storage.SHA256Hex(payload),
		StorageTier:      "active",
		IsArchiveExempt:  true,
		ExemptReason:     "active_resident_profile",
		UploadedAt:       oldTime,
	})
	if err != nil {
		t.Fatalf("register exempt object: %v", err)
	}

	worker := NewArchiveWorker(repo, mockStore)
	worker.PacingDelay = 0

	// Fail after each archive transition; the active copy must survive and an
	// uncommitted archive copy must not be left behind.
	for _, failStep := range []string{"copied", "verified", "before_metadata_commit"} {
		worker.TestHookFailAfterStep = func(step, _ string) error {
			if step == failStep {
				return errors.New("simulated archive transition failure")
			}
			return nil
		}
		jobFail, err := worker.RunJob(ctx, "", "manual")
		if err != nil {
			t.Fatalf("RunJob fault injection at %s: %v", failStep, err)
		}
		if jobFail.Status != "failed" || jobFail.FailedCount != 1 {
			t.Fatalf("expected failed job at %s with 1 failed item, got status=%s failed=%d", failStep, jobFail.Status, jobFail.FailedCount)
		}
		if _, err := mockStore.StatBucketObject(ctx, mockStore.ActiveBucketName(), key); err != nil {
			t.Fatalf("active object was deleted after %s failure: %v", failStep, err)
		}
		var tier string
		if err := repo.DB().QueryRowContext(ctx, `SELECT storage_tier FROM storage_objects WHERE id = $1::uuid`, objID).Scan(&tier); err != nil {
			t.Fatalf("read object tier after %s failure: %v", failStep, err)
		}
		if tier != "active" {
			t.Fatalf("expected storage_tier reverted to 'active' after %s, got %q", failStep, tier)
		}
		var archiveKey string
		if err := repo.DB().QueryRowContext(ctx, `
			SELECT archive_object_key FROM archive_job_items WHERE job_id = $1::uuid
		`, jobFail.ID).Scan(&archiveKey); err != nil {
			t.Fatalf("read archive key after %s failure: %v", failStep, err)
		}
		if archiveKey != "" {
			if _, err := mockStore.StatBucketObject(ctx, mockStore.ArchiveBucketName(), archiveKey); !errors.Is(err, storage.ErrNotFound) {
				t.Fatalf("uncommitted archive copy remained after %s failure: %v", failStep, err)
			}
		}
	}

	// 2. Normal successful run: copy -> verify -> record metadata -> delete active object
	worker.TestHookFailAfterStep = nil
	jobOK, err := worker.RunJob(ctx, "", "manual")
	if err != nil {
		t.Fatalf("RunJob success: %v", err)
	}
	if jobOK.Status != "completed" || jobOK.SucceededCount != 1 || jobOK.TotalCandidates != 1 {
		t.Fatalf("expected 1 archived candidate (exempt skipped), got %+v", jobOK)
	}
	// Active copy of archived object must now be removed
	if _, err := mockStore.StatBucketObject(ctx, mockStore.ActiveBucketName(), key); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("expected active object deleted after verified archive, got err=%v", err)
	}
	// Exempt avatar must remain untouched in active bucket!
	if _, err := mockStore.StatBucketObject(ctx, mockStore.ActiveBucketName(), exemptKey); err != nil {
		t.Fatalf("exempt avatar must remain in active bucket: %v", err)
	}
	// Registry must report key as archived (so active endpoints return 410 Gone)
	if _, err := repo.DB().ExecContext(ctx, `
		UPDATE file_archives SET active_deleted_at = NULL WHERE original_object_key = $1
	`, key); err != nil {
		t.Fatalf("simulate pending active-object deletion: %v", err)
	}
	isArch, err := reg.IsKeyArchived(ctx, key)
	if err != nil || isArch {
		t.Fatalf("pending active-object deletion must not be reported as archived, got %v (err=%v)", isArch, err)
	}
	if _, err := repo.DB().ExecContext(ctx, `
		UPDATE file_archives SET active_deleted_at = now() WHERE original_object_key = $1
	`, key); err != nil {
		t.Fatalf("restore completed active-object deletion metadata: %v", err)
	}
	isArch, err = reg.IsKeyArchived(ctx, key)
	if err != nil || !isArch {
		t.Fatalf("expected IsKeyArchived=true, got %v (err=%v)", isArch, err)
	}
}

func TestRestoreService_CrossRTIsolationPartialFailureIdempotencyAndSessionBinding(t *testing.T) {
	repo, mockStore, reg, rtA, rtB, userA, userB := setupBackupTestEnv(t)
	ctx := context.Background()

	seedArchive := func(rtID, filename string, data []byte) string {
		key := "proofs/" + rtID + "/" + filename
		_ = mockStore.PutBucketObject(ctx, mockStore.ActiveBucketName(), key, "image/jpeg", bytes.NewReader(data), int64(len(data)), nil)
		_, err := reg.RegisterObject(ctx, storage.ObjectRecord{
			OwnerScope:       "rt",
			RTID:             rtID,
			ModuleCode:       "keuangan",
			SubmenuCode:      "iuran",
			Category:         "payment_proof",
			EntityType:       "payment",
			ActiveBucket:     mockStore.ActiveBucketName(),
			ObjectKey:        key,
			OriginalFilename: filename,
			MimeType:         "image/jpeg",
			SizeBytes:        int64(len(data)),
			SHA256Checksum:   storage.SHA256Hex(data),
			StorageTier:      "active",
			UploadedAt:       time.Now().UTC().AddDate(0, 0, -400),
		})
		if err != nil {
			t.Fatalf("register: %v", err)
		}
		w := NewArchiveWorker(repo, mockStore)
		w.PacingDelay = 0
		if _, err := w.RunJob(ctx, "", "manual"); err != nil {
			t.Fatalf("archive: %v", err)
		}
		var archID string
		if err := repo.DB().QueryRowContext(ctx, `SELECT id::text FROM file_archives WHERE original_object_key = $1`, key).Scan(&archID); err != nil {
			t.Fatalf("lookup archive: %v", err)
		}
		return archID
	}

	archA := seedArchive(rtA, "rtA_receipt.jpg", []byte("rtA-secret-receipt-data"))
	archB := seedArchive(rtB, "rtB_receipt.jpg", []byte("rtB-secret-receipt-data"))

	scoping := &auth.ScopingConfig{RTIDs: []string{rtA, rtB}}
	restoreSvc := NewRestoreService(repo, mockStore, scoping)

	acKetuaA := &auth.AuthContext{UserID: userA, RTID: rtA, TenantRole: auth.RolePengurus, Jabatan: auth.JabatanKetua}
	acOtherInRTA := &auth.AuthContext{UserID: userB, RTID: rtA, TenantRole: auth.RolePengurus, Jabatan: auth.JabatanKetua}

	// Multi-select containing: own RT A archive + RT B archive (forbidden) + missing UUID
	req := CreateRestoreRequest{
		ArchiveIDs: []string{archA, archB, uuid.NewString()},
		Reason:     "Audit iuran tahun lalu",
	}
	sess, err := restoreSvc.CreateRestoreSession(ctx, acKetuaA, req, "idem-restore-001", "127.0.0.1", "req-1")
	if err != nil {
		t.Fatalf("CreateRestoreSession: %v", err)
	}
	if sess.Status != "partial_ready" || sess.RestoredCount != 1 || sess.FailedCount != 2 {
		t.Fatalf("expected partial_ready (1 ready, 2 failed/denied), got status=%s restored=%d failed=%d", sess.Status, sess.RestoredCount, sess.FailedCount)
	}

	// Idempotency replay returns exact same session
	sessReplay, err := restoreSvc.CreateRestoreSession(ctx, acKetuaA, req, "idem-restore-001", "127.0.0.1", "req-2")
	if err != nil || sessReplay.ID != sess.ID {
		t.Fatalf("idempotency failed: %v != %v (err=%v)", sessReplay.ID, sess.ID, err)
	}

	// Find ready item
	var readyItemID string
	for _, it := range sess.Items {
		if it.Status == "ready" {
			readyItemID = it.ID
		}
	}
	if readyItemID == "" {
		t.Fatalf("expected a ready item")
	}

	// Owner Ketua RT A can preview/download read-only directly from archive bucket
	fa, rd, err := restoreSvc.OpenRestoredItem(ctx, acKetuaA, sess.ID, readyItemID, true, "127.0.0.1", "req-3")
	if err != nil {
		t.Fatalf("OpenRestoredItem failed for owner: %v", err)
	}
	gotBytes, _ := io.ReadAll(rd.Body)
	_ = rd.Body.Close()
	if string(gotBytes) != "rtA-secret-receipt-data" {
		t.Fatalf("unexpected downloaded bytes: %q", string(gotBytes))
	}
	handler := &Handler{restoreSvc: restoreSvc}
	routeCtx := chi.NewRouteContext()
	routeCtx.URLParams.Add("sessionId", sess.ID)
	routeCtx.URLParams.Add("itemId", readyItemID)
	streamReq := httptest.NewRequest(http.MethodGet, "/restores/"+sess.ID+"/items/"+readyItemID+"/preview", nil)
	streamReq = streamReq.WithContext(context.WithValue(streamReq.Context(), chi.RouteCtxKey, routeCtx))
	streamReq = streamReq.WithContext(context.WithValue(streamReq.Context(), auth.AuthContextKey, acKetuaA))
	streamRec := httptest.NewRecorder()
	handler.StreamRestoredItem(false)(streamRec, streamReq)
	if streamRec.Code != http.StatusOK || streamRec.Header().Get("Content-Security-Policy") != "sandbox" {
		t.Fatalf("inline restore response must be sandboxed, status=%d CSP=%q", streamRec.Code, streamRec.Header().Get("Content-Security-Policy"))
	}
	// Verify file was NEVER copied back to active bucket!
	if _, err := mockStore.StatBucketObject(ctx, mockStore.ActiveBucketName(), fa.OriginalObjectKey); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("CRITICAL: restore copied file back into active bucket!")
	}

	// Different user trying to hijack the session MUST be blocked!
	if _, _, err := restoreSvc.OpenRestoredItem(ctx, acOtherInRTA, sess.ID, readyItemID, false, "127.0.0.1", "req-4"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for session hijacking attempt, got %v", err)
	}

	// Revoke session blocks subsequent access
	if err := restoreSvc.RevokeRestoreSession(ctx, acKetuaA, sess.ID, "127.0.0.1", "req-5"); err != nil {
		t.Fatalf("RevokeRestoreSession: %v", err)
	}
	if _, _, err := restoreSvc.OpenRestoredItem(ctx, acKetuaA, sess.ID, readyItemID, false, "127.0.0.1", "req-6"); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("expected ErrSessionExpired after revoke, got %v", err)
	}
}

func TestBackupHandlersRejectInvalidScopeUUIDAndScheduleTime(t *testing.T) {
	repo, mockStore, _, rtA, _, userA, _ := setupBackupTestEnv(t)
	handler := &Handler{
		repo:          repo,
		archiveWorker: NewArchiveWorker(repo, mockStore),
		scopingCfg:    &auth.ScopingConfig{RTIDs: []string{rtA}},
	}
	ac := &auth.AuthContext{UserID: userA, SystemRole: auth.SystemRoleSuperAdmin}

	req := httptest.NewRequest(http.MethodPost, "/retention/config", strings.NewReader(
		`{"retention_days":365,"scheduler_interval_hours":24,"batch_size":100,"schedule_time_wib":"25:00"}`,
	))
	req = req.WithContext(context.WithValue(req.Context(), auth.AuthContextKey, ac))
	rec := httptest.NewRecorder()
	handler.UpdateRetentionConfig(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid schedule time must return 400, got %d: %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/retention/jobs", strings.NewReader(`{"rt_id":"not-a-uuid"}`))
	req = req.WithContext(context.WithValue(req.Context(), auth.AuthContextKey, ac))
	rec = httptest.NewRecorder()
	handler.TriggerArchiveJob(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid RT scope must return 400, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestScopedSuperAdminCannotReadOtherTenantActivityOrRestoreSessions(t *testing.T) {
	repo, mockStore, _, rtA, rtB, userA, userB := setupBackupTestEnv(t)
	ctx := context.Background()

	repo.LogActivity(ctx, ActivityEntry{
		Category: "restore", Action: "scope_test", ActorUserID: userA,
		RTID: rtA, TargetType: "restore_session", TargetID: uuid.NewString(),
		Status: "success",
	})
	repo.LogActivity(ctx, ActivityEntry{
		Category: "restore", Action: "scope_test", ActorUserID: userB,
		RTID: rtB, TargetType: "restore_session", TargetID: uuid.NewString(),
		Status: "success",
	})

	logs, total, err := repo.ListActivityLogs(ctx, ActivityFilter{
		IsSuperAdmin: true,
		AllowedRTIDs: []string{rtA},
		AllowedRWIDs: []string{},
		Page:         1,
		PerPage:      20,
	})
	if err != nil {
		t.Fatalf("ListActivityLogs: %v", err)
	}
	if total != 1 || len(logs) != 1 || logs[0].RTID == nil || *logs[0].RTID != rtA {
		t.Fatalf("scoped activity logs exposed other tenant or lost allowed row: total=%d logs=%+v", total, logs)
	}

	logs, total, err = repo.ListActivityLogs(ctx, ActivityFilter{
		IsSuperAdmin: true,
		AllowedRTIDs: []string{},
		AllowedRWIDs: []string{},
		Page:         1,
		PerPage:      20,
	})
	if err != nil {
		t.Fatalf("ListActivityLogs with empty scope: %v", err)
	}
	if total != 0 || len(logs) != 0 {
		t.Fatalf("empty scope must fail closed: total=%d logs=%+v", total, logs)
	}

	var sessionA, sessionB string
	for _, row := range []struct {
		rtID      string
		requester string
		target    *string
	}{
		{rtID: rtA, requester: userA, target: &sessionA},
		{rtID: rtB, requester: userB, target: &sessionB},
	} {
		if err := repo.DB().QueryRowContext(ctx, `
			INSERT INTO archive_restore_sessions (
				requested_by, owner_scope, rt_id, access_mode, status,
				total_requested, expires_at
			) VALUES ($1::uuid, 'rt', $2::uuid, 'read_only', 'ready', 1, now() + interval '1 day')
			RETURNING id::text
		`, row.requester, row.rtID).Scan(row.target); err != nil {
			t.Fatalf("seed restore session for RT %s: %v", row.rtID, err)
		}
	}
	for _, row := range []struct {
		sessionID string
		rtID      string
		refID     string
	}{
		{sessionID: sessionA, rtID: rtA, refID: "allowed-item"},
		{sessionID: sessionA, rtID: rtB, refID: "out-of-scope-item"},
	} {
		if _, err := repo.DB().ExecContext(ctx, `
			INSERT INTO archive_restore_items (
				session_id, requested_ref_id, rt_id, status, error_code, error_message
			) VALUES ($1::uuid, $2, $3::uuid, 'failed', 'test', 'test')
		`, row.sessionID, row.refID, row.rtID); err != nil {
			t.Fatalf("seed restore item %q: %v", row.refID, err)
		}
	}

	scopedAdmin := &auth.AuthContext{
		UserID: userA, SystemRole: auth.SystemRoleSuperAdmin,
	}
	restoreSvc := NewRestoreService(repo, mockStore, &auth.ScopingConfig{RTIDs: []string{rtA}})
	sessions, total, err := restoreSvc.ListRestoreSessions(ctx, scopedAdmin, 1, 20)
	if err != nil {
		t.Fatalf("ListRestoreSessions: %v", err)
	}
	if total != 1 || len(sessions) != 1 || sessions[0].ID != sessionA {
		t.Fatalf("scoped restore listing exposed other tenant or lost allowed row: total=%d sessions=%+v", total, sessions)
	}
	if _, err := restoreSvc.GetRestoreSession(ctx, scopedAdmin, sessionB); !errors.Is(err, ErrNotFound) {
		t.Fatalf("out-of-scope restore session ID must be hidden, got %v", err)
	}
	details, err := restoreSvc.GetRestoreSession(ctx, scopedAdmin, sessionA)
	if err != nil {
		t.Fatalf("GetRestoreSession for scoped session: %v", err)
	}
	if len(details.Items) != 1 || details.Items[0].RTID == nil || *details.Items[0].RTID != rtA {
		t.Fatalf("scoped restore session exposed items outside allowed RTs: %+v", details.Items)
	}
	if err := restoreSvc.RevokeRestoreSession(ctx, scopedAdmin, sessionB, "127.0.0.1", "scope-test"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("out-of-scope restore session must not be revocable, got %v", err)
	}
	var status string
	if err := repo.DB().QueryRowContext(ctx, `SELECT status FROM archive_restore_sessions WHERE id = $1::uuid`, sessionB).Scan(&status); err != nil {
		t.Fatalf("verify other tenant session remains: %v", err)
	}
	if status != "ready" {
		t.Fatalf("out-of-scope session status changed to %q", status)
	}

	handler := &Handler{repo: repo, scopingCfg: &auth.ScopingConfig{RTIDs: []string{rtA}}}
	called := false
	systemRoute := handler.RequireFullTenantScope(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		called = true
	}))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/backup/system/backups", nil)
	req = req.WithContext(context.WithValue(req.Context(), auth.AuthContextKey, scopedAdmin))
	rec := httptest.NewRecorder()
	systemRoute.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || called {
		t.Fatalf("partially scoped SuperAdmin must be denied global backup route: status=%d called=%t", rec.Code, called)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/backup/overview?rt_id="+rtB, nil)
	req = req.WithContext(context.WithValue(req.Context(), auth.AuthContextKey, scopedAdmin))
	rec = httptest.NewRecorder()
	handler.GetOverview(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("out-of-scope rt_id query must be rejected by handler: status=%d body=%s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/backup/overview", nil)
	req = req.WithContext(context.WithValue(req.Context(), auth.AuthContextKey, scopedAdmin))
	rec = httptest.NewRecorder()
	handler.GetOverview(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("scoped overview request failed: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var overview OverviewResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &overview); err != nil {
		t.Fatalf("decode scoped overview: %v", err)
	}
	if overview.Scope == "global" || overview.BackupStorageBytes != nil ||
		overview.GeneratedBackupCount != nil || overview.ImportedBackupCount != nil ||
		overview.LatestSuccessfulBackup != nil || overview.CapacityStatus != nil {
		t.Fatalf("scoped overview exposed global backup metadata: %+v", overview)
	}
}

func TestCapacityFailsClosedAtImportSetLimitAndUnknownDiskCapacity(t *testing.T) {
	repo, _, _, _, _, _, _ := setupBackupTestEnv(t)
	ctx := context.Background()
	if _, err := repo.DB().ExecContext(ctx, `
		UPDATE system_backup_configs
		SET max_backup_sets = 1, count_imported_toward_set_limit = true,
		    max_backup_storage_gb = 20, min_free_disk_gb = 1
		WHERE scope = 'global'
	`); err != nil {
		t.Fatalf("configure test capacity: %v", err)
	}
	if _, err := repo.DB().ExecContext(ctx, `
		INSERT INTO system_backups (
			backup_code, original_backup_id, trigger_type, app_version, status,
			backup_bucket, prefix_key
		) VALUES ('capacity-limit-test', gen_random_uuid(), 'manual', 'test', 'completed', 'test-backups', 'test')
	`); err != nil {
		t.Fatalf("seed backup set for capacity test: %v", err)
	}

	svc := NewCapacityService(repo, "/")
	svc.diskStats = func(string) (int64, int64, error) { return 100 * bytesPerGB, 80 * bytesPerGB, nil }
	status, err := svc.Evaluate(ctx)
	if err != nil {
		t.Fatalf("evaluate capacity at set limit: %v", err)
	}
	if status.CanImportBackup {
		t.Fatalf("imports must be blocked when imported sets count toward a reached set limit: %+v", status)
	}

	svc.diskStats = func(string) (int64, int64, error) { return 0, 0, errors.New("injected statfs failure") }
	status, err = svc.Evaluate(ctx)
	if err != nil {
		t.Fatalf("evaluate capacity with unavailable disk stats: %v", err)
	}
	if status.CanCreateBackup || status.CanImportBackup || len(status.Reasons) == 0 {
		t.Fatalf("unknown disk capacity must fail closed with an operator-visible reason: %+v", status)
	}
}

func TestCreateSystemBackupRejectsSynchronousExecution(t *testing.T) {
	handler := &Handler{}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/backup/system/backups", strings.NewReader(`{"run_sync":true}`))
	rec := httptest.NewRecorder()
	handler.CreateSystemBackup(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("run_sync must be rejected before attempting to execute a backup in the API process: status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestRegistryMarksPhysicallyDeletedObjects(t *testing.T) {
	repo, _, registry, rtID, _, _, _ := setupBackupTestEnv(t)
	ctx := context.Background()
	key := "proofs/" + rtID + "/deleted-proof.jpg"
	if _, err := registry.RegisterObject(ctx, storage.ObjectRecord{
		OwnerScope: "rt", RTID: rtID, ActiveBucket: "test-active",
		ObjectKey: key, Category: "payment_proof", EntityType: "resident", StorageTier: "active",
	}); err != nil {
		t.Fatalf("register test object: %v", err)
	}
	if err := registry.MarkObjectDeleted(ctx, "test-active", key); err != nil {
		t.Fatalf("mark physically deleted object: %v", err)
	}
	var tier string
	if err := repo.DB().QueryRowContext(ctx, `
		SELECT storage_tier FROM storage_objects WHERE active_bucket = $1 AND object_key = $2
	`, "test-active", key).Scan(&tier); err != nil {
		t.Fatalf("read object tier: %v", err)
	}
	if tier != "deleted" {
		t.Fatalf("storage tier after physical delete = %q, want deleted", tier)
	}

	if _, err := repo.DB().ExecContext(ctx, `
		UPDATE storage_objects SET storage_tier = 'archived' WHERE active_bucket = $1 AND object_key = $2
	`, "test-active", key); err != nil {
		t.Fatalf("set archived tier: %v", err)
	}
	if err := registry.MarkObjectDeleted(ctx, "test-active", key); err != nil {
		t.Fatalf("mark archived object deletion: %v", err)
	}
	if err := repo.DB().QueryRowContext(ctx, `
		SELECT storage_tier FROM storage_objects WHERE active_bucket = $1 AND object_key = $2
	`, "test-active", key).Scan(&tier); err != nil {
		t.Fatalf("read archived object tier: %v", err)
	}
	if tier != "archived" {
		t.Fatalf("marking active delete must not overwrite archived tier, got %q", tier)
	}
}

func TestSystemBackup_CapacityVerifyDownloadImportRoundTripAndUntrustedTarRejection(t *testing.T) {
	repo, mockStore, reg, rtA, _, userA, userB := setupBackupTestEnv(t)
	ctx := context.Background()

	// Put sample active & archive objects
	_ = mockStore.PutBucketObject(ctx, mockStore.ActiveBucketName(), "proofs/"+rtA+"/active.jpg", "image/jpeg", bytes.NewReader([]byte("active-img")), 10, nil)
	_ = mockStore.PutBucketObject(ctx, mockStore.ArchiveBucketName(), "archive/rt/"+rtA+"/old.jpg", "image/jpeg", bytes.NewReader([]byte("archived-img")), 12, nil)

	capSvc := NewCapacityService(repo, "/")
	capSvc.diskStats = func(path string) (int64, int64, error) {
		return 60 * bytesPerGB, 30 * bytesPerGB, nil
	}
	cfg := config.Config{
		AppVersion:                  "urena-test",
		DBName:                      "social_finance_test",
		BackupSigningKey:            "test-signing-key-32-bytes-minimum",
		RecoveryTargetDBName:        "social_finance_recovery_drill",
		RecoveryTargetActiveBucket:  "social-finance-recovery-active",
		RecoveryTargetArchiveBucket: "social-finance-recovery-archive",
		RecoveryDBHost:              "recovery-postgres",
		RecoveryDBPort:              "5432",
		RecoveryDBUser:              "recovery_test_user",
		RecoveryDBPassword:          "recovery_test_password",
		RecoveryDBSSLMode:           "disable",
	}
	sysBkp := NewSystemBackupService(repo, mockStore, reg, capSvc, cfg)

	// Mock PGDMP custom format dump stream for isolated unit test
	sysBkp.PGDump = func(ctx context.Context, w io.Writer) error {
		_, err := w.Write([]byte("PGDMP\x01\x0e\x00test-custom-dump-payload-2026"))
		return err
	}
	impSvc := NewImportService(repo, mockStore, capSvc, sysBkp)
	recSvc := NewRecoveryService(repo, mockStore, capSvc, sysBkp, cfg)
	recSvc.targetDBEmptyCheck = func(context.Context, config.Config, string) error { return nil }

	recoveryTargets := []struct {
		name    string
		db      string
		active  string
		archive string
	}{
		{
			name:    "live database",
			db:      cfg.DBName,
			active:  "social-finance-recovery-active",
			archive: "social-finance-recovery-archive",
		},
		{
			name:    "live active bucket",
			db:      "social_finance_recovery_drill",
			active:  mockStore.ActiveBucketName(),
			archive: "social-finance-recovery-archive",
		},
		{
			name:    "live archive bucket",
			db:      "social_finance_recovery_drill",
			active:  "social-finance-recovery-active",
			archive: mockStore.ArchiveBucketName(),
		},
		{
			name:    "live backup bucket",
			db:      "social_finance_recovery_drill",
			active:  mockStore.BackupBucketName(),
			archive: "social-finance-recovery-archive",
		},
		{
			name:    "same destination buckets",
			db:      "social_finance_recovery_drill",
			active:  "social-finance-recovery",
			archive: "social-finance-recovery",
		},
	}
	for _, target := range recoveryTargets {
		t.Run("rejects "+target.name, func(t *testing.T) {
			err := recSvc.ExecuteIsolatedRestore(ctx, "not-looked-up", "not-looked-up", "not-looked-up", "not-looked-up", RecoveryTarget{
				DBName: target.db, ActiveBucket: target.active, ArchiveBucket: target.archive,
			})
			if !errors.Is(err, ErrValidation) {
				t.Fatalf("expected ErrValidation for %s target, got %v", target.name, err)
			}
		})
	}

	// 1. Create & execute System Backup
	queued, err := sysBkp.QueueBackup(ctx, userA, "SuperAdmin", "manual", "idem-bkp-1", "127.0.0.1", "req-1")
	if err != nil {
		t.Fatalf("QueueBackup: %v", err)
	}
	bkp, err := sysBkp.ExecuteBackup(ctx, queued.ID)
	if err != nil || bkp.Status != "completed" || bkp.IntegrityStatus != "verified" {
		t.Fatalf("ExecuteBackup failed: %+v err=%v", bkp, err)
	}

	// 2. Verify Integrity passes
	verified, err := sysBkp.VerifyBackupIntegrity(ctx, bkp.ID, userA, "SuperAdmin", "127.0.0.1", "req-2")
	if err != nil || verified.IntegrityStatus != "verified" {
		t.Fatalf("VerifyBackupIntegrity failed: %+v err=%v", verified, err)
	}

	// 3. Recovery Preflight passes and produces single-use token + CLI command
	recoveryTarget := RecoveryTarget{
		DBName: "social_finance_recovery_drill", ActiveBucket: "social-finance-recovery-active",
		ArchiveBucket: "social-finance-recovery-archive",
	}
	if err := mockStore.PutBucketObject(ctx, recoveryTarget.ActiveBucket, "unexpected/object", "text/plain", strings.NewReader("existing"), 8, nil); err != nil {
		t.Fatalf("seed occupied recovery bucket: %v", err)
	}
	if _, err := recSvc.RunPreflight(ctx, bkp.ID, userA, "SuperAdmin", recoveryTarget, "127.0.0.1", "req-preflight-occupied"); !errors.Is(err, ErrValidation) {
		t.Fatalf("preflight must reject a non-empty recovery bucket, got %v", err)
	}
	if err := mockStore.RemoveBucketObject(ctx, recoveryTarget.ActiveBucket, "unexpected/object"); err != nil {
		t.Fatalf("clear occupied recovery bucket: %v", err)
	}
	plan, err := recSvc.RunPreflight(ctx, bkp.ID, userA, "SuperAdmin", recoveryTarget, "127.0.0.1", "req-preflight")
	if err != nil || plan.Status != "preflight_passed" || plan.PlanToken == "" || !strings.Contains(plan.CLICommand, "--restore-backup=") {
		t.Fatalf("RunPreflight failed: %+v err=%v", plan, err)
	}
	if !strings.Contains(plan.CLICommand, "run --rm --entrypoint server backup-worker") {
		t.Fatalf("recovery command must explicitly invoke the server entrypoint: %q", plan.CLICommand)
	}
	var storedTokenHash, storedCLICommand string
	var storedReport []byte
	if err := repo.DB().QueryRowContext(ctx, `
		SELECT plan_token_hash, cli_command, preflight_report
		FROM system_recovery_plans WHERE id = $1::uuid
	`, plan.ID).Scan(&storedTokenHash, &storedCLICommand, &storedReport); err != nil {
		t.Fatalf("read stored recovery plan: %v", err)
	}
	if storedTokenHash != storage.SHA256Hex([]byte(plan.PlanToken)) ||
		strings.Contains(storedCLICommand, plan.PlanToken) || bytes.Contains(storedReport, []byte(plan.PlanToken)) {
		t.Fatal("recovery token must be hashed at rest and omitted from all stored recovery plan fields")
	}
	var preflightDetails string
	if err := repo.DB().QueryRowContext(ctx, `
		SELECT COALESCE(string_agg(details::text, ' '), '')
		FROM backup_activity_logs
		WHERE category = 'system_recovery' AND target_id = $1
	`, bkp.ID).Scan(&preflightDetails); err != nil {
		t.Fatalf("read recovery audit details: %v", err)
	}
	if strings.Contains(preflightDetails, plan.PlanToken) {
		t.Fatal("raw recovery token must not appear in persisted audit logs")
	}

	execute := func(backupCode, planID, actorID, token string, target RecoveryTarget) error {
		return recSvc.ExecuteIsolatedRestore(ctx, backupCode, planID, actorID, token, target)
	}
	if err := execute(bkp.BackupCode, plan.ID, userA, "unknown-token", recoveryTarget); !errors.Is(err, ErrForbidden) {
		t.Fatalf("unknown token must be rejected, got %v", err)
	}
	if err := execute(bkp.BackupCode, plan.ID, userB, plan.PlanToken, recoveryTarget); !errors.Is(err, ErrForbidden) {
		t.Fatalf("token used by a different actor must be rejected, got %v", err)
	}
	changedTarget := recoveryTarget
	changedTarget.DBName = "social_finance_recovery_other"
	if err := execute(bkp.BackupCode, plan.ID, userA, plan.PlanToken, changedTarget); !errors.Is(err, ErrValidation) {
		t.Fatalf("token used with a changed target must be rejected, got %v", err)
	}
	changedTarget = recoveryTarget
	changedTarget.ActiveBucket = "social-finance-recovery-other"
	if err := execute(bkp.BackupCode, plan.ID, userA, plan.PlanToken, changedTarget); !errors.Is(err, ErrValidation) {
		t.Fatalf("token used with a changed active bucket must be rejected, got %v", err)
	}
	changedTarget = recoveryTarget
	changedTarget.ArchiveBucket = "social-finance-recovery-other"
	if err := execute(bkp.BackupCode, plan.ID, userA, plan.PlanToken, changedTarget); !errors.Is(err, ErrValidation) {
		t.Fatalf("token used with a changed archive bucket must be rejected, got %v", err)
	}
	if err := execute(bkp.BackupCode, uuid.NewString(), userA, plan.PlanToken, recoveryTarget); !errors.Is(err, ErrForbidden) {
		t.Fatalf("token used with an unknown recovery plan must be rejected, got %v", err)
	}

	secondQueued, err := sysBkp.QueueBackup(ctx, userA, "SuperAdmin", "manual", "idem-bkp-token-binding", "127.0.0.1", "req-bkp-2")
	if err != nil {
		t.Fatalf("queue second backup for binding test: %v", err)
	}
	secondBackup, err := sysBkp.ExecuteBackup(ctx, secondQueued.ID)
	if err != nil {
		t.Fatalf("execute second backup for binding test: %v", err)
	}
	if err := execute(secondBackup.BackupCode, plan.ID, userA, plan.PlanToken, recoveryTarget); !errors.Is(err, ErrForbidden) {
		t.Fatalf("token used with another backup must be rejected, got %v", err)
	}

	expiredPlan, err := recSvc.RunPreflight(ctx, bkp.ID, userA, "SuperAdmin", recoveryTarget, "127.0.0.1", "req-preflight-expire")
	if err != nil || expiredPlan.PlanToken == "" {
		t.Fatalf("create expiring preflight plan: plan=%+v err=%v", expiredPlan, err)
	}
	if _, err := repo.DB().ExecContext(ctx, `UPDATE system_recovery_plans SET expires_at = now() - interval '1 second' WHERE id = $1::uuid`, expiredPlan.ID); err != nil {
		t.Fatalf("expire recovery plan: %v", err)
	}
	if err := execute(bkp.BackupCode, expiredPlan.ID, userA, expiredPlan.PlanToken, recoveryTarget); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("expired token must be rejected, got %v", err)
	}

	revokedPlan, err := recSvc.RunPreflight(ctx, bkp.ID, userA, "SuperAdmin", recoveryTarget, "127.0.0.1", "req-preflight-revoke")
	if err != nil || revokedPlan.PlanToken == "" {
		t.Fatalf("create revocable preflight plan: plan=%+v err=%v", revokedPlan, err)
	}
	if err := recSvc.RevokePreflightPlan(ctx, revokedPlan.ID, userB, "Other SuperAdmin", "127.0.0.1", "req-revoke-other"); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("another actor must not revoke this recovery plan, got %v", err)
	}
	if err := recSvc.RevokePreflightPlan(ctx, revokedPlan.ID, userA, "SuperAdmin", "127.0.0.1", "req-revoke"); err != nil {
		t.Fatalf("revoke recovery plan: %v", err)
	}
	if err := execute(bkp.BackupCode, revokedPlan.ID, userA, revokedPlan.PlanToken, recoveryTarget); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("revoked token must be rejected, got %v", err)
	}

	if bkp.ManifestObjectKey == nil || bkp.ManifestSHA256 == nil || bkp.RootSHA256 == nil {
		t.Fatal("verified backup is missing manifest metadata")
	}
	manifestComponent, checksumComponent := SystemBackupComponent{}, SystemBackupComponent{}
	for _, component := range bkp.Components {
		switch component.ComponentType {
		case "manifest":
			manifestComponent = component
		case "manifest_checksum":
			checksumComponent = component
		}
	}
	if manifestComponent.ObjectKey == "" || checksumComponent.ObjectKey == "" {
		t.Fatal("verified backup is missing manifest components")
	}
	manifestReader, err := mockStore.GetBucketObject(ctx, bkp.BackupBucket, manifestComponent.ObjectKey)
	if err != nil {
		t.Fatalf("read backup manifest for HMAC tamper test: %v", err)
	}
	originalManifest, err := io.ReadAll(manifestReader.Body)
	_ = manifestReader.Body.Close()
	if err != nil {
		t.Fatalf("read backup manifest bytes: %v", err)
	}
	checksumReader, err := mockStore.GetBucketObject(ctx, bkp.BackupBucket, checksumComponent.ObjectKey)
	if err != nil {
		t.Fatalf("read backup manifest checksum for HMAC tamper test: %v", err)
	}
	originalChecksum, err := io.ReadAll(checksumReader.Body)
	_ = checksumReader.Body.Close()
	if err != nil {
		t.Fatalf("read backup manifest checksum bytes: %v", err)
	}
	var manifest BackupManifest
	if err := json.Unmarshal(originalManifest, &manifest); err != nil {
		t.Fatalf("decode backup manifest: %v", err)
	}
	manifest.ManifestHMAC = strings.Repeat("0", 64)
	tamperedManifest, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatalf("encode tampered backup manifest: %v", err)
	}
	tamperedManifestSHA := storage.SHA256Hex(tamperedManifest)
	tamperedChecksum := []byte(tamperedManifestSHA + "  manifest.json\n" + *bkp.RootSHA256 + "  root_sha256\n")
	if err := mockStore.PutBucketObject(ctx, bkp.BackupBucket, manifestComponent.ObjectKey, "application/json", bytes.NewReader(tamperedManifest), int64(len(tamperedManifest)), nil); err != nil {
		t.Fatalf("tamper backup HMAC: %v", err)
	}
	if err := mockStore.PutBucketObject(ctx, bkp.BackupBucket, checksumComponent.ObjectKey, "text/plain", bytes.NewReader(tamperedChecksum), int64(len(tamperedChecksum)), nil); err != nil {
		t.Fatalf("update checksum for HMAC tamper test: %v", err)
	}
	tamperedChecksumSHA := storage.SHA256Hex(tamperedChecksum)
	if _, err := repo.DB().ExecContext(ctx, `
		UPDATE system_backup_components SET sha256_checksum = CASE component_type
			WHEN 'manifest' THEN $2
			WHEN 'manifest_checksum' THEN $3
			ELSE sha256_checksum
		END
		WHERE backup_id = $1::uuid AND component_type IN ('manifest', 'manifest_checksum')
	`, bkp.ID, tamperedManifestSHA, tamperedChecksumSHA); err != nil {
		t.Fatalf("update catalog hashes for HMAC tamper test: %v", err)
	}
	if _, err := repo.DB().ExecContext(ctx, `UPDATE system_backups SET manifest_sha256 = $2 WHERE id = $1::uuid`, bkp.ID, tamperedManifestSHA); err != nil {
		t.Fatalf("update manifest hash for HMAC tamper test: %v", err)
	}
	keyRotatedPlan, err := recSvc.RunPreflight(ctx, bkp.ID, userA, "SuperAdmin", recoveryTarget, "127.0.0.1", "req-preflight-key-rotated")
	if err != nil || keyRotatedPlan.Status != "preflight_failed" || keyRotatedPlan.PlanToken != "" {
		t.Fatalf("unverified HMAC must fail preflight without a token, got plan=%+v err=%v", keyRotatedPlan, err)
	}
	err = recSvc.ExecuteIsolatedRestore(
		ctx,
		bkp.BackupCode,
		plan.ID,
		userA,
		plan.PlanToken,
		recoveryTarget,
	)
	if !errors.Is(err, ErrIntegrityFailed) {
		t.Fatalf("unverified HMAC must block CLI recovery, got %v", err)
	}
	if err := mockStore.PutBucketObject(ctx, bkp.BackupBucket, manifestComponent.ObjectKey, "application/json", bytes.NewReader(originalManifest), int64(len(originalManifest)), nil); err != nil {
		t.Fatalf("restore original backup manifest after HMAC test: %v", err)
	}
	if err := mockStore.PutBucketObject(ctx, bkp.BackupBucket, checksumComponent.ObjectKey, "text/plain", bytes.NewReader(originalChecksum), int64(len(originalChecksum)), nil); err != nil {
		t.Fatalf("restore original backup checksum after HMAC test: %v", err)
	}
	if _, err := repo.DB().ExecContext(ctx, `
		UPDATE system_backup_components SET sha256_checksum = CASE component_type
			WHEN 'manifest' THEN $2
			WHEN 'manifest_checksum' THEN $3
			ELSE sha256_checksum
		END
		WHERE backup_id = $1::uuid AND component_type IN ('manifest', 'manifest_checksum')
	`, bkp.ID, manifestComponent.SHA256, checksumComponent.SHA256); err != nil {
		t.Fatalf("restore catalog hashes after HMAC test: %v", err)
	}
	if _, err := repo.DB().ExecContext(ctx, `UPDATE system_backups SET manifest_sha256 = $2 WHERE id = $1::uuid`, bkp.ID, *bkp.ManifestSHA256); err != nil {
		t.Fatalf("restore manifest hash after HMAC test: %v", err)
	}
	if _, err := sysBkp.VerifyBackupIntegrity(ctx, bkp.ID, userA, "SuperAdmin", "127.0.0.1", "req-verify-after-hmac-test"); err != nil {
		t.Fatalf("re-verify restored backup after HMAC test: %v", err)
	}
	manifestReader, err = mockStore.GetBucketObject(ctx, bkp.BackupBucket, *bkp.ManifestObjectKey)
	if err != nil {
		t.Fatalf("read backup manifest for tamper test: %v", err)
	}
	manifestBytes, err := io.ReadAll(manifestReader.Body)
	_ = manifestReader.Body.Close()
	if err != nil || len(manifestBytes) == 0 {
		t.Fatalf("read backup manifest bytes: len=%d err=%v", len(manifestBytes), err)
	}
	tamperedManifest = append([]byte(nil), manifestBytes...)
	tamperedManifest[0] = '['
	if err := mockStore.PutBucketObject(ctx, bkp.BackupBucket, *bkp.ManifestObjectKey, "application/json", bytes.NewReader(tamperedManifest), int64(len(tamperedManifest)), nil); err != nil {
		t.Fatalf("tamper backup manifest: %v", err)
	}
	if err := execute(bkp.BackupCode, plan.ID, userA, plan.PlanToken, recoveryTarget); !errors.Is(err, ErrIntegrityFailed) {
		t.Fatalf("changed manifest after preflight must be rejected, got %v", err)
	}
	if err := mockStore.PutBucketObject(ctx, bkp.BackupBucket, *bkp.ManifestObjectKey, "application/json", bytes.NewReader(manifestBytes), int64(len(manifestBytes)), nil); err != nil {
		t.Fatalf("restore original backup manifest: %v", err)
	}
	if _, err := sysBkp.VerifyBackupIntegrity(ctx, bkp.ID, userA, "SuperAdmin", "127.0.0.1", "req-verify-after-manifest-test"); err != nil {
		t.Fatalf("re-verify restored manifest: %v", err)
	}

	postgresComponent := SystemBackupComponent{}
	for _, component := range bkp.Components {
		if component.ComponentType == "postgres" {
			postgresComponent = component
			break
		}
	}
	if postgresComponent.ObjectKey == "" {
		t.Fatal("verified backup is missing postgres component")
	}
	tamperPlan, err := recSvc.RunPreflight(ctx, bkp.ID, userA, "SuperAdmin", recoveryTarget, "127.0.0.1", "req-preflight-component-tamper")
	if err != nil {
		t.Fatalf("create component-tamper preflight: %v", err)
	}
	recSvc.storage = &tamperOnReadStorage{
		MultiBucketService: mockStore,
		bucket:             bkp.BackupBucket,
		key:                postgresComponent.ObjectKey,
	}
	pgRestoreCalled := false
	recSvc.pgRestore = func(context.Context, string, string) error {
		pgRestoreCalled = true
		return nil
	}
	tamperErr := execute(bkp.BackupCode, tamperPlan.ID, userA, tamperPlan.PlanToken, recoveryTarget)
	recSvc.storage = mockStore
	if !errors.Is(tamperErr, ErrIntegrityFailed) {
		t.Fatalf("component changed after verification must block recovery, got %v", tamperErr)
	}
	if pgRestoreCalled {
		t.Fatal("component hash mismatch must be detected before pg_restore")
	}
	for _, bucket := range []string{recoveryTarget.ActiveBucket, recoveryTarget.ArchiveBucket} {
		objects, err := mockStore.ListBucketObjects(ctx, bucket, "")
		if err != nil || len(objects) != 0 {
			t.Fatalf("component verification failure must not write target bucket %s: objects=%v err=%v", bucket, objects, err)
		}
	}

	restoreStarted := make(chan struct{})
	releaseRestore := make(chan struct{})
	var restoreCalls atomic.Int32
	recSvc.pgRestore = func(context.Context, string, string) error {
		if restoreCalls.Add(1) == 1 {
			close(restoreStarted)
			<-releaseRestore
		}
		return nil
	}
	concurrentResults := make(chan error, 1)
	go func() {
		concurrentResults <- execute(bkp.BackupCode, plan.ID, userA, plan.PlanToken, recoveryTarget)
	}()
	select {
	case <-restoreStarted:
	case <-time.After(5 * time.Second):
		close(releaseRestore)
		t.Fatal("first recovery did not reach isolated pg_restore")
	}
	secondExecutionErr := execute(bkp.BackupCode, plan.ID, userA, plan.PlanToken, recoveryTarget)
	close(releaseRestore)
	firstExecutionErr := <-concurrentResults
	if firstExecutionErr != nil {
		t.Fatalf("one concurrent token consumer must complete recovery: %v", firstExecutionErr)
	}
	if !errors.Is(secondExecutionErr, ErrSessionExpired) {
		t.Fatalf("second concurrent token consumer must be rejected, got %v", secondExecutionErr)
	}
	if restoreCalls.Load() != 1 {
		t.Fatalf("atomic token consumption allowed %d pg_restore operations", restoreCalls.Load())
	}
	if err := execute(bkp.BackupCode, plan.ID, userA, plan.PlanToken, recoveryTarget); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("replayed recovery token must be rejected, got %v", err)
	}
	for _, bucket := range []string{recoveryTarget.ActiveBucket, recoveryTarget.ArchiveBucket} {
		objects, err := mockStore.ListBucketObjects(ctx, bucket, "")
		if err != nil {
			t.Fatalf("list disposable recovery bucket %s: %v", bucket, err)
		}
		for _, object := range objects {
			if err := mockStore.RemoveBucketObject(ctx, bucket, object.Key); err != nil {
				t.Fatalf("clear disposable recovery object %s/%s: %v", bucket, object.Key, err)
			}
		}
	}

	failedPlan, err := recSvc.RunPreflight(ctx, bkp.ID, userA, "SuperAdmin", recoveryTarget, "127.0.0.1", "req-preflight-restore-failure")
	if err != nil || failedPlan.PlanToken == "" {
		t.Fatalf("create failure-injection preflight: plan=%+v err=%v", failedPlan, err)
	}
	restoreFailure := errors.New("injected isolated restore failure")
	recSvc.pgRestore = func(context.Context, string, string) error { return restoreFailure }
	if err := execute(bkp.BackupCode, failedPlan.ID, userA, failedPlan.PlanToken, recoveryTarget); !errors.Is(err, restoreFailure) {
		t.Fatalf("restore failure should be returned after consuming token, got %v", err)
	}
	var failedPlanStatus string
	var failedPlanReport []byte
	if err := repo.DB().QueryRowContext(ctx, `
		SELECT status, preflight_report FROM system_recovery_plans WHERE id = $1::uuid
	`, failedPlan.ID).Scan(&failedPlanStatus, &failedPlanReport); err != nil {
		t.Fatalf("read failed recovery plan state: %v", err)
	}
	if failedPlanStatus != "preflight_failed" || !bytes.Contains(failedPlanReport, []byte(`"token_consumed": true`)) {
		t.Fatalf("failed restore must leave token consumed: status=%s report=%s", failedPlanStatus, failedPlanReport)
	}
	for _, bucket := range []string{recoveryTarget.ActiveBucket, recoveryTarget.ArchiveBucket} {
		objects, err := mockStore.ListBucketObjects(ctx, bucket, "")
		if err != nil || len(objects) != 0 {
			t.Fatalf("failed pg_restore must clean target bucket %s: objects=%v err=%v", bucket, objects, err)
		}
	}
	if err := execute(bkp.BackupCode, failedPlan.ID, userA, failedPlan.PlanToken, recoveryTarget); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("failed recovery token must not be reusable, got %v", err)
	}

	// 4. Download Full Backup Set (.sfbkp.tar)
	var bundleBuf bytes.Buffer
	err = sysBkp.StreamDownload(ctx, bkp.ID, "full", userA, "SuperAdmin", "127.0.0.1", "req-dl", func(fn, ct string) {}, &bundleBuf)
	if err != nil || bundleBuf.Len() == 0 {
		t.Fatalf("StreamDownload full failed: len=%d err=%v", bundleBuf.Len(), err)
	}
	bundleBytes := bundleBuf.Bytes()

	// 5. Capacity enforcement: max_backup_sets=1 must block 2nd generated backup (NO auto-prune!)
	one := 1
	twenty := 20
	if _, err := repo.UpdateSystemBackupConfig(ctx, UpdateSystemBackupConfigRequest{
		MaxBackupSets:           &one,
		MaxBackupStorageGB:      &twenty,
		WarningThresholdPercent: 80,
		MinFreeDiskGB:           1,
		AutoPruneEnabled:        true, // MUST be rejected!
	}, userA); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation when trying to enable auto_prune_enabled, got %v", err)
	}
	_, err = repo.UpdateSystemBackupConfig(ctx, UpdateSystemBackupConfigRequest{
		MaxBackupSets:               &one,
		MaxBackupStorageGB:          &twenty,
		WarningThresholdPercent:     80,
		MinFreeDiskGB:               1,
		CountImportedTowardSetLimit: false,
		AutoPruneEnabled:            false,
	}, userA)
	if err != nil {
		t.Fatalf("UpdateSystemBackupConfig: %v", err)
	}
	if _, err := sysBkp.QueueBackup(ctx, userA, "SuperAdmin", "manual", "idem-bkp-2", "127.0.0.1", "req-cap"); !errors.Is(err, ErrCapacityFull) {
		t.Fatalf("expected ErrCapacityFull when max_backup_sets reached, got %v", err)
	}

	// 6. Test Duplicate Detection on Upload/Import (while original backup still exists on server)
	sessDup, err := impSvc.InitImportSession(ctx, userA, "SuperAdmin", InitImportRequest{
		Filename:       bkp.BackupCode + ".sfbkp.tar",
		TotalSizeBytes: int64(len(bundleBytes)),
		ChunkSizeBytes: len(bundleBytes),
	}, "127.0.0.1", "req-imp-1")
	if err != nil {
		t.Fatalf("InitImportSession (imported must NOT be blocked by max_backup_sets=1!): %v", err)
	}
	if _, err := impSvc.UploadChunk(ctx, sessDup.ID, 1, storage.SHA256Hex(bundleBytes), bytes.NewReader(bundleBytes)); err != nil {
		t.Fatalf("UploadChunk: %v", err)
	}
	afterDup, err := impSvc.CompleteAndValidate(ctx, sessDup.ID, userA, "SuperAdmin", "127.0.0.1", "req-imp-2")
	if err != nil || afterDup.Status != "conflict" || !afterDup.ConflictSameHash {
		t.Fatalf("expected duplicate conflict with same_hash=true, got status=%s same=%v err=%v", afterDup.Status, afterDup.ConflictSameHash, err)
	}
	resolved, err := impSvc.ResolveConflict(ctx, sessDup.ID, "import_as_new_copy", userA, "SuperAdmin", "127.0.0.1", "req-imp-3")
	if err != nil || resolved.Status != "imported" || resolved.ResultBackupID == nil {
		t.Fatalf("ResolveConflict import_as_new_copy failed: %+v err=%v", resolved, err)
	}
	importedBkp, err := repo.GetSystemBackup(ctx, *resolved.ResultBackupID)
	if err != nil || importedBkp.Source != "imported" || importedBkp.ImportedAt == nil {
		t.Fatalf("expected source='imported' with imported_at set, got %+v err=%v", importedBkp, err)
	}
	if !importedBkp.OriginalBackupAt.Truncate(time.Second).Equal(bkp.OriginalBackupAt.Truncate(time.Second)) {
		t.Fatalf("original_backup_at must be preserved: got %v want %v", importedBkp.OriginalBackupAt, bkp.OriginalBackupAt)
	}

	// Browse objects index from imported backup (Tier 1 Import for Browsing — zero SQL!)
	idxItems, idxTotal, err := impSvc.BrowseObjectsIndex(ctx, importedBkp.ID, "", "", "", 1, 20)
	if err != nil || idxTotal != 2 || len(idxItems) != 2 {
		t.Fatalf("expected 2 objects in imported backup index, got total=%d len=%d err=%v", idxTotal, len(idxItems), err)
	}

	// 7. Delete server backup requires exact confirmation code
	if err := sysBkp.DeleteServerBackup(ctx, bkp.ID, "WRONG-CODE", userA, "SuperAdmin", "127.0.0.1", "req-del-bad"); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for wrong confirm code, got %v", err)
	}
	if err := sysBkp.DeleteServerBackup(ctx, bkp.ID, bkp.BackupCode, userA, "SuperAdmin", "127.0.0.1", "req-del-ok"); err != nil {
		t.Fatalf("DeleteServerBackup failed: %v", err)
	}
	// 8. Untrusted TAR security tests: path traversal & symlink MUST be rejected!
	var evilTar bytes.Buffer
	tw := tar.NewWriter(&evilTar)
	_ = tw.WriteHeader(&tar.Header{Name: "../../etc/passwd", Mode: 0644, Size: 4, Typeflag: tar.TypeReg})
	_, _ = tw.Write([]byte("evil"))
	_ = tw.Close()

	evilSess, err := impSvc.InitImportSession(ctx, userA, "SuperAdmin", InitImportRequest{
		Filename: "evil.sfbkp.tar", TotalSizeBytes: int64(evilTar.Len()), ChunkSizeBytes: evilTar.Len(),
	}, "127.0.0.1", "req-evil")
	if err != nil {
		t.Fatalf("init evil import: %v", err)
	}
	_, _ = impSvc.UploadChunk(ctx, evilSess.ID, 1, "", bytes.NewReader(evilTar.Bytes()))
	evilDone, err := impSvc.CompleteAndValidate(ctx, evilSess.ID, userA, "SuperAdmin", "127.0.0.1", "req-evil2")
	if err != nil || evilDone.Status != "failed" || len(evilDone.ValidationErrors) == 0 {
		t.Fatalf("expected traversal TAR to fail validation, got %+v err=%v", evilDone, err)
	}

	// 9. Tamper detection on imported backup
	for _, c := range importedBkp.Components {
		if c.ComponentType == "postgres" {
			_ = mockStore.PutBucketObject(ctx, importedBkp.BackupBucket, c.ObjectKey, "application/octet-stream", bytes.NewReader([]byte("TAMPERED")), 8, nil)
		}
	}
	corrupted, err := sysBkp.VerifyBackupIntegrity(ctx, importedBkp.ID, userA, "SuperAdmin", "127.0.0.1", "req-tamper")
	if err != nil || corrupted.IntegrityStatus != "failed" || corrupted.Status != "corrupted" {
		t.Fatalf("expected tamper detection status=corrupted/failed, got %s/%s err=%v", corrupted.Status, corrupted.IntegrityStatus, err)
	}

	if err := sysBkp.DeleteServerBackup(ctx, importedBkp.ID, importedBkp.BackupCode, userA, "SuperAdmin", "127.0.0.1", "req-del-imported"); err != nil {
		t.Fatalf("delete imported backup before re-import test: %v", err)
	}
	reimport, err := impSvc.InitImportSession(ctx, userA, "SuperAdmin", InitImportRequest{
		Filename:       bkp.BackupCode + ".sfbkp.tar",
		TotalSizeBytes: int64(len(bundleBytes)),
		ChunkSizeBytes: len(bundleBytes),
	}, "127.0.0.1", "req-reimport")
	if err != nil {
		t.Fatalf("initialize re-import after deleting previous copies: %v", err)
	}
	if _, err := impSvc.UploadChunk(ctx, reimport.ID, 1, storage.SHA256Hex(bundleBytes), bytes.NewReader(bundleBytes)); err != nil {
		t.Fatalf("upload re-import bundle: %v", err)
	}
	reimported, err := impSvc.CompleteAndValidate(ctx, reimport.ID, userA, "SuperAdmin", "127.0.0.1", "req-reimport-complete")
	if err != nil || reimported.Status != "imported" {
		t.Fatalf("re-import after all prior copies are soft-deleted should succeed: status=%q errors=%v err=%v", reimported.Status, reimported.ValidationErrors, err)
	}
}

func TestRBAC_StrictPermissionAndSeedMatrix(t *testing.T) {
	pool := testutil.GetTestPool(t)
	ctx := context.Background()

	// Verify migration 100 grants backup.archive.read ONLY to 'ketua' (NOT wakil_ketua, bendahara, sekretaris)
	var positions []string
	rows, err := pool.Raw().QueryContext(ctx, `
		SELECT pp.position
		FROM position_permissions pp
		JOIN permission_types pt ON pt.id = pp.permission_id
		WHERE pt.code = 'backup.archive.read'
		ORDER BY pp.position
	`)
	if err != nil {
		t.Fatalf("query position_permissions: %v", err)
	}
	for rows.Next() {
		var p string
		_ = rows.Scan(&p)
		positions = append(positions, p)
	}
	rows.Close()
	if len(positions) != 1 || positions[0] != "ketua" {
		t.Fatalf("expected ONLY 'ketua' to hold backup.archive.read, got %v", positions)
	}

	// Verify RequireStrictPermission blocks role-only users (ac.Jabatan == "")
	called := false
	mw := auth.RequireStrictPermission(pool, "backup.archive.read")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/backup/archives", nil)
	ctxWithRoleOnly := context.WithValue(req.Context(), auth.AuthContextKey, &auth.AuthContext{
		UserID:     uuid.NewString(),
		RTID:       uuid.NewString(),
		TenantRole: auth.RolePengurus,
		Jabatan:    "", // role-only must be rejected!
	})
	rr := httptest.NewRecorder()
	mw.ServeHTTP(rr, req.WithContext(ctxWithRoleOnly))
	if called || rr.Code != http.StatusForbidden {
		t.Fatalf("RequireStrictPermission MUST reject role-only user with 403, got code=%d called=%v", rr.Code, called)
	}

	// Verify JSON error body is structured cleanly
	var errResp map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &errResp); err != nil {
		t.Fatalf("expected JSON error response: %v", err)
	}
}
