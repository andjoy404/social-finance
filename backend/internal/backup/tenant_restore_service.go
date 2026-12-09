package backup

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"social-finance/internal/storage"
)

// TenantRestoreJournal tracks the non-destructive Historical Restore lifecycle for one RT:
// validating backup ownership/integrity -> indexing historical snapshot -> ready in Backup Explorer.
//
// CRITICAL INVARIANT:
// Restore NEVER mutates operational PostgreSQL tables and NEVER writes to the active RustFS bucket.
type TenantRestoreJournal struct {
	ID                   string          `json:"id"`
	TenantBackupID       string          `json:"tenant_backup_id"`
	BackupCode           string          `json:"backup_code,omitempty"`
	RTID                 string          `json:"rt_id"`
	RTName               string          `json:"rt_name,omitempty"`
	RequestedBy          *string         `json:"requested_by,omitempty"`
	ActorRole            string          `json:"actor_role"`
	Phase                string          `json:"phase"`
	Status               string          `json:"status"`
	ValidationReport     json.RawMessage `json:"validation_report,omitempty"`
	StagingSummary       json.RawMessage `json:"staging_summary,omitempty"`
	ObjectsRestored      int             `json:"objects_restored"`
	ObjectsSkippedShared int             `json:"objects_skipped_shared"`
	RowsRestored         json.RawMessage `json:"rows_restored,omitempty"`
	ErrorMessage         *string         `json:"error_message,omitempty"`
	CorrelationID        *string         `json:"correlation_id,omitempty"`
	StartedAt            *time.Time      `json:"started_at,omitempty"`
	FinishedAt           *time.Time      `json:"finished_at,omitempty"`
	CreatedAt            time.Time       `json:"created_at"`
	UpdatedAt            time.Time       `json:"updated_at"`
}

type TenantRestoreService struct {
	repo      *Repository
	storage   storage.MultiBucketService
	tenantBkp *TenantBackupService
	explorer  *HistoricalExplorerService
}

func NewTenantRestoreService(repo *Repository, store storage.MultiBucketService, tenantBkp *TenantBackupService) *TenantRestoreService {
	return &TenantRestoreService{
		repo:      repo,
		storage:   store,
		tenantBkp: tenantBkp,
		explorer:  NewHistoricalExplorerService(repo, store, tenantBkp, nil),
	}
}

// SetExplorerService attaches a shared HistoricalExplorerService instance.
func (s *TenantRestoreService) SetExplorerService(exp *HistoricalExplorerService) {
	if exp != nil {
		s.explorer = exp
	}
}

