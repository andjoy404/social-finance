package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"social-finance/internal/storage"
)

// ArchiveWorker executes the safe 4-step retention & permanent archive state machine:
//
//	pending -> copied -> verified -> metadata_recorded -> active_deleted
//
// Active objects are NEVER deleted unless copy, size+SHA256 verification, and
// PostgreSQL archive metadata commit ALL succeed.
type ArchiveWorker struct {
	repo    *Repository
	storage storage.MultiBucketService
	// CopyOnly disables all physical deletes on Active Storage (COPY-ONLY safety mode).
	CopyOnly bool
	// TestHookFailAfterStep allows fault-injection tests to simulate failures at any step.
	TestHookFailAfterStep func(step string, objectKey string) error
	// PacingDelay yields briefly between items to keep VPS I/O responsive.
	PacingDelay time.Duration
}

func NewArchiveWorker(repo *Repository, store storage.MultiBucketService) *ArchiveWorker {
	return &ArchiveWorker{
		repo:        repo,
		storage:     store,
		CopyOnly:    true, // Non-destructive by default: NEVER delete files from Active operational bucket.
		PacingDelay: 50 * time.Millisecond,
	}
}

// ReconcileOnStartup recovers safely from a prior worker crash:
// 1. Any archive_jobs stuck in 'running' become 'partial_failed'.
// 2. Any storage_objects stuck in 'archiving' without a file_archives row revert to 'active'.
// 3. Any verified file_archives whose active_deleted_at is NULL have their active copy swept safely.
func (w *ArchiveWorker) ReconcileOnStartup(ctx context.Context) error {
	// Only run if no archive worker currently holds the advisory lock.
	conn, err := w.repo.DB().Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	var locked bool
	if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, AdvisoryLockArchiveWorker).Scan(&locked); err != nil {
		return err
	}
	if !locked {
		return nil
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, AdvisoryLockArchiveWorker)
	}()

	_, _ = w.repo.DB().ExecContext(ctx, `
		UPDATE archive_jobs
		SET status = 'partial_failed',
		    error_summary = COALESCE(error_summary, 'Worker interrupted; reconciled on startup'),
		    finished_at = COALESCE(finished_at, now()),
		    updated_at = now()
		WHERE status = 'running'
	`)

	// Revert interrupted 'archiving' objects that never recorded metadata back to 'active'.
	_, _ = w.repo.DB().ExecContext(ctx, `
		UPDATE storage_objects so
		SET storage_tier = 'active', updated_at = now()
		WHERE so.storage_tier = 'archiving'
		  AND NOT EXISTS (SELECT 1 FROM file_archives fa WHERE fa.storage_object_id = so.id)
	`)

	// Sweep verified archives whose active copy deletion did not complete before crash.
	return w.SweepPendingActiveDeletes(ctx)
}

