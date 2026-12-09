package storage

import (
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

	"github.com/google/uuid"
	"social-finance/internal/database"
)

const BackupConsistencyAdvisoryLock int64 = 91420262

// ErrFileArchived is returned when an active endpoint attempts to serve a file
// whose physical object has already been moved to permanent archive.
var ErrFileArchived = errors.New("storage: file has been moved to permanent archive")

// ObjectRecord represents a row in storage_objects.
type ObjectRecord struct {
	ID                string
	OwnerScope        string // "rt", "rw", "system"
	RTID              string
	RWID              string
	ModuleCode        string
	SubmenuCode       string
	Category          string
	EntityType        string
	EntityID          string
	EntityLabel       string
	ActiveBucket      string
	ObjectKey         string
	OriginalFilename  string
	MimeType          string
	IsImage           bool
	Width             int
	Height            int
	HasAlpha          bool
	SizeBytes         int64
	OriginalSizeBytes int64
	SHA256Checksum    string
	IsOptimized       bool
	StorageTier       string // "active", "archiving", "archived", "missing", "deleted"
	IsArchiveExempt   bool
	ExemptReason      string
	ActiveReference   bool
	UploadedBy        string
	UploadedAt        time.Time
}

// Registry manages storage_objects, storage_object_references, and storage_deferred_deletes.
type Registry struct {
	pool *database.Pool
}

// NewRegistry creates a new storage metadata registry backed by PostgreSQL.
func NewRegistry(pool *database.Pool) *Registry {
	return &Registry{pool: pool}
}

func (r *Registry) ImageOptimizationEnabled(ctx context.Context) (bool, error) {
	if r == nil || r.pool == nil {
		return true, nil
	}
	var enabled bool
	if err := r.pool.Raw().QueryRowContext(ctx, `
		SELECT image_optimization_enabled
		FROM storage_retention_configs
		WHERE scope = 'global'
	`).Scan(&enabled); err != nil {
		return false, fmt.Errorf("read image optimization setting: %w", err)
	}
	return enabled, nil
}

// NormalizeObjectKey strips known API proxy prefixes and query/fragment suffixes
// so the canonical RustFS object key is stored and queried consistently across
// storage_objects, backfill, and tenant backup enumeration.
// External URLs (http://, https://, //, data:, javascript:), unknown /api/...
// paths, and path traversal sequences are rejected by returning "".
func NormalizeObjectKey(raw string) string {
	key := strings.TrimSpace(raw)
	if key == "" {
		return ""
	}
	lower := strings.ToLower(key)
	if strings.Contains(lower, "://") ||
		strings.HasPrefix(key, "//") ||
		strings.HasPrefix(lower, "data:") ||
		strings.HasPrefix(lower, "javascript:") {
		return ""
	}
	if qIdx := strings.IndexAny(key, "?#"); qIdx >= 0 {
		key = key[:qIdx]
	}
	key = strings.TrimLeft(key, "/")
	if key == "" {
		return ""
	}
	for _, prefix := range []string{
		"api/v1/community/images/",
		"api/community/images/",
		"api/v1/notifications/images/",
		"api/notifications/images/",
		"api/v1/security-device/images/",
		"api/security-device/images/",
	} {
		if strings.HasPrefix(key, prefix) {
			key = key[len(prefix):]
			break
		}
	}
	key = strings.TrimLeft(key, "/")
	if key == "" ||
		strings.HasPrefix(strings.ToLower(key), "api/") ||
		strings.Contains(key, "..") ||
		strings.Contains(key, "\\") {
		return ""
	}
	return key
}

// TaxonomyForCategory maps a storage category to its canonical File Archive Explorer
// (module_code, submenu_code, normalized_category).
func TaxonomyForCategory(category string) (moduleCode, submenuCode, normCat string) {
	switch strings.ToLower(strings.TrimSpace(category)) {
	case "payment_proof":
		return "keuangan", "iuran", "payment_proof"
	case "rw_kas_proof":
		return "keuangan", "kas_rw", "rw_kas_proof"
	case "profile", "avatar", "resident":
		return "warga", "profil_warga", "profile"
	case "profile_thumb":
		return "warga", "profil_warga", "profile_thumb"
	case "patrol":
		return "keamanan", "patroli", "patrol"
	case "guest_book", "guest-book":
		return "keamanan", "buku_tamu", "guest_book"
	case "paket":
		return "operasional", "paket", "paket"
	case "waste_truck", "waste-truck":
		return "operasional", "sampah", "waste_truck"
	case "announcement":
		return "komunikasi", "pengumuman", "announcement"
	case "activity":
		return "komunikasi", "kegiatan", "activity"
	case "banner":
		return "komunikasi", "pengumuman", "banner"
	case "banner_template":
		return "komunikasi", "template_banner", "banner_template"
	case "notification", "manual", "rw-kas", "rw-manual":
		return "komunikasi", "notifikasi", "notification"
	case "document":
		return "sistem", "dokumen", "document"
	default:
		return "sistem", "umum", "general"
	}
}

