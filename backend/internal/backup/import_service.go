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
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"social-finance/internal/storage"
)

// ImportService implements Import for Browsing (Tier 1):
//   - Resumable chunked upload (<= 8 MB chunks, works behind Nginx 10M limit) directly to S3 Multipart staging.
//   - Untrusted TAR streaming validation: path traversal, symlink/hardlink rejection, zip-bomb caps,
//     PGDMP magic bytes verification, byte-for-byte SHA-256 verification.
//   - ZERO SQL execution and ZERO modification of production DB or active storage.
//   - Duplicate backup ID detection without overwriting existing backups.
type ImportService struct {
	repo     *Repository
	storage  storage.MultiBucketService
	capacity *CapacityService
	sysBkp   *SystemBackupService
}

func NewImportService(repo *Repository, store storage.MultiBucketService, capSvc *CapacityService, sysBkp *SystemBackupService) *ImportService {
	return &ImportService{
		repo:     repo,
		storage:  store,
		capacity: capSvc,
		sysBkp:   sysBkp,
	}
}

var allowedBundleEntries = map[string]string{
	"manifest.json":         "manifest",
	"manifest.sha256":       "manifest_checksum",
	"db-summary.json":       "db_summary",
	"objects-index.json.gz": "objects_index",
	"postgres.dump":         "postgres",
	"rustfs-active.tar.gz":  "rustfs_active",
	"rustfs-archive.tar.gz": "rustfs_archive",
}