// SweepPendingActiveDeletes safely removes active copies for already-verified permanent archives.
func (w *ArchiveWorker) SweepPendingActiveDeletes(ctx context.Context) error {
	if w.CopyOnly {
		return nil
	}
	conn, err := w.repo.DB().Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	var locked bool
	if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, AdvisoryLockSystemBackup).Scan(&locked); err != nil {
		return err
	}
	if !locked {
		return nil
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, AdvisoryLockSystemBackup)
	}()

	var backupRunning bool
	if err := conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM system_backups WHERE status = 'running')`).Scan(&backupRunning); err != nil {
		return err
	}
	if backupRunning {
		return nil
	}

	rows, err := w.repo.DB().QueryContext(ctx, `
		SELECT id, original_bucket, original_object_key, archive_bucket, archive_object_key, size_bytes, sha256_checksum
		FROM file_archives
		WHERE active_deleted_at IS NULL AND verification_status = 'verified'
		ORDER BY archived_at ASC
		LIMIT 100
	`)
	if err != nil {
		return err
	}
	defer rows.Close()

	type pending struct {
		id, origBucket, origKey, archBucket, archKey, sha string
		size                                              int64
	}
	var list []pending
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.id, &p.origBucket, &p.origKey, &p.archBucket, &p.archKey, &p.size, &p.sha); err != nil {
			return err
		}
		list = append(list, p)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for _, p := range list {
		// Re-verify archive object exists and matches size+SHA256 before removing active copy!
		archSize, archSHA, err := storage.StreamBucketObjectSHA256(ctx, w.storage, p.archBucket, p.archKey)
		if err != nil || archSize != p.size || archSHA != p.sha {
			slog.Warn("skipping active delete sweep: archive verification failed", "archive_id", p.id, "error", err)
			continue
		}
		if err := w.storage.RemoveBucketObject(ctx, p.origBucket, p.origKey); err != nil && !errors.Is(err, storage.ErrNotFound) {
			slog.Warn("active delete sweep failed", "archive_id", p.id, "error", err)
			continue
		}
		if _, err := w.repo.DB().ExecContext(ctx, `UPDATE file_archives SET active_deleted_at = now() WHERE id = $1::uuid`, p.id); err != nil {
			return fmt.Errorf("mark active delete complete for archive %s: %w", p.id, err)
		}
	}
	return nil
}

// QueueManualJob creates a queued archive job (with idempotency support).
func (w *ArchiveWorker) QueueManualJob(ctx context.Context, actorID, actorName, scopeRTID, idempotencyKey string, dryRun bool) (*ArchiveJob, error) {
	if idempotencyKey != "" {
		var existingID string
		err := w.repo.DB().QueryRowContext(ctx, `SELECT id FROM archive_jobs WHERE idempotency_key = $1`, idempotencyKey).Scan(&existingID)
		if err == nil && existingID != "" {
			return w.repo.GetArchiveJob(ctx, existingID)
		}
	}

	var running bool
	_ = w.repo.DB().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM archive_jobs WHERE status = 'running')`).Scan(&running)
	if running {
		return nil, ErrJobAlreadyRunning
	}

	cfg, err := w.repo.GetRetentionConfig(ctx)
	if err != nil {
		return nil, err
	}

	var jobID string
	err = w.repo.DB().QueryRowContext(ctx, `
		INSERT INTO archive_jobs (
			idempotency_key, trigger_type, triggered_by, scope_rt_id, dry_run,
			retention_days_snapshot, batch_size_snapshot, status
		) VALUES (
			NULLIF($1, ''), 'manual', NULLIF($2, '')::uuid, NULLIF($3, '')::uuid, $4,
			$5, $6, 'queued'
		) RETURNING id
	`, idempotencyKey, actorID, scopeRTID, dryRun, cfg.RetentionDays, cfg.BatchSize).Scan(&jobID)
	if err != nil {
		return nil, fmt.Errorf("create manual archive job: %w", err)
	}

	w.repo.LogActivity(ctx, ActivityEntry{
		Category:    "archive",
		Action:      "archive.job.queued",
		ActorUserID: actorID,
		ActorName:   actorName,
		ActorRole:   "super_admin",
		RTID:        scopeRTID,
		TargetType:  "archive_job",
		TargetID:    jobID,
		Status:      "success",
		Details:     map[string]any{"dry_run": dryRun, "retention_days": cfg.RetentionDays, "batch_size": cfg.BatchSize},
	})

	return w.repo.GetArchiveJob(ctx, jobID)
}