// RequestTenantRestore validates backup ownership, prevents concurrent indexing or deletion
// on the same backup/RT using a row-level FOR UPDATE transaction lock, creates a pending
// historical restore journal, and logs an audit event.
func (s *TenantRestoreService) RequestTenantRestore(ctx context.Context, backupID, targetRTID, actorID, actorName, actorRole, ipAddr, reqID string) (*TenantRestoreJournal, error) {
	tx, err := s.repo.DB().BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var (
		bRTID           string
		bCode           string
		bStatus         string
		bIntegrity      string
	)
	err = tx.QueryRowContext(ctx, `
		SELECT rt_id::text, backup_code, status, integrity_status
		FROM tenant_backups
		WHERE id = $1::uuid AND deleted_at IS NULL
		FOR UPDATE
	`, backupID).Scan(&bRTID, &bCode, &bStatus, &bIntegrity)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	// Strict tenant ownership check: backup MUST belong to targetRTID.
	if bRTID != targetRTID {
		return nil, fmt.Errorf("%w: backup does not belong to target RT", ErrForbidden)
	}
	if bStatus != "completed" && bStatus != "restored" {
		return nil, fmt.Errorf("%w: cannot restore backup with status %s", ErrConflict, bStatus)
	}
	if bIntegrity != "verified" {
		return nil, fmt.Errorf("%w: backup integrity is not verified (%s)", ErrIntegrityFailed, bIntegrity)
	}

	var active bool
	if err := tx.QueryRowContext(ctx, `
		SELECT EXISTS(SELECT 1 FROM tenant_restore_journals WHERE rt_id = $1::uuid AND status IN ('pending', 'running', 'validating', 'indexing'))
	`, targetRTID).Scan(&active); err != nil {
		return nil, err
	}
	if active {
		return nil, ErrJobAlreadyRunning
	}

	journalID := uuid.NewString()
	corrID := reqID
	if corrID == "" {
		corrID = uuid.NewString()
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO tenant_restore_journals (
			id, tenant_backup_id, rt_id, requested_by, actor_role, phase, status, correlation_id
		) VALUES (
			$1::uuid, $2::uuid, $3::uuid, NULLIF($4, '')::uuid, $5, 'pending', 'pending', $6
		)
	`, journalID, backupID, targetRTID, actorID, actorRole, corrID)
	if err != nil {
		return nil, fmt.Errorf("create tenant restore journal: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit tenant restore journal: %w", err)
	}

	s.repo.LogActivity(ctx, ActivityEntry{
		Category:    "tenant_restore",
		Action:      "tenant_restore.requested",
		ActorUserID: actorID,
		ActorName:   actorName,
		ActorRole:   actorRole,
		RTID:        targetRTID,
		TargetType:  "tenant_restore_journal",
		TargetID:    journalID,
		Status:      "success",
		Details: map[string]any{
			"backup_id":       backupID,
			"backup_code":     bCode,
			"rt_id":           targetRTID,
			"correlation_id":  corrID,
			"mode":            "historical_explorer",
			"non_destructive": true,
		},
		IPAddress: ipAddr,
		RequestID: corrID,
	})

	return s.GetRestoreJournal(ctx, journalID)
}

// ExecuteTenantRestore runs the strictly NON-DESTRUCTIVE Historical Restore pipeline:
//  1. Acquires per-RT advisory lock (isolates RT without blocking other RTs or live traffic).
//  2. Validates backup ownership, manifest, HMAC, checksums, and schema compatibility.
//  3. Builds/refreshes the read-only Historical Snapshot Index in Backup Explorer
//     and stages verified historical files into the read-only Explorer prefix inside
//     the Archive bucket — NEVER mutating operational PostgreSQL tables and NEVER writing
//     to the Active operational bucket.
//  4. Marks the restore journal 'completed' (phase 'ready') with indexed metadata.
func (s *TenantRestoreService) ExecuteTenantRestore(ctx context.Context, journalID string) (*TenantRestoreJournal, error) {
	j, err := s.GetRestoreJournal(ctx, journalID)
	if err != nil {
		return nil, err
	}
	b, err := s.tenantBkp.GetTenantBackup(ctx, j.TenantBackupID)
	if err != nil {
		return s.failJournal(ctx, journalID, j.RTID, "failed", "load tenant backup failed: "+err.Error())
	}
	if b.RTID != j.RTID {
		return s.failJournal(ctx, journalID, j.RTID, "failed", "tenant ownership mismatch between journal and backup")
	}
	if b.Status == "deleting" || b.Status == "deleted" {
		return s.failJournal(ctx, journalID, j.RTID, "failed", "backup is deleting or deleted and cannot be restored")
	}

	// Acquire tenant-scoped advisory lock (isolates RT001 without blocking RT002).
	conn, err := s.repo.DB().Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	lockKey := tenantAdvisoryLockKey("tenant_restore", j.RTID)
	var locked bool
	if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, lockKey).Scan(&locked); err != nil {
		return nil, fmt.Errorf("acquire tenant restore lock: %w", err)
	}
	if !locked {
		return nil, ErrJobAlreadyRunning
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, lockKey)
	}()

	now := time.Now().UTC()
	_, _ = s.repo.DB().ExecContext(ctx, `
		UPDATE tenant_restore_journals
		SET phase = 'validating', status = 'running', started_at = COALESCE(started_at, $2), error_message = NULL, updated_at = now()
		WHERE id = $1::uuid
	`, journalID, now)

	s.repo.LogActivity(ctx, ActivityEntry{
		Category:   "tenant_restore",
		Action:     "tenant_restore.started",
		ActorRole:  j.ActorRole,
		RTID:       j.RTID,
		TargetType: "tenant_restore_journal",
		TargetID:   journalID,
		Status:     "success",
		Details: map[string]any{
			"backup_id":       b.ID,
			"backup_code":     b.BackupCode,
			"mode":            "historical_explorer",
			"non_destructive": true,
		},
	})

	// Stage 1: Verify manifest, HMAC, checksums, and every artifact byte-for-byte (read-only).
	manifest, _, err := s.tenantBkp.loadAndVerifyArtifacts(ctx, b)
	if err != nil {
		return s.failJournal(ctx, journalID, j.RTID, "failed", "manifest/checksum verification failed: "+sanitizeOperatorError(err))
	}

	// Validate every table name in manifest against our allowlist registry.
	allowedTables := make(map[string]bool)
	for _, spec := range TenantBackupTables() {
		allowedTables[spec.Table] = true
	}
	for _, art := range manifest.TableInventory {
		if !allowedTables[art.Table] {
			return s.failJournal(ctx, journalID, j.RTID, "failed",
				fmt.Sprintf("manifest contains disallowed or unknown table %q", art.Table))
		}
	}

	valReport, _ := json.Marshal(map[string]any{
		"mode":              "historical_explorer",
		"non_destructive":   true,
		"manifest_verified": true,
		"schema_backup":     manifest.DBSchemaVersion,
		"objects_total":     len(manifest.ObjectInventory),
		"tables_total":      len(manifest.TableInventory),
	})
	_, _ = s.repo.DB().ExecContext(ctx, `
		UPDATE tenant_restore_journals
		SET phase = 'indexing', validation_report = $2, updated_at = now()
		WHERE id = $1::uuid
	`, journalID, valReport)

	// Stage 2: Build/refresh Historical Snapshot Index & register in Backup Explorer.
	// Strictly non-destructive: zero writes to operational DB tables, zero writes to Active bucket.
	actorID := ""
	if j.RequestedBy != nil {
		actorID = *j.RequestedBy
	}
	corrID := ""
	if j.CorrelationID != nil {
		corrID = *j.CorrelationID
	}
	if s.explorer == nil {
		s.explorer = NewHistoricalExplorerService(s.repo, s.storage, s.tenantBkp, nil)
	}
	snap, err := s.explorer.IndexTenantBackupForExplorer(ctx, b.ID, actorID, "", j.ActorRole, corrID)
	if err != nil {
		return s.failJournal(ctx, journalID, j.RTID, "failed", "historical explorer indexing failed: "+sanitizeOperatorError(err))
	}

	// Stage 3: Finalize journal as ready/completed (idempotent, operational data untouched).
	tableCounts := map[string]int{}
	for _, m := range snap.Modules {
		for _, t := range m.Tables {
			tableCounts[t.Table] = t.RecordCount
		}
	}
	rowsIndexedJSON, _ := json.Marshal(tableCounts)
	stagingSummaryJSON, _ := json.Marshal(map[string]any{
		"mode":                 "historical_explorer",
		"non_destructive":      true,
		"explorer_ready":       true,
		"snapshot_id":          snap.ID,
		"backup_code":          snap.BackupCode,
		"indexed_object_count": snap.IndexedObjectCount,
		"indexed_bytes":        snap.IndexedBytes,
		"financial_summary":    snap.FinancialSummary,
		"modules_count":        len(snap.Modules),
	})

	_, err = s.repo.DB().ExecContext(ctx, `
		UPDATE tenant_restore_journals
		SET phase                = 'ready',
		    status               = 'completed',
		    staging_summary      = $2,
		    objects_restored     = $3,
		    objects_skipped_shared = 0,
		    rows_restored        = $4,
		    error_message        = NULL,
		    finished_at          = now(),
		    updated_at           = now()
		WHERE id = $1::uuid
	`, journalID, stagingSummaryJSON, snap.IndexedObjectCount, rowsIndexedJSON)
	if err != nil {
		return nil, fmt.Errorf("finalize tenant restore journal: %w", err)
	}

	// Keep tenant_backups status 'completed' (ready & intact, never stuck in 'restoring').
	_, _ = s.repo.DB().ExecContext(ctx, `
		UPDATE tenant_backups SET status = 'completed', updated_at = now()
		WHERE id = $1::uuid AND status = 'restoring'
	`, b.ID)

	s.repo.LogActivity(ctx, ActivityEntry{
		Category:   "tenant_restore",
		Action:     "tenant_restore.completed",
		ActorRole:  j.ActorRole,
		RTID:       j.RTID,
		TargetType: "tenant_restore_journal",
		TargetID:   journalID,
		Status:     "success",
		Details: map[string]any{
			"backup_id":            b.ID,
			"backup_code":          b.BackupCode,
			"snapshot_id":          snap.ID,
			"indexed_object_count": snap.IndexedObjectCount,
			"mode":                 "historical_explorer",
			"non_destructive":      true,
		},
	})

	return s.GetRestoreJournal(ctx, journalID)
}

// QueueRetryTenantRestore queues an eligible restore journal back to 'pending' so backup-worker
// executes non-destructive Historical Explorer indexing under sf-backup IAM identity (ZERO S3
// calls inside sf-api).
//
// Legacy safety guard (P5): Journals in status 'needs_recovery' came from the legacy destructive
// restore engine and MUST NOT be blindly auto-retried; callers must pass
// acknowledgeLegacyRecovery=true after forensic review to transition them to non-destructive indexing.
func (s *TenantRestoreService) QueueRetryTenantRestore(
	ctx context.Context,
	journalID, targetRTID, actorID, actorName, actorRole, ipAddr, reqID string,
	acknowledgeLegacyRecovery bool,
) (*TenantRestoreJournal, error) {
	j, err := s.GetRestoreJournal(ctx, journalID)
	if err != nil {
		return nil, err
	}
	if j.RTID != targetRTID {
		return nil, fmt.Errorf("%w: restore journal does not belong to target RT", ErrForbidden)
	}
	if j.Status == "needs_recovery" && !acknowledgeLegacyRecovery {
		return nil, fmt.Errorf("%w: legacy destructive restore journal (%s) requires forensic audit and explicit acknowledge_legacy_recovery=true before indexing into Backup Explorer", ErrConflict, journalID)
	}
	switch j.Status {
	case "failed", "rolled_back", "needs_recovery", "cancelled":
		// Verify referenced backup is still eligible and belongs to targetRTID before queuing.
		b, bErr := s.tenantBkp.GetTenantBackup(ctx, j.TenantBackupID)
		if bErr != nil {
			return nil, bErr
		}
		if b.RTID != targetRTID {
			return nil, fmt.Errorf("%w: backup does not belong to target RT", ErrForbidden)
		}
		if b.Status != "completed" && b.Status != "restored" {
			return nil, fmt.Errorf("%w: cannot retry restore for backup with status %s", ErrConflict, b.Status)
		}
		if b.IntegrityStatus != "verified" {
			return nil, fmt.Errorf("%w: backup integrity is not verified (%s)", ErrIntegrityFailed, b.IntegrityStatus)
		}

		// Prevent concurrent restore/indexing jobs on the same RT.
		var active bool
		_ = s.repo.DB().QueryRowContext(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM tenant_restore_journals
				WHERE rt_id = $1::uuid AND id <> $2::uuid
				  AND status IN ('pending', 'running', 'validating', 'indexing')
			)
		`, targetRTID, journalID).Scan(&active)
		if active {
			return nil, ErrJobAlreadyRunning
		}

		_, err := s.repo.DB().ExecContext(ctx, `
			UPDATE tenant_restore_journals
			SET phase = 'pending', status = 'pending', error_message = NULL, finished_at = NULL, updated_at = now()
			WHERE id = $1::uuid AND status IN ('failed', 'rolled_back', 'needs_recovery', 'cancelled')
		`, journalID)
		if err != nil {
			return nil, err
		}
		s.repo.LogActivity(ctx, ActivityEntry{
			Category:    "tenant_restore",
			Action:      "tenant_restore.retry_requested",
			ActorUserID: actorID,
			ActorName:   actorName,
			ActorRole:   actorRole,
			RTID:        targetRTID,
			TargetType:  "tenant_restore_journal",
			TargetID:    journalID,
			Status:      "success",
			Details: map[string]any{
				"previous_status":                  j.Status,
				"legacy_needs_recovery_acknowledged": j.Status == "needs_recovery" && acknowledgeLegacyRecovery,
				"mode":                             "historical_explorer",
				"non_destructive":                  true,
				"delegated":                        true,
			},
			IPAddress: ipAddr,
			RequestID: reqID,
		})
		return s.GetRestoreJournal(ctx, journalID)

	default:
		return nil, fmt.Errorf("%w: cannot retry restore journal in status %s", ErrConflict, j.Status)
	}
}