func (s *ImportService) InitImportSession(ctx context.Context, actorID, actorName string, req InitImportRequest, ipAddr, reqID string) (*ImportSession, error) {
	if strings.TrimSpace(req.Filename) == "" {
		return nil, fmt.Errorf("%w: filename is required", ErrValidation)
	}
	if !strings.HasSuffix(strings.ToLower(strings.TrimSpace(req.Filename)), ".tar") {
		return nil, fmt.Errorf("%w: only .sfbkp.tar backup bundles are accepted", ErrValidation)
	}
	if req.TotalSizeBytes <= 0 {
		return nil, fmt.Errorf("%w: total_size_bytes must be positive", ErrValidation)
	}
	if req.TotalSizeBytes > MaxImportBundleBytes {
		return nil, fmt.Errorf("%w: total_size_bytes exceeds maximum %d bytes", ErrValidation, MaxImportBundleBytes)
	}
	chunkSize := req.ChunkSizeBytes
	if chunkSize <= 0 {
		chunkSize = 5 * 1024 * 1024 // 5 MB default
	}
	if chunkSize > MaxImportChunkBytes {
		return nil, fmt.Errorf("%w: chunk_size_bytes exceeds maximum %d bytes", ErrValidation, MaxImportChunkBytes)
	}
	totalChunks := 1 + (req.TotalSizeBytes-1)/int64(chunkSize)
	if totalChunks > 1 && chunkSize < 5*1024*1024 {
		return nil, fmt.Errorf("%w: multipart chunks must be at least 5 MiB", ErrValidation)
	}
	if totalChunks > 10000 {
		return nil, fmt.Errorf("%w: import exceeds the multipart part limit", ErrValidation)
	}

	// Enforce storage GB cap & free disk floor (imported backups count toward storage GB, NOT backup sets!).
	capSt, err := s.capacity.Evaluate(ctx)
	if err != nil {
		return nil, err
	}
	if !capSt.CanImportBackup {
		return nil, fmt.Errorf("%w: %s", ErrCapacityFull, strings.Join(capSt.Reasons, " "))
	}
	if capSt.MaxBackupStorageBytes != nil && (capSt.BackupStorageUsedByte+req.TotalSizeBytes) > *capSt.MaxBackupStorageBytes {
		return nil, fmt.Errorf("%w: ukuran file import akan melebihi batas Maximum Backup Storage (GB)", ErrCapacityFull)
	}

	// Enforce single active import session on 4GB VPS.
	var activeExists bool
	_ = s.repo.DB().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM backup_import_sessions WHERE status IN ('uploading','validating'))`).Scan(&activeExists)
	if activeExists {
		return nil, fmt.Errorf("%w: another backup import is currently in progress", ErrJobAlreadyRunning)
	}

	totalChunksInt := int(totalChunks)
	sessionID := uuid.NewString()
	stagingBucket := s.storage.BackupBucketName()
	stagingKey := fmt.Sprintf("imports-staging/%s/bundle.sfbkp.tar", sessionID)

	uploadID, err := s.storage.NewMultipartUpload(ctx, stagingBucket, stagingKey, "application/x-tar")
	if err != nil {
		return nil, fmt.Errorf("init staging multipart upload: %w", err)
	}

	expiresAt := time.Now().UTC().Add(DefaultImportSessionTTL)
	safeName := filepath.Base(strings.TrimSpace(req.Filename))
	_, err = s.repo.DB().ExecContext(ctx, `
		INSERT INTO backup_import_sessions (
			id, uploaded_by, original_filename, expected_size_bytes, chunk_size_bytes,
			total_chunks, staging_bucket, staging_object_key, s3_upload_id, status, expires_at
		) VALUES (
			$1::uuid, $2::uuid, $3, $4, $5, $6, $7, $8, $9, 'uploading', $10
		)
	`, sessionID, actorID, safeName, req.TotalSizeBytes, chunkSize, totalChunksInt, stagingBucket, stagingKey, uploadID, expiresAt)
	if err != nil {
		_ = s.storage.AbortMultipartUpload(context.Background(), stagingBucket, stagingKey, uploadID)
		return nil, fmt.Errorf("create import session: %w", err)
	}

	s.repo.LogActivity(ctx, ActivityEntry{
		Category:    "system_import",
		Action:      "system_import.session_started",
		ActorUserID: actorID,
		ActorName:   actorName,
		ActorRole:   "super_admin",
		TargetType:  "import_session",
		TargetID:    sessionID,
		Status:      "success",
		Details:     map[string]any{"filename": safeName, "expected_size_bytes": req.TotalSizeBytes, "total_chunks": totalChunks},
		IPAddress:   ipAddr,
		RequestID:   reqID,
	})

	return s.GetImportSession(ctx, sessionID)
}

func (s *ImportService) UploadChunk(ctx context.Context, sessionID string, partNumber int, expectedSHA256 string, body io.Reader) (*ImportSession, error) {
	sess, err := s.GetImportSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if sess.Status != "uploading" {
		return nil, fmt.Errorf("%w: import session is not accepting chunks (status=%s)", ErrConflict, sess.Status)
	}
	if time.Now().UTC().After(sess.ExpiresAt) {
		_ = s.AbortImportSession(ctx, sessionID, sess.UploadedBy, "")
		return nil, ErrSessionExpired
	}
	if partNumber < 1 || partNumber > sess.TotalChunks {
		return nil, fmt.Errorf("%w: invalid part_number %d (expected 1..%d)", ErrValidation, partNumber, sess.TotalChunks)
	}

	data, err := io.ReadAll(io.LimitReader(body, int64(MaxImportChunkBytes)+1))
	if err != nil {
		return nil, fmt.Errorf("read chunk: %w", err)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: empty chunk", ErrValidation)
	}
	if len(data) > MaxImportChunkBytes {
		return nil, fmt.Errorf("%w: chunk exceeds max %d bytes", ErrValidation, MaxImportChunkBytes)
	}
	actualSHA := storage.SHA256Hex(data)
	if expectedSHA256 != "" && !strings.EqualFold(strings.TrimSpace(expectedSHA256), actualSHA) {
		return nil, fmt.Errorf("%w: chunk SHA-256 mismatch", ErrIntegrityFailed)
	}

	tx, err := s.repo.DB().BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var status, bucket, key, uploadID string
	var expectedSize int64
	var chunkSize, totalChunks int
	var chunksJSON []byte
	var expiresAt time.Time
	if err := tx.QueryRowContext(ctx, `
		SELECT status, expected_size_bytes, chunk_size_bytes, total_chunks,
		       uploaded_chunks, staging_bucket, staging_object_key, s3_upload_id, expires_at
		FROM backup_import_sessions
		WHERE id = $1::uuid
		FOR UPDATE
	`, sessionID).Scan(&status, &expectedSize, &chunkSize, &totalChunks, &chunksJSON, &bucket, &key, &uploadID, &expiresAt); err != nil {
		return nil, err
	}
	if status != "uploading" {
		return nil, fmt.Errorf("%w: import session is not accepting chunks (status=%s)", ErrConflict, status)
	}
	if time.Now().UTC().After(expiresAt) {
		return nil, ErrSessionExpired
	}
	if partNumber < 1 || partNumber > totalChunks {
		return nil, fmt.Errorf("%w: invalid part_number %d (expected 1..%d)", ErrValidation, partNumber, totalChunks)
	}
	partOffset := int64(partNumber-1) * int64(chunkSize)
	partExpectedSize := min(int64(chunkSize), expectedSize-partOffset)
	if partExpectedSize <= 0 || int64(len(data)) != partExpectedSize {
		return nil, fmt.Errorf("%w: part %d must contain exactly %d bytes", ErrValidation, partNumber, partExpectedSize)
	}
	var current []ImportChunkRecord
	if err := json.Unmarshal(chunksJSON, &current); err != nil {
		return nil, fmt.Errorf("decode stored import chunks: %w", err)
	}
	if current == nil {
		current = []ImportChunkRecord{}
	}

	updated := make([]ImportChunkRecord, 0, len(current)+1)
	replaced := false
	seenParts := make(map[int]struct{}, len(current))
	var uploadedTotal int64
	for _, c := range current {
		if _, exists := seenParts[c.PartNumber]; exists {
			return nil, fmt.Errorf("%w: duplicate stored import part %d", ErrIntegrityFailed, c.PartNumber)
		}
		seenParts[c.PartNumber] = struct{}{}
		if c.PartNumber == partNumber {
			updated = append(updated, ImportChunkRecord{PartNumber: partNumber, SizeBytes: int64(len(data)), SHA256: actualSHA})
			replaced = true
		} else {
			updated = append(updated, c)
			uploadedTotal += c.SizeBytes
		}
	}
	if !replaced {
		updated = append(updated, ImportChunkRecord{PartNumber: partNumber, SizeBytes: int64(len(data)), SHA256: actualSHA})
	}
	if uploadedTotal+int64(len(data)) > expectedSize {
		return nil, fmt.Errorf("%w: uploaded chunks exceed declared total size", ErrValidation)
	}

	etag, err := s.storage.PutObjectPart(ctx, bucket, key, uploadID, partNumber, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("upload chunk part %d: %w", partNumber, err)
	}
	for i := range updated {
		if updated[i].PartNumber == partNumber {
			updated[i].ETag = etag
			break
		}
	}
	chunksJSON, err = json.Marshal(updated)
	if err != nil {
		return nil, fmt.Errorf("encode uploaded import chunks: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE backup_import_sessions SET uploaded_chunks = $2, updated_at = now() WHERE id = $1::uuid
	`, sessionID, chunksJSON); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetImportSession(ctx, sessionID)
}