// RegisterObject inserts or updates a canonical storage_objects record idempotently.
func (r *Registry) RegisterObject(ctx context.Context, rec ObjectRecord) (string, error) {
	if r == nil || r.pool == nil {
		return "", nil
	}
	key := NormalizeObjectKey(rec.ObjectKey)
	if key == "" {
		return "", errors.New("storage registry: empty object_key")
	}
	if rec.ModuleCode == "" || rec.SubmenuCode == "" {
		m, s, c := TaxonomyForCategory(rec.Category)
		if rec.ModuleCode == "" {
			rec.ModuleCode = m
		}
		if rec.SubmenuCode == "" {
			rec.SubmenuCode = s
		}
		if rec.Category == "" {
			rec.Category = c
		}
	}
	if rec.OwnerScope == "" {
		switch {
		case rec.RTID != "":
			rec.OwnerScope = "rt"
		case rec.RWID != "":
			rec.OwnerScope = "rw"
		default:
			rec.OwnerScope = "system"
		}
	}
	if rec.StorageTier == "" {
		rec.StorageTier = "active"
	}
	if rec.ActiveBucket == "" {
		rec.ActiveBucket = DefaultBucketName
	}
	if rec.OriginalFilename == "" {
		rec.OriginalFilename = "file"
	}
	if rec.MimeType == "" {
		rec.MimeType = "application/octet-stream"
	}
	if len(rec.SHA256Checksum) != 64 {
		rec.SHA256Checksum = strings.Repeat("0", 64)
	}
	if rec.UploadedAt.IsZero() {
		rec.UploadedAt = time.Now().UTC()
	}

	var id string
	err := r.pool.Raw().QueryRowContext(ctx, `
		INSERT INTO storage_objects (
			owner_scope, rt_id, rw_id, module_code, submenu_code, category,
			entity_type, entity_id, entity_label, active_bucket, object_key,
			original_filename, mime_type, is_image, width, height, has_alpha,
			size_bytes, original_size_bytes, sha256_checksum, is_optimized,
			storage_tier, is_archive_exempt, exempt_reason, uploaded_by, uploaded_at
		) VALUES (
			$1, NULLIF($2, '')::uuid, NULLIF($3, '')::uuid, $4, $5, $6,
			$7, NULLIF($8, '')::uuid, NULLIF($9, ''), $10, $11,
			$12, $13, $14, NULLIF($15, 0), NULLIF($16, 0), $17,
			$18, NULLIF($19, 0), $20, $21,
			$22, $23, NULLIF($24, ''), NULLIF($25, '')::uuid, $26
		)
		ON CONFLICT (object_key) DO UPDATE SET
			entity_id = COALESCE(storage_objects.entity_id, EXCLUDED.entity_id),
			entity_label = COALESCE(storage_objects.entity_label, EXCLUDED.entity_label),
			storage_tier = CASE
				WHEN storage_objects.storage_tier = 'missing' AND EXCLUDED.storage_tier = 'active' THEN 'active'
				WHEN storage_objects.storage_tier = 'archived' AND NOT EXISTS (
					SELECT 1 FROM file_archives fa
					WHERE fa.storage_object_id = storage_objects.id AND fa.verification_status = 'verified'
				) THEN EXCLUDED.storage_tier
				ELSE storage_objects.storage_tier
			END,
			is_archive_exempt = CASE
				WHEN storage_objects.storage_tier = 'archived' THEN storage_objects.is_archive_exempt
				ELSE EXCLUDED.is_archive_exempt
			END,
			exempt_reason = CASE
				WHEN storage_objects.storage_tier = 'archived' THEN storage_objects.exempt_reason
				ELSE EXCLUDED.exempt_reason
			END,
			updated_at = now()
		RETURNING id
	`,
		rec.OwnerScope, rec.RTID, rec.RWID, rec.ModuleCode, rec.SubmenuCode, rec.Category,
		rec.EntityType, rec.EntityID, rec.EntityLabel, rec.ActiveBucket, key,
		rec.OriginalFilename, rec.MimeType, rec.IsImage, rec.Width, rec.Height, rec.HasAlpha,
		rec.SizeBytes, rec.OriginalSizeBytes, rec.SHA256Checksum, rec.IsOptimized,
		rec.StorageTier, rec.IsArchiveExempt, rec.ExemptReason, rec.UploadedBy, rec.UploadedAt,
	).Scan(&id)
	if err != nil {
		return "", fmt.Errorf("register storage object %s: %w", key, err)
	}

	if rec.EntityID != "" {
		if err := r.AddReference(ctx, id, rec.OwnerScope, rec.RTID, rec.RWID, rec.EntityType, rec.EntityID, "primary", rec.ActiveReference); err != nil {
			return "", err
		}
	}
	return id, nil
}