// ResumeOrRetryTenantRestore queues and executes a retry synchronously (intended for backup-worker
// and direct integration tests; sf-api HTTP handlers use QueueRetryTenantRestore).
func (s *TenantRestoreService) ResumeOrRetryTenantRestore(ctx context.Context, journalID, targetRTID, actorID, actorName, actorRole, ipAddr, reqID string) (*TenantRestoreJournal, error) {
	if _, err := s.QueueRetryTenantRestore(ctx, journalID, targetRTID, actorID, actorName, actorRole, ipAddr, reqID, false); err != nil {
		return nil, err
	}
	return s.ExecuteTenantRestore(ctx, journalID)
}

// ReconcileTenantRestoresOnStartup inspects any historical restore journals interrupted by a
// worker crash and marks them 'failed' so they can be safely retried. Because Historical Restore
// never mutates operational data, no 'needs_recovery' state is ever produced.
func (s *TenantRestoreService) ReconcileTenantRestoresOnStartup(ctx context.Context) error {
	_, err1 := s.repo.DB().ExecContext(ctx, `
		UPDATE tenant_restore_journals
		SET phase = 'failed', status = 'failed',
		    error_message = COALESCE(error_message, 'Historical snapshot indexing interrupted by worker restart; operational data untouched and safe to retry'),
		    finished_at = COALESCE(finished_at, now()), updated_at = now()
		WHERE status IN ('pending', 'running', 'validating', 'indexing')
	`)
	_, err2 := s.repo.DB().ExecContext(ctx, `
		UPDATE historical_explorer_snapshots
		SET status = 'failed',
		    error_message = COALESCE(error_message, 'Indexing interrupted by worker restart; safe to retry'),
		    updated_at = now()
		WHERE status IN ('queued', 'validating', 'indexing')
	`)
	_, err3 := s.repo.DB().ExecContext(ctx, `
		UPDATE tenant_backups SET status = 'completed', updated_at = now() WHERE status = 'restoring'
	`)
	return errors.Join(err1, err2, err3)
}