// CompleteAndValidate finalizes the S3 multipart upload and runs the strict untrusted
// TAR streaming validator. On success without conflict, registers the backup with source='imported'.
func (s *ImportService) CompleteAndValidate(ctx context.Context, sessionID, actorID, actorName, ipAddr, reqID string) (*ImportSession, error) {
	sess, err := s.GetImportSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if time.Now().UTC().After(sess.ExpiresAt) {
		if err := s.AbortImportSession(ctx, sessionID, actorID, actorName); err != nil {
			return nil, fmt.Errorf("%w: expire import session: %v", ErrSessionExpired, err)
		}
		return nil, ErrSessionExpired
	}
	if sess.Status == "validating" {
		return s.validateStagedBundle(ctx, sessionID, "", actorID, actorName, ipAddr, reqID)
	}
	if sess.Status != "uploading" {
		return sess, nil
	}
	parts, err := validateImportChunks(sess)
	if err != nil {
		return nil, err
	}

	result, err := s.repo.DB().ExecContext(ctx, `
		UPDATE backup_import_sessions SET status = 'validating', updated_at = now()
		WHERE id = $1::uuid AND status = 'uploading'
	`, sessionID)
	if err != nil {
		return nil, err
	}
	if count, err := result.RowsAffected(); err != nil {
		return nil, err
	} else if count != 1 {
		return nil, fmt.Errorf("%w: import session is no longer accepting completion", ErrConflict)
	}
	if err := s.storage.CompleteMultipartUpload(ctx, sess.StagingBucket, sess.StagingObjectKey, sess.S3UploadID, parts); err != nil {
		if abortErr := s.storage.AbortMultipartUpload(context.Background(), sess.StagingBucket, sess.StagingObjectKey, sess.S3UploadID); abortErr != nil {
			slog.Warn("abort failed multipart import", "session_id", sessionID, "error", abortErr)
		}
		s.failImport(ctx, sessionID, []string{"Failed to assemble uploaded chunks: " + err.Error()}, actorID, actorName, ipAddr, reqID)
		return s.GetImportSession(ctx, sessionID)
	}

	return s.validateStagedBundle(ctx, sessionID, "", actorID, actorName, ipAddr, reqID)
}

func validateImportChunks(sess *ImportSession) ([]storage.CompletedPart, error) {
	if sess == nil || sess.TotalChunks <= 0 || sess.ChunkSizeBytes <= 0 || sess.ExpectedSizeBytes <= 0 {
		return nil, fmt.Errorf("%w: import chunk metadata is invalid", ErrIntegrityFailed)
	}
	if len(sess.UploadedChunks) != sess.TotalChunks {
		return nil, fmt.Errorf("%w: incomplete upload (%d/%d chunks uploaded)", ErrValidation, len(sess.UploadedChunks), sess.TotalChunks)
	}
	byPart := make(map[int]ImportChunkRecord, len(sess.UploadedChunks))
	for _, chunk := range sess.UploadedChunks {
		if chunk.PartNumber < 1 || chunk.PartNumber > sess.TotalChunks || chunk.ETag == "" {
			return nil, fmt.Errorf("%w: invalid uploaded chunk metadata", ErrIntegrityFailed)
		}
		if _, exists := byPart[chunk.PartNumber]; exists {
			return nil, fmt.Errorf("%w: duplicate uploaded part %d", ErrIntegrityFailed, chunk.PartNumber)
		}
		byPart[chunk.PartNumber] = chunk
	}
	parts := make([]storage.CompletedPart, sess.TotalChunks)
	var total int64
	for part := 1; part <= sess.TotalChunks; part++ {
		chunk, exists := byPart[part]
		if !exists {
			return nil, fmt.Errorf("%w: uploaded part %d is missing", ErrValidation, part)
		}
		offset := int64(part-1) * int64(sess.ChunkSizeBytes)
		expected := min(int64(sess.ChunkSizeBytes), sess.ExpectedSizeBytes-offset)
		if expected <= 0 || chunk.SizeBytes != expected {
			return nil, fmt.Errorf("%w: uploaded part %d has size %d, expected %d", ErrIntegrityFailed, part, chunk.SizeBytes, expected)
		}
		total += chunk.SizeBytes
		parts[part-1] = storage.CompletedPart{PartNumber: part, ETag: chunk.ETag}
	}
	if total != sess.ExpectedSizeBytes {
		return nil, fmt.Errorf("%w: uploaded size %d does not match declared size %d", ErrIntegrityFailed, total, sess.ExpectedSizeBytes)
	}
	return parts, nil
}

func (s *ImportService) ResolveConflict(ctx context.Context, sessionID, action, actorID, actorName, ipAddr, reqID string) (*ImportSession, error) {
	sess, err := s.GetImportSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if time.Now().UTC().After(sess.ExpiresAt) {
		return nil, ErrSessionExpired
	}
	if sess.Status != "conflict" {
		return nil, fmt.Errorf("%w: import session is not awaiting conflict resolution", ErrConflict)
	}
	switch action {
	case "skip":
		if err := s.storage.RemoveBucketObject(ctx, sess.StagingBucket, sess.StagingObjectKey); err != nil && !errors.Is(err, storage.ErrNotFound) {
			return nil, fmt.Errorf("remove skipped import staging bundle: %w", err)
		}
		if _, err := s.repo.DB().ExecContext(ctx, `
			UPDATE backup_import_sessions SET status = 'aborted', conflict_resolution = 'skip', updated_at = now() WHERE id = $1::uuid
		`, sessionID); err != nil {
			return nil, err
		}
		s.repo.LogActivity(ctx, ActivityEntry{
			Category:    "system_import",
			Action:      "system_import.conflict_skipped",
			ActorUserID: actorID,
			ActorName:   actorName,
			ActorRole:   "super_admin",
			TargetType:  "import_session",
			TargetID:    sessionID,
			Status:      "success",
			IPAddress:   ipAddr,
			RequestID:   reqID,
		})
		return s.GetImportSession(ctx, sessionID)
	case "import_as_new_copy":
		result, err := s.repo.DB().ExecContext(ctx, `
			UPDATE backup_import_sessions SET status = 'validating', conflict_resolution = 'import_as_new_copy', updated_at = now() WHERE id = $1::uuid
		`, sessionID)
		if err != nil {
			return nil, err
		}
		if count, err := result.RowsAffected(); err != nil {
			return nil, err
		} else if count != 1 {
			return nil, fmt.Errorf("%w: import conflict state changed", ErrConflict)
		}
		return s.validateStagedBundle(ctx, sessionID, "import_as_new_copy", actorID, actorName, ipAddr, reqID)
	default:
		return nil, fmt.Errorf("%w: conflict action must be 'skip' or 'import_as_new_copy'", ErrValidation)
	}
}