// RegisterProofObject resolves whether scopeID belongs to an RT or RW and
// registers the uploaded payment/RW-KAS proof in storage_objects.
func (r *Registry) RegisterProofObject(ctx context.Context, scopeID, targetID string, meta *ObjectMetadata, bucket string) error {
	if r == nil || r.pool == nil || meta == nil {
		return nil
	}
	if _, err := uuid.Parse(scopeID); err != nil {
		return fmt.Errorf("storage registry: invalid proof scope ID: %w", err)
	}
	var isRT bool
	if err := r.pool.Raw().QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM rts WHERE id = $1::uuid)`, scopeID).Scan(&isRT); err != nil {
		return fmt.Errorf("resolve proof RT scope: %w", err)
	}

	rec := ObjectRecord{
		ActiveBucket:      bucket,
		ObjectKey:         meta.Key,
		OriginalFilename:  meta.OriginalName,
		MimeType:          meta.ContentType,
		IsImage:           true,
		Width:             meta.Width,
		Height:            meta.Height,
		HasAlpha:          meta.HasAlpha,
		SizeBytes:         meta.Size,
		OriginalSizeBytes: meta.OriginalSize,
		SHA256Checksum:    meta.SHA256,
		IsOptimized:       meta.IsOptimized,
		StorageTier:       "active",
		UploadedAt:        meta.UploadedAt,
	}
	if isRT {
		rec.OwnerScope = "rt"
		rec.RTID = scopeID
		rec.ModuleCode = "keuangan"
		rec.SubmenuCode = "iuran"
		rec.Category = "payment_proof"
		rec.EntityType = "payment"
		if targetUUID, err := uuid.Parse(targetID); err == nil {
			var status string
			err := r.pool.Raw().QueryRowContext(ctx, `
				SELECT status FROM payments WHERE id = $1::uuid AND rt_id = $2::uuid
			`, targetUUID.String(), scopeID).Scan(&status)
			if err == nil {
				rec.EntityID = targetUUID.String()
				rec.ActiveReference = status == "PENDING"
			} else if !errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("resolve payment proof reference: %w", err)
			}
		}
	} else {
		var isRW bool
		if err := r.pool.Raw().QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM rws WHERE id = $1::uuid)`, scopeID).Scan(&isRW); err != nil {
			return fmt.Errorf("resolve proof RW scope: %w", err)
		}
		if isRW {
			rec.OwnerScope = "rw"
			rec.RWID = scopeID
			rec.ModuleCode = "keuangan"
			rec.SubmenuCode = "kas_rw"
			rec.Category = "rw_kas_proof"
			rec.EntityType = "rw_transaction"
			if targetUUID, err := uuid.Parse(targetID); err == nil {
				var status string
				err := r.pool.Raw().QueryRowContext(ctx, `
					SELECT status FROM rw_transactions WHERE id = $1::uuid AND rw_id = $2::uuid
				`, targetUUID.String(), scopeID).Scan(&status)
				if err == nil {
					rec.EntityID = targetUUID.String()
					rec.ActiveReference = status == "draft"
				} else if !errors.Is(err, sql.ErrNoRows) {
					return fmt.Errorf("resolve RW transaction proof reference: %w", err)
				}
			}
		} else {
			return errors.New("storage registry: proof scope is not a known RT or RW")
		}
	}
	_, err := r.RegisterObject(ctx, rec)
	return err
}

// AddReference links an additional domain entity to a canonical storage_objects row.
func (r *Registry) AddReference(ctx context.Context, storageObjectID, ownerScope, rtID, rwID, entityType, entityID, refRole string, active bool) error {
	if r == nil || r.pool == nil || storageObjectID == "" || entityID == "" {
		return nil
	}
	if refRole == "" {
		refRole = "primary"
	}
	_, err := r.pool.Raw().ExecContext(ctx, `
		INSERT INTO storage_object_references (
			storage_object_id, owner_scope, rt_id, rw_id, entity_type, entity_id, ref_role, is_active_ref
		) VALUES (
			$1::uuid, $2, NULLIF($3, '')::uuid, NULLIF($4, '')::uuid, $5, $6::uuid, $7, $8
		)
		ON CONFLICT (storage_object_id, entity_type, entity_id, ref_role) DO UPDATE SET
			is_active_ref = EXCLUDED.is_active_ref,
			updated_at = now()
	`, storageObjectID, ownerScope, rtID, rwID, entityType, entityID, refRole, active)
	if err != nil {
		return fmt.Errorf("add storage reference: %w", err)
	}
	return nil
}

