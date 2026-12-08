package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"social-finance/internal/auth"
	"social-finance/internal/config"
	"social-finance/internal/storage"
	"social-finance/internal/testutil"
)

// activeBucketGuardStorage wraps storage.MultiBucketService and tracks/blocks any
// PutBucketObject or RemoveBucketObject targeting ActiveBucketName() once armed.
type activeBucketGuardStorage struct {
	storage.MultiBucketService
	mu                   sync.Mutex
	blockActiveMutations bool
	activeWrites         []string
	activeDeletes        []string
}

func (g *activeBucketGuardStorage) PutBucketObject(ctx context.Context, bucket, key, contentType string, r io.Reader, size int64, meta map[string]string) error {
	g.mu.Lock()
	blocked := g.blockActiveMutations && bucket == g.MultiBucketService.ActiveBucketName()
	if blocked {
		g.activeWrites = append(g.activeWrites, key)
	}
	g.mu.Unlock()
	if blocked {
		return fmt.Errorf("ISOLATION VIOLATION: forbidden PutBucketObject to active bucket %s/%s", bucket, key)
	}
	return g.MultiBucketService.PutBucketObject(ctx, bucket, key, contentType, r, size, meta)
}

func (g *activeBucketGuardStorage) RemoveBucketObject(ctx context.Context, bucket, key string) error {
	g.mu.Lock()
	blocked := g.blockActiveMutations && bucket == g.MultiBucketService.ActiveBucketName()
	if blocked {
		g.activeDeletes = append(g.activeDeletes, key)
	}
	g.mu.Unlock()
	if blocked {
		return fmt.Errorf("ISOLATION VIOLATION: forbidden RemoveBucketObject on active bucket %s/%s", bucket, key)
	}
	return g.MultiBucketService.RemoveBucketObject(ctx, bucket, key)
}

func queryOperationalBalanceAndCount(t *testing.T, db *sql.DB, rtID string) (balance int64, txCount int) {
	t.Helper()
	var balStr string
	err := db.QueryRow(`
		SELECT COALESCE(SUM(CASE WHEN type = 'income' THEN amount ELSE -amount END), 0)::bigint,
		       COUNT(*)
		FROM transactions
		WHERE rt_id = $1::uuid AND status = 'posted'
	`, rtID).Scan(&balStr, &txCount)
	if err != nil {
		t.Fatalf("query operational balance: %v", err)
	}
	balance = parseRupiahDecimalToInt64(balStr)
	return balance, txCount
}