func (s *ImportService) validateStagedBundle(ctx context.Context, sessionID, resolution, actorID, actorName, ipAddr, reqID string) (*ImportSession, error) {
	sess, err := s.GetImportSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}

	// Pass 1: Strict streaming untrusted TAR validation (NO SQL execution, NO disk extraction!)
	valRes, valErrs := s.inspectUntrustedTar(ctx, sess.StagingBucket, sess.StagingObjectKey)
	if len(valErrs) > 0 {
		_ = s.storage.RemoveBucketObject(context.Background(), sess.StagingBucket, sess.StagingObjectKey)
		s.failImport(ctx, sessionID, valErrs, actorID, actorName, ipAddr, reqID)
		return s.GetImportSession(ctx, sessionID)
	}

	manifest := valRes.manifest
	manifestJSON, _ := json.Marshal(manifest)

	// Check for duplicate backup ID or backup_code (NEVER overwrite!).
	var conflictID string
	var existingRootSHA sql.NullString
	dupErr := s.repo.DB().QueryRowContext(ctx, `
		SELECT id::text, root_sha256
		FROM system_backups
		WHERE deleted_at IS NULL AND (original_backup_id = $1::uuid OR backup_code = $2)
		ORDER BY created_at DESC LIMIT 1
	`, manifest.BackupID, manifest.BackupCode).Scan(&conflictID, &existingRootSHA)

	if dupErr == nil && conflictID != "" && resolution != "import_as_new_copy" {
		sameHash := existingRootSHA.Valid && existingRootSHA.String == manifest.RootSHA256
		_, _ = s.repo.DB().ExecContext(ctx, `
			UPDATE backup_import_sessions
			SET status = 'conflict',
			    detected_backup_id = $2::uuid,
			    detected_backup_code = $3,
			    detected_root_sha256 = $4,
			    detected_manifest = $5,
			    conflict_backup_id = $6::uuid,
			    conflict_same_hash = $7,
			    updated_at = now()
			WHERE id = $1::uuid
		`, sessionID, manifest.BackupID, manifest.BackupCode, manifest.RootSHA256, manifestJSON, conflictID, sameHash)

		s.repo.LogActivity(ctx, ActivityEntry{
			Category:    "system_import",
			Action:      "system_import.duplicate_detected",
			ActorUserID: actorID,
			ActorName:   actorName,
			ActorRole:   "super_admin",
			TargetType:  "import_session",
			TargetID:    sessionID,
			Status:      "partial",
			Details:     map[string]any{"detected_backup_code": manifest.BackupCode, "conflict_backup_id": conflictID, "same_hash": sameHash},
			IPAddress:   ipAddr,
			RequestID:   reqID,
		})
		return s.GetImportSession(ctx, sessionID)
	}

	// Pass 2: Extract validated components from staged bundle into backups/imported/{finalCode}/
	// (strictly inside social-finance-backups — NEVER touches active/archive buckets or production DB!)
	newID := uuid.NewString()
	finalCode := manifest.BackupCode
	var dupOf *string
	if conflictID != "" {
		finalCode = fmt.Sprintf("%s-imp-%s", manifest.BackupCode, time.Now().UTC().Format("20060102150405"))
		dupOf = &conflictID
	}
	prefixKey := fmt.Sprintf("backups/imported/%s/%s", finalCode, newID)
	dstBucket := s.storage.BackupBucketName()

	extractedComps, dbSummaryBytes, pgSize, activeSize, archiveSize, totalSize, err := s.promoteValidatedComponents(ctx, sess.StagingBucket, sess.StagingObjectKey, dstBucket, prefixKey, valRes)
	if err != nil {
		_ = s.storage.RemoveBucketObject(context.Background(), sess.StagingBucket, sess.StagingObjectKey)
		s.failImport(ctx, sessionID, []string{"Failed to store validated backup components: " + err.Error()}, actorID, actorName, ipAddr, reqID)
		return s.GetImportSession(ctx, sessionID)
	}

	hmacStatus := "verified"

	now := time.Now().UTC()
	manifestKey := prefixKey + "/manifest.json"
	var dupOfStr string
	if dupOf != nil {
		dupOfStr = *dupOf
	}
	_, err = s.repo.DB().ExecContext(ctx, `
		INSERT INTO system_backups (
			id, backup_code, source, original_backup_id, duplicate_of_backup_id,
			trigger_type, triggered_by, app_version, db_schema_version,
			status, integrity_status, hmac_status, backup_bucket, prefix_key,
			manifest_object_key, manifest_sha256, root_sha256, manifest_json, db_summary_json,
			db_size_bytes, active_storage_size_bytes, archive_storage_size_bytes, total_size_bytes,
			is_same_host_warning, original_backup_at, imported_at, imported_by,
			started_at, finished_at, verified_at
		) VALUES (
			$1::uuid, $2, 'imported', $3::uuid, NULLIF($4, '')::uuid,
			'import', NULLIF($5, '')::uuid, $6, $7,
			'completed', 'verified', $8, $9, $10,
			$11, $12, $13, $14, $15,
			$16, $17, $18, $19,
			true, $20, $21, NULLIF($5, '')::uuid,
			$21, $21, $21
		)
	`,
		newID, finalCode, manifest.BackupID, dupOfStr,
		actorID, manifest.AppVersion, manifest.DBSchemaVersion,
		hmacStatus, dstBucket, prefixKey,
		manifestKey, valRes.manifestSHA, manifest.RootSHA256, manifestJSON, dbSummaryBytes,
		pgSize, activeSize, archiveSize, totalSize,
		manifest.OriginalBackupAt, now,
	)
	if err != nil {
		failure := fmt.Errorf("database catalog insert failed: %w", err)
		if cleanupErr := s.cleanupPromotedComponents(context.Background(), dstBucket, extractedComps); cleanupErr != nil {
			failure = errors.Join(failure, fmt.Errorf("remove promoted import objects: %w", cleanupErr))
		}
		s.failImport(ctx, sessionID, []string{failure.Error()}, actorID, actorName, ipAddr, reqID)
		return s.GetImportSession(ctx, sessionID)
	}

	for _, c := range extractedComps {
		var cntPtr *int
		if c.ObjectCount > 0 {
			cnt := c.ObjectCount
			cntPtr = &cnt
		}
		if err := s.sysBkp.upsertComponent(ctx, newID, c.Type, c.ObjectKey, c.SizeBytes, cntPtr, c.SHA256, "verified", ""); err != nil {
			_, _ = s.repo.DB().ExecContext(ctx, `
				UPDATE system_backups
				SET status = 'failed', integrity_status = 'failed', hmac_status = 'failed', error_message = $2, updated_at = now()
				WHERE id = $1::uuid
			`, newID, err.Error())
			s.failImport(ctx, sessionID, []string{"Failed to register imported component metadata: " + err.Error()}, actorID, actorName, ipAddr, reqID)
			return s.GetImportSession(ctx, sessionID)
		}
	}

	// Clean up staging bundle after successful promotion.
	_ = s.storage.RemoveBucketObject(context.Background(), sess.StagingBucket, sess.StagingObjectKey)

	_, _ = s.repo.DB().ExecContext(ctx, `
		UPDATE backup_import_sessions
		SET status = 'imported',
		    detected_backup_id = $2::uuid,
		    detected_backup_code = $3,
		    detected_root_sha256 = $4,
		    detected_manifest = $5,
		    result_backup_id = $6::uuid,
		    updated_at = now()
		WHERE id = $1::uuid
	`, sessionID, manifest.BackupID, finalCode, manifest.RootSHA256, manifestJSON, newID)

	s.repo.LogActivity(ctx, ActivityEntry{
		Category:    "system_import",
		Action:      "system_import.completed",
		ActorUserID: actorID,
		ActorName:   actorName,
		ActorRole:   "super_admin",
		TargetType:  "system_backup",
		TargetID:    newID,
		Status:      "success",
		Details: map[string]any{
			"backup_code":        finalCode,
			"original_backup_at": manifest.OriginalBackupAt,
			"imported_at":        now,
			"hmac_status":        hmacStatus,
			"total_size_bytes":   totalSize,
		},
		IPAddress: ipAddr,
		RequestID: reqID,
	})

	if postCap, cErr := s.capacity.Evaluate(ctx); cErr == nil {
		s.capacity.NotifySuperAdminsIfThresholdCrossed(ctx, postCap)
	}

	return s.GetImportSession(ctx, sessionID)
}