// IsKeyArchived checks whether an object key has been moved to permanent archive.
// Active serving endpoints call this to return 410 Gone instead of reading archive bucket.
func (r *Registry) IsKeyArchived(ctx context.Context, rawKey string) (bool, error) {
	if r == nil || r.pool == nil {
		return false, nil
	}
	key := NormalizeObjectKey(rawKey)
	if key == "" {
		return false, nil
	}
	var tier string
	err := r.pool.Raw().QueryRowContext(ctx, `
		SELECT so.storage_tier
		FROM storage_objects so
		WHERE so.object_key = $1
		  AND EXISTS (
			SELECT 1 FROM file_archives fa
			WHERE fa.storage_object_id = so.id
			  AND fa.verification_status = 'verified'
			  AND fa.active_deleted_at IS NOT NULL
		  )
	`, key).Scan(&tier)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return tier == "archived", nil
}

// IsBackupInProgress reports whether a coordinated System Backup is currently running.
func (r *Registry) IsBackupInProgress(ctx context.Context) (bool, error) {
	if r == nil || r.pool == nil {
		return false, nil
	}
	var exists bool
	err := r.pool.Raw().QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM system_backups WHERE status = 'running')
	`).Scan(&exists)
	if err != nil {
		return false, err
	}
	return exists, nil
}

// TryLockBackupMutation holds a shared consistency lock while an active-bucket
// object is uploaded or deleted. A false result means a System Backup owns the
// exclusive lock or is marked running without a live lock.
func (r *Registry) TryLockBackupMutation(ctx context.Context) (func(), bool, error) {
	if r == nil || r.pool == nil {
		return func() {}, true, nil
	}
	conn, err := r.pool.Raw().Conn(ctx)
	if err != nil {
		return nil, false, err
	}
	var locked bool
	if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock_shared($1)`, BackupConsistencyAdvisoryLock).Scan(&locked); err != nil {
		_ = conn.Close()
		return nil, false, err
	}
	if !locked {
		var running bool
		if err := r.pool.Raw().QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM system_backups WHERE status = 'running')`).Scan(&running); err != nil {
			_ = conn.Close()
			return nil, false, err
		}
		if running {
			_ = conn.Close()
			return nil, false, nil
		}
		if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock_shared($1)`, BackupConsistencyAdvisoryLock); err != nil {
			_ = conn.Close()
			return nil, false, err
		}
	}
	var running bool
	if err := conn.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM system_backups WHERE status = 'running')`).Scan(&running); err != nil {
		_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock_shared($1)`, BackupConsistencyAdvisoryLock)
		_ = conn.Close()
		return nil, false, err
	}
	if running {
		_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock_shared($1)`, BackupConsistencyAdvisoryLock)
		_ = conn.Close()
		return nil, false, nil
	}
	release := func() {
		_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock_shared($1)`, BackupConsistencyAdvisoryLock)
		_ = conn.Close()
	}
	return release, true, nil
}

// QueueDeferredDelete records a physical S3 deletion to execute once the active
// coordinated System Backup completes, preserving PostgreSQL<->RustFS snapshot consistency.
func (r *Registry) QueueDeferredDelete(ctx context.Context, bucket, key, reason string) error {
	if r == nil || r.pool == nil {
		return nil
	}
	if reason == "" {
		reason = "backup_in_progress"
	}
	_, err := r.pool.Raw().ExecContext(ctx, `
		INSERT INTO storage_deferred_deletes (bucket_name, object_key, reason, status)
		VALUES ($1, $2, $3, 'pending')
	`, bucket, key, reason)
	return err
}

func (r *Registry) MarkObjectDeleted(ctx context.Context, bucket, key string) error {
	if r == nil || r.pool == nil {
		return nil
	}
	_, err := r.pool.Raw().ExecContext(ctx, `
		UPDATE storage_objects
		SET storage_tier = 'deleted', updated_at = now()
		WHERE active_bucket = $1 AND object_key = $2
		  AND storage_tier <> 'archived'
	`, bucket, NormalizeObjectKey(key))
	return err
}

