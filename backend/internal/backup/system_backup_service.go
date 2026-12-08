package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"social-finance/internal/config"
	"social-finance/internal/storage"
)

// PGDumpFunc streams a PostgreSQL custom-format dump into w.
// Injectable for isolated unit tests when pg_dump is not run directly.
type PGDumpFunc func(ctx context.Context, w io.Writer) error

type SystemBackupService struct {
	repo     *Repository
	storage  storage.MultiBucketService
	registry *storage.Registry
	capacity *CapacityService
	cfg      config.Config
	PGDump   PGDumpFunc
}

func importedComponentsMatch(manifestComponents []BackupManifestComponent, components []SystemBackupComponent) bool {
	dbComponents := make(map[string]SystemBackupComponent, len(components))
	for _, component := range components {
		if component.ComponentType != "manifest" && component.ComponentType != "manifest_checksum" {
			dbComponents[component.ComponentType] = component
		}
	}
	if len(manifestComponents) != len(dbComponents) {
		return false
	}
	for _, manifestComponent := range manifestComponents {
		component, ok := dbComponents[manifestComponent.Type]
		if !ok || component.SizeBytes != manifestComponent.SizeBytes || component.SHA256 != manifestComponent.SHA256 {
			return false
		}
		if component.ObjectCount != nil && *component.ObjectCount != manifestComponent.ObjectCount {
			return false
		}
	}
	return true
}

func NewSystemBackupService(repo *Repository, store storage.MultiBucketService, registry *storage.Registry, capSvc *CapacityService, cfg config.Config) *SystemBackupService {
	svc := &SystemBackupService{
		repo:     repo,
		storage:  store,
		registry: registry,
		capacity: capSvc,
		cfg:      cfg,
	}
	svc.PGDump = svc.defaultPGDump
	return svc
}

func (s *SystemBackupService) defaultPGDump(ctx context.Context, w io.Writer) error {
	args := []string{
		"--format=custom",
		"--compress=6",
		"--no-owner",
		"--no-privileges",
		"--lock-wait-timeout=30000",
		"-h", s.cfg.DBHost,
		"-p", s.cfg.DBPort,
		"-U", s.cfg.DBUser,
		s.cfg.DBName,
	}
	cmd := exec.CommandContext(ctx, "pg_dump", args...)
	// Pass PGPASSWORD via env ONLY (never CLI args so it cannot appear in ps aux).
	cmd.Env = append(os.Environ(), "PGPASSWORD="+s.cfg.DBPassword)
	var stderr bytes.Buffer
	cmd.Stdout = w
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 400 {
			msg = msg[:400]
		}
		return fmt.Errorf("pg_dump failed: %w (%s)", err, msg)
	}
	return nil
}