func (s *ImportService) cleanupPromotedComponents(ctx context.Context, bucket string, components []BackupManifestComponent) error {
	var cleanupErr error
	for _, component := range components {
		if component.ObjectKey == "" {
			continue
		}
		if err := s.storage.RemoveBucketObject(ctx, bucket, component.ObjectKey); err != nil && !errors.Is(err, storage.ErrNotFound) {
			cleanupErr = errors.Join(cleanupErr, fmt.Errorf("%s: %w", component.ObjectKey, err))
		}
	}
	return cleanupErr
}

type tarInspectionResult struct {
	manifest     BackupManifest
	manifestSHA  string
	seenEntries  map[string]int64
	actualHashes map[string]string
	actualSizes  map[string]int64
	objectCounts map[string]int
	checksumText string
}

func (s *ImportService) inspectUntrustedTar(ctx context.Context, bucket, key string) (*tarInspectionResult, []string) {
	rd, err := s.storage.GetBucketObject(ctx, bucket, key)
	if err != nil {
		return nil, []string{"Cannot read staged upload: " + err.Error()}
	}
	defer rd.Body.Close()

	res := &tarInspectionResult{
		seenEntries:  make(map[string]int64),
		actualHashes: make(map[string]string),
		actualSizes:  make(map[string]int64),
		objectCounts: make(map[string]int),
	}
	var errs []string
	tr := tar.NewReader(rd.Body)
	firstEntry := true
	var totalExpanded int64

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			errs = append(errs, "Corrupt TAR archive stream: "+err.Error())
			return nil, errs
		}

		// Security check 1: Reject non-regular files (symlinks, hardlinks, devices, FIFOs)
		if hdr.Typeflag != tar.TypeReg {
			errs = append(errs, fmt.Sprintf("Unsafe TAR entry type (%d) for %q: symlinks/special files are forbidden", hdr.Typeflag, hdr.Name))
			return nil, errs
		}

		// Security check 2: Reject path traversal / absolute paths / unknown files
		name := hdr.Name
		if strings.Contains(name, "..") || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") || strings.ContainsRune(name, 0) {
			errs = append(errs, fmt.Sprintf("Path traversal detected in TAR entry %q", name))
			return nil, errs
		}
		compType, allowed := allowedBundleEntries[name]
		if !allowed {
			errs = append(errs, fmt.Sprintf("Unexpected file %q inside backup bundle (rejected by allowlist)", name))
			return nil, errs
		}
		if _, duplicate := res.seenEntries[name]; duplicate {
			errs = append(errs, fmt.Sprintf("Duplicate TAR entry %q is forbidden", name))
			return nil, errs
		}

		if firstEntry {
			firstEntry = false
			if name != "manifest.json" {
				errs = append(errs, "Invalid backup bundle structure: first TAR entry must be manifest.json")
				return nil, errs
			}
			if hdr.Size <= 0 || hdr.Size > MaxImportManifestBytes {
				errs = append(errs, "manifest.json exceeds allowed size limit (5 MB)")
				return nil, errs
			}
			mBytes, rErr := io.ReadAll(io.LimitReader(tr, hdr.Size+1))
			if rErr != nil {
				errs = append(errs, "Failed to read manifest.json: "+rErr.Error())
				return nil, errs
			}
			if int64(len(mBytes)) != hdr.Size {
				errs = append(errs, "manifest.json size does not match its TAR header")
				return nil, errs
			}
			if err := json.Unmarshal(mBytes, &res.manifest); err != nil {
				errs = append(errs, "Malformed manifest.json: "+err.Error())
				return nil, errs
			}
			if res.manifest.BackupID == "" || res.manifest.BackupCode == "" || len(res.manifest.Components) == 0 ||
				res.manifest.RootSHA256 == "" || res.manifest.ManifestHMAC == "" {
				errs = append(errs, "Incomplete manifest.json metadata (missing backup_id, backup_code, or components)")
				return nil, errs
			}
			if _, uErr := uuid.Parse(res.manifest.BackupID); uErr != nil {
				errs = append(errs, "Invalid manifest backup_id UUID")
				return nil, errs
			}
			res.manifestSHA = storage.SHA256Hex(mBytes)
			res.seenEntries[name] = int64(len(mBytes))
			res.actualHashes[compType] = res.manifestSHA
			res.actualSizes[compType] = int64(len(mBytes))
			continue
		}

		if hdr.Size < 0 || hdr.Size > MaxInnerArchiveExpandCap-totalExpanded {
			errs = append(errs, "Archive size exceeds safe decompression limit")
			return nil, errs
		}
		totalExpanded += hdr.Size

		limited := io.LimitReader(tr, hdr.Size)
		h := sha256.New()
		var bytesRead int64

		switch compType {
		case "postgres":
			// Validate PGDMP custom dump magic bytes (NEVER execute SQL!)
			magic := make([]byte, 5)
			n, rErr := io.ReadFull(io.TeeReader(limited, h), magic)
			if rErr != nil || n < 5 || string(magic) != "PGDMP" {
				errs = append(errs, "Invalid postgres.dump: missing PGDMP PostgreSQL custom format header")
				return nil, errs
			}
			bytesRead = int64(n)
			remaining, cErr := io.Copy(h, limited)
			bytesRead += remaining
			if cErr != nil {
				errs = append(errs, "Failed reading postgres.dump: "+cErr.Error())
				return nil, errs
			}
		case "rustfs_active", "rustfs_archive":
			// Stream-validate inner tar.gz for path traversal, symlinks, and decompression bombs!
			cnt, innerErr := validateInnerTarGz(io.TeeReader(limited, h), MaxInnerArchiveExpandCap)
			if innerErr != nil {
				errs = append(errs, fmt.Sprintf("Unsafe or corrupt %s: %v", name, innerErr))
				return nil, errs
			}
			res.objectCounts[compType] = cnt
			bytesRead = hdr.Size
		case "manifest_checksum":
			if hdr.Size <= 0 || hdr.Size > 1024 {
				errs = append(errs, "manifest.sha256 exceeds allowed size limit")
				return nil, errs
			}
			checksumBytes, cErr := io.ReadAll(limited)
			if cErr != nil || int64(len(checksumBytes)) != hdr.Size {
				errs = append(errs, "Failed reading complete manifest.sha256")
				return nil, errs
			}
			res.checksumText = string(checksumBytes)
			bytesRead = int64(len(checksumBytes))
			_, _ = h.Write(checksumBytes)
		default:
			var cErr error
			bytesRead, cErr = io.Copy(h, limited)
			if cErr != nil {
				errs = append(errs, fmt.Sprintf("Failed reading %s: %v", name, cErr))
				return nil, errs
			}
		}
		if bytesRead != hdr.Size {
			errs = append(errs, fmt.Sprintf("TAR entry %q size does not match its header", name))
			return nil, errs
		}

		res.seenEntries[name] = hdr.Size
		res.actualHashes[compType] = hex.EncodeToString(h.Sum(nil))
		res.actualSizes[compType] = hdr.Size
	}

	if firstEntry {
		return nil, []string{"Empty TAR bundle"}
	}

	for name := range allowedBundleEntries {
		if _, exists := res.seenEntries[name]; !exists {
			errs = append(errs, fmt.Sprintf("Required bundle entry %q is missing", name))
		}
	}

	required := map[string]bool{
		"postgres": false, "db_summary": false, "objects_index": false,
		"rustfs_active": false, "rustfs_archive": false,
	}
	seenComponentTypes := make(map[string]struct{}, len(res.manifest.Components))
	for _, mc := range res.manifest.Components {
		if _, duplicate := seenComponentTypes[mc.Type]; duplicate {
			errs = append(errs, fmt.Sprintf("Duplicate manifest component type %q", mc.Type))
			continue
		}
		seenComponentTypes[mc.Type] = struct{}{}
		expectedEntry, allowed := allowedBundleEntries[mc.Filename]
		if !allowed || expectedEntry != mc.Type || mc.ObjectKey == "" || mc.SizeBytes < 0 || len(mc.SHA256) != sha256.Size*2 {
			errs = append(errs, fmt.Sprintf("Invalid manifest component metadata for %q", mc.Type))
			continue
		}
		actualHash, exists := res.actualHashes[mc.Type]
		if !exists {
			errs = append(errs, fmt.Sprintf("Missing declared component %q (%s)", mc.Type, mc.Filename))
			continue
		}
		if !strings.EqualFold(actualHash, mc.SHA256) || res.actualSizes[mc.Type] != mc.SizeBytes {
			errs = append(errs, fmt.Sprintf("Checksum mismatch for %q: expected %s, got %s", mc.Type, mc.SHA256, actualHash))
		}
		if _, isReq := required[mc.Type]; isReq {
			required[mc.Type] = true
		}
	}
	for reqType, found := range required {
		if !found {
			errs = append(errs, fmt.Sprintf("Required backup component %q is missing", reqType))
		}
	}

	expectedRoot := computeRootSHA256(res.manifest.Components)
	if res.manifest.RootSHA256 == "" || res.manifest.RootSHA256 != expectedRoot {
		errs = append(errs, fmt.Sprintf("Manifest root_sha256 mismatch: expected %s, computed %s", res.manifest.RootSHA256, expectedRoot))
	}
	expectedChecksum := fmt.Sprintf("%s  manifest.json\n%s  root_sha256\n", res.manifestSHA, expectedRoot)
	if res.checksumText != expectedChecksum {
		errs = append(errs, "manifest.sha256 does not match manifest.json and root_sha256")
	}
	if !validBackupSigningKey(s.sysBkp.cfg.BackupSigningKey) {
		errs = append(errs, "BACKUP_SIGNING_KEY is not configured with at least 32 bytes")
	} else {
		signature, sigErr := hex.DecodeString(res.manifest.ManifestHMAC)
		expectedSignature, expectedErr := hex.DecodeString(s.sysBkp.signRoot(res.manifest.BackupID, res.manifest.BackupCode, res.manifest.RootSHA256))
		if sigErr != nil || expectedErr != nil || !hmac.Equal(signature, expectedSignature) {
			errs = append(errs, "Manifest HMAC verification failed")
		}
	}

	return res, errs
}