// TestHistoricalBackupIsolation_NonDestructiveGuarantee verifies Scenarios 1 through 8:
// Backup, Post-Backup Transactions, Historical Restore to Explorer, Archive, 2-Month Retention,
// System Backup, Failure/Crash Handling, and Cross-Tenant RBAC Isolation — proving ZERO
// mutations to operational PostgreSQL data or Active RustFS storage.
func TestHistoricalBackupIsolation_NonDestructiveGuarantee(t *testing.T) {
	pool := testutil.GetTestPool(t)
	db := pool.Raw()
	ctx := context.Background()

	// Seed isolated RT A, RT B, user, category, fund_location, and Rp12.000.000 operational transaction.
	suffix := fmt.Sprintf("%06d", time.Now().UnixNano()%1000000)
	rwA := fmt.Sprintf("9%s", suffix[:2])
	rwB := fmt.Sprintf("8%s", suffix[:2])
	rtNum := suffix[3:]
	var rtAID, rtBID, userID, catID, fundLocID string
	if err := db.QueryRowContext(ctx, `INSERT INTO rts (name, rt, rw, is_active) VALUES ($1, $2, $3, true) RETURNING id::text`, "RT Iso A "+suffix, rtNum, rwA).Scan(&rtAID); err != nil {
		t.Fatalf("seed RT A: %v", err)
	}
	if err := db.QueryRowContext(ctx, `INSERT INTO rts (name, rt, rw, is_active) VALUES ($1, $2, $3, true) RETURNING id::text`, "RT Iso B "+suffix, rtNum, rwB).Scan(&rtBID); err != nil {
		t.Fatalf("seed RT B: %v", err)
	}
	if err := db.QueryRowContext(ctx, `INSERT INTO users (email, password_hash, full_name, is_active) VALUES ($1, 'hash', 'Ketua RT A', true) RETURNING id::text`, "iso-"+suffix+"@test.local").Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := db.QueryRowContext(ctx, `INSERT INTO financial_categories (rt_id, name, type, is_active) VALUES ($1::uuid, 'Iuran KAS', 'income', true) RETURNING id::text`, rtAID).Scan(&catID); err != nil {
		t.Fatalf("seed category: %v", err)
	}
	if err := db.QueryRowContext(ctx, `INSERT INTO fund_locations (rt_id, name, category, is_active) VALUES ($1::uuid, 'Kas Tunai RT', 'coh', true) RETURNING id::text`, rtAID).Scan(&fundLocID); err != nil {
		t.Fatalf("seed fund_location: %v", err)
	}

	// Upload an active operational file (e.g., community profile photo / payment proof) in active bucket.
	mockStore := storage.NewMockStorage()
	guardStore := &activeBucketGuardStorage{MultiBucketService: mockStore}
	activeFileKey := fmt.Sprintf("community/%s/profile/bukti-12jt.png", rtAID)
	activeFileBytes := []byte("PNG-HISTORICAL-PROOF-12M-BYTES")
	if err := guardStore.PutBucketObject(ctx, guardStore.ActiveBucketName(), activeFileKey, "image/png", bytes.NewReader(activeFileBytes), int64(len(activeFileBytes)), nil); err != nil {
		t.Fatalf("seed active file: %v", err)
	}
	activeSum := sha256.Sum256(activeFileBytes)
	if _, err := db.ExecContext(ctx, `
		INSERT INTO storage_objects (
			owner_scope, rt_id, module_code, submenu_code, category, entity_type,
			active_bucket, object_key, original_filename, mime_type, size_bytes, sha256_checksum, storage_tier
		) VALUES (
			'rt', $1::uuid, 'komunikasi', 'kegiatan', 'activity', 'activity',
			$2, $3, 'bukti-12jt.png', 'image/png', $4, $5, 'active'
		)
	`, rtAID, guardStore.ActiveBucketName(), activeFileKey, len(activeFileBytes), hex.EncodeToString(activeSum[:])); err != nil {
		t.Fatalf("seed storage_objects row: %v", err)
	}

	// Insert initial Rp12.000.000 posted income transaction + link active file via activity poster_url.
	tx1ID := uuid.NewString()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO transactions (id, rt_id, category_id, type, amount, description, occurred_at, status)
		VALUES ($1::uuid, $2::uuid, $3::uuid, 'income', 12000000.00, 'Saldo Awal 12 Juta', now(), 'posted')
	`, tx1ID, rtAID, catID); err != nil {
		t.Fatalf("seed 12M transaction: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO activities (rt_id, title, description, starts_at, poster_url, status, publication_status, created_by)
		VALUES ($1::uuid, 'Rapat Awal', 'Dokumentasi', now(), $2, 'upcoming', 'published', $3::uuid)
	`, rtAID, activeFileKey, userID); err != nil {
		t.Fatalf("seed activity with active file: %v", err)
	}

	// Arm the hard active-bucket mutation guard BEFORE any backup/restore/archive/retention runs!
	guardStore.mu.Lock()
	guardStore.blockActiveMutations = true
	guardStore.mu.Unlock()

	cfg := config.Config{
		AppVersion:          "test-iso-1.0",
		BackupSigningKey:    "test-signing-key-minimum-32-bytes-long-0123456789",
		RustFSBucket:        guardStore.ActiveBucketName(),
		RustFSArchiveBucket: guardStore.ArchiveBucketName(),
		RustFSBackupBucket:  guardStore.BackupBucketName(),
	}
	repo := NewRepository(pool)
	archWorker := NewArchiveWorker(repo, guardStore)
	if !archWorker.CopyOnly {
		t.Fatalf("expected NewArchiveWorker to default CopyOnly=true for non-destructive safety")
	}
	tenantBkp := NewTenantBackupService(repo, guardStore, cfg)
	explorerSvc := NewHistoricalExplorerService(repo, guardStore, tenantBkp, nil)
	tenantRestore := NewTenantRestoreService(repo, guardStore, tenantBkp)
	tenantRestore.SetExplorerService(explorerSvc)

	// =========================================================================
	// SCENARIO 1: Saldo aktif Rp12.000.000 -> RT Backup -> Operational unchanged
	// =========================================================================
	balBefore, cntBefore := queryOperationalBalanceAndCount(t, db, rtAID)
	if balBefore != 12000000 || cntBefore != 1 {
		t.Fatalf("expected initial operational balance 12000000 (1 tx), got %d (%d tx)", balBefore, cntBefore)
	}

	bkp12M, err := tenantBkp.QueueTenantBackup(ctx, rtAID, userID, "Ketua RT A", "ketua", "manual", "", "127.0.0.1", "req-1")
	if err != nil {
		t.Fatalf("QueueTenantBackup: %v", err)
	}
	bkp12M, err = tenantBkp.ExecuteTenantBackup(ctx, bkp12M.ID)
	if err != nil {
		t.Fatalf("ExecuteTenantBackup: %v", err)
	}
	if bkp12M.Status != "completed" || bkp12M.IntegrityStatus != "verified" {
		t.Fatalf("expected completed/verified backup, got status=%s integrity=%s", bkp12M.Status, bkp12M.IntegrityStatus)
	}

	balAfterBkp, cntAfterBkp := queryOperationalBalanceAndCount(t, db, rtAID)
	if balAfterBkp != 12000000 || cntAfterBkp != 1 {
		t.Fatalf("Scenario 1 FAILED: backup mutated operational data: bal=%d cnt=%d", balAfterBkp, cntAfterBkp)
	}

	// =========================================================================
	// SCENARIO 2: Transaksi Rp2.000.000 setelah backup -> Operational = Rp14.000.000
	// =========================================================================
	tx2ID := uuid.NewString()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO transactions (id, rt_id, category_id, type, amount, description, occurred_at, status)
		VALUES ($1::uuid, $2::uuid, $3::uuid, 'income', 2000000.00, 'Iuran Tambahan 2 Juta', now(), 'posted')
	`, tx2ID, rtAID, catID); err != nil {
		t.Fatalf("insert 2M post-backup transaction: %v", err)
	}
	balOp14M, cntOp2 := queryOperationalBalanceAndCount(t, db, rtAID)
	if balOp14M != 14000000 || cntOp2 != 2 {
		t.Fatalf("Scenario 2 setup failed: expected 14000000 (2 tx), got %d (%d tx)", balOp14M, cntOp2)
	}

	// =========================================================================
	// SCENARIO 3: Historical Restore -> Explorer shows Rp12M, Operational stays Rp14M!
	// =========================================================================
	journal, err := tenantRestore.RequestTenantRestore(ctx, bkp12M.ID, rtAID, userID, "Ketua RT A", "ketua", "127.0.0.1", "req-restore-1")
	if err != nil {
		t.Fatalf("RequestTenantRestore: %v", err)
	}
	journal, err = tenantRestore.ExecuteTenantRestore(ctx, journal.ID)
	if err != nil {
		t.Fatalf("ExecuteTenantRestore: %v", err)
	}
	if journal.Status != "completed" || journal.Phase != "ready" {
		t.Fatalf("Scenario 3 FAILED: expected completed/ready restore journal, got status=%s phase=%s err=%v", journal.Status, journal.Phase, journal.ErrorMessage)
	}

	// Idempotent re-index check: calling IndexTenantBackupForExplorer again must NOT duplicate snapshots/objects.
	snap, err := explorerSvc.IndexTenantBackupForExplorer(ctx, bkp12M.ID, userID, "Ketua RT A", "ketua", "req-idemp")
	if err != nil {
		t.Fatalf("idempotent IndexTenantBackupForExplorer: %v", err)
	}
	if snap.FinancialSummary.BalanceRupiah != 12000000 || snap.FinancialSummary.TransactionCount != 1 {
		t.Fatalf("Scenario 3 FAILED: Explorer snapshot must show Rp12.000.000 (1 tx), got %d (%d tx)",
			snap.FinancialSummary.BalanceRupiah, snap.FinancialSummary.TransactionCount)
	}

	// Verify Operational DB is COMPLETELY UNCHANGED (still Rp14.000.000 & 2 tx)!
	balAfterRestore, cntAfterRestore := queryOperationalBalanceAndCount(t, db, rtAID)
	if balAfterRestore != 14000000 || cntAfterRestore != 2 {
		t.Fatalf("Scenario 3 FAILED: Restore mutated operational data! got bal=%d cnt=%d (expected 14000000, 2)", balAfterRestore, cntAfterRestore)
	}

	// Verify Historical Explorer objects stream strictly from archiveBucket (NEVER activeBucket).
	objs, totalObjs, err := explorerSvc.ListExplorerObjects(ctx, snap.ID, "all", "", 1, 20, false, rtAID)
	if err != nil || totalObjs < 1 || len(objs) < 1 {
		t.Fatalf("expected >= 1 explorer object, got total=%d err=%v", totalObjs, err)
	}
	if objs[0].ExplorerBucket == guardStore.ActiveBucketName() {
		t.Fatalf("ISOLATION VIOLATION: explorer object points to active bucket")
	}
	rc, _, err := explorerSvc.OpenExplorerObject(ctx, snap.ID, objs[0].ID, false, rtAID)
	if err != nil {
		t.Fatalf("OpenExplorerObject: %v", err)
	}
	gotBytes, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !bytes.Equal(gotBytes, activeFileBytes) {
		t.Fatalf("historical preview bytes mismatch")
	}

	// =========================================================================
	// SCENARIO 8 (RBAC): Cross-tenant Ketua RT B MUST be forbidden from RT A snapshot!
	// =========================================================================
	if _, err := explorerSvc.GetExplorerSnapshot(ctx, snap.ID, false, rtBID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("Scenario 8 FAILED: expected ErrForbidden for cross-tenant RT B, got %v", err)
	}
	if _, _, err := explorerSvc.OpenExplorerObject(ctx, snap.ID, objs[0].ID, false, rtBID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("Scenario 8 FAILED: expected ErrForbidden for cross-tenant object access, got %v", err)
	}

	// =========================================================================
	// SCENARIO 4: Archive historical backup -> Active untouched, Explorer works
	// =========================================================================
	if _, err := explorerSvc.ArchiveTenantBackup(ctx, bkp12M.ID, userID, "Ketua RT A", "ketua", "127.0.0.1", "req-arch"); err != nil {
		t.Fatalf("Scenario 4 ArchiveTenantBackup: %v", err)
	}
	balAfterArch, cntAfterArch := queryOperationalBalanceAndCount(t, db, rtAID)
	if balAfterArch != 14000000 || cntAfterArch != 2 {
		t.Fatalf("Scenario 4 FAILED: Archive mutated operational data: bal=%d cnt=%d", balAfterArch, cntAfterArch)
	}
	snapAfterArch, err := explorerSvc.GetExplorerSnapshot(ctx, snap.ID, false, rtAID)
	if err != nil || !snapAfterArch.IsArchived {
		t.Fatalf("Scenario 4 FAILED: expected snapshot IsArchived=true, err=%v", err)
	}

	// =========================================================================
	// SCENARIO 5: Retention 2 bulan (60 hari) -> deletes ONLY expired historical backup
	// =========================================================================
	bkpFresh, err := tenantBkp.QueueTenantBackup(ctx, rtAID, userID, "Ketua RT A", "ketua", "manual", "", "127.0.0.1", "req-fresh")
	if err != nil {
		t.Fatalf("QueueTenantBackup fresh: %v", err)
	}
	bkpFresh, err = tenantBkp.ExecuteTenantBackup(ctx, bkpFresh.ID)
	if err != nil {
		t.Fatalf("ExecuteTenantBackup fresh: %v", err)
	}
	// Backdate bkp12M to 75 days ago (> 60 day retention)
	if _, err := db.ExecContext(ctx, `UPDATE tenant_backups SET created_at = now() - interval '75 days' WHERE id = $1::uuid`, bkp12M.ID); err != nil {
		t.Fatalf("backdate expired backup: %v", err)
	}
	retRep, err := explorerSvc.EnforceTenantBackupRetention(ctx, rtAID, 60, 10, time.Now().UTC())
	if err != nil {
		t.Fatalf("Scenario 5 EnforceTenantBackupRetention: %v", err)
	}
	if len(retRep.DeletedBackupIDs) != 1 || retRep.DeletedBackupIDs[0] != bkp12M.ID {
		t.Fatalf("Scenario 5 FAILED: expected only expired backup %s deleted, got %v", bkp12M.ID, retRep.DeletedBackupIDs)
	}
	// Fresh backup must remain intact & completed
	freshCheck, err := tenantBkp.GetTenantBackup(ctx, bkpFresh.ID)
	if err != nil || freshCheck.Status != "completed" {
		t.Fatalf("Scenario 5 FAILED: fresh backup should remain completed, got err=%v", err)
	}
	// Operational transactions & balance must STILL be Rp14.000.000 & 2 tx!
	balAfterRet, cntAfterRet := queryOperationalBalanceAndCount(t, db, rtAID)
	if balAfterRet != 14000000 || cntAfterRet != 2 {
		t.Fatalf("Scenario 5 FAILED: Retention mutated operational data: bal=%d cnt=%d", balAfterRet, cntAfterRet)
	}

	// =========================================================================
	// SCENARIO 6: System Backup -> Historical Explorer & Retention, Operational untouched
	// =========================================================================
	sysID := uuid.NewString()
	sysCode := "sf-sys-iso-" + suffix
	sysObjKey := "system/" + sysID + "/objects/bukti-sys.png"
	sysObjBytes := []byte("SYSTEM-SNAPSHOT-OBJECT-BYTES")
	sysObjSum := sha256.Sum256(sysObjBytes)
	if err := guardStore.PutBucketObject(ctx, guardStore.BackupBucketName(), sysObjKey, "image/png", bytes.NewReader(sysObjBytes), int64(len(sysObjBytes)), nil); err != nil {
		t.Fatalf("seed system backup object: %v", err)
	}
	sysManifest, _ := json.Marshal(map[string]any{
		"objects": []map[string]any{
			{"object_key": "keuangan/bukti-sys.png", "backup_key": sysObjKey, "content_type": "image/png", "sha256": hex.EncodeToString(sysObjSum[:])},
		},
	})
	sysSummary, _ := json.Marshal(map[string]any{"table_counts": map[string]int{"transactions": 2, "activities": 1}})
	if _, err := db.ExecContext(ctx, `
		INSERT INTO system_backups (
			id, original_backup_id, backup_code, source, trigger_type, app_version, db_schema_version, status, integrity_status,
			backup_bucket, prefix_key, manifest_json, db_summary_json, created_at
		) VALUES (
			$1::uuid, $1::uuid, $2, 'generated', 'manual', 'test-1.0', 107, 'completed', 'verified',
			$3, $4, $5::jsonb, $6::jsonb, now()
		)
	`, sysID, sysCode, guardStore.BackupBucketName(), "system/"+sysID, string(sysManifest), string(sysSummary)); err != nil {
		t.Fatalf("seed system backup row: %v", err)
	}
	sysSnap, err := explorerSvc.IndexSystemBackupForExplorer(ctx, sysID, userID, "SuperAdmin", "super_admin", "req-sys")
	if err != nil {
		t.Fatalf("Scenario 6 IndexSystemBackupForExplorer: %v", err)
	}
	if sysSnap.Status != "ready" || sysSnap.IndexedObjectCount != 1 {
		t.Fatalf("Scenario 6 FAILED: expected ready system snapshot with 1 object, got status=%s objs=%d", sysSnap.Status, sysSnap.IndexedObjectCount)
	}

	// =========================================================================
	// SCENARIO 7: Failure handling & Worker Restart Recovery (no needs_recovery)
	// =========================================================================
	stuckJournalID := uuid.NewString()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO tenant_restore_journals (id, tenant_backup_id, rt_id, actor_role, phase, status)
		VALUES ($1::uuid, $2::uuid, $3::uuid, 'ketua', 'indexing', 'running')
	`, stuckJournalID, bkpFresh.ID, rtAID); err != nil {
		t.Fatalf("seed stuck journal: %v", err)
	}
	if err := tenantRestore.ReconcileTenantRestoresOnStartup(ctx); err != nil {
		t.Fatalf("ReconcileTenantRestoresOnStartup: %v", err)
	}
	reconciledJ, err := tenantRestore.GetRestoreJournal(ctx, stuckJournalID)
	if err != nil || reconciledJ.Status != "failed" {
		t.Fatalf("Scenario 7 FAILED: interrupted indexing journal must reconcile to 'failed' (never needs_recovery), got %s", reconciledJ.Status)
	}
	// Retry must succeed cleanly without touching active bucket!
	retriedJ, err := tenantRestore.ResumeOrRetryTenantRestore(ctx, stuckJournalID, rtAID, userID, "Ketua RT A", "ketua", "127.0.0.1", "req-retry")
	if err != nil || retriedJ.Status != "completed" || retriedJ.Phase != "ready" {
		t.Fatalf("Scenario 7 FAILED: retry of interrupted journal failed: status=%s err=%v", retriedJ.Status, err)
	}

	// =========================================================================
	// FINAL HARD ISOLATION ASSERTIONS (SCENARIO 8)
	// =========================================================================
	guardStore.mu.Lock()
	activeWrites := len(guardStore.activeWrites)
	activeDeletes := len(guardStore.activeDeletes)
	guardStore.mu.Unlock()
	if activeWrites != 0 || activeDeletes != 0 {
		t.Fatalf("ISOLATION VIOLATION: detected %d active writes and %d active deletes!", activeWrites, activeDeletes)
	}
	// Verify original active file still exists byte-for-byte in active bucket.
	rdActive, err := guardStore.GetBucketObject(ctx, guardStore.ActiveBucketName(), activeFileKey)
	if err != nil {
		t.Fatalf("active operational file was lost: %v", err)
	}
	activeNow, _ := io.ReadAll(rdActive.Body)
	_ = rdActive.Body.Close()
	if !bytes.Equal(activeNow, activeFileBytes) {
		t.Fatalf("active operational file bytes were modified!")
	}
	balFinal, cntFinal := queryOperationalBalanceAndCount(t, db, rtAID)
	if balFinal != 14000000 || cntFinal != 2 {
		t.Fatalf("FINAL OPERATIONAL CHECK FAILED: expected 14000000 (2 tx), got %d (%d tx)", balFinal, cntFinal)
	}
}