// RunJob executes a queued archive job or creates+runs a scheduled job under PostgreSQL advisory lock.
func (w *ArchiveWorker) RunJob(ctx context.Context, existingJobID string, triggerType string) (*ArchiveJob, error) {
	conn, err := w.repo.DB().Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	var locked bool
	if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, AdvisoryLockArchiveWorker).Scan(&locked); err != nil {
		return nil, fmt.Errorf("acquire archive advisory lock: %w", err)
	}
	if !locked {
		return nil, ErrJobAlreadyRunning
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, AdvisoryLockArchiveWorker)
	}()

	// Serialize object movement against System Backup and active storage mutations.
	var backupLocked bool
	if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, AdvisoryLockSystemBackup).Scan(&backupLocked); err != nil {
		return nil, fmt.Errorf("acquire backup consistency advisory lock: %w", err)
	}
	if !backupLocked {
		return nil, ErrJobAlreadyRunning
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, AdvisoryLockSystemBackup)
	}()

	var backupRunning bool
	if err := conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM system_backups WHERE status = 'running')`).Scan(&backupRunning); err != nil {
		return nil, err
	}
	if backupRunning {
		return nil, fmt.Errorf("%w: system backup currently running", ErrJobAlreadyRunning)
	}

	cfg, err := w.repo.GetRetentionConfig(ctx)
	if err != nil {
		return nil, err
	}

	jobID := existingJobID
	var scopeRTID string
	var dryRun bool
	if jobID == "" {
		err = w.repo.DB().QueryRowContext(ctx, `
			INSERT INTO archive_jobs (
				trigger_type, dry_run, retention_days_snapshot, batch_size_snapshot, status, started_at
			) VALUES ($1, false, $2, $3, 'running', now())
			RETURNING id
		`, triggerType, cfg.RetentionDays, cfg.BatchSize).Scan(&jobID)
		if err != nil {
			return nil, fmt.Errorf("start scheduled archive job: %w", err)
		}
	} else {
		var rt sql.NullString
		err = w.repo.DB().QueryRowContext(ctx, `
			UPDATE archive_jobs
			SET status = 'running', started_at = now(), updated_at = now()
			WHERE id = $1::uuid AND status = 'queued'
			RETURNING scope_rt_id, dry_run
		`, jobID).Scan(&rt, &dryRun)
		if errors.Is(err, sql.ErrNoRows) {
			return w.repo.GetArchiveJob(ctx, jobID)
		}
		if err != nil {
			return nil, err
		}
		if rt.Valid {
			scopeRTID = rt.String
		}
	}

	where, args := buildEligibilityConditions(cfg, scopeRTID, nil, nil, "", "", "")
	argsWithLimit := append(append([]any(nil), args...), cfg.BatchSize)
	query := fmt.Sprintf(`
		SELECT so.id, so.owner_scope, so.rt_id, so.rw_id, so.module_code, so.submenu_code,
		       so.category, so.entity_type, so.entity_id, so.entity_label,
		       so.active_bucket, so.object_key, so.original_filename, so.mime_type,
		       so.size_bytes, so.sha256_checksum, so.uploaded_at
		FROM storage_objects so
		WHERE %s
		ORDER BY so.uploaded_at ASC
		LIMIT $%d
	`, where, len(args)+1)

	rows, err := w.repo.DB().QueryContext(ctx, query, argsWithLimit...)
	if err != nil {
		w.finishJob(ctx, jobID, "failed", 0, 0, 0, 0, 0, err.Error())
		return w.repo.GetArchiveJob(ctx, jobID)
	}

	type candidate struct {
		id, ownerScope, moduleCode, submenuCode, category, entityType string
		rtID, rwID, entityID, entityLabel                             sql.NullString
		activeBucket, objectKey, origFilename, mimeType, sha256       string
		sizeBytes                                                     int64
		uploadedAt                                                    time.Time
	}
	var candidates []candidate
	for rows.Next() {
		var c candidate
		if err := rows.Scan(
			&c.id, &c.ownerScope, &c.rtID, &c.rwID, &c.moduleCode, &c.submenuCode,
			&c.category, &c.entityType, &c.entityID, &c.entityLabel,
			&c.activeBucket, &c.objectKey, &c.origFilename, &c.mimeType,
			&c.sizeBytes, &c.sha256, &c.uploadedAt,
		); err != nil {
			rows.Close()
			w.finishJob(ctx, jobID, "failed", 0, 0, 0, 0, 0, err.Error())
			return w.repo.GetArchiveJob(ctx, jobID)
		}
		candidates = append(candidates, c)
	}
	rows.Close()

	_, _ = w.repo.DB().ExecContext(ctx, `UPDATE archive_jobs SET total_candidates = $2, updated_at = now() WHERE id = $1::uuid`, jobID, len(candidates))

	var succeeded, failed, skipped int
	var bytesFreed int64
	archiveBucket := w.storage.ArchiveBucketName()

	for _, c := range candidates {
		if ctx.Err() != nil {
			w.finishJob(ctx, jobID, "partial_failed", len(candidates), succeeded, failed, skipped, bytesFreed, "context cancelled")
			return w.repo.GetArchiveJob(ctx, jobID)
		}

		// Record pending item
		var itemID string
		err := w.repo.DB().QueryRowContext(ctx, `
			INSERT INTO archive_job_items (
				job_id, storage_object_id, rt_id, original_object_key, step_reached, status, size_bytes
			) VALUES ($1::uuid, $2::uuid, NULLIF($3, '')::uuid, $4, 'pending', 'pending', $5)
			ON CONFLICT (job_id, storage_object_id) DO UPDATE SET attempts = archive_job_items.attempts + 1
			RETURNING id
		`, jobID, c.id, c.rtID.String, c.objectKey, c.sizeBytes).Scan(&itemID)
		if err != nil {
			failed++
			continue
		}

		if dryRun {
			skipped++
			_, _ = w.repo.DB().ExecContext(ctx, `
				UPDATE archive_job_items SET status = 'skipped', skip_reason = 'dry_run', processed_at = now() WHERE id = $1::uuid
			`, itemID)
			continue
		}

		// Re-check eligibility right before moving (prevents archiving newly referenced active files).
		stillEligible, reason := w.recheckEligibility(ctx, cfg, c.id, c.objectKey)
		if !stillEligible {
			skipped++
			_, _ = w.repo.DB().ExecContext(ctx, `
				UPDATE archive_job_items SET status = 'skipped', skip_reason = $2, processed_at = now() WHERE id = $1::uuid
			`, itemID, reason)
			continue
		}

		ownerKeySeg := "system"
		if c.ownerScope == "rt" && c.rtID.Valid {
			ownerKeySeg = "rt/" + c.rtID.String
		} else if c.ownerScope == "rw" && c.rwID.Valid {
			ownerKeySeg = "rw/" + c.rwID.String
		}
		archiveKey := fmt.Sprintf("archive/%s/%s/%04d/%02d/%s_%s",
			ownerKeySeg, c.category, c.uploadedAt.UTC().Year(), c.uploadedAt.UTC().Month(), c.id, sanitizeFilename(c.origFilename))

		freed, itemErr := w.archiveSingleFile(ctx, jobID, itemID, c.id, c.ownerScope, c.rtID.String, c.rwID.String,
			c.moduleCode, c.submenuCode, c.category, c.entityType, c.entityID.String, c.entityLabel.String,
			c.activeBucket, c.objectKey, archiveBucket, archiveKey, c.origFilename, c.mimeType, c.sha256, c.uploadedAt)
		if itemErr != nil {
			failed++
			slog.Warn("archive item failed (active object preserved)", "job_id", jobID, "object_key", c.objectKey, "error", itemErr)
		} else {
			succeeded++
			bytesFreed += freed
		}

		if w.PacingDelay > 0 {
			select {
			case <-time.After(w.PacingDelay):
			case <-ctx.Done():
			}
		}
	}

	finalStatus := "completed"
	var errSummary string
	if failed > 0 && succeeded > 0 {
		finalStatus = "partial_failed"
		errSummary = fmt.Sprintf("%d of %d items failed; active objects preserved for failed items", failed, len(candidates))
	} else if failed > 0 && succeeded == 0 {
		finalStatus = "failed"
		errSummary = fmt.Sprintf("all %d items failed; active objects preserved", failed)
	}

	w.finishJob(ctx, jobID, finalStatus, len(candidates), succeeded, failed, skipped, bytesFreed, errSummary)

	logStatus := "success"
	if finalStatus == "partial_failed" {
		logStatus = "partial"
	} else if finalStatus == "failed" {
		logStatus = "failed"
	}
	w.repo.LogActivity(ctx, ActivityEntry{
		Category:     "archive",
		Action:       "archive.job." + finalStatus,
		ActorRole:    triggerType,
		RTID:         scopeRTID,
		TargetType:   "archive_job",
		TargetID:     jobID,
		Status:       logStatus,
		Details:      map[string]any{"candidates": len(candidates), "succeeded": succeeded, "failed": failed, "skipped": skipped, "bytes_freed": bytesFreed, "dry_run": dryRun},
		ErrorMessage: errSummary,
	})

	return w.repo.GetArchiveJob(ctx, jobID)
}

func (w *ArchiveWorker) archiveSingleFile(
	ctx context.Context,
	jobID, itemID, storageObjectID, ownerScope, rtID, rwID string,
	moduleCode, submenuCode, category, entityType, entityID, entityLabel string,
	activeBucket, origKey, archiveBucket, archiveKey, origFilename, mimeType, expectedSHA string,
	uploadedAt time.Time,
) (int64, error) {
	metadataRecorded := false
	markFail := func(err error, revertActive bool) (int64, error) {
		if revertActive {
			_, _ = w.repo.DB().ExecContext(ctx, `UPDATE storage_objects SET storage_tier = 'active', updated_at = now() WHERE id = $1::uuid AND storage_tier = 'archiving'`, storageObjectID)
		}
		if !metadataRecorded {
			var archiveExists bool
			checkErr := w.repo.DB().QueryRowContext(ctx, `
				SELECT EXISTS (SELECT 1 FROM file_archives WHERE storage_object_id = $1::uuid)
			`, storageObjectID).Scan(&archiveExists)
			if checkErr == nil && !archiveExists {
				if cleanupErr := w.storage.RemoveBucketObject(ctx, archiveBucket, archiveKey); cleanupErr != nil && !errors.Is(cleanupErr, storage.ErrNotFound) {
					slog.Warn("failed to remove uncommitted archive copy", "object_key", archiveKey, "error", cleanupErr)
				}
			} else if checkErr != nil {
				slog.Warn("could not determine whether failed archive copy is referenced", "object_key", archiveKey, "error", checkErr)
			}
		}
		_, _ = w.repo.DB().ExecContext(ctx, `
			UPDATE archive_job_items SET status = 'failed', error_message = $2, processed_at = now() WHERE id = $1::uuid
		`, itemID, err.Error())
		return 0, err
	}

	// Mark object transitioning
	transition, err := w.repo.DB().ExecContext(ctx, `
		UPDATE storage_objects SET storage_tier = 'archiving', updated_at = now()
		WHERE id = $1::uuid AND storage_tier = 'active'
	`, storageObjectID)
	if err != nil {
		return markFail(err, false)
	}
	if affected, err := transition.RowsAffected(); err != nil {
		return markFail(err, false)
	} else if affected != 1 {
		return markFail(fmt.Errorf("storage object is no longer active"), false)
	}

	// STEP 1: Read active object, compute actual size & SHA-256, copy to archive bucket.
	srcReader, err := w.storage.GetBucketObject(ctx, activeBucket, origKey)
	if err != nil {
		return markFail(fmt.Errorf("read active object: %w", err), true)
	}
	srcBytes, readErr := io.ReadAll(srcReader.Body)
	_ = srcReader.Body.Close()
	if readErr != nil {
		return markFail(fmt.Errorf("stream active object: %w", readErr), true)
	}
	srcSize := int64(len(srcBytes))
	srcHashArr := sha256.Sum256(srcBytes)
	srcSHA := hex.EncodeToString(srcHashArr[:])

	// If storage_objects already has a real SHA-256 (not legacy 0000... placeholder), verify source integrity.
	if expectedSHA != "" && expectedSHA != strings.Repeat("0", 64) && expectedSHA != srcSHA {
		return markFail(fmt.Errorf("%w: active object checksum mismatch (expected %s, got %s)", ErrIntegrityFailed, expectedSHA, srcSHA), true)
	}

	if err := w.storage.PutBucketObject(ctx, archiveBucket, archiveKey, mimeType, bytes.NewReader(srcBytes), srcSize, map[string]string{
		"original-key": origKey,
		"sha256":       srcSHA,
		"owner-scope":  ownerScope,
	}); err != nil {
		return markFail(fmt.Errorf("copy to archive bucket: %w", err), true)
	}
	srcBytes = nil // release buffer immediately

	_, _ = w.repo.DB().ExecContext(ctx, `
		UPDATE archive_job_items SET archive_object_key = $2, step_reached = 'copied', size_bytes = $3 WHERE id = $1::uuid
	`, itemID, archiveKey, srcSize)

	if w.TestHookFailAfterStep != nil {
		if err := w.TestHookFailAfterStep("copied", origKey); err != nil {
			return markFail(err, true)
		}
	}

	// STEP 2: Verify size and SHA-256 by reading back from archive bucket.
	archSize, archSHA, err := storage.StreamBucketObjectSHA256(ctx, w.storage, archiveBucket, archiveKey)
	if err != nil {
		return markFail(fmt.Errorf("verify archive readback: %w", err), true)
	}
	if archSize != srcSize || archSHA != srcSHA {
		return markFail(fmt.Errorf("%w: archive verification mismatch (size %d vs %d, sha %s vs %s)", ErrIntegrityFailed, archSize, srcSize, archSHA, srcSHA), true)
	}

	_, _ = w.repo.DB().ExecContext(ctx, `
		UPDATE archive_job_items SET step_reached = 'verified', checksum_verified = true WHERE id = $1::uuid
	`, itemID)

	if w.TestHookFailAfterStep != nil {
		if err := w.TestHookFailAfterStep("verified", origKey); err != nil {
			return markFail(err, true)
		}
	}

	// STEP 3: Atomically record permanent archive metadata and update storage_objects tier to 'archived'.
	tx, err := w.repo.DB().BeginTx(ctx, nil)
	if err != nil {
		return markFail(fmt.Errorf("begin archive metadata tx: %w", err), true)
	}
	failTx := func(txErr error) (int64, error) {
		_ = tx.Rollback()
		return markFail(txErr, true)
	}

	var archiveID string
	err = tx.QueryRowContext(ctx, `
		INSERT INTO file_archives (
			storage_object_id, owner_scope, rt_id, rw_id, module_code, submenu_code,
			category, entity_type, entity_id, entity_label,
			original_bucket, original_object_key, archive_bucket, archive_object_key,
			original_filename, mime_type, size_bytes, sha256_checksum,
			uploaded_at, archived_at, archived_by_job_id, verification_status
		) VALUES (
			$1::uuid, $2, NULLIF($3, '')::uuid, NULLIF($4, '')::uuid, $5, $6,
			$7, $8, NULLIF($9, '')::uuid, NULLIF($10, ''),
			$11, $12, $13, $14,
			$15, $16, $17, $18,
			$19, now(), $20::uuid, 'verified'
		)
		ON CONFLICT (storage_object_id) DO UPDATE SET
			archive_object_key = EXCLUDED.archive_object_key,
			size_bytes = EXCLUDED.size_bytes,
			sha256_checksum = EXCLUDED.sha256_checksum,
			verification_status = 'verified',
			last_verified_at = now()
		RETURNING id
	`,
		storageObjectID, ownerScope, rtID, rwID, moduleCode, submenuCode,
		category, entityType, entityID, entityLabel,
		activeBucket, origKey, archiveBucket, archiveKey,
		origFilename, mimeType, archSize, archSHA,
		uploadedAt, jobID,
	).Scan(&archiveID)
	if err != nil {
		return failTx(fmt.Errorf("insert file_archives: %w", err))
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE storage_objects
		SET storage_tier = 'archived',
		    size_bytes = $2,
		    sha256_checksum = $3,
		    archived_at = now(),
		    updated_at = now()
		WHERE id = $1::uuid
	`, storageObjectID, archSize, archSHA); err != nil {
		return failTx(fmt.Errorf("update storage_objects tier: %w", err))
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE archive_job_items SET step_reached = 'metadata_recorded' WHERE id = $1::uuid
	`, itemID); err != nil {
		return failTx(fmt.Errorf("update job item metadata_recorded: %w", err))
	}

	if w.TestHookFailAfterStep != nil {
		if err := w.TestHookFailAfterStep("before_metadata_commit", origKey); err != nil {
			return failTx(err)
		}
	}

	if err := tx.Commit(); err != nil {
		return failTx(fmt.Errorf("commit archive metadata: %w", err))
	}
	metadataRecorded = true

	// STEP 4: ONLY AFTER copy + size/SHA256 verification + DB metadata commit succeeded,
	// remove the object from the active bucket!
	if err := w.storage.RemoveBucketObject(ctx, activeBucket, origKey); err != nil && !errors.Is(err, storage.ErrNotFound) {
		// Metadata is safely committed and archive is verified; active_deleted_at stays NULL
		// so SweepPendingActiveDeletes will finish deleting the active copy safely.
		_, _ = w.repo.DB().ExecContext(ctx, `
			UPDATE archive_job_items
			SET status = 'succeeded', error_message = $2, processed_at = now()
			WHERE id = $1::uuid
		`, itemID, "archived safely; deferred active delete: "+err.Error())
		return 0, nil
	}

	_, _ = w.repo.DB().ExecContext(ctx, `UPDATE file_archives SET active_deleted_at = now() WHERE id = $1::uuid`, archiveID)
	_, _ = w.repo.DB().ExecContext(ctx, `
		UPDATE archive_job_items
		SET step_reached = 'active_deleted', status = 'succeeded', processed_at = now()
		WHERE id = $1::uuid
	`, itemID)

	return archSize, nil
}

func (w *ArchiveWorker) recheckEligibility(ctx context.Context, cfg *RetentionConfig, storageObjectID, objectKey string) (bool, string) {
	where, args := buildEligibilityConditions(cfg, "", nil, nil, "", "", "")
	args = append(args, storageObjectID)
	var eligible bool
	err := w.repo.DB().QueryRowContext(ctx, fmt.Sprintf(`
		SELECT EXISTS (SELECT 1 FROM storage_objects so WHERE %s AND so.id = $%d::uuid)
	`, where, len(args)), args...).Scan(&eligible)
	if err != nil {
		return false, "eligibility_check_error"
	}
	if !eligible {
		return false, "active_reference_or_exempt"
	}
	return true, ""
}

func (w *ArchiveWorker) finishJob(ctx context.Context, jobID, status string, total, succeeded, failed, skipped int, bytesFreed int64, errSummary string) {
	_, _ = w.repo.DB().ExecContext(ctx, `
		UPDATE archive_jobs
		SET status = $2,
		    total_candidates = $3,
		    succeeded_count = $4,
		    failed_count = $5,
		    skipped_count = $6,
		    bytes_freed = $7,
		    error_summary = NULLIF($8, ''),
		    finished_at = now(),
		    updated_at = now()
		WHERE id = $1::uuid
	`, jobID, status, total, succeeded, failed, skipped, bytesFreed, errSummary)
}

// CopyOnlyArchiveObject performs a strictly NON-DESTRUCTIVE COPY-ONLY archive of a single
// storage_object from Active Storage into Archive Storage:
//  1. Reads source object from Active Storage and computes live SHA-256.
//  2. Copies object to Archive Storage (idempotent: avoids duplicate archive rows).
//  3. Re-reads destination object from Archive Storage and verifies size + SHA-256.
//  4. Re-verifies source object STILL EXISTS in Active Storage with identical SHA-256.
//  5. Records verified metadata in file_archives with active_deleted_at = NULL.
//  6. NEVER deletes or modifies the Active Storage object or PostgreSQL transaction data.
func (w *ArchiveWorker) CopyOnlyArchiveObject(ctx context.Context, storageObjectID string) (*FileArchive, error) {
	var (
		ownerScope, moduleCode, submenuCode, category, entityType string
		origBucket, origKey, origFilename, mimeType, expectedSHA  string
		rtID, rwID, entityID, entityLabel                         sql.NullString
		sizeBytes                                                 int64
		uploadedAt                                                time.Time
	)
	err := w.repo.DB().QueryRowContext(ctx, `
		SELECT owner_scope, rt_id::text, rw_id::text, module_code, submenu_code, category,
		       entity_type, entity_id::text, entity_label, active_bucket, object_key,
		       original_filename, mime_type, size_bytes, sha256_checksum, created_at
		FROM storage_objects
		WHERE id = $1::uuid
	`, storageObjectID).Scan(
		&ownerScope, &rtID, &rwID, &moduleCode, &submenuCode, &category,
		&entityType, &entityID, &entityLabel, &origBucket, &origKey,
		&origFilename, &mimeType, &sizeBytes, &expectedSHA, &uploadedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	// Idempotency: if a verified archive already exists for this storage_object_id, return it without duplicating.
	var existingID string
	if err := w.repo.DB().QueryRowContext(ctx, `
		SELECT id::text FROM file_archives WHERE storage_object_id = $1::uuid AND verification_status = 'verified' LIMIT 1
	`, storageObjectID).Scan(&existingID); err == nil && existingID != "" {
		return w.repo.GetArchiveByID(ctx, existingID)
	}

	// 1. Read source object from Active Storage.
	rd, err := w.storage.GetBucketObject(ctx, origBucket, origKey)
	if err != nil {
		return nil, fmt.Errorf("copy-only read active object %s/%s: %w", origBucket, origKey, err)
	}
	raw, readErr := io.ReadAll(io.LimitReader(rd.Body, 50<<20))
	_ = rd.Body.Close()
	if readErr != nil {
		return nil, fmt.Errorf("copy-only stream active object: %w", readErr)
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("%w: active source object is empty", ErrIntegrityFailed)
	}
	srcSHA := storage.SHA256Hex(raw)
	if expectedSHA != "" && srcSHA != expectedSHA {
		return nil, fmt.Errorf("%w: active source checksum mismatch", ErrIntegrityFailed)
	}

	// 2. Copy to Archive Storage.
	scopeSeg := "global"
	if rtID.Valid && rtID.String != "" {
		scopeSeg = "rt-" + rtID.String
	} else if rwID.Valid && rwID.String != "" {
		scopeSeg = "rw-" + rwID.String
	}
	archBucket := w.storage.ArchiveBucketName()
	archKey := fmt.Sprintf("archive/%s/%s/%04d/%02d/%s",
		scopeSeg, moduleCode, uploadedAt.UTC().Year(), uploadedAt.UTC().Month(), strings.TrimPrefix(origKey, "/"))
	ct := mimeType
	if ct == "" {
		ct = "application/octet-stream"
	}
	if err := w.storage.PutBucketObject(ctx, archBucket, archKey, ct, bytes.NewReader(raw), int64(len(raw)), nil); err != nil {
		return nil, fmt.Errorf("copy-only write archive object %s/%s: %w", archBucket, archKey, err)
	}

	// 3. Re-read destination from Archive Storage and verify size + SHA-256.
	dstSize, dstSHA, err := storage.StreamBucketObjectSHA256(ctx, w.storage, archBucket, archKey)
	if err != nil || dstSize != int64(len(raw)) || dstSHA != srcSHA {
		return nil, fmt.Errorf("%w: archive destination checksum verification failed (err=%v)", ErrIntegrityFailed, err)
	}

	// 4. Re-verify source object STILL EXISTS in Active Storage with identical SHA-256 (non-destructive guarantee).
	stillSize, stillSHA, err := storage.StreamBucketObjectSHA256(ctx, w.storage, origBucket, origKey)
	if err != nil || stillSize != int64(len(raw)) || stillSHA != srcSHA {
		return nil, fmt.Errorf("%w: non-destructive invariant violated on active object (err=%v)", ErrIntegrityFailed, err)
	}

	// 5. Record verified metadata in file_archives with active_deleted_at = NULL (never touching active copy!).
	var archiveID string
	err = w.repo.DB().QueryRowContext(ctx, `
		INSERT INTO file_archives (
			storage_object_id, owner_scope, rt_id, rw_id, module_code, submenu_code, category,
			entity_type, entity_id, entity_label, original_bucket, original_object_key,
			archive_bucket, archive_object_key, original_filename, mime_type, size_bytes,
			sha256_checksum, uploaded_at, archived_at, active_deleted_at, verification_status
		) VALUES (
			$1::uuid, $2, NULLIF($3, '')::uuid, NULLIF($4, '')::uuid, $5, $6, $7,
			$8, NULLIF($9, '')::uuid, NULLIF($10, ''), $11, $12,
			$13, $14, $15, $16, $17,
			$18, $19, now(), NULL, 'verified'
		)
		ON CONFLICT (storage_object_id) DO UPDATE SET
			archive_bucket = EXCLUDED.archive_bucket,
			archive_object_key = EXCLUDED.archive_object_key,
			size_bytes = EXCLUDED.size_bytes,
			sha256_checksum = EXCLUDED.sha256_checksum,
			verification_status = 'verified'
		RETURNING id::text
	`, storageObjectID, ownerScope, rtID.String, rwID.String, moduleCode, submenuCode, category,
		entityType, entityID.String, entityLabel.String, origBucket, origKey,
		archBucket, archKey, origFilename, ct, int64(len(raw)), srcSHA, uploadedAt,
	).Scan(&archiveID)
	if err != nil {
		return nil, fmt.Errorf("copy-only record file_archives metadata: %w", err)
	}

	w.repo.LogActivity(ctx, ActivityEntry{
		Category:   "archive",
		Action:     "archive.copy_only_verified",
		ActorRole:  "backup_worker",
		RTID:       rtID.String,
		RWID:       rwID.String,
		TargetType: "file_archive",
		TargetID:   archiveID,
		Status:     "success",
		Details: map[string]any{
			"mode":               "copy_only",
			"original_key":       origKey,
			"archive_key":        archKey,
			"size_bytes":         len(raw),
			"sha256":             srcSHA,
			"active_preserved":   true,
		},
	})

	return w.repo.GetArchiveByID(ctx, archiveID)
}

func sanitizeFilename(name string) string {
	clean := strings.TrimSpace(name)
	clean = strings.ReplaceAll(clean, "/", "_")
	clean = strings.ReplaceAll(clean, "\\", "_")
	clean = strings.ReplaceAll(clean, "..", "_")
	if clean == "" {
		return "file"
	}
	if len(clean) > 80 {
		return clean[len(clean)-80:]
	}
	return clean
}