func validateInnerTarGz(r io.Reader, maxUncompressed int64) (int, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return 0, fmt.Errorf("invalid gzip stream: %w", err)
	}
	defer gz.Close()

	limited := io.LimitReader(gz, maxUncompressed+1)
	tr := tar.NewReader(limited)
	count := 0
	var totalBytes int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return 0, fmt.Errorf("invalid inner tar: %w", err)
		}
		if count >= MaxInnerArchiveEntries {
			return 0, errors.New("inner archive exceeds maximum file count")
		}
		if hdr.Typeflag != tar.TypeReg {
			return 0, fmt.Errorf("non-regular entry %q rejected", hdr.Name)
		}
		if strings.Contains(hdr.Name, "..") || strings.HasPrefix(hdr.Name, "/") || strings.Contains(hdr.Name, "\\") || strings.ContainsRune(hdr.Name, 0) {
			return 0, fmt.Errorf("path traversal in inner archive entry %q", hdr.Name)
		}
		n, err := io.Copy(io.Discard, io.LimitReader(tr, maxUncompressed-totalBytes+1))
		if err != nil {
			return 0, err
		}
		totalBytes += n
		if totalBytes > maxUncompressed {
			return 0, errors.New("decompression bomb detected: uncompressed size exceeds safety cap")
		}
		count++
	}
	// Drain any trailing gzip trailer bytes so TeeReader hashes entire compressed stream.
	_, _ = io.Copy(io.Discard, r)
	return count, nil
}