func (s *TenantRestoreService) GetRestoreJournal(ctx context.Context, journalID string) (*TenantRestoreJournal, error) {
	var j TenantRestoreJournal
	var backupCode, rtName sql.NullString
	var valRep, stagSum, rowsRes []byte
	err := s.repo.DB().QueryRowContext(ctx, `
		SELECT j.id::text, j.tenant_backup_id::text, tb.backup_code, j.rt_id::text, r.name,
		       j.requested_by::text, j.actor_role, j.phase, j.status,
		       j.validation_report, j.staging_summary, j.objects_restored, j.objects_skipped_shared,
		       j.rows_restored, j.error_message, j.correlation_id, j.started_at, j.finished_at,
		       j.created_at, j.updated_at
		FROM tenant_restore_journals j
		JOIN tenant_backups tb ON tb.id = j.tenant_backup_id
		JOIN rts r ON r.id = j.rt_id
		WHERE j.id = $1::uuid
	`, journalID).Scan(
		&j.ID, &j.TenantBackupID, &backupCode, &j.RTID, &rtName,
		&j.RequestedBy, &j.ActorRole, &j.Phase, &j.Status,
		&valRep, &stagSum, &j.ObjectsRestored, &j.ObjectsSkippedShared,
		&rowsRes, &j.ErrorMessage, &j.CorrelationID, &j.StartedAt, &j.FinishedAt,
		&j.CreatedAt, &j.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	j.BackupCode = backupCode.String
	j.RTName = rtName.String
	if len(valRep) > 0 {
		j.ValidationReport = json.RawMessage(valRep)
	}
	if len(stagSum) > 0 {
		j.StagingSummary = json.RawMessage(stagSum)
	}
	if len(rowsRes) > 0 {
		j.RowsRestored = json.RawMessage(rowsRes)
	}
	return &j, nil
}

func (s *TenantRestoreService) ListRestoreJournals(ctx context.Context, rtID string, page, perPage int) ([]TenantRestoreJournal, int, error) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 || perPage > 100 {
		perPage = 20
	}
	where := "1=1"
	args := []any{}
	idx := 1
	if rtID != "" {
		where = fmt.Sprintf("j.rt_id = $%d::uuid", idx)
		args = append(args, rtID)
		idx++
	}
	var total int
	if err := s.repo.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM tenant_restore_journals j WHERE "+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, perPage, (page-1)*perPage)
	q := fmt.Sprintf(`
		SELECT j.id::text, j.tenant_backup_id::text, tb.backup_code, j.rt_id::text, r.name,
		       j.requested_by::text, j.actor_role, j.phase, j.status,
		       j.validation_report, j.staging_summary,
		       j.objects_restored, j.objects_skipped_shared, j.error_message, j.correlation_id,
		       j.started_at, j.finished_at, j.created_at, j.updated_at
		FROM tenant_restore_journals j
		JOIN tenant_backups tb ON tb.id = j.tenant_backup_id
		JOIN rts r ON r.id = j.rt_id
		WHERE %s
		ORDER BY j.created_at DESC
		LIMIT $%d OFFSET $%d
	`, where, idx, idx+1)
	rows, err := s.repo.DB().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := make([]TenantRestoreJournal, 0)
	for rows.Next() {
		var j TenantRestoreJournal
		var bCode, rtName sql.NullString
		var valRep, stagSum []byte
		if err := rows.Scan(
			&j.ID, &j.TenantBackupID, &bCode, &j.RTID, &rtName,
			&j.RequestedBy, &j.ActorRole, &j.Phase, &j.Status,
			&valRep, &stagSum,
			&j.ObjectsRestored, &j.ObjectsSkippedShared, &j.ErrorMessage, &j.CorrelationID,
			&j.StartedAt, &j.FinishedAt, &j.CreatedAt, &j.UpdatedAt,
		); err != nil {
			return nil, 0, err
		}
		j.BackupCode = bCode.String
		j.RTName = rtName.String
		if len(valRep) > 0 {
			j.ValidationReport = json.RawMessage(valRep)
		}
		if len(stagSum) > 0 {
			j.StagingSummary = json.RawMessage(stagSum)
		}
		items = append(items, j)
	}
	return items, total, rows.Err()
}

func (s *TenantRestoreService) failJournal(ctx context.Context, journalID, rtID, status, msg string) (*TenantRestoreJournal, error) {
	phase := status
	_, _ = s.repo.DB().ExecContext(ctx, `
		UPDATE tenant_restore_journals
		SET phase = $2, status = $3, error_message = $4, finished_at = now(), updated_at = now()
		WHERE id = $1::uuid
	`, journalID, phase, status, msg)
	s.repo.LogActivity(ctx, ActivityEntry{
		Category:     "tenant_restore",
		Action:       "tenant_restore.failed",
		ActorRole:    "backup_worker",
		RTID:         rtID,
		TargetType:   "tenant_restore_journal",
		TargetID:     journalID,
		Status:       "failed",
		ErrorMessage: msg,
	})
	return s.GetRestoreJournal(ctx, journalID)
}