// FlushDeferredDeletes executes pending deferred physical deletions safely after
// a System Backup releases its lock.
func (r *Registry) FlushDeferredDeletes(ctx context.Context, mb MultiBucketService) (int, error) {
	if r == nil || r.pool == nil || mb == nil {
		return 0, nil
	}
	type item struct {
		id     string
		bucket string
		key    string
	}
	if _, err := r.pool.Raw().ExecContext(ctx, `
		UPDATE storage_deferred_deletes
		SET status = 'failed', last_error = COALESCE(last_error, 'retry limit reached'), processed_at = now()
		WHERE status = 'pending' AND attempts >= 10
	`); err != nil {
		return 0, err
	}

	flushed := 0
	for {
		tx, err := r.pool.Raw().BeginTx(ctx, nil)
		if err != nil {
			return flushed, err
		}
		var it item
		err = tx.QueryRowContext(ctx, `
			SELECT id::text, bucket_name, object_key
			FROM storage_deferred_deletes
			WHERE status = 'pending' AND attempts < 10
			ORDER BY created_at ASC
			LIMIT 1
			FOR UPDATE SKIP LOCKED
		`).Scan(&it.id, &it.bucket, &it.key)
		if errors.Is(err, sql.ErrNoRows) {
			if err := tx.Commit(); err != nil {
				return flushed, err
			}
			return flushed, nil
		}
		if err != nil {
			_ = tx.Rollback()
			return flushed, err
		}

		delErr := mb.RemoveBucketObject(ctx, it.bucket, it.key)
		if delErr != nil && !errors.Is(delErr, ErrNotFound) {
			_, err = tx.ExecContext(ctx, `
				UPDATE storage_deferred_deletes
				SET attempts = attempts + 1,
				    last_error = $2,
				    status = CASE WHEN attempts + 1 >= 10 THEN 'failed' ELSE 'pending' END,
				    processed_at = CASE WHEN attempts + 1 >= 10 THEN now() ELSE NULL END
				WHERE id = $1::uuid
			`, it.id, delErr.Error())
			if err != nil {
				_ = tx.Rollback()
				return flushed, err
			}
			if err := tx.Commit(); err != nil {
				return flushed, err
			}
			continue
		}
		_, err = tx.ExecContext(ctx, `
			UPDATE storage_deferred_deletes
			SET status = 'completed', attempts = attempts + 1, processed_at = now()
			WHERE id = $1::uuid
		`, it.id)
		if err != nil {
			_ = tx.Rollback()
			return flushed, err
		}
		_, err = tx.ExecContext(ctx, `
			UPDATE storage_objects
			SET storage_tier = 'deleted', updated_at = now()
			WHERE active_bucket = $1 AND object_key = $2
			  AND storage_tier <> 'archived'
		`, it.bucket, NormalizeObjectKey(it.key))
		if err != nil {
			_ = tx.Rollback()
			return flushed, err
		}
		if err := tx.Commit(); err != nil {
			return flushed, err
		}
		flushed++
	}
}

// BackfillStats reports results of an idempotent metadata backfill run.
type BackfillStats struct {
	Scanned  int
	Inserted int
	Missing  int
	Unmapped int
	Errors   int
}

// classifyUnmappedObjectKey returns a safe, non-sensitive rejection reason for logging
// without ever exposing full external URLs or embedded query credentials.
func classifyUnmappedObjectKey(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "empty"
	}
	lower := strings.ToLower(s)
	switch {
	case strings.Contains(lower, "://") || strings.HasPrefix(s, "//"):
		return "external_url"
	case strings.HasPrefix(lower, "data:") || strings.HasPrefix(lower, "javascript:"):
		return "disallowed_scheme"
	case strings.Contains(s, "..") || strings.Contains(s, "\\"):
		return "path_traversal"
	case strings.HasPrefix(strings.TrimLeft(lower, "/"), "api/"):
		return "unknown_api_prefix"
	default:
		return "invalid_key"
	}
}