func (s *ImportService) promoteValidatedComponents(ctx context.Context, srcBucket, srcKey, dstBucket, prefixKey string, val *tarInspectionResult) ([]BackupManifestComponent, []byte, int64, int64, int64, int64, error) {
	rd, err := s.storage.GetBucketObject(ctx, srcBucket, srcKey)
	if err != nil {
		return nil, nil, 0, 0, 0, 0, err
	}
	defer rd.Body.Close()

	tr := tar.NewReader(rd.Body)
	var out []BackupManifestComponent
	var dbSummaryBytes []byte
	var pgSize, activeSize, archiveSize, totalSize int64

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, 0, 0, 0, 0, err
		}
		compType, ok := allowedBundleEntries[hdr.Name]
		if !ok {
			continue
		}
		dstKey := prefixKey + "/" + hdr.Name
		ct := "application/octet-stream"
		if strings.HasSuffix(hdr.Name, ".json") {
			ct = "application/json"
		} else if strings.HasSuffix(hdr.Name, ".gz") {
			ct = "application/gzip"
		} else if strings.HasSuffix(hdr.Name, ".sha256") {
			ct = "text/plain"
		}

		var reader io.Reader = io.LimitReader(tr, hdr.Size)
		if compType == "db_summary" && hdr.Size <= MaxImportManifestBytes {
			buf, _ := io.ReadAll(reader)
			dbSummaryBytes = buf
			reader = bytes.NewReader(buf)
		}

		if err := s.storage.PutBucketObject(ctx, dstBucket, dstKey, ct, reader, hdr.Size, nil); err != nil {
			return nil, nil, 0, 0, 0, 0, err
		}
		totalSize += hdr.Size
		switch compType {
		case "postgres":
			pgSize = hdr.Size
		case "rustfs_active":
			activeSize = hdr.Size
		case "rustfs_archive":
			archiveSize = hdr.Size
		}
		out = append(out, BackupManifestComponent{
			Type:        compType,
			Filename:    hdr.Name,
			ObjectKey:   dstKey,
			SizeBytes:   hdr.Size,
			ObjectCount: val.objectCounts[compType],
			SHA256:      val.actualHashes[compType],
		})
	}
	return out, dbSummaryBytes, pgSize, activeSize, archiveSize, totalSize, nil
}

func (s *ImportService) BrowseObjectsIndex(ctx context.Context, backupID, tier, moduleCode, query string, page, perPage int) ([]ObjectIndexEntry, int, error) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 || perPage > 100 {
		perPage = 20
	}
	b, err := s.repo.GetSystemBackup(ctx, backupID)
	if err != nil {
		return nil, 0, err
	}
	var idxKey string
	for _, c := range b.Components {
		if c.ComponentType == "objects_index" {
			idxKey = c.ObjectKey
			break
		}
	}
	if idxKey == "" {
		return []ObjectIndexEntry{}, 0, nil
	}

	rd, err := s.storage.GetBucketObject(ctx, b.BackupBucket, idxKey)
	if err != nil {
		if isStorageAccessOrTransportError(err) {
			return nil, 0, fmt.Errorf("%w: object index tidak dapat dibaca melalui API (%s)", ErrForbidden, sanitizeOperatorError(err))
		}
		return nil, 0, err
	}
	defer rd.Body.Close()

	gz, err := gzip.NewReader(rd.Body)
	if err != nil {
		return nil, 0, err
	}
	defer gz.Close()

	var all []ObjectIndexEntry
	if err := json.NewDecoder(io.LimitReader(gz, 50*1024*1024)).Decode(&all); err != nil {
		return nil, 0, err
	}

	qLower := strings.ToLower(strings.TrimSpace(query))
	filtered := make([]ObjectIndexEntry, 0, len(all))
	for _, e := range all {
		if tier != "" && e.Tier != tier {
			continue
		}
		if moduleCode != "" && e.ModuleCode != moduleCode {
			continue
		}
		if qLower != "" {
			if !strings.Contains(strings.ToLower(e.ObjectKey), qLower) &&
				!strings.Contains(strings.ToLower(e.Filename), qLower) &&
				!strings.Contains(strings.ToLower(e.EntityLabel), qLower) {
				continue
			}
		}
		filtered = append(filtered, e)
	}

	total := len(filtered)
	start := (page - 1) * perPage
	if start >= total {
		return []ObjectIndexEntry{}, total, nil
	}
	end := start + perPage
	if end > total {
		end = total
	}
	return filtered[start:end], total, nil
}