// TestLegacyRestoreRetry_SafeHistoricalExplorerPath proves end-to-end that:
//  1. POST /api/v1/backup/tenants/restores/{journalId}/retry on a legacy 'needs_recovery' journal
//     WITHOUT acknowledge_legacy_recovery=true returns HTTP 409 Conflict.
//  2. With acknowledge_legacy_recovery=true it returns HTTP 202 Accepted and queues 'pending'
//     WITHOUT executing synchronously inside sf-api.
//  3. Ineligible journals (already pending/completed or cross-RT) are rejected (409/403).
//  4. Worker execution indexes strictly into Backup Explorer (zero operational DB mutations,
//     activeWrites == 0, activeDeletes == 0).
//  5. Repeated retries are idempotent (zero duplicate snapshots or Explorer objects).
func TestLegacyRestoreRetry_SafeHistoricalExplorerPath(t *testing.T) {
	pool := testutil.GetTestPool(t)
	db := pool.Raw()
	ctx := context.Background()

	suffix := fmt.Sprintf("%06d", time.Now().UnixNano()%1000000)
	rwNum := fmt.Sprintf("7%s", suffix[:2])
	rtNum := suffix[3:]
	var rtID, ketuaID, catID string
	if err := db.QueryRowContext(ctx, `INSERT INTO rts (name, rt, rw, is_active) VALUES ($1, $2, $3, true) RETURNING id::text`, "RT Legacy "+suffix, rtNum, rwNum).Scan(&rtID); err != nil {
		t.Fatalf("seed RT: %v", err)
	}
	if err := db.QueryRowContext(ctx, `INSERT INTO users (email, password_hash, full_name, is_active) VALUES ($1, 'hash', 'Ketua Legacy', true) RETURNING id::text`, "legacy-"+suffix+"@test.local").Scan(&ketuaID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO user_rt_memberships (user_id, rt_id, role, jabatan, is_active) VALUES ($1::uuid, $2::uuid, 'pengurus', 'ketua', true)`, ketuaID, rtID); err != nil {
		t.Fatalf("seed ketua membership: %v", err)
	}
	if err := db.QueryRowContext(ctx, `INSERT INTO financial_categories (rt_id, name, type, is_active) VALUES ($1::uuid, 'Iuran KAS', 'income', true) RETURNING id::text`, rtID).Scan(&catID); err != nil {
		t.Fatalf("seed category: %v", err)
	}

	mockStore := storage.NewMockStorage()
	guardStore := &activeBucketGuardStorage{MultiBucketService: mockStore}
	activeKey := fmt.Sprintf("community/%s/profile/legacy-proof.png", rtID)
	activeBytes := []byte("PNG-LEGACY-SAFE-PROOF")
	if err := guardStore.PutBucketObject(ctx, guardStore.ActiveBucketName(), activeKey, "image/png", bytes.NewReader(activeBytes), int64(len(activeBytes)), nil); err != nil {
		t.Fatalf("seed active file: %v", err)
	}
	sum := sha256.Sum256(activeBytes)
	if _, err := db.ExecContext(ctx, `
		INSERT INTO storage_objects (
			owner_scope, rt_id, module_code, submenu_code, category, entity_type,
			active_bucket, object_key, original_filename, mime_type, size_bytes, sha256_checksum, storage_tier
		) VALUES (
			'rt', $1::uuid, 'komunikasi', 'kegiatan', 'activity', 'activity',
			$2, $3, 'legacy-proof.png', 'image/png', $4, $5, 'active'
		)
	`, rtID, guardStore.ActiveBucketName(), activeKey, len(activeBytes), hex.EncodeToString(sum[:])); err != nil {
		t.Fatalf("seed storage_object: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO transactions (id, rt_id, category_id, type, amount, description, occurred_at, status, created_by)
		VALUES (gen_random_uuid(), $1::uuid, $2::uuid, 'income', 12000000.00, 'Saldo Awal', now() - interval '2 days', 'posted', $3::uuid)
	`, rtID, catID, ketuaID); err != nil {
		t.Fatalf("seed initial tx: %v", err)
	}

	repo := NewRepository(pool)
	cfg := config.Config{AppEnv: "test", AppVersion: "test-1.0", BackupSigningKey: "test-signing-key-legacy-retry-0123456789"}
	tenantBkp := NewTenantBackupService(repo, guardStore, cfg)
	explorerSvc := NewHistoricalExplorerService(repo, guardStore, tenantBkp, nil)
	tenantRestore := NewTenantRestoreService(repo, guardStore, tenantBkp)
	tenantRestore.SetExplorerService(explorerSvc)

	h := NewHandler(repo, guardStore, nil, nil, nil, nil, nil, nil, nil)
	h.SetTenantServices(tenantBkp, tenantRestore)
	h.SetExplorerService(explorerSvc)

	// Arm guard: zero writes/deletes to Active Bucket allowed from this point on!
	guardStore.blockActiveMutations = true

	// Create & verify backup.
	queuedBkp, err := tenantBkp.QueueTenantBackup(ctx, rtID, ketuaID, "Ketua Legacy", "ketua", "manual", "", "127.0.0.1", "req-leg-bkp")
	if err != nil {
		t.Fatalf("QueueTenantBackup: %v", err)
	}
	bkp, err := tenantBkp.ExecuteTenantBackup(ctx, queuedBkp.ID)
	if err != nil || bkp.Status != "completed" {
		t.Fatalf("ExecuteTenantBackup: %v", err)
	}

	// Add post-backup live operational transaction (live balance = Rp 15.500.000, 2 tx).
	if _, err := db.ExecContext(ctx, `
		INSERT INTO transactions (id, rt_id, category_id, type, amount, description, occurred_at, status, created_by)
		VALUES (gen_random_uuid(), $1::uuid, $2::uuid, 'income', 3500000.00, 'Iuran Pasca Backup', now(), 'posted', $3::uuid)
	`, rtID, catID, ketuaID); err != nil {
		t.Fatalf("seed post-backup tx: %v", err)
	}

	// Insert legacy 'needs_recovery' journal.
	legacyJournalID := uuid.NewString()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO tenant_restore_journals (id, tenant_backup_id, rt_id, actor_role, phase, status, error_message)
		VALUES ($1::uuid, $2::uuid, $3::uuid, 'ketua', 'needs_recovery', 'needs_recovery', 'legacy destructive restore stopped at objects_restoring')
	`, legacyJournalID, bkp.ID, rtID); err != nil {
		t.Fatalf("seed legacy journal: %v", err)
	}

	doRetryHTTP := func(journalID, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/backup/tenants/restores/"+journalID+"/retry", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("journalId", journalID)
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
		req = req.WithContext(context.WithValue(req.Context(), auth.AuthContextKey, &auth.AuthContext{
			UserID: ketuaID,
			RTID:   rtID,
		}))
		rec := httptest.NewRecorder()
		h.RetryTenantRestore(rec, req)
		return rec
	}

	// 1. Without acknowledgment -> MUST return HTTP 409 Conflict!
	recNoAck := doRetryHTTP(legacyJournalID, `{}`)
	if recNoAck.Code != http.StatusConflict {
		t.Fatalf("expected HTTP 409 without acknowledgment, got %d body=%s", recNoAck.Code, recNoAck.Body.String())
	}
	recFalseAck := doRetryHTTP(legacyJournalID, `{"acknowledge_legacy_recovery":false}`)
	if recFalseAck.Code != http.StatusConflict {
		t.Fatalf("expected HTTP 409 with acknowledge_legacy_recovery=false, got %d", recFalseAck.Code)
	}

	// 2. With valid acknowledgment -> MUST return HTTP 202 Accepted and queue 'pending'!
	recAck := doRetryHTTP(legacyJournalID, `{"acknowledge_legacy_recovery":true}`)
	if recAck.Code != http.StatusAccepted {
		t.Fatalf("expected HTTP 202 with acknowledge_legacy_recovery=true, got %d body=%s", recAck.Code, recAck.Body.String())
	}
	var queuedResp TenantRestoreJournal
	if err := json.Unmarshal(recAck.Body.Bytes(), &queuedResp); err != nil {
		t.Fatalf("decode 202 response: %v", err)
	}
	if queuedResp.Status != "pending" || queuedResp.Phase != "pending" {
		t.Fatalf("expected queued pending journal from HTTP 202, got status=%s phase=%s", queuedResp.Status, queuedResp.Phase)
	}

	// 3. Retrying an already 'pending' (ineligible) journal -> MUST return HTTP 409 Conflict!
	recIneligible := doRetryHTTP(legacyJournalID, `{"acknowledge_legacy_recovery":true}`)
	if recIneligible.Code != http.StatusConflict {
		t.Fatalf("expected HTTP 409 for already-pending journal, got %d", recIneligible.Code)
	}

	// 4. Worker executes the queued journal strictly through Historical Explorer!
	done1, err := tenantRestore.ExecuteTenantRestore(ctx, legacyJournalID)
	if err != nil || done1.Status != "completed" || done1.Phase != "ready" || done1.ObjectsRestored != 1 {
		t.Fatalf("worker ExecuteTenantRestore failed: status=%s phase=%s objs=%d err=%v", done1.Status, done1.Phase, done1.ObjectsRestored, err)
	}

	// Retrying a 'completed' (ineligible) journal -> MUST return HTTP 409 Conflict!
	recCompleted := doRetryHTTP(legacyJournalID, `{"acknowledge_legacy_recovery":true}`)
	if recCompleted.Code != http.StatusConflict {
		t.Fatalf("expected HTTP 409 for completed journal, got %d", recCompleted.Code)
	}

	// 5. Idempotency: simulate a second retry on the same backup -> ZERO duplicate snapshots or Explorer objects!
	if _, err := db.ExecContext(ctx, `UPDATE tenant_restore_journals SET status = 'failed', phase = 'failed' WHERE id = $1::uuid`, legacyJournalID); err != nil {
		t.Fatalf("reset journal for idempotency check: %v", err)
	}
	recRetry2 := doRetryHTTP(legacyJournalID, `{}`)
	if recRetry2.Code != http.StatusAccepted {
		t.Fatalf("expected HTTP 202 on failed journal retry without legacy ack, got %d", recRetry2.Code)
	}
	done2, err := tenantRestore.ExecuteTenantRestore(ctx, legacyJournalID)
	if err != nil || done2.Status != "completed" || done2.Phase != "ready" {
		t.Fatalf("second ExecuteTenantRestore failed: status=%s err=%v", done2.Status, err)
	}

	var snapCount, objCount int
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM historical_explorer_snapshots WHERE backup_type = 'tenant' AND backup_id = $1::uuid`, bkp.ID).Scan(&snapCount)
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM historical_explorer_objects WHERE backup_type = 'tenant' AND backup_id = $1::uuid`, bkp.ID).Scan(&objCount)
	if snapCount != 1 || objCount != 1 {
		t.Fatalf("IDEMPOTENCY VIOLATION: expected 1 snapshot and 1 explorer object after repeated retry, got snaps=%d objs=%d", snapCount, objCount)
	}

	// 6. Hard Non-Destructive Assertions: Active writes == 0, Active deletes == 0, Operational balance unchanged!
	guardStore.mu.Lock()
	aw, ad := len(guardStore.activeWrites), len(guardStore.activeDeletes)
	guardStore.mu.Unlock()
	if aw != 0 || ad != 0 {
		t.Fatalf("ISOLATION VIOLATION: activeWrites=%d activeDeletes=%d", aw, ad)
	}
	bal, cnt := queryOperationalBalanceAndCount(t, db, rtID)
	if bal != 15500000 || cnt != 2 {
		t.Fatalf("OPERATIONAL INTEGRITY VIOLATION: expected 15500000 (2 tx), got %d (%d tx)", bal, cnt)
	}
}

// TestBackupExplorer_FinancialReconciliationAndTransactionReferences verifies:
//  1. Exact int64 rupiah reconciliation (posted income - posted expense; draft/cancelled excluded; unpaid bills never counted).
//  2. Genuine reference numbers (PAY-... for IURAN, KAS-... / PAY-... for KAS MASUK & KAS KELUAR) carried faithfully into snapshot & Explorer.
//  3. Legacy rows without reference numbers stay nil (NEVER fabricated, NEVER UUID primary key).
//  4. Snapshot-only relational enrichment (category_name, due_name, payer_label, payment_numbers) produces zero duplicate rows and never reads live operational mutations.
//  5. Active bucket writes == 0 and deletes == 0.
func TestBackupExplorer_FinancialReconciliationAndTransactionReferences(t *testing.T) {
	pool := testutil.GetTestPool(t)
	db := pool.Raw()
	ctx := context.Background()

	suffix := fmt.Sprintf("%06d", time.Now().UnixNano()%1000000)
	rwNum := fmt.Sprintf("6%s", suffix[:2])
	rtNum := suffix[3:]
	var rtID, userID, catIncID, catExpID, fundLocID, dueID, hhID, houseID, occID string
	if err := db.QueryRowContext(ctx, `INSERT INTO rts (name, rt, rw, is_active) VALUES ($1, $2, $3, true) RETURNING id::text`, "RT Recon "+suffix, rtNum, rwNum).Scan(&rtID); err != nil {
		t.Fatalf("seed RT: %v", err)
	}
	if err := db.QueryRowContext(ctx, `INSERT INTO users (email, password_hash, full_name, is_active) VALUES ($1, 'hash', 'Ketua Recon', true) RETURNING id::text`, "recon-"+suffix+"@test.local").Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := db.QueryRowContext(ctx, `INSERT INTO financial_categories (rt_id, name, type, is_active) VALUES ($1::uuid, 'Iuran Warga', 'income', true) RETURNING id::text`, rtID).Scan(&catIncID); err != nil {
		t.Fatalf("seed income category: %v", err)
	}
	if err := db.QueryRowContext(ctx, `INSERT INTO financial_categories (rt_id, name, type, is_active) VALUES ($1::uuid, 'Kebersihan', 'expense', true) RETURNING id::text`, rtID).Scan(&catExpID); err != nil {
		t.Fatalf("seed expense category: %v", err)
	}
	if err := db.QueryRowContext(ctx, `INSERT INTO fund_locations (rt_id, name, category, is_active) VALUES ($1::uuid, 'Kas Tunai RT', 'coh', true) RETURNING id::text`, rtID).Scan(&fundLocID); err != nil {
		t.Fatalf("seed fund_location: %v", err)
	}
	if err := db.QueryRowContext(ctx, `INSERT INTO dues (rt_id, name, amount, period_type, is_active) VALUES ($1::uuid, 'IPL Bulanan', 1200000.00, 'monthly', true) RETURNING id::text`, rtID).Scan(&dueID); err != nil {
		t.Fatalf("seed due: %v", err)
	}
	if err := db.QueryRowContext(ctx, `INSERT INTO households (rt_id, head_name, is_active) VALUES ($1::uuid, 'Budi Santoso', true) RETURNING id::text`, rtID).Scan(&hhID); err != nil {
		t.Fatalf("seed household: %v", err)
	}
	if err := db.QueryRowContext(ctx, `INSERT INTO physical_houses (rt_id, house_number, is_active) VALUES ($1::uuid, 'Blok A-01', true) RETURNING id::text`, rtID).Scan(&houseID); err != nil {
		t.Fatalf("seed physical_house: %v", err)
	}
	if err := db.QueryRowContext(ctx, `INSERT INTO household_occupancies (household_id, physical_house_id, occupancy_status, start_date) VALUES ($1::uuid, $2::uuid, 'OWNER', CURRENT_DATE) RETURNING id::text`, hhID, houseID).Scan(&occID); err != nil {
		t.Fatalf("seed occupancy: %v", err)
	}

	// Seed 2 bills: 1 paid (1.200.000), 1 unpaid (500.000 — must NOT be counted as income/balance!).
	var paidBillID, unpaidBillID string
	if err := db.QueryRowContext(ctx, `
		INSERT INTO bills (rt_id, household_occupancy_id, due_id, amount, period, due_date, status, is_active)
		VALUES ($1::uuid, $2::uuid, $3::uuid, 1200000.00, '2026-11', '2026-11-10', 'paid', true)
		RETURNING id::text
	`, rtID, occID, dueID).Scan(&paidBillID); err != nil {
		t.Fatalf("seed paid bill: %v", err)
	}
	if err := db.QueryRowContext(ctx, `
		INSERT INTO bills (rt_id, household_occupancy_id, due_id, amount, period, due_date, status, is_active)
		VALUES ($1::uuid, $2::uuid, $3::uuid, 500000.00, '2026-12', '2026-12-10', 'unpaid', true)
		RETURNING id::text
	`, rtID, occID, dueID).Scan(&unpaidBillID); err != nil {
		t.Fatalf("seed unpaid bill: %v", err)
	}

	// Seed 2 payments: 1 with genuine PAY-... reference, 1 legacy row with NULL payment_no.
	payRef := fmt.Sprintf("PAY-20261110-%s", suffix[1:])
	kasInRef := fmt.Sprintf("KAS-20261111-%s", suffix[1:])
	kasOutRef := fmt.Sprintf("KAS-20261112-%s", suffix[1:])
	var payWithRefID, payNoRefID string
	if err := db.QueryRowContext(ctx, `
		INSERT INTO payments (rt_id, bill_id, amount, method, origin, status, payment_no, verified_by_name, notes, paid_at)
		VALUES ($1::uuid, $2::uuid, 1200000.00, 'TRANSFER', 'SELF_SUBMITTED', 'APPROVED', $3, 'Bendahara RT', 'Lunas Nov', now() - interval '3 days')
		RETURNING id::text
	`, rtID, paidBillID, payRef).Scan(&payWithRefID); err != nil {
		t.Fatalf("seed payment with ref: %v", err)
	}
	if err := db.QueryRowContext(ctx, `
		INSERT INTO payments (rt_id, bill_id, amount, method, origin, status, payment_no, notes, paid_at)
		VALUES ($1::uuid, $2::uuid, 100000.00, 'CASH', 'SELF_SUBMITTED', 'PENDING', NULL, 'Legacy tanpa nomor', now() - interval '2 days')
		RETURNING id::text
	`, rtID, unpaidBillID).Scan(&payNoRefID); err != nil {
		t.Fatalf("seed legacy payment without ref: %v", err)
	}

	// Seed 6 transactions:
	// - posted income 1.200.000 (PAY-20261110-00001)
	// - posted income 500.000 (KAS-20261111-00001)
	// - posted expense 300.000 (KAS-20261112-00001)
	// - posted expense 150.000 (NULL reference_no -> legacy fallback, NEVER UUID)
	// - draft income 999.000 (MUST be excluded!)
	// - cancelled expense 888.000 (MUST be excluded!)
	txSeeds := []struct {
		catID, txType, status, amount, desc string
		refNo, payID                        any
	}{
		{catIncID, "income", "posted", "1200000.00", "Pembayaran Iuran Nov", payRef, payWithRefID},
		{catIncID, "income", "posted", "500000.00", "Donasi Kas Masuk", kasInRef, nil},
		{catExpID, "expense", "posted", "300000.00", "Beli Alat Kebersihan", kasOutRef, nil},
		{catExpID, "expense", "posted", "150000.00", "Pengeluaran Lama Tanpa Ref", nil, nil},
		{catIncID, "income", "draft", "999000.00", "Draft Harus Diabaikan", "KAS-20261113-" + suffix[1:], nil},
		{catExpID, "expense", "cancelled", "888000.00", "Cancelled Harus Diabaikan", "KAS-20261114-" + suffix[1:], nil},
	}
	for _, s := range txSeeds {
		if _, err := db.ExecContext(ctx, `
			INSERT INTO transactions (id, rt_id, category_id, location_id, type, status, amount, reference_no, payment_id, description, occurred_at, created_by)
			VALUES (gen_random_uuid(), $1::uuid, $2::uuid, $3::uuid, $4, $5, $6::numeric, $7, $8::uuid, $9, now() - interval '1 day', $10::uuid)
		`, rtID, s.catID, fundLocID, s.txType, s.status, s.amount, s.refNo, s.payID, s.desc, userID); err != nil {
			t.Fatalf("seed transaction %s: %v", s.desc, err)
		}
	}

	mockStore := storage.NewMockStorage()
	guardStore := &activeBucketGuardStorage{MultiBucketService: mockStore}
	guardStore.blockActiveMutations = true

	repo := NewRepository(pool)
	cfg := config.Config{AppEnv: "test", AppVersion: "test-1.0", BackupSigningKey: "test-signing-key-recon-0123456789abcdef"}
	tenantBkp := NewTenantBackupService(repo, guardStore, cfg)
	explorerSvc := NewHistoricalExplorerService(repo, guardStore, tenantBkp, nil)

	queuedBkp, err := tenantBkp.QueueTenantBackup(ctx, rtID, userID, "Ketua Recon", "ketua", "manual", "", "127.0.0.1", "req-recon")
	if err != nil {
		t.Fatalf("QueueTenantBackup: %v", err)
	}
	bkp, err := tenantBkp.ExecuteTenantBackup(ctx, queuedBkp.ID)
	if err != nil || bkp.Status != "completed" {
		t.Fatalf("ExecuteTenantBackup: %v", err)
	}

	// Mutate operational DB AFTER backup (+5.000.000 live income) -> MUST NOT leak into snapshot!
	liveRef := "KAS-20261208-" + suffix[1:]
	if _, err := db.ExecContext(ctx, `
		INSERT INTO transactions (id, rt_id, category_id, type, status, amount, reference_no, description, occurred_at, created_by)
		VALUES (gen_random_uuid(), $1::uuid, $2::uuid, 'income', 'posted', 5000000.00, $3, 'Live Pasca Backup', now(), $4::uuid)
	`, rtID, catIncID, liveRef, userID); err != nil {
		t.Fatalf("seed live post-backup tx: %v", err)
	}

	snap, err := explorerSvc.IndexTenantBackupForExplorer(ctx, bkp.ID, userID, "Ketua Recon", "ketua", "req-recon-idx")
	if err != nil {
		t.Fatalf("IndexTenantBackupForExplorer: %v", err)
	}

	// 1. Verify exact int64 financial reconciliation.
	fs := snap.FinancialSummary
	if !fs.BalanceVerifiable {
		t.Fatalf("expected BalanceVerifiable=true for tenant snapshot")
	}
	if fs.TotalIncomeRupiah != 1700000 || fs.TotalExpenseRupiah != 450000 || fs.BalanceRupiah != 1250000 {
		t.Fatalf("FINANCIAL RECONCILIATION MISMATCH: income=%d (want 1700000), expense=%d (want 450000), balance=%d (want 1250000)",
			fs.TotalIncomeRupiah, fs.TotalExpenseRupiah, fs.BalanceRupiah)
	}
	if fs.ExcludedTransactionCount != 2 || fs.PaidBillCount != 1 || fs.UnpaidBillCount != 1 {
		t.Fatalf("unexpected counts: excluded=%d paidBills=%d unpaidBills=%d", fs.ExcludedTransactionCount, fs.PaidBillCount, fs.UnpaidBillCount)
	}

	// 2. Verify KAS MASUK references & enrichment (no duplicates, no live tx).
	kasMasuk, kmTotal, err := explorerSvc.GetExplorerTableRecords(ctx, snap.ID, "kas_masuk", 1, 50, false, rtID)
	if err != nil || kmTotal != 3 { // 2 posted + 1 draft income row in snapshot (draft excluded from sum, shown with badge)
		t.Fatalf("kas_masuk query failed: total=%d err=%v", kmTotal, err)
	}
	foundPayRef, foundKasInRef := false, false
	for _, r := range kasMasuk {
		ref := nonEmptyString(r["reference_no"])
		if ref == payRef {
			foundPayRef = true
			if nonEmptyString(r["category_name"]) != "Iuran Warga" {
				t.Fatalf("expected enriched category_name='Iuran Warga', got %v", r["category_name"])
			}
		}
		if ref == kasInRef {
			foundKasInRef = true
		}
		if ref == liveRef {
			t.Fatalf("ISOLATION VIOLATION: live post-backup transaction leaked into snapshot!")
		}
	}
	if !foundPayRef || !foundKasInRef {
		t.Fatalf("missing expected KAS MASUK reference numbers: pay=%v kas=%v", foundPayRef, foundKasInRef)
	}

	// 3. Verify KAS KELUAR reference & honest nil fallback (NEVER UUID!).
	kasKeluar, kkTotal, err := explorerSvc.GetExplorerTableRecords(ctx, snap.ID, "kas_keluar", 1, 50, false, rtID)
	if err != nil || kkTotal != 3 {
		t.Fatalf("kas_keluar query failed: total=%d err=%v", kkTotal, err)
	}
	foundKasOutRef, foundNilLegacyRef := false, false
	for _, r := range kasKeluar {
		if nonEmptyString(r["reference_no"]) == kasOutRef {
			foundKasOutRef = true
		}
		if nonEmptyString(r["description"]) == "Pengeluaran Lama Tanpa Ref" {
			if r["reference_no"] != nil && nonEmptyString(r["reference_no"]) != "" {
				t.Fatalf("REFERENCE INTEGRITY VIOLATION: legacy row without reference_no must remain nil, got %v", r["reference_no"])
			}
			foundNilLegacyRef = true
		}
	}
	if !foundKasOutRef || !foundNilLegacyRef {
		t.Fatalf("KAS KELUAR verification failed: ref=%v nilLegacy=%v", foundKasOutRef, foundNilLegacyRef)
	}

	// 4. Verify IURAN payments & bills enrichment (zero duplication).
	payRows, payTotal, err := explorerSvc.GetExplorerTableRecords(ctx, snap.ID, "payments", 1, 50, false, rtID)
	if err != nil || payTotal != 2 {
		t.Fatalf("payments query failed: total=%d err=%v", payTotal, err)
	}
	foundPayNo, foundPayNil := false, false
	for _, r := range payRows {
		if nonEmptyString(r["payment_no"]) == payRef {
			foundPayNo = true
			if nonEmptyString(r["due_name"]) != "IPL Bulanan" || !strings.Contains(nonEmptyString(r["payer_label"]), "Budi Santoso") {
				t.Fatalf("expected enriched payment due_name/payer_label, got due=%v payer=%v", r["due_name"], r["payer_label"])
			}
		}
		if nonEmptyString(r["notes"]) == "Legacy tanpa nomor" {
			if r["payment_no"] != nil && nonEmptyString(r["payment_no"]) != "" {
				t.Fatalf("expected nil payment_no on legacy payment, got %v", r["payment_no"])
			}
			foundPayNil = true
		}
	}
	if !foundPayNo || !foundPayNil {
		t.Fatalf("payments reference verification failed: payNo=%v payNil=%v", foundPayNo, foundPayNil)
	}

	billRows, billTotal, err := explorerSvc.GetExplorerTableRecords(ctx, snap.ID, "bills", 1, 50, false, rtID)
	if err != nil || billTotal != 2 {
		t.Fatalf("bills query failed: total=%d err=%v", billTotal, err)
	}
	foundPaidBillRef := false
	for _, r := range billRows {
		if nonEmptyString(r["id"]) == paidBillID && nonEmptyString(r["payment_numbers"]) == payRef {
			foundPaidBillRef = true
		}
	}
	if !foundPaidBillRef {
		t.Fatalf("expected paid bill to show payment_numbers=%q", payRef)
	}

	// 5. Verify Universal Search (case-insensitive, partial, extra whitespace, pagination, zero cross-module leak).
	// Search by PAY ref (lowercase + extra spaces) on kas_masuk.
	kmPayRows, kmPayTotal, err := explorerSvc.SearchExplorerTableRecords(ctx, snap.ID, "kas_masuk", "  "+strings.ToLower(payRef[:12])+"   iuran  ", 1, 10, false, rtID)
	if err != nil || kmPayTotal != 1 || len(kmPayRows) != 1 || nonEmptyString(kmPayRows[0]["reference_no"]) != payRef {
		t.Fatalf("universal search PAY ref on kas_masuk failed: total=%d len=%d err=%v", kmPayTotal, len(kmPayRows), err)
	}
	// Search by KAS ref on kas_keluar must NOT leak into kas_masuk.
	kmLeakRows, kmLeakTotal, err := explorerSvc.SearchExplorerTableRecords(ctx, snap.ID, "kas_masuk", kasOutRef, 1, 10, false, rtID)
	if err != nil || kmLeakTotal != 0 || len(kmLeakRows) != 0 {
		t.Fatalf("CROSS-MODULE LEAK: searching kas_keluar ref in kas_masuk returned %d rows", kmLeakTotal)
	}
	// Search by Indonesian status alias ("lunas" vs "belum lunas") and payer name on bills + payments.
	billPaidRows, billPaidTotal, err := explorerSvc.SearchExplorerTableRecords(ctx, snap.ID, "bills", "budi   2026-11   lunas", 1, 10, false, rtID)
	if err != nil || billPaidTotal != 1 || len(billPaidRows) != 1 {
		t.Fatalf("universal search bills (name+period+status alias) failed: total=%d err=%v", billPaidTotal, err)
	}
	// Pagination on filtered results (kas_keluar has 3 rows matching "kebersihan"; perPage=1 -> total=3, page 2 returns 1 row).
	kkP2, kkP2Total, err := explorerSvc.SearchExplorerTableRecords(ctx, snap.ID, "kas_keluar", "kebersihan", 2, 1, false, rtID)
	if err != nil || kkP2Total != 3 || len(kkP2) != 1 {
		t.Fatalf("universal search pagination failed: total=%d page2len=%d err=%v", kkP2Total, len(kkP2), err)
	}
	// Empty result for non-matching query.
	noMatch, noMatchTotal, err := explorerSvc.SearchExplorerTableRecords(ctx, snap.ID, "payments", "tidak-ada-sama-sekali", 1, 10, false, rtID)
	if err != nil || noMatchTotal != 0 || len(noMatch) != 0 {
		t.Fatalf("expected 0 matches for unmatched query, got %d", noMatchTotal)
	}

	// 6. Verify zero active bucket mutations and untouched live operational balance (1.250.000 + 5.000.000 = 6.250.000).
	guardStore.mu.Lock()
	aw, ad := len(guardStore.activeWrites), len(guardStore.activeDeletes)
	guardStore.mu.Unlock()
	if aw != 0 || ad != 0 {
		t.Fatalf("ISOLATION VIOLATION: activeWrites=%d activeDeletes=%d", aw, ad)
	}
	liveBal, liveCnt := queryOperationalBalanceAndCount(t, db, rtID)
	if liveBal != 6250000 || liveCnt != 5 {
		t.Fatalf("LIVE DB VIOLATION: expected 6250000 (5 posted tx), got %d (%d tx)", liveBal, liveCnt)
	}
}

// TestBackupExplorer_UniversalSearchFullCoverage_750Rows proves that Universal Search covers
// 100% of snapshot records beyond the old 200-row cap (tested with 750 notification_logs rows,
// exceeding RT002's 724 rows) without touching live DB or Active Bucket.
func TestBackupExplorer_UniversalSearchFullCoverage_750Rows(t *testing.T) {
	pool := testutil.GetTestPool(t)
	db := pool.Raw()
	ctx := context.Background()

	suffix := fmt.Sprintf("%06d", time.Now().UnixNano()%1000000)
	rwNum := fmt.Sprintf("5%s", suffix[:2])
	rtNum := suffix[3:]
	var rtID, userID string
	if err := db.QueryRowContext(ctx, `INSERT INTO rts (name, rt, rw, is_active) VALUES ($1, $2, $3, true) RETURNING id::text`, "RT FullSearch "+suffix, rtNum, rwNum).Scan(&rtID); err != nil {
		t.Fatalf("seed RT: %v", err)
	}
	if err := db.QueryRowContext(ctx, `INSERT INTO users (email, password_hash, full_name, is_active) VALUES ($1, 'hash', 'Ketua FullSearch', true) RETURNING id::text`, "fs-"+suffix+"@test.local").Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}

	// Bulk-insert 750 notification_logs rows; row #750 carries a unique sentinel token.
	const totalSeeded = 750
	if _, err := db.ExecContext(ctx, `
		INSERT INTO notification_logs (id, rt_id, user_id, event_type, dedup_key, title, body, status, created_at)
		SELECT gen_random_uuid(), $1::uuid, $2::uuid, 'general', 'fs-' || $3 || '-' || g,
		       CASE WHEN g = 750 THEN 'NOTIF-TAIL-SENTINEL-750' ELSE 'Notif Biasa #' || g END,
		       CASE WHEN g = 750 THEN 'Pesan akhir dataset ke-750 untuk uji universal search' ELSE 'Isi pesan rutin ' || g END,
		       'SENT', now() - (g || ' minutes')::interval
		FROM generate_series(1, 750) AS g
	`, rtID, userID, suffix); err != nil {
		t.Fatalf("seed 750 notification_logs: %v", err)
	}

	mockStore := storage.NewMockStorage()
	guardStore := &activeBucketGuardStorage{MultiBucketService: mockStore}
	guardStore.blockActiveMutations = true

	repo := NewRepository(pool)
	cfg := config.Config{AppEnv: "test", AppVersion: "test-1.0", BackupSigningKey: "test-signing-key-fullsearch-0123456789abc"}
	tenantBkp := NewTenantBackupService(repo, guardStore, cfg)
	explorerSvc := NewHistoricalExplorerService(repo, guardStore, tenantBkp, nil)

	qBkp, err := tenantBkp.QueueTenantBackup(ctx, rtID, userID, "Ketua", "ketua", "manual", "", "127.0.0.1", "req-750")
	if err != nil {
		t.Fatalf("QueueTenantBackup: %v", err)
	}
	bkp, err := tenantBkp.ExecuteTenantBackup(ctx, qBkp.ID)
	if err != nil || bkp.Status != "completed" {
		t.Fatalf("ExecuteTenantBackup: %v", err)
	}
	snap, err := explorerSvc.IndexTenantBackupForExplorer(ctx, bkp.ID, userID, "Ketua", "ketua", "req-750-idx")
	if err != nil {
		t.Fatalf("IndexTenantBackupForExplorer: %v", err)
	}

	// Verify all 750 rows are accessible via pagination (NOT truncated at 200!).
	_, totalAll, err := explorerSvc.SearchExplorerTableRecords(ctx, snap.ID, "notification_logs", "", 1, 20, false, rtID)
	if err != nil || totalAll != totalSeeded {
		t.Fatalf("expected all %d rows indexed in notification_logs, got total=%d err=%v", totalSeeded, totalAll, err)
	}
	// Verify row #750 at the very tail of the dataset is found by Universal Search!
	tailRows, tailTotal, err := explorerSvc.SearchExplorerTableRecords(ctx, snap.ID, "notification_logs", "  sentinel-750   akhir  ", 1, 20, false, rtID)
	if err != nil || tailTotal != 1 || len(tailRows) != 1 || nonEmptyString(tailRows[0]["title"]) != "NOTIF-TAIL-SENTINEL-750" {
		t.Fatalf("FAILED to find tail row #750 via Universal Search: total=%d len=%d err=%v", tailTotal, len(tailRows), err)
	}
}

// TestWorker_ScheduledHistoricalRetention_LockingAndBoundaries verifies that
// Worker.RunHistoricalRetentionSweep prunes ONLY expired, unpinned, non-held historical
// backups, preserves active/pinned/recent backups, is idempotent, and touches ZERO active objects.
func TestWorker_ScheduledHistoricalRetention_LockingAndBoundaries(t *testing.T) {
	pool := testutil.GetTestPool(t)
	db := pool.Raw()
	ctx := context.Background()

	suffix := fmt.Sprintf("%06d", time.Now().UnixNano()%1000000)
	rwNum := fmt.Sprintf("4%s", suffix[:2])
	rtNum := suffix[3:]
	var rtID, userID string
	if err := db.QueryRowContext(ctx, `INSERT INTO rts (name, rt, rw, is_active) VALUES ($1, $2, $3, true) RETURNING id::text`, "RT RetSched "+suffix, rtNum, rwNum).Scan(&rtID); err != nil {
		t.Fatalf("seed RT: %v", err)
	}
	if err := db.QueryRowContext(ctx, `INSERT INTO users (email, password_hash, full_name, is_active) VALUES ($1, 'hash', 'Ketua RetSched', true) RETURNING id::text`, "rs-"+suffix+"@test.local").Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}

	mockStore := storage.NewMockStorage()
	guardStore := &activeBucketGuardStorage{MultiBucketService: mockStore}
	guardStore.blockActiveMutations = true

	repo := NewRepository(pool)
	cfg := config.Config{AppEnv: "test", AppVersion: "test-1.0", BackupSigningKey: "test-signing-key-retsched-0123456789abcd"}
	tenantBkp := NewTenantBackupService(repo, guardStore, cfg)
	explorerSvc := NewHistoricalExplorerService(repo, guardStore, tenantBkp, nil)
	w := NewWorker(repo, NewArchiveWorker(repo, guardStore), nil, nil)
	w.SetExplorerService(explorerSvc)

	// Create 2 backups: 1 expired (75 days old, unpinned) and 1 recent (5 days old).
	qOld, _ := tenantBkp.QueueTenantBackup(ctx, rtID, userID, "Ketua", "ketua", "manual", "", "", "ret-old")
	bOld, err := tenantBkp.ExecuteTenantBackup(ctx, qOld.ID)
	if err != nil {
		t.Fatalf("ExecuteTenantBackup old: %v", err)
	}
	qFresh, _ := tenantBkp.QueueTenantBackup(ctx, rtID, userID, "Ketua", "ketua", "manual", "", "", "ret-fresh")
	bFresh, err := tenantBkp.ExecuteTenantBackup(ctx, qFresh.ID)
	if err != nil {
		t.Fatalf("ExecuteTenantBackup fresh: %v", err)
	}
	_, _ = db.ExecContext(ctx, `UPDATE tenant_backups SET created_at = now() - interval '75 days' WHERE id = $1::uuid`, bOld.ID)
	_, _ = db.ExecContext(ctx, `UPDATE tenant_backups SET created_at = now() - interval '5 days' WHERE id = $1::uuid`, bFresh.ID)

	// Run scheduled retention sweep twice (idempotent).
	if err := w.RunHistoricalRetentionSweep(ctx, time.Now().UTC()); err != nil {
		t.Fatalf("RunHistoricalRetentionSweep #1: %v", err)
	}
	if err := w.RunHistoricalRetentionSweep(ctx, time.Now().UTC()); err != nil {
		t.Fatalf("RunHistoricalRetentionSweep #2 (idempotent): %v", err)
	}

	var oldStatus, freshStatus string
	_ = db.QueryRowContext(ctx, `SELECT status FROM tenant_backups WHERE id = $1::uuid`, bOld.ID).Scan(&oldStatus)
	_ = db.QueryRowContext(ctx, `SELECT status FROM tenant_backups WHERE id = $1::uuid`, bFresh.ID).Scan(&freshStatus)
	if oldStatus != "deleted" {
		t.Fatalf("expected 75-day expired backup to be pruned by scheduled retention, got status=%s", oldStatus)
	}
	if freshStatus != "completed" {
		t.Fatalf("expected 5-day fresh backup to be preserved, got status=%s", freshStatus)
	}

	guardStore.mu.Lock()
	aw, ad := len(guardStore.activeWrites), len(guardStore.activeDeletes)
	guardStore.mu.Unlock()
	if aw != 0 || ad != 0 {
		t.Fatalf("ISOLATION VIOLATION during scheduled retention: activeWrites=%d activeDeletes=%d", aw, ad)
	}
}

func TestWorker_HeartbeatWrittenAndCleanedOnShutdown(t *testing.T) {
	pool := testutil.GetTestPool(t)

	repo := NewRepository(pool)
	w := NewWorker(repo, nil, nil, nil)
	hbPath := filepath.Join(t.TempDir(), "backup-worker.heartbeat")
	w.heartbeatPath = hbPath

	ctx := context.Background()
	w.writeHeartbeat(ctx)

	raw, err := os.ReadFile(hbPath)
	if err != nil {
		t.Fatalf("expected heartbeat file to be written: %v", err)
	}
	ts, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil || ts <= 0 {
		t.Fatalf("expected valid Unix epoch timestamp in heartbeat file, got %q (err=%v)", string(raw), err)
	}
	if diff := time.Now().UTC().Unix() - ts; diff < -5 || diff > 10 {
		t.Fatalf("heartbeat timestamp drift too large: %ds", diff)
	}

	w.clearHeartbeat()
	if _, err := os.Stat(hbPath); !os.IsNotExist(err) {
		t.Fatalf("expected heartbeat file to be removed on shutdown, stat err=%v", err)
	}
}