// BackfillExistingMetadata idempotently scans all 12 domain tables and indexes
// their existing active RustFS objects into storage_objects and storage_object_references.
func (r *Registry) BackfillExistingMetadata(ctx context.Context, mb MultiBucketService) (BackfillStats, error) {
	var stats BackfillStats
	if r == nil || r.pool == nil || mb == nil {
		return stats, errors.New("registry and multi-bucket storage required")
	}

	activeBucket := mb.ActiveBucketName()

	type sourceRow struct {
		ownerScope  string
		rtID        string
		rwID        string
		category    string
		entityType  string
		entityID    string
		entityLabel string
		rawKey      string
		uploadedAt  time.Time
		exempt      bool
		exemptWhy   string
		activeRef   bool
	}

	collect := func(query string, scanFn func(*sql.Rows) (sourceRow, error)) error {
		rows, err := r.pool.Raw().QueryContext(ctx, query)
		if err != nil {
			stats.Errors++
			return err
		}
		defer rows.Close()
		var rowErrors []error
		for rows.Next() {
			sr, err := scanFn(rows)
			if err != nil {
				stats.Errors++
				rowErrors = append(rowErrors, err)
				continue
			}
			key := NormalizeObjectKey(sr.rawKey)
			if key == "" {
				stats.Unmapped++
				slog.Warn("storage metadata backfill skipped unmapped object reference",
					"owner_scope", sr.ownerScope,
					"entity_type", sr.entityType,
					"entity_id", sr.entityID,
					"reason", classifyUnmappedObjectKey(sr.rawKey),
				)
				continue
			}
			stats.Scanned++
			mod, sub, normCat := TaxonomyForCategory(sr.category)

			var existingTier string
			var hasVerifiedArchive bool
			tierErr := r.pool.Raw().QueryRowContext(ctx, `
				SELECT so.storage_tier, EXISTS (
					SELECT 1 FROM file_archives fa
					WHERE fa.storage_object_id = so.id AND fa.verification_status = 'verified'
				)
				FROM storage_objects so WHERE so.object_key = $1
			`, key).Scan(&existingTier, &hasVerifiedArchive)
			if tierErr != nil && !errors.Is(tierErr, sql.ErrNoRows) {
				stats.Errors++
				rowErrors = append(rowErrors, fmt.Errorf("lookup registry object %s: %w", key, tierErr))
				continue
			}
			if existingTier == "archived" && hasVerifiedArchive {
				continue
			}

			tier := "active"
			var sizeBytes int64
			mimeType := "application/octet-stream"
			checksum := strings.Repeat("0", 64)

			reader, err := mb.GetBucketObject(ctx, activeBucket, key)
			if err != nil {
				if errors.Is(err, ErrNotFound) {
					tier = "missing"
					stats.Missing++
				} else {
					slog.Warn("backfill read object failed", "key", key, "error", err)
					stats.Errors++
					rowErrors = append(rowErrors, fmt.Errorf("read active object %s: %w", key, err))
					continue
				}
			} else {
				h := sha256.New()
				n, copyErr := io.Copy(h, reader.Body)
				_ = reader.Body.Close()
				if copyErr != nil {
					stats.Errors++
					rowErrors = append(rowErrors, fmt.Errorf("hash active object %s: %w", key, copyErr))
					continue
				}
				sizeBytes = n
				if reader.ContentType != "" {
					mimeType = reader.ContentType
				}
				checksum = hex.EncodeToString(h.Sum(nil))
			}

			_, regErr := r.RegisterObject(ctx, ObjectRecord{
				OwnerScope:       sr.ownerScope,
				RTID:             sr.rtID,
				RWID:             sr.rwID,
				ModuleCode:       mod,
				SubmenuCode:      sub,
				Category:         normCat,
				EntityType:       sr.entityType,
				EntityID:         sr.entityID,
				EntityLabel:      sr.entityLabel,
				ActiveBucket:     activeBucket,
				ObjectKey:        key,
				OriginalFilename: key[strings.LastIndex(key, "/")+1:],
				MimeType:         mimeType,
				IsImage:          strings.HasPrefix(mimeType, "image/"),
				SizeBytes:        sizeBytes,
				SHA256Checksum:   checksum,
				IsOptimized:      false,
				StorageTier:      tier,
				IsArchiveExempt:  sr.exempt,
				ExemptReason:     sr.exemptWhy,
				ActiveReference:  sr.activeRef,
				UploadedAt:       sr.uploadedAt,
			})
			if regErr != nil {
				stats.Errors++
				rowErrors = append(rowErrors, regErr)
				continue
			}
			stats.Inserted++
		}
		if err := rows.Err(); err != nil {
			stats.Errors++
			rowErrors = append(rowErrors, err)
		}
		return errors.Join(rowErrors...)
	}

	var collectErrors []error
	runCollect := func(query string, scanFn func(*sql.Rows) (sourceRow, error)) {
		if err := collect(query, scanFn); err != nil {
			collectErrors = append(collectErrors, err)
			slog.Error("storage metadata backfill query failed", "error", err)
		}
	}

	// 1. payments
	runCollect(`SELECT id::text, rt_id::text, proof_path, COALESCE(payment_no, id::text), COALESCE(proof_uploaded_at, created_at), status FROM payments WHERE proof_path IS NOT NULL AND proof_path <> ''`, func(rows *sql.Rows) (sourceRow, error) {
		var id, rtID, key, label, status string
		var ts time.Time
		err := rows.Scan(&id, &rtID, &key, &label, &ts, &status)
		return sourceRow{ownerScope: "rt", rtID: rtID, category: "payment_proof", entityType: "payment", entityID: id, entityLabel: "Pembayaran " + label, rawKey: key, uploadedAt: ts, exempt: status == "PENDING", exemptWhy: "pending_payment", activeRef: status == "PENDING"}, err
	})

	// 2. rw_transactions
	runCollect(`SELECT id::text, rw_id::text, proof_path, COALESCE(description, id::text), COALESCE(proof_uploaded_at, created_at), status FROM rw_transactions WHERE proof_path IS NOT NULL AND proof_path <> ''`, func(rows *sql.Rows) (sourceRow, error) {
		var id, rwID, key, label, status string
		var ts time.Time
		err := rows.Scan(&id, &rwID, &key, &label, &ts, &status)
		return sourceRow{ownerScope: "rw", rwID: rwID, category: "rw_kas_proof", entityType: "rw_transaction", entityID: id, entityLabel: "Kas RW: " + label, rawKey: key, uploadedAt: ts, exempt: status == "draft", exemptWhy: "draft_rw_transaction", activeRef: status == "draft"}, err
	})

	// 3. residents (avatar_path & avatar_thumb_path)
	runCollect(`SELECT id::text, rt_id::text, avatar_path, full_name, updated_at, is_active FROM residents WHERE avatar_path IS NOT NULL AND avatar_path <> ''`, func(rows *sql.Rows) (sourceRow, error) {
		var id, rtID, key, name string
		var ts time.Time
		var active bool
		err := rows.Scan(&id, &rtID, &key, &name, &ts, &active)
		return sourceRow{ownerScope: "rt", rtID: rtID, category: "profile", entityType: "resident", entityID: id, entityLabel: "Profil " + name, rawKey: key, uploadedAt: ts, exempt: active, exemptWhy: "active_resident_profile", activeRef: active}, err
	})
	runCollect(`SELECT id::text, rt_id::text, avatar_thumb_path, full_name, updated_at, is_active FROM residents WHERE avatar_thumb_path IS NOT NULL AND avatar_thumb_path <> ''`, func(rows *sql.Rows) (sourceRow, error) {
		var id, rtID, key, name string
		var ts time.Time
		var active bool
		err := rows.Scan(&id, &rtID, &key, &name, &ts, &active)
		return sourceRow{ownerScope: "rt", rtID: rtID, category: "profile_thumb", entityType: "resident", entityID: id, entityLabel: "Thumbnail Profil " + name, rawKey: key, uploadedAt: ts, exempt: active, exemptWhy: "active_resident_profile", activeRef: active}, err
	})

	// 4. notification_templates
	runCollect(`SELECT id::text, COALESCE(rt_id::text, ''), COALESCE(rw_id::text, ''), image_url, name, created_at, is_active FROM notification_templates WHERE image_url IS NOT NULL AND image_url <> ''`, func(rows *sql.Rows) (sourceRow, error) {
		var id, rtID, rwID, key, name string
		var ts time.Time
		var active bool
		err := rows.Scan(&id, &rtID, &rwID, &key, &name, &ts, &active)
		scope := "system"
		if rtID != "" {
			scope = "rt"
		} else if rwID != "" {
			scope = "rw"
		}
		return sourceRow{ownerScope: scope, rtID: rtID, rwID: rwID, category: "notification", entityType: "notification_template", entityID: id, entityLabel: "Template Notifikasi: " + name, rawKey: key, uploadedAt: ts, exempt: active, exemptWhy: "active_notification_template", activeRef: active}, err
	})

	// 5. notification_logs (column + payload->>'image_url')
	runCollect(`SELECT id::text, COALESCE(rt_id::text, ''), COALESCE(rw_id::text, ''), COALESCE(NULLIF(image_url, ''), payload->>'image_url'), event_type, title, created_at FROM notification_logs WHERE COALESCE(NULLIF(image_url, ''), payload->>'image_url') IS NOT NULL AND COALESCE(NULLIF(image_url, ''), payload->>'image_url') <> ''`, func(rows *sql.Rows) (sourceRow, error) {
		var id, rtID, rwID, key, eventType, title string
		var ts time.Time
		err := rows.Scan(&id, &rtID, &rwID, &key, &eventType, &title, &ts)
		scope := "system"
		if rtID != "" {
			scope = "rt"
		} else if rwID != "" {
			scope = "rw"
		}
		cat := "notification"
		if eventType == "waste_truck_arrival" {
			cat = "waste_truck"
		}
		return sourceRow{ownerScope: scope, rtID: rtID, rwID: rwID, category: cat, entityType: "notification_log", entityID: id, entityLabel: title, rawKey: key, uploadedAt: ts, exempt: false, activeRef: false}, err
	})

	// 6. banner_templates
	runCollect(`SELECT id::text, COALESCE(rt_id::text, ''), image_url, name, created_at, is_active FROM banner_templates WHERE image_url IS NOT NULL AND image_url <> ''`, func(rows *sql.Rows) (sourceRow, error) {
		var id, rtID, key, name string
		var ts time.Time
		var active bool
		err := rows.Scan(&id, &rtID, &key, &name, &ts, &active)
		scope := "system"
		if rtID != "" {
			scope = "rt"
		}
		return sourceRow{ownerScope: scope, rtID: rtID, category: "banner_template", entityType: "banner_template", entityID: id, entityLabel: "Template Banner: " + name, rawKey: key, uploadedAt: ts, exempt: active, exemptWhy: "active_banner_template", activeRef: active}, err
	})

	// 7. activities
	runCollect(`SELECT id::text, rt_id::text, COALESCE(NULLIF(poster_url, ''), style_config->'image'->>'url'), title, created_at, status, publication_status FROM activities WHERE COALESCE(NULLIF(poster_url, ''), style_config->'image'->>'url') IS NOT NULL`, func(rows *sql.Rows) (sourceRow, error) {
		var id, rtID, key, title, status, pub string
		var ts time.Time
		err := rows.Scan(&id, &rtID, &key, &title, &ts, &status, &pub)
		isActive := status == "upcoming" || status == "ongoing" || pub == "draft"
		return sourceRow{ownerScope: "rt", rtID: rtID, category: "activity", entityType: "activity", entityID: id, entityLabel: "Kegiatan: " + title, rawKey: key, uploadedAt: ts, exempt: isActive, exemptWhy: "active_activity", activeRef: isActive}, err
	})

	// 8. announcements
	runCollect(`SELECT id::text, rt_id::text, COALESCE(NULLIF(image_url, ''), style_config->'image'->>'url'), title, created_at, status, is_permanent FROM announcements WHERE COALESCE(NULLIF(image_url, ''), style_config->'image'->>'url') IS NOT NULL`, func(rows *sql.Rows) (sourceRow, error) {
		var id, rtID, key, title, status string
		var ts time.Time
		var perm bool
		err := rows.Scan(&id, &rtID, &key, &title, &ts, &status, &perm)
		isActive := perm || status == "draft" || status == "scheduled" || status == "active"
		return sourceRow{ownerScope: "rt", rtID: rtID, category: "announcement", entityType: "announcement", entityID: id, entityLabel: "Pengumuman: " + title, rawKey: key, uploadedAt: ts, exempt: isActive, exemptWhy: "active_announcement", activeRef: isActive}, err
	})

	// 9. banners
	runCollect(`SELECT id::text, rt_id::text, COALESCE(NULLIF(image_url, ''), style_config->'image'->>'url'), title, created_at, is_active FROM banners WHERE COALESCE(NULLIF(image_url, ''), style_config->'image'->>'url') IS NOT NULL`, func(rows *sql.Rows) (sourceRow, error) {
		var id, rtID, key, title string
		var ts time.Time
		var active bool
		err := rows.Scan(&id, &rtID, &key, &title, &ts, &active)
		return sourceRow{ownerScope: "rt", rtID: rtID, category: "banner", entityType: "banner", entityID: id, entityLabel: "Banner: " + title, rawKey: key, uploadedAt: ts, exempt: active, exemptWhy: "active_banner", activeRef: active}, err
	})

	// 10. patrol_photos (indirect rt_id via patrol_bundles)
	runCollect(`SELECT pp.id::text, pb.rt_id::text, pp.image_key, COALESCE(pp.location_label, 'Patroli'), pp.created_at FROM patrol_photos pp JOIN patrol_bundles pb ON pb.id = pp.patrol_bundle_id WHERE pp.image_key <> ''`, func(rows *sql.Rows) (sourceRow, error) {
		var id, rtID, key, label string
		var ts time.Time
		err := rows.Scan(&id, &rtID, &key, &label, &ts)
		return sourceRow{ownerScope: "rt", rtID: rtID, category: "patrol", entityType: "patrol_photo", entityID: id, entityLabel: "Patroli: " + label, rawKey: key, uploadedAt: ts, exempt: false, activeRef: false}, err
	})

	// 11. paket_photos (indirect rt_id via paket_reports + paket_items status)
	runCollect(`SELECT pp.id::text, pr.rt_id::text, pp.image_key, pp.photo_type, pp.created_at, pi.status FROM paket_photos pp JOIN paket_reports pr ON pr.id = pp.paket_report_id JOIN paket_items pi ON pi.id = pp.paket_item_id WHERE pp.image_key <> ''`, func(rows *sql.Rows) (sourceRow, error) {
		var id, rtID, key, pType, itemStatus string
		var ts time.Time
		err := rows.Scan(&id, &rtID, &key, &pType, &ts, &itemStatus)
		isActive := itemStatus == "dititipkan"
		return sourceRow{ownerScope: "rt", rtID: rtID, category: "paket", entityType: "paket_photo", entityID: id, entityLabel: "Paket (" + pType + ")", rawKey: key, uploadedAt: ts, exempt: isActive, exemptWhy: "active_package_held", activeRef: isActive}, err
	})

	// 12. security_guest_books
	runCollect(`SELECT id::text, rt_id::text, photo_key, guest_name, created_at FROM security_guest_books WHERE photo_key IS NOT NULL AND photo_key <> ''`, func(rows *sql.Rows) (sourceRow, error) {
		var id, rtID, key, visitor string
		var ts time.Time
		err := rows.Scan(&id, &rtID, &key, &visitor, &ts)
		return sourceRow{ownerScope: "rt", rtID: rtID, category: "guest_book", entityType: "security_guest_book", entityID: id, entityLabel: "Tamu: " + visitor, rawKey: key, uploadedAt: ts, exempt: false, activeRef: false}, err
	})

	return stats, errors.Join(collectErrors...)
}