func (s *ImportService) GetImportSession(ctx context.Context, sessionID string) (*ImportSession, error) {
	var sess ImportSession
	var chunksJSON, manifestJSON, errsJSON []byte
	err := s.repo.DB().QueryRowContext(ctx, `
		SELECT id, uploaded_by, original_filename, expected_size_bytes, chunk_size_bytes,
		       total_chunks, uploaded_chunks, staging_bucket, staging_object_key, s3_upload_id,
		       detected_backup_id, detected_backup_code, detected_root_sha256, detected_manifest,
		       conflict_backup_id, conflict_same_hash, conflict_resolution, result_backup_id,
		       status, validation_errors, error_message, expires_at, created_at, updated_at
		FROM backup_import_sessions
		WHERE id = $1::uuid
	`, sessionID).Scan(
		&sess.ID, &sess.UploadedBy, &sess.OriginalFilename, &sess.ExpectedSizeBytes, &sess.ChunkSizeBytes,
		&sess.TotalChunks, &chunksJSON, &sess.StagingBucket, &sess.StagingObjectKey, &sess.S3UploadID,
		&sess.DetectedBackupID, &sess.DetectedBackupCode, &sess.DetectedRootSHA256, &manifestJSON,
		&sess.ConflictBackupID, &sess.ConflictSameHash, &sess.ConflictResolution, &sess.ResultBackupID,
		&sess.Status, &errsJSON, &sess.ErrorMessage, &sess.ExpiresAt, &sess.CreatedAt, &sess.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(chunksJSON, &sess.UploadedChunks)
	if sess.UploadedChunks == nil {
		sess.UploadedChunks = []ImportChunkRecord{}
	}
	if len(manifestJSON) > 0 {
		sess.DetectedManifest = json.RawMessage(manifestJSON)
	}
	_ = json.Unmarshal(errsJSON, &sess.ValidationErrors)
	if sess.ValidationErrors == nil {
		sess.ValidationErrors = []string{}
	}
	return &sess, nil
}

func (s *ImportService) ListImportSessions(ctx context.Context, page, perPage int) ([]ImportSession, int, error) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 || perPage > 100 {
		perPage = 20
	}
	var total int
	if err := s.repo.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM backup_import_sessions`).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.repo.DB().QueryContext(ctx, `
		SELECT id FROM backup_import_sessions ORDER BY created_at DESC LIMIT $1 OFFSET $2
	`, perPage, (page-1)*perPage)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			ids = append(ids, id)
		}
	}
	out := make([]ImportSession, 0, len(ids))
	for _, id := range ids {
		if sess, err := s.GetImportSession(ctx, id); err == nil {
			out = append(out, *sess)
		}
	}
	return out, total, nil
}

func (s *ImportService) AbortImportSession(ctx context.Context, sessionID, actorID, actorName string) error {
	sess, err := s.GetImportSession(ctx, sessionID)
	if err != nil {
		return err
	}
	if sess.S3UploadID != "" && sess.Status == "uploading" {
		_ = s.storage.AbortMultipartUpload(context.Background(), sess.StagingBucket, sess.StagingObjectKey, sess.S3UploadID)
	}
	_ = s.storage.RemoveBucketObject(context.Background(), sess.StagingBucket, sess.StagingObjectKey)
	_, err = s.repo.DB().ExecContext(ctx, `UPDATE backup_import_sessions SET status = 'aborted', updated_at = now() WHERE id = $1::uuid`, sessionID)
	return err
}

func (s *ImportService) SweepExpiredSessions(ctx context.Context) {
	rows, err := s.repo.DB().QueryContext(ctx, `
		SELECT id, staging_bucket, staging_object_key, s3_upload_id, status
		FROM backup_import_sessions
		WHERE status IN ('uploading', 'conflict') AND expires_at < now()
	`)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id, bucket, key, uploadID, status string
		if err := rows.Scan(&id, &bucket, &key, &uploadID, &status); err != nil {
			continue
		}
		if status == "uploading" && uploadID != "" {
			_ = s.storage.AbortMultipartUpload(context.Background(), bucket, key, uploadID)
		}
		_ = s.storage.RemoveBucketObject(context.Background(), bucket, key)
		_, _ = s.repo.DB().ExecContext(ctx, `UPDATE backup_import_sessions SET status = 'expired', updated_at = now() WHERE id = $1::uuid`, id)
		slog.Info("expired stale backup import session", "session_id", id)
	}
}

func (s *ImportService) failImport(ctx context.Context, sessionID string, valErrs []string, actorID, actorName, ipAddr, reqID string) {
	errsJSON, _ := json.Marshal(valErrs)
	summary := strings.Join(valErrs, "; ")
	_, _ = s.repo.DB().ExecContext(ctx, `
		UPDATE backup_import_sessions
		SET status = 'failed', validation_errors = $2, error_message = $3, updated_at = now()
		WHERE id = $1::uuid
	`, sessionID, errsJSON, summary)
	s.repo.LogActivity(ctx, ActivityEntry{
		Category:     "system_import",
		Action:       "system_import.validation_failed",
		ActorUserID:  actorID,
		ActorName:    actorName,
		ActorRole:    "super_admin",
		TargetType:   "import_session",
		TargetID:     sessionID,
		Status:       "failed",
		Details:      map[string]any{"validation_errors": valErrs},
		ErrorMessage: summary,
		IPAddress:    ipAddr,
		RequestID:    reqID,
	})
}