// QueueBackup validates capacity limits (NEVER auto-prunes) and queues a new System Backup.
func (s *SystemBackupService) QueueBackup(ctx context.Context, actorID, actorName, triggerType, idempotencyKey, ipAddr, reqID string) (*SystemBackup, error) {
	if !validBackupSigningKey(s.cfg.BackupSigningKey) {
		return nil, fmt.Errorf("BACKUP_SIGNING_KEY must be configured with at least 32 bytes")
	}
	if idempotencyKey != "" {
		var existingID string
		err := s.repo.DB().QueryRowContext(ctx, `SELECT id FROM system_backups WHERE idempotency_key = $1 AND deleted_at IS NULL`, idempotencyKey).Scan(&existingID)
		if err == nil && existingID != "" {
			return s.repo.GetSystemBackup(ctx, existingID)
		}
	}

	var running bool
	_ = s.repo.DB().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM system_backups WHERE status = 'running')`).Scan(&running)
	if running {
		return nil, ErrJobAlreadyRunning
	}

	capStatus, err := s.capacity.Evaluate(ctx)
	if err != nil {
		return nil, err
	}
	if !capStatus.CanCreateBackup {
		s.capacity.NotifySuperAdminsIfThresholdCrossed(ctx, capStatus)
		reason := "Kapasitas System Backup penuh"
		if len(capStatus.Reasons) > 0 {
			reason = strings.Join(capStatus.Reasons, " ")
		}
		s.repo.LogActivity(ctx, ActivityEntry{
			Category:     "system_backup",
			Action:       "system_backup.blocked_capacity_full",
			ActorUserID:  actorID,
			ActorName:    actorName,
			ActorRole:    "super_admin",
			TargetType:   "system_backup",
			TargetID:     "capacity_guard",
			Status:       "denied",
			ErrorMessage: reason,
			IPAddress:    ipAddr,
			RequestID:    reqID,
		})
		return nil, fmt.Errorf("%w: %s", ErrCapacityFull, reason)
	}

	now := time.Now().UTC()
	backupID := uuid.NewString()
	backupCode := fmt.Sprintf("sf-bkp-%s-%s", now.Format("20060102-150405"), backupID[:6])
	prefixKey := fmt.Sprintf("backups/%04d/%02d/%s", now.Year(), now.Month(), backupCode)
	schemaVer := s.repo.GetDBSchemaVersion(ctx)
	appVer := s.cfg.AppVersion
	if appVer == "" {
		appVer = "urena-dev"
	}

	_, err = s.repo.DB().ExecContext(ctx, `
		INSERT INTO system_backups (
			id, idempotency_key, backup_code, source, original_backup_id,
			trigger_type, triggered_by, app_version, db_schema_version,
			status, integrity_status, hmac_status, backup_bucket, prefix_key,
			is_same_host_warning, original_backup_at
		) VALUES (
			$1::uuid, NULLIF($2, ''), $3, 'generated', $1::uuid,
			$4, NULLIF($5, '')::uuid, $6, $7,
			'queued', 'pending', 'verified', $8, $9,
			true, $10
		)
	`, backupID, idempotencyKey, backupCode, triggerType, actorID, appVer, schemaVer, s.storage.BackupBucketName(), prefixKey, now)
	if err != nil {
		return nil, fmt.Errorf("queue system backup: %w", err)
	}

	s.repo.LogActivity(ctx, ActivityEntry{
		Category:    "system_backup",
		Action:      "system_backup.queued",
		ActorUserID: actorID,
		ActorName:   actorName,
		ActorRole:   "super_admin",
		TargetType:  "system_backup",
		TargetID:    backupID,
		Status:      "success",
		Details:     map[string]any{"backup_code": backupCode, "trigger_type": triggerType},
		IPAddress:   ipAddr,
		RequestID:   reqID,
	})

	return s.repo.GetSystemBackup(ctx, backupID)
}

// ReconcileOnStartup marks interrupted backups as failed and removes only
// objects beneath their generated backup prefixes. Failed rows are retried so
// a storage outage cannot strand partial objects permanently.
func (s *SystemBackupService) ReconcileOnStartup(ctx context.Context) error {
	conn, err := s.repo.DB().Conn(ctx)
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

	rows, err := s.repo.DB().QueryContext(ctx, `
		SELECT id, backup_code, backup_bucket, prefix_key, status
		FROM system_backups
		WHERE source = 'generated'
		  AND deleted_at IS NULL
		  AND status IN ('running', 'failed')
		ORDER BY created_at
	`)
	if err != nil {
		return fmt.Errorf("list interrupted system backups: %w", err)
	}
	type incompleteBackup struct {
		id, code, bucket, prefix, status string
	}
	var incomplete []incompleteBackup
	for rows.Next() {
		var backup incompleteBackup
		if err := rows.Scan(&backup.id, &backup.code, &backup.bucket, &backup.prefix, &backup.status); err != nil {
			rows.Close()
			return fmt.Errorf("scan interrupted system backup: %w", err)
		}
		incomplete = append(incomplete, backup)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("read interrupted system backups: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close interrupted system backups: %w", err)
	}

	var reconciliationErrors []error
	for _, backup := range incomplete {
		if backup.status == "running" {
			_, err := s.repo.DB().ExecContext(ctx, `
		UPDATE system_backups
		SET status = 'failed',
		    error_message = COALESCE(error_message, 'Backup worker interrupted before completion'),
		    finished_at = COALESCE(finished_at, now()),
		    updated_at = now()
		WHERE id = $1::uuid AND status = 'running'
	`, backup.id)
			if err != nil {
				reconciliationErrors = append(reconciliationErrors, fmt.Errorf("mark interrupted backup %s failed: %w", backup.id, err))
				continue
			}
		}

		parts := strings.Split(backup.prefix, "/")
		if backup.bucket == "" || len(parts) != 4 || parts[0] != "backups" ||
			len(parts[1]) != 4 || strings.Trim(parts[1], "0123456789") != "" ||
			len(parts[2]) != 2 || strings.Trim(parts[2], "0123456789") != "" ||
			parts[3] != backup.code {
			reconciliationErrors = append(reconciliationErrors, fmt.Errorf("incomplete backup %s has an invalid generated object bucket or prefix", backup.id))
			continue
		}
		objects, err := s.storage.ListBucketObjects(ctx, backup.bucket, strings.TrimRight(backup.prefix, "/")+"/")
		if err != nil {
			reconciliationErrors = append(reconciliationErrors, fmt.Errorf("list partial objects for backup %s: %w", backup.id, err))
			continue
		}
		for _, object := range objects {
			if err := s.storage.RemoveBucketObject(ctx, backup.bucket, object.Key); err != nil && !errors.Is(err, storage.ErrNotFound) {
				reconciliationErrors = append(reconciliationErrors, fmt.Errorf("remove partial backup object %s: %w", object.Key, err))
			}
		}
	}

	if s.registry != nil {
		if _, err := s.registry.FlushDeferredDeletes(ctx, s.storage); err != nil {
			reconciliationErrors = append(reconciliationErrors, fmt.Errorf("flush deferred storage deletes: %w", err))
		}
	}
	return errors.Join(reconciliationErrors...)
}

// ExecuteBackup runs the coordinated PostgreSQL + RustFS Active + RustFS Archive backup set.
func (s *SystemBackupService) ExecuteBackup(ctx context.Context, backupID string) (*SystemBackup, error) {
	if !validBackupSigningKey(s.cfg.BackupSigningKey) {
		return s.failAndGet(ctx, backupID, "BACKUP_SIGNING_KEY must be configured with at least 32 bytes")
	}
	conn, err := s.repo.DB().Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	var locked bool
	if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, AdvisoryLockSystemBackup).Scan(&locked); err != nil {
		return nil, fmt.Errorf("acquire backup advisory lock: %w", err)
	}
	if !locked {
		return nil, ErrJobAlreadyRunning
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, AdvisoryLockSystemBackup)
	}()

	// Re-check capacity right before writing bytes
	capStatus, err := s.capacity.Evaluate(ctx)
	if err != nil {
		return nil, err
	}
	if !capStatus.CanCreateBackup {
		return s.failAndGet(ctx, backupID, "Capacity full before execution: "+strings.Join(capStatus.Reasons, "; "))
	}

	// Mark running -> this signals ArchiveWorker to pause AND S3Storage to defer physical deletes!
	startedAt := time.Now().UTC()
	var backupCode, prefixKey, appVersion, backupBucket string
	var origAt time.Time
	var schemaVer int
	err = s.repo.DB().QueryRowContext(ctx, `
		UPDATE system_backups
		SET status = 'running', started_at = $2, updated_at = now()
		WHERE id = $1::uuid AND status = 'queued'
		RETURNING backup_code, prefix_key, app_version, db_schema_version, backup_bucket, original_backup_at
	`, backupID, startedAt).Scan(&backupCode, &prefixKey, &appVersion, &schemaVer, &backupBucket, &origAt)
	if errors.Is(err, sql.ErrNoRows) {
		return s.repo.GetSystemBackup(ctx, backupID)
	}
	if err != nil {
		return nil, err
	}

	// Flush only after the backup has left running state; a failed catalog write
	// must not allow deferred mutations to run against an incomplete snapshot.
	defer func() {
		var status string
		if err := s.repo.DB().QueryRowContext(context.Background(), `SELECT status FROM system_backups WHERE id = $1::uuid`, backupID).Scan(&status); err != nil {
			slog.Warn("cannot determine backup state before flushing deferred deletes", "backup_id", backupID, "error", err)
			return
		}
		if status == "running" {
			slog.Error("leaving deferred deletes queued because backup is still running", "backup_id", backupID)
			return
		}
		if s.registry != nil {
			if n, fErr := s.registry.FlushDeferredDeletes(context.Background(), s.storage); fErr != nil {
				slog.Warn("flush deferred deletes after backup failed", "error", fErr)
			} else if n > 0 {
				slog.Info("flushed deferred deletes after backup", "count", n)
			}
		}
	}()

	var components []BackupManifestComponent
	var allIndex []ObjectIndexEntry

	// 1. PostgreSQL custom dump (streaming via io.Pipe directly to RustFS!)
	pgKey := prefixKey + "/postgres.dump"
	pgSize, pgSHA, err := s.streamToBucket(ctx, backupBucket, pgKey, "application/octet-stream", func(w io.Writer) error {
		return s.PGDump(ctx, w)
	})
	if err != nil {
		return s.failAndGet(ctx, backupID, "postgres dump failed: "+err.Error())
	}
	if err := s.upsertComponent(ctx, backupID, "postgres", pgKey, pgSize, nil, pgSHA, "verified", ""); err != nil {
		return s.failAndGet(ctx, backupID, "record postgres component failed: "+err.Error())
	}
	components = append(components, BackupManifestComponent{
		Type: "postgres", Filename: "postgres.dump", ObjectKey: pgKey, SizeBytes: pgSize, SHA256: pgSHA,
	})

	// 2. DB Summary JSON (Tier 1 Import for Browsing — read-only row counts without executing SQL)
	dbSummary := s.collectDBSummary(ctx, schemaVer)
	dbSummaryBytes, _ := json.MarshalIndent(dbSummary, "", "  ")
	dbSummarySHA := storage.SHA256Hex(dbSummaryBytes)
	dbSummaryKey := prefixKey + "/db-summary.json"
	if err := s.storage.PutBucketObject(ctx, backupBucket, dbSummaryKey, "application/json", bytes.NewReader(dbSummaryBytes), int64(len(dbSummaryBytes)), nil); err != nil {
		return s.failAndGet(ctx, backupID, "upload db-summary failed: "+err.Error())
	}
	if err := s.upsertComponent(ctx, backupID, "db_summary", dbSummaryKey, int64(len(dbSummaryBytes)), nil, dbSummarySHA, "verified", ""); err != nil {
		return s.failAndGet(ctx, backupID, "record db-summary component failed: "+err.Error())
	}
	components = append(components, BackupManifestComponent{
		Type: "db_summary", Filename: "db-summary.json", ObjectKey: dbSummaryKey, SizeBytes: int64(len(dbSummaryBytes)), SHA256: dbSummarySHA,
	})

	// Load metadata lookup map for enriching objects-index.json.gz
	metaMap := s.loadObjectMetaMap(ctx)

	// 3. RustFS Active Bucket Snapshot (streaming tar.gz -> RustFS)
	activeKey := prefixKey + "/rustfs-active.tar.gz"
	activeSize, activeSHA, activeCount, activeEntries, err := s.snapshotBucketToTarGz(ctx, s.storage.ActiveBucketName(), "active", backupBucket, activeKey, metaMap)
	if err != nil {
		return s.failAndGet(ctx, backupID, "rustfs active snapshot failed: "+err.Error())
	}
	if err := s.upsertComponent(ctx, backupID, "rustfs_active", activeKey, activeSize, &activeCount, activeSHA, "verified", ""); err != nil {
		return s.failAndGet(ctx, backupID, "record active storage component failed: "+err.Error())
	}
	allIndex = append(allIndex, activeEntries...)
	components = append(components, BackupManifestComponent{
		Type: "rustfs_active", Filename: "rustfs-active.tar.gz", ObjectKey: activeKey, SizeBytes: activeSize, ObjectCount: activeCount, SHA256: activeSHA,
	})

	// 4. RustFS Archive Bucket Snapshot (streaming tar.gz -> RustFS)
	archiveKey := prefixKey + "/rustfs-archive.tar.gz"
	archiveSize, archiveSHA, archiveCount, archiveEntries, err := s.snapshotBucketToTarGz(ctx, s.storage.ArchiveBucketName(), "archive", backupBucket, archiveKey, metaMap)
	if err != nil {
		return s.failAndGet(ctx, backupID, "rustfs archive snapshot failed: "+err.Error())
	}
	if err := s.upsertComponent(ctx, backupID, "rustfs_archive", archiveKey, archiveSize, &archiveCount, archiveSHA, "verified", ""); err != nil {
		return s.failAndGet(ctx, backupID, "record archive storage component failed: "+err.Error())
	}
	allIndex = append(allIndex, archiveEntries...)
	components = append(components, BackupManifestComponent{
		Type: "rustfs_archive", Filename: "rustfs-archive.tar.gz", ObjectKey: archiveKey, SizeBytes: archiveSize, ObjectCount: archiveCount, SHA256: archiveSHA,
	})

	// 5. Objects Index (gzipped JSON for instant Tier 1 Import for Browsing)
	idxKey := prefixKey + "/objects-index.json.gz"
	var idxBuf bytes.Buffer
	gzw := gzip.NewWriter(&idxBuf)
	if err := json.NewEncoder(gzw).Encode(allIndex); err != nil {
		_ = gzw.Close()
		return s.failAndGet(ctx, backupID, "encode objects index failed: "+err.Error())
	}
	if err := gzw.Close(); err != nil {
		return s.failAndGet(ctx, backupID, "compress objects index failed: "+err.Error())
	}
	idxBytes := idxBuf.Bytes()
	idxSHA := storage.SHA256Hex(idxBytes)
	if err := s.storage.PutBucketObject(ctx, backupBucket, idxKey, "application/gzip", bytes.NewReader(idxBytes), int64(len(idxBytes)), nil); err != nil {
		return s.failAndGet(ctx, backupID, "upload objects-index failed: "+err.Error())
	}
	idxCount := len(allIndex)
	if err := s.upsertComponent(ctx, backupID, "objects_index", idxKey, int64(len(idxBytes)), &idxCount, idxSHA, "verified", ""); err != nil {
		return s.failAndGet(ctx, backupID, "record objects-index component failed: "+err.Error())
	}
	components = append(components, BackupManifestComponent{
		Type: "objects_index", Filename: "objects-index.json.gz", ObjectKey: idxKey, SizeBytes: int64(len(idxBytes)), ObjectCount: idxCount, SHA256: idxSHA,
	})

	// 6. Manifest + HMAC + manifest.sha256
	finishedAt := time.Now().UTC()
	rootSHA := computeRootSHA256(components)
	manifest := BackupManifest{
		FormatVersion:    "1.0",
		BackupID:         backupID,
		BackupCode:       backupCode,
		Source:           "generated",
		OriginalBackupAt: origAt,
		StartedAt:        startedAt,
		FinishedAt:       finishedAt,
		AppVersion:       appVersion,
		DBSchemaVersion:  schemaVer,
		ActiveBucket:     s.storage.ActiveBucketName(),
		ArchiveBucket:    s.storage.ArchiveBucketName(),
		ConsistencyNote:  "Coordinated snapshot: the exclusive backup consistency lock pauses archive movement and active-bucket uploads/deletes for the entire pg_dump and RustFS snapshot window.",
		Components:       components,
		RootSHA256:       rootSHA,
		Status:           "completed",
	}
	manifest.ManifestHMAC = s.signRoot(backupID, backupCode, rootSHA)

	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return s.failAndGet(ctx, backupID, "marshal manifest: "+err.Error())
	}
	manifestSHA := storage.SHA256Hex(manifestBytes)
	manifestKey := prefixKey + "/manifest.json"
	if err := s.storage.PutBucketObject(ctx, backupBucket, manifestKey, "application/json", bytes.NewReader(manifestBytes), int64(len(manifestBytes)), nil); err != nil {
		return s.failAndGet(ctx, backupID, "upload manifest failed: "+err.Error())
	}
	if err := s.upsertComponent(ctx, backupID, "manifest", manifestKey, int64(len(manifestBytes)), nil, manifestSHA, "verified", ""); err != nil {
		return s.failAndGet(ctx, backupID, "record manifest component failed: "+err.Error())
	}

	checksumText := fmt.Sprintf("%s  manifest.json\n%s  root_sha256\n", manifestSHA, rootSHA)
	checksumKey := prefixKey + "/manifest.sha256"
	checksumSHA := storage.SHA256Hex([]byte(checksumText))
	if err := s.storage.PutBucketObject(ctx, backupBucket, checksumKey, "text/plain", strings.NewReader(checksumText), int64(len(checksumText)), nil); err != nil {
		return s.failAndGet(ctx, backupID, "upload manifest checksum failed: "+err.Error())
	}
	if err := s.upsertComponent(ctx, backupID, "manifest_checksum", checksumKey, int64(len(checksumText)), nil, checksumSHA, "verified", ""); err != nil {
		return s.failAndGet(ctx, backupID, "record manifest checksum component failed: "+err.Error())
	}

	totalBytes := pgSize + int64(len(dbSummaryBytes)) + activeSize + archiveSize + int64(len(idxBytes)) + int64(len(manifestBytes)) + int64(len(checksumText))

	// 7. Mandatory post-upload readback verification BEFORE marking status='completed'.
	// Ensures every required object exists in RustFS with exact byte length and SHA-256.
	verifyTargets := make([]struct {
		compType, key, sha string
		size               int64
	}, 0, len(components)+2)
	for _, c := range components {
		verifyTargets = append(verifyTargets, struct {
			compType, key, sha string
			size               int64
		}{c.Type, c.ObjectKey, c.SHA256, c.SizeBytes})
	}
	verifyTargets = append(verifyTargets,
		struct {
			compType, key, sha string
			size               int64
		}{"manifest", manifestKey, manifestSHA, int64(len(manifestBytes))},
		struct {
			compType, key, sha string
			size               int64
		}{"manifest_checksum", checksumKey, checksumSHA, int64(len(checksumText))},
	)
	var postUploadErrors []string
	for _, vt := range verifyTargets {
		gotSize, gotSHA, vErr := storage.StreamBucketObjectSHA256(ctx, s.storage, backupBucket, vt.key)
		if vErr != nil {
			postUploadErrors = append(postUploadErrors, fmt.Sprintf("%s: post-upload readback failed (%s)", vt.compType, sanitizeOperatorError(vErr)))
			_, _ = s.repo.DB().ExecContext(ctx, `UPDATE system_backup_components SET status = 'mismatch', error_message = $3 WHERE backup_id = $1::uuid AND component_type = $2`,
				backupID, vt.compType, "post-upload readback failed: "+sanitizeOperatorError(vErr))
			continue
		}
		if gotSize != vt.size || gotSHA != vt.sha {
			reason := fmt.Sprintf("post-upload integrity mismatch (size %d!=%d or sha mismatch)", gotSize, vt.size)
			postUploadErrors = append(postUploadErrors, vt.compType+": "+reason)
			_, _ = s.repo.DB().ExecContext(ctx, `UPDATE system_backup_components SET status = 'mismatch', error_message = $3 WHERE backup_id = $1::uuid AND component_type = $2`,
				backupID, vt.compType, reason)
		}
	}
	if len(postUploadErrors) > 0 {
		errMsg := strings.Join(postUploadErrors, "; ")
		_, _ = s.repo.DB().ExecContext(ctx, `
			UPDATE system_backups
			SET status = 'corrupted',
			    integrity_status = 'failed',
			    hmac_status = 'failed',
			    error_message = $2,
			    finished_at = now(),
			    updated_at = now()
			WHERE id = $1::uuid
		`, backupID, errMsg)
		s.repo.LogActivity(ctx, ActivityEntry{
			Category:     "system_backup",
			Action:       "system_backup.integrity_failed",
			ActorRole:    "backup_worker",
			TargetType:   "system_backup",
			TargetID:     backupID,
			Status:       "failed",
			ErrorMessage: errMsg,
			Details:      map[string]any{"backup_code": backupCode, "stage": "post_upload_verification"},
		})
		return s.repo.GetSystemBackup(ctx, backupID)
	}

	_, err = s.repo.DB().ExecContext(ctx, `
		UPDATE system_backups
		SET status = 'completed',
		    integrity_status = 'verified',
		    hmac_status = 'verified',
		    manifest_object_key = $2,
		    manifest_sha256 = $3,
		    root_sha256 = $4,
		    manifest_json = $5,
		    db_summary_json = $6,
		    db_size_bytes = $7,
		    active_storage_size_bytes = $8,
		    archive_storage_size_bytes = $9,
		    total_size_bytes = $10,
		    finished_at = $11,
		    verified_at = $11,
		    updated_at = now()
		WHERE id = $1::uuid
	`, backupID, manifestKey, manifestSHA, rootSHA, manifestBytes, dbSummaryBytes, pgSize, activeSize, archiveSize, totalBytes, finishedAt)
	if err != nil {
		if failErr := s.failBackup(ctx, backupID, "finalize system_backups failed: "+err.Error()); failErr != nil {
			return nil, errors.Join(fmt.Errorf("finalize system_backups: %w", err), failErr)
		}
		return nil, fmt.Errorf("finalize system_backups: %w", err)
	}

	s.repo.LogActivity(ctx, ActivityEntry{
		Category:   "system_backup",
		Action:     "system_backup.completed",
		ActorRole:  "backup_worker",
		TargetType: "system_backup",
		TargetID:   backupID,
		Status:     "success",
		Details: map[string]any{
			"backup_code":      backupCode,
			"db_size_bytes":    pgSize,
			"active_bytes":     activeSize,
			"archive_bytes":    archiveSize,
			"total_size_bytes": totalBytes,
			"root_sha256":      rootSHA,
		},
	})

	// Evaluate capacity thresholds after backup completes and notify SuperAdmins if >= warning threshold.
	if postCap, cErr := s.capacity.Evaluate(ctx); cErr == nil {
		s.capacity.NotifySuperAdminsIfThresholdCrossed(ctx, postCap)
	}

	return s.repo.GetSystemBackup(ctx, backupID)
}

func (s *SystemBackupService) signRoot(backupID, backupCode, rootSHA string) string {
	key := strings.TrimSpace(s.cfg.BackupSigningKey)
	if len([]byte(key)) < 32 {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(backupID + "|" + backupCode + "|" + rootSHA))
	return hex.EncodeToString(mac.Sum(nil))
}

func validBackupSigningKey(key string) bool {
	return len([]byte(strings.TrimSpace(key))) >= 32
}

func computeRootSHA256(comps []BackupManifestComponent) string {
	cp := append([]BackupManifestComponent(nil), comps...)
	sort.Slice(cp, func(i, j int) bool { return cp[i].Type < cp[j].Type })
	h := sha256.New()
	for _, c := range cp {
		h.Write([]byte(c.Type + ":" + c.SHA256 + "\n"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// streamToBucket streams producer output directly to RustFS via io.Pipe while calculating SHA-256 and byte length.
func (s *SystemBackupService) streamToBucket(ctx context.Context, bucket, key, contentType string, produce func(w io.Writer) error) (int64, string, error) {
	pr, pw := io.Pipe()
	h := sha256.New()
	var written int64
	errCh := make(chan error, 1)

	go func() {
		mw := io.MultiWriter(pw, h)
		cw := &countingWriter{w: mw, n: &written}
		err := produce(cw)
		_ = pw.CloseWithError(err)
		errCh <- err
	}()

	putErr := s.storage.PutBucketObject(ctx, bucket, key, contentType, pr, -1, nil)
	_ = pr.Close()
	prodErr := <-errCh

	if prodErr != nil {
		_ = s.storage.RemoveBucketObject(context.Background(), bucket, key)
		return 0, "", prodErr
	}
	if putErr != nil {
		return 0, "", putErr
	}
	return written, hex.EncodeToString(h.Sum(nil)), nil
}

type countingWriter struct {
	w io.Writer
	n *int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	*c.n += int64(n)
	return n, err
}

func (s *SystemBackupService) snapshotBucketToTarGz(ctx context.Context, srcBucket, tier, dstBucket, dstKey string, metaMap map[string]ObjectIndexEntry) (int64, string, int, []ObjectIndexEntry, error) {
	objs, err := s.storage.ListBucketObjects(ctx, srcBucket, "")
	if err != nil {
		return 0, "", 0, nil, err
	}

	var entries []ObjectIndexEntry
	size, sum, err := s.streamToBucket(ctx, dstBucket, dstKey, "application/gzip", func(w io.Writer) error {
		gz := gzip.NewWriter(w)
		tw := tar.NewWriter(gz)
		for _, obj := range objs {
			if ctx.Err() != nil {
				_ = tw.Close()
				_ = gz.Close()
				return ctx.Err()
			}
			rd, gErr := s.storage.GetBucketObject(ctx, srcBucket, obj.Key)
			if gErr != nil {
				_ = tw.Close()
				_ = gz.Close()
				return fmt.Errorf("listed object %s/%s could not be read: %w", srcBucket, obj.Key, gErr)
			}
			hdr := &tar.Header{
				Name:    obj.Key,
				Mode:    0644,
				Size:    rd.Size,
				ModTime: obj.LastModified,
			}
			if err := tw.WriteHeader(hdr); err != nil {
				_ = rd.Body.Close()
				_ = tw.Close()
				_ = gz.Close()
				return err
			}
			oh := sha256.New()
			n, cErr := io.Copy(io.MultiWriter(tw, oh), rd.Body)
			_ = rd.Body.Close()
			if cErr != nil {
				_ = tw.Close()
				_ = gz.Close()
				return cErr
			}
			entry := ObjectIndexEntry{
				Bucket:       srcBucket,
				Tier:         tier,
				ObjectKey:    obj.Key,
				MimeType:     rd.ContentType,
				SizeBytes:    n,
				SHA256:       hex.EncodeToString(oh.Sum(nil)),
				LastModified: obj.LastModified,
			}
			if m, ok := metaMap[obj.Key]; ok {
				entry.OwnerScope = m.OwnerScope
				entry.RTID = m.RTID
				entry.ModuleCode = m.ModuleCode
				entry.SubmenuCode = m.SubmenuCode
				entry.Category = m.Category
				entry.EntityLabel = m.EntityLabel
				entry.Filename = m.Filename
			}
			entries = append(entries, entry)
		}
		if err := tw.Close(); err != nil {
			_ = gz.Close()
			return err
		}
		return gz.Close()
	})
	if err != nil {
		return 0, "", 0, nil, err
	}
	return size, sum, len(entries), entries, nil
}

func (s *SystemBackupService) loadObjectMetaMap(ctx context.Context) map[string]ObjectIndexEntry {
	m := make(map[string]ObjectIndexEntry)
	rows, err := s.repo.DB().QueryContext(ctx, `
		SELECT object_key, owner_scope, COALESCE(rt_id::text,''), module_code, submenu_code, category, COALESCE(entity_label,''), original_filename
		FROM storage_objects
	`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var k string
			var e ObjectIndexEntry
			if err := rows.Scan(&k, &e.OwnerScope, &e.RTID, &e.ModuleCode, &e.SubmenuCode, &e.Category, &e.EntityLabel, &e.Filename); err == nil {
				m[k] = e
			}
		}
	}
	arows, err := s.repo.DB().QueryContext(ctx, `
		SELECT archive_object_key, owner_scope, COALESCE(rt_id::text,''), module_code, submenu_code, category, COALESCE(entity_label,''), original_filename
		FROM file_archives
	`)
	if err == nil {
		defer arows.Close()
		for arows.Next() {
			var k string
			var e ObjectIndexEntry
			if err := arows.Scan(&k, &e.OwnerScope, &e.RTID, &e.ModuleCode, &e.SubmenuCode, &e.Category, &e.EntityLabel, &e.Filename); err == nil {
				m[k] = e
			}
		}
	}
	return m
}

func (s *SystemBackupService) collectDBSummary(ctx context.Context, schemaVer int) DBSummary {
	sum := DBSummary{
		GeneratedAt:     time.Now().UTC(),
		DBSchemaVersion: schemaVer,
		TableCounts:     make(map[string]int64),
	}
	tables := []string{
		"rts", "rws", "users", "households", "residents", "bills", "payments",
		"transactions", "rw_transactions", "activities", "announcements", "banners",
		"notification_logs", "patrol_photos", "paket_photos", "security_guest_books",
		"storage_objects", "file_archives",
	}
	for _, tbl := range tables {
		var cnt int64
		if err := s.repo.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM "+tbl).Scan(&cnt); err == nil {
			sum.TableCounts[tbl] = cnt
		}
	}
	sum.RTCount = sum.TableCounts["rts"]
	sum.RWCount = sum.TableCounts["rws"]
	return sum
}

func (s *SystemBackupService) upsertComponent(ctx context.Context, backupID, compType, objKey string, size int64, objCount *int, sha, status, errMsg string) error {
	_, err := s.repo.DB().ExecContext(ctx, `
		INSERT INTO system_backup_components (
			backup_id, component_type, object_key, size_bytes, object_count, sha256_checksum, status, error_message, started_at, finished_at
		) VALUES (
			$1::uuid, $2, $3, $4, $5, $6, $7, NULLIF($8, ''), now(), now()
		)
		ON CONFLICT (backup_id, component_type) DO UPDATE SET
			object_key = EXCLUDED.object_key,
			size_bytes = EXCLUDED.size_bytes,
			object_count = EXCLUDED.object_count,
			sha256_checksum = EXCLUDED.sha256_checksum,
			status = EXCLUDED.status,
			error_message = EXCLUDED.error_message,
			finished_at = now()
	`, backupID, compType, objKey, size, objCount, sha, status, errMsg)
	if err != nil {
		return fmt.Errorf("upsert backup component %s: %w", compType, err)
	}
	return nil
}

func (s *SystemBackupService) failBackup(ctx context.Context, backupID, msg string) error {
	result, err := s.repo.DB().ExecContext(ctx, `
		UPDATE system_backups
		SET status = 'failed', integrity_status = 'failed', error_message = $2, finished_at = now(), updated_at = now()
		WHERE id = $1::uuid
	`, backupID, msg)
	if err != nil {
		return fmt.Errorf("mark backup %s failed: %w", backupID, err)
	}
	if count, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("check failed backup update: %w", err)
	} else if count != 1 {
		return fmt.Errorf("mark backup %s failed: expected one row, updated %d", backupID, count)
	}
	s.repo.LogActivity(ctx, ActivityEntry{
		Category:     "system_backup",
		Action:       "system_backup.failed",
		ActorRole:    "backup_worker",
		TargetType:   "system_backup",
		TargetID:     backupID,
		Status:       "failed",
		ErrorMessage: msg,
	})
	return nil
}

func (s *SystemBackupService) failAndGet(ctx context.Context, backupID, msg string) (*SystemBackup, error) {
	if err := s.failBackup(ctx, backupID, msg); err != nil {
		return nil, errors.Join(errors.New(msg), err)
	}
	return s.repo.GetSystemBackup(ctx, backupID)
}

// isStorageAccessOrTransportError returns true when an S3 read failed due to
// permission/IAM isolation (e.g., sf-api denied backup bucket) or transient
// network/service unavailability — NEVER due to missing/corrupted backup data.
func isStorageAccessOrTransportError(err error) bool {
	if err == nil || errors.Is(err, storage.ErrNotFound) {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, marker := range []string{
		"access denied", "accessdenied", "forbidden", "status code 403", "403",
		"unauthorized", "status code 401", "invalidaccesskeyid", "signaturedoesnotmatch",
		"connection refused", "connection reset", "i/o timeout", "context deadline exceeded",
		"timeout", "service unavailable", "502", "503", "504", "no such host",
		"broken pipe", "unexpected eof", "network is unreachable",
	} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

// sanitizeOperatorError produces a concise, human-readable error without credentials.
func sanitizeOperatorError(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	lower := strings.ToLower(msg)
	if strings.Contains(lower, "access denied") || strings.Contains(lower, "accessdenied") || strings.Contains(lower, "403") {
		return "storage access denied (requires backup-worker identity)"
	}
	if errors.Is(err, storage.ErrNotFound) || strings.Contains(lower, "nosuchkey") || strings.Contains(lower, "not found") {
		return "object not found in backup bucket"
	}
	if len(msg) > 200 {
		msg = msg[:200]
	}
	return msg
}

// VerifyBackupIntegrity recalculates SHA-256 byte-for-byte for every component in RustFS.
// CRITICAL: Storage permission/access errors (e.g. API identity sf-api lacking access to
// social-finance-backups) NEVER mark a healthy backup as corrupted; instead they delegate
// verification to backup-worker (sf-backup) via verify_requested_at.
func (s *SystemBackupService) VerifyBackupIntegrity(ctx context.Context, backupID, actorID, actorName, ipAddr, reqID string) (*SystemBackup, error) {
	// Acquire per-backup advisory lock so concurrent verifications cannot race.
	lockConn, lockErr := s.repo.DB().Conn(ctx)
	if lockErr == nil {
		defer lockConn.Close()
		lockKey := tenantAdvisoryLockKey("verify_system_backup", backupID)
		var locked bool
		if err := lockConn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, lockKey).Scan(&locked); err == nil {
			if !locked {
				return s.repo.GetSystemBackup(ctx, backupID)
			}
			defer func() {
				_, _ = lockConn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, lockKey)
			}()
		}
	}

	b, err := s.repo.GetSystemBackup(ctx, backupID)
	if err != nil {
		return nil, err
	}
	if b.Status != "completed" && b.Status != "corrupted" && b.Status != "restored" {
		return nil, fmt.Errorf("%w: cannot verify backup with status %s", ErrConflict, b.Status)
	}

	componentByType := make(map[string]SystemBackupComponent, len(b.Components))
	for _, c := range b.Components {
		if _, exists := componentByType[c.ComponentType]; exists {
			return nil, fmt.Errorf("%w: duplicate backup component %s", ErrIntegrityFailed, c.ComponentType)
		}
		componentByType[c.ComponentType] = c
	}
	required := []string{"postgres", "db_summary", "rustfs_active", "rustfs_archive", "objects_index", "manifest", "manifest_checksum"}
	var mismatches []string
	allOK := len(b.Components) == len(required)
	if !allOK {
		mismatches = append(mismatches, fmt.Sprintf("component set is incomplete (%d components)", len(b.Components)))
	}

	for _, c := range b.Components {
		actualSize, actualSHA, err := storage.StreamBucketObjectSHA256(ctx, s.storage, b.BackupBucket, c.ObjectKey)
		if err != nil && isStorageAccessOrTransportError(err) {
			// Do NOT mutate backup or component status to corrupted/mismatch!
			// Delegate verification to backup-worker (which runs with sf-backup IAM policy).
			_, _ = s.repo.DB().ExecContext(ctx, `
				UPDATE system_backups
				SET verify_requested_at = now(),
				    verify_requested_by = NULLIF($2, '')::uuid,
				    updated_at = now()
				WHERE id = $1::uuid
			`, backupID, actorID)
			s.repo.LogActivity(ctx, ActivityEntry{
				Category:    "system_backup",
				Action:      "system_backup.verify_delegated",
				ActorUserID: actorID,
				ActorName:   actorName,
				ActorRole:   "super_admin",
				TargetType:  "system_backup",
				TargetID:    backupID,
				Status:      "success",
				Details:     map[string]any{"backup_code": b.BackupCode, "reason": sanitizeOperatorError(err)},
				IPAddress:   ipAddr,
				RequestID:   reqID,
			})
			return s.repo.GetSystemBackup(ctx, backupID)
		}
		if err != nil || actualSize != c.SizeBytes || actualSHA != c.SHA256 {
			allOK = false
			reason := sanitizeOperatorError(err)
			if err == nil {
				reason = fmt.Sprintf("mismatch (size %d!=%d or sha %s!=%s)", actualSize, c.SizeBytes, actualSHA, c.SHA256)
			}
			mismatches = append(mismatches, c.ComponentType+": "+reason)
			if _, dbErr := s.repo.DB().ExecContext(ctx, `
				UPDATE system_backup_components SET status = 'mismatch', error_message = $3 WHERE backup_id = $1::uuid AND component_type = $2
			`, backupID, c.ComponentType, reason); dbErr != nil {
				return nil, fmt.Errorf("record component integrity failure: %w", dbErr)
			}
		} else {
			if _, dbErr := s.repo.DB().ExecContext(ctx, `
				UPDATE system_backup_components SET status = 'verified', error_message = NULL WHERE backup_id = $1::uuid AND component_type = $2
			`, backupID, c.ComponentType); dbErr != nil {
				return nil, fmt.Errorf("record verified component: %w", dbErr)
			}
		}
	}
	for _, componentType := range required {
		if _, exists := componentByType[componentType]; !exists {
			allOK = false
			mismatches = append(mismatches, "required component missing: "+componentType)
		}
	}

	hmacStatus := "failed"
	if allOK {
		if err := s.verifyManifestAndChecksum(ctx, b, componentByType); err != nil {
			allOK = false
			mismatches = append(mismatches, err.Error())
		} else {
			hmacStatus = "verified"
		}
	}

	integrity := "verified"
	newStatus := b.Status
	errMsg := ""
	logStatus := "success"
	if !allOK {
		integrity = "failed"
		newStatus = "corrupted"
		errMsg = strings.Join(mismatches, "; ")
		logStatus = "failed"
	} else if b.Status == "corrupted" {
		newStatus = "completed"
	}

	result, err := s.repo.DB().ExecContext(ctx, `
		UPDATE system_backups
		SET status = $2, integrity_status = $3, hmac_status = $4,
		    error_message = NULLIF($5, ''), verified_at = now(),
		    verify_requested_at = NULL, updated_at = now()
		WHERE id = $1::uuid
	`, backupID, newStatus, integrity, hmacStatus, errMsg)
	if err != nil {
		return nil, fmt.Errorf("update backup integrity status: %w", err)
	}
	if count, err := result.RowsAffected(); err != nil {
		return nil, fmt.Errorf("check backup integrity update: %w", err)
	} else if count != 1 {
		return nil, fmt.Errorf("update backup integrity status: expected one row, updated %d", count)
	}

	s.repo.LogActivity(ctx, ActivityEntry{
		Category:     "system_backup",
		Action:       "system_backup.verified",
		ActorUserID:  actorID,
		ActorName:    actorName,
		ActorRole:    "super_admin",
		TargetType:   "system_backup",
		TargetID:     backupID,
		Status:       logStatus,
		Details:      map[string]any{"backup_code": b.BackupCode, "integrity_status": integrity},
		ErrorMessage: errMsg,
		IPAddress:    ipAddr,
		RequestID:    reqID,
	})

	return s.repo.GetSystemBackup(ctx, backupID)
}

func (s *SystemBackupService) verifyManifestAndChecksum(ctx context.Context, b *SystemBackup, components map[string]SystemBackupComponent) error {
	if !validBackupSigningKey(s.cfg.BackupSigningKey) || b.ManifestObjectKey == nil || b.ManifestSHA256 == nil || b.RootSHA256 == nil {
		return fmt.Errorf("%w: missing manifest metadata or signing key", ErrIntegrityFailed)
	}
	manifestComponent, ok := components["manifest"]
	if !ok || manifestComponent.ObjectKey != *b.ManifestObjectKey || manifestComponent.SHA256 != *b.ManifestSHA256 {
		return fmt.Errorf("%w: manifest catalog metadata mismatch", ErrIntegrityFailed)
	}

	reader, err := s.storage.GetBucketObject(ctx, b.BackupBucket, manifestComponent.ObjectKey)
	if err != nil {
		return fmt.Errorf("%w: cannot read manifest: %v", ErrIntegrityFailed, err)
	}
	const maxManifestBytes = 4 << 20
	manifestBytes, readErr := io.ReadAll(io.LimitReader(reader.Body, maxManifestBytes+1))
	closeErr := reader.Body.Close()
	if readErr != nil || closeErr != nil || len(manifestBytes) > maxManifestBytes {
		return fmt.Errorf("%w: invalid manifest data", ErrIntegrityFailed)
	}
	manifestSHA := storage.SHA256Hex(manifestBytes)
	if !hmac.Equal([]byte(manifestSHA), []byte(*b.ManifestSHA256)) {
		return fmt.Errorf("%w: manifest checksum mismatch", ErrIntegrityFailed)
	}

	var manifest BackupManifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return fmt.Errorf("%w: malformed manifest: %v", ErrIntegrityFailed, err)
	}
	rootSHA := computeRootSHA256(manifest.Components)
	expectedBackupID := b.ID
	if b.Source == "imported" {
		expectedBackupID = b.OriginalBackupID
	}
	codeMatches := manifest.BackupCode == b.BackupCode
	if b.Source == "imported" {
		codeMatches = b.BackupCode == manifest.BackupCode || strings.HasPrefix(b.BackupCode, manifest.BackupCode+"-imp-")
	}
	if manifest.Status != "completed" || manifest.BackupID != expectedBackupID || !codeMatches ||
		manifest.RootSHA256 == "" || manifest.RootSHA256 != rootSHA || manifest.RootSHA256 != *b.RootSHA256 {
		return fmt.Errorf("%w: manifest metadata or root checksum mismatch", ErrIntegrityFailed)
	}
	componentsMatch := recoveryComponentsMatch(manifest.Components, b.Components)
	if b.Source == "imported" {
		componentsMatch = importedComponentsMatch(manifest.Components, b.Components)
	}
	if !componentsMatch {
		return fmt.Errorf("%w: manifest components do not match the catalog", ErrIntegrityFailed)
	}
	signature, err := hex.DecodeString(manifest.ManifestHMAC)
	if err != nil {
		return fmt.Errorf("%w: malformed manifest HMAC", ErrIntegrityFailed)
	}
	expected, err := hex.DecodeString(s.signRoot(manifest.BackupID, manifest.BackupCode, rootSHA))
	if err != nil || !hmac.Equal(signature, expected) {
		return fmt.Errorf("%w: manifest HMAC mismatch", ErrIntegrityFailed)
	}

	checksumComponent := components["manifest_checksum"]
	checksumReader, err := s.storage.GetBucketObject(ctx, b.BackupBucket, checksumComponent.ObjectKey)
	if err != nil {
		return fmt.Errorf("%w: cannot read manifest checksum: %v", ErrIntegrityFailed, err)
	}
	checksumTextBytes, readErr := io.ReadAll(io.LimitReader(checksumReader.Body, 1025))
	closeErr = checksumReader.Body.Close()
	if readErr != nil || closeErr != nil || len(checksumTextBytes) > 1024 {
		return fmt.Errorf("%w: invalid manifest checksum data", ErrIntegrityFailed)
	}
	expectedChecksum := fmt.Sprintf("%s  manifest.json\n%s  root_sha256\n", manifestSHA, rootSHA)
	if string(checksumTextBytes) != expectedChecksum {
		return fmt.Errorf("%w: manifest.sha256 contents mismatch", ErrIntegrityFailed)
	}
	return nil
}

// StreamDownload writes either a single component or the complete Full Backup Set (.sfbkp.tar)
// in deterministic order directly to w without buffering the bundle in RAM or local disk.
func (s *SystemBackupService) StreamDownload(ctx context.Context, backupID, target, actorID, actorName, ipAddr, reqID string, setHeaders func(filename, contentType string), w io.Writer) error {
	b, err := s.repo.GetSystemBackup(ctx, backupID)
	if err != nil {
		return err
	}
	if b.Status != "completed" && b.Status != "corrupted" {
		return fmt.Errorf("%w: backup is not ready for download (status=%s)", ErrConflict, b.Status)
	}

	compByType := make(map[string]SystemBackupComponent)
	for _, c := range b.Components {
		compByType[c.ComponentType] = c
	}

	recordDownload := func() {
		_, _ = s.repo.DB().ExecContext(ctx, `
			UPDATE system_backups SET download_count = download_count + 1, last_downloaded_at = now(), updated_at = now() WHERE id = $1::uuid
		`, backupID)
		s.repo.LogActivity(ctx, ActivityEntry{
			Category:    "system_backup",
			Action:      "system_backup.downloaded",
			ActorUserID: actorID,
			ActorName:   actorName,
			ActorRole:   "super_admin",
			TargetType:  "system_backup",
			TargetID:    backupID,
			Status:      "success",
			Details:     map[string]any{"backup_code": b.BackupCode, "target": target},
			IPAddress:   ipAddr,
			RequestID:   reqID,
		})
	}

	if target == "" || target == "full" {
		setHeaders(b.BackupCode+".sfbkp.tar", "application/x-tar")
		tw := tar.NewWriter(w)
		order := []struct {
			compType string
			filename string
		}{
			{"manifest", "manifest.json"},
			{"manifest_checksum", "manifest.sha256"},
			{"db_summary", "db-summary.json"},
			{"objects_index", "objects-index.json.gz"},
			{"postgres", "postgres.dump"},
			{"rustfs_active", "rustfs-active.tar.gz"},
			{"rustfs_archive", "rustfs-archive.tar.gz"},
		}
		for _, item := range order {
			c, ok := compByType[item.compType]
			if !ok {
				continue
			}
			rd, gErr := s.storage.GetBucketObject(ctx, b.BackupBucket, c.ObjectKey)
			if gErr != nil {
				_ = tw.Close()
				return fmt.Errorf("read component %s: %w", item.compType, gErr)
			}
			hdr := &tar.Header{
				Name:    item.filename,
				Mode:    0644,
				Size:    rd.Size,
				ModTime: b.OriginalBackupAt,
			}
			if err := tw.WriteHeader(hdr); err != nil {
				_ = rd.Body.Close()
				_ = tw.Close()
				return err
			}
			_, copyErr := io.Copy(tw, rd.Body)
			_ = rd.Body.Close()
			if copyErr != nil {
				_ = tw.Close()
				return copyErr
			}
		}
		if err := tw.Close(); err != nil {
			return err
		}
		recordDownload()
		return nil
	}

	mappedType := target
	filename := target
	ct := "application/octet-stream"
	switch target {
	case "postgres":
		filename = b.BackupCode + "-postgres.dump"
	case "rustfs_active":
		filename = b.BackupCode + "-rustfs-active.tar.gz"
		ct = "application/gzip"
	case "rustfs_archive":
		filename = b.BackupCode + "-rustfs-archive.tar.gz"
		ct = "application/gzip"
	case "manifest":
		filename = b.BackupCode + "-manifest.json"
		ct = "application/json"
	case "checksum":
		mappedType = "manifest_checksum"
		filename = b.BackupCode + "-manifest.sha256"
		ct = "text/plain"
	default:
		return fmt.Errorf("%w: invalid download target %q", ErrValidation, target)
	}

	c, ok := compByType[mappedType]
	if !ok {
		return ErrNotFound
	}
	rd, err := s.storage.GetBucketObject(ctx, b.BackupBucket, c.ObjectKey)
	if err != nil {
		return err
	}
	defer rd.Body.Close()

	setHeaders(filename, ct)
	if _, err := io.Copy(w, rd.Body); err != nil {
		return err
	}
	recordDownload()
	return nil
}

// DeleteServerBackup removes a backup set from RustFS server storage and soft-marks
// the catalog row deleted, requiring exact confirmation of backup_code.
// Local user downloads are never affected.
func (s *SystemBackupService) DeleteServerBackup(ctx context.Context, backupID, confirmCode, actorID, actorName, ipAddr, reqID string) error {
	b, err := s.repo.GetSystemBackup(ctx, backupID)
	if err != nil {
		return err
	}
	if b.Status == "running" || b.Status == "queued" {
		return fmt.Errorf("%w: cannot delete an active/running backup", ErrConflict)
	}
	if strings.TrimSpace(confirmCode) != b.BackupCode {
		return fmt.Errorf("%w: confirmation backup code does not match %q", ErrValidation, b.BackupCode)
	}

	_, _ = s.repo.DB().ExecContext(ctx, `UPDATE system_backups SET status = 'deleting', updated_at = now() WHERE id = $1::uuid`, backupID)

	for _, c := range b.Components {
		if err := s.storage.RemoveBucketObject(ctx, b.BackupBucket, c.ObjectKey); err != nil && !errors.Is(err, storage.ErrNotFound) {
			slog.Warn("remove backup component failed", "backup_id", backupID, "object_key", c.ObjectKey, "error", err)
		}
	}

	_, err = s.repo.DB().ExecContext(ctx, `
		UPDATE system_backups
		SET status = 'deleted', deleted_at = now(), deleted_by = NULLIF($2, '')::uuid, updated_at = now()
		WHERE id = $1::uuid
	`, backupID, actorID)
	if err != nil {
		return err
	}

	s.repo.LogActivity(ctx, ActivityEntry{
		Category:    "system_backup",
		Action:      "system_backup.deleted_from_server",
		ActorUserID: actorID,
		ActorName:   actorName,
		ActorRole:   "super_admin",
		TargetType:  "system_backup",
		TargetID:    backupID,
		Status:      "success",
		Details:     map[string]any{"backup_code": b.BackupCode, "was_downloaded": b.DownloadCount > 0, "freed_bytes": b.TotalSizeBytes},
		IPAddress:   ipAddr,
		RequestID:   reqID,
	})
	return nil
}
