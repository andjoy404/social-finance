package backup

import (
	"bufio"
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
	"hash/fnv"
	"io"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"social-finance/internal/config"
	"social-finance/internal/storage"
)

const (
	TenantBackupFormatVersion = "2.0"
)

// TenantBackup represents a single isolated RT backup catalog entry.
type TenantBackup struct {
	ID                  string          `json:"id"`
	BackupCode          string          `json:"backup_code"`
	Scope               string          `json:"scope"`
	TenantType          string          `json:"tenant_type"`
	RTID                string          `json:"rt_id"`
	RTName              string          `json:"rt_name,omitempty"`
	TriggerType         string          `json:"trigger_type"`
	TriggeredBy         *string         `json:"triggered_by,omitempty"`
	AppVersion          string          `json:"app_version"`
	DBSchemaVersion     int             `json:"db_schema_version"`
	FormatVersion       string          `json:"format_version"`
	Status              string          `json:"status"`
	IntegrityStatus     string          `json:"integrity_status"`
	HMACStatus          string          `json:"hmac_status"`
	BackupBucket        string          `json:"backup_bucket"`
	PrefixKey           string          `json:"prefix_key"`
	ManifestObjectKey   *string         `json:"manifest_object_key,omitempty"`
	ChecksumsObjectKey  *string         `json:"checksums_object_key,omitempty"`
	ManifestSHA256      *string         `json:"manifest_sha256,omitempty"`
	RootSHA256          *string         `json:"root_sha256,omitempty"`
	ManifestJSON        json.RawMessage `json:"manifest_json,omitempty"`
	TableCountsJSON     json.RawMessage `json:"table_counts_json,omitempty"`
	ObjectCount         int             `json:"object_count"`
	SharedObjectCount   int             `json:"shared_object_count"`
	DBSizeBytes         int64           `json:"db_size_bytes"`
	ObjectsSizeBytes    int64           `json:"objects_size_bytes"`
	TotalSizeBytes      int64           `json:"total_size_bytes"`
	RetentionHold       bool            `json:"retention_hold"`
	RetentionHoldReason *string         `json:"retention_hold_reason,omitempty"`
	ErrorMessage        *string         `json:"error_message,omitempty"`
	StartedAt           *time.Time      `json:"started_at,omitempty"`
	FinishedAt          *time.Time      `json:"finished_at,omitempty"`
	VerifiedAt          *time.Time      `json:"verified_at,omitempty"`
	CreatedAt           time.Time       `json:"created_at"`
	UpdatedAt           time.Time       `json:"updated_at"`
}

// TenantBackupManifest is the versioned, HMAC-signed manifest stored at
// tenants/{rt_id}/{backup_id}/manifest.json.
type TenantBackupManifest struct {
	FormatVersion        string                     `json:"format_version"`
	BackupID             string                     `json:"backup_id"`
	BackupCode           string                     `json:"backup_code"`
	Scope                string                     `json:"scope"`
	TenantType           string                     `json:"tenant_type"`
	TenantID             string                     `json:"tenant_id"`
	CreatedAt            time.Time                  `json:"created_at"`
	StartedAt            time.Time                  `json:"started_at"`
	FinishedAt           time.Time                  `json:"finished_at"`
	AppVersion           string                     `json:"application_version"`
	DBSchemaVersion      int                        `json:"schema_version"`
	SnapshotMetadata     TenantSnapshotMetadata     `json:"database_snapshot"`
	TableInventory       []TenantTableArtifact      `json:"table_inventory"`
	ObjectInventory      []TenantObjectArtifact     `json:"object_inventory"`
	ObjectCompleteness   *TenantObjectCompleteness  `json:"object_completeness,omitempty"`
	DependencyReferences TenantDependencyReferences `json:"dependency_references"`
	ComponentStatuses    map[string]string          `json:"component_status"`
	RootSHA256           string                     `json:"root_sha256"`
	ManifestHMAC         string                     `json:"manifest_hmac"`
	CompletionStatus     string                     `json:"completion_status"`
}

type TenantSnapshotMetadata struct {
	IsolationLevel string    `json:"isolation_level"`
	SnapshotTxID   string    `json:"snapshot_txid"`
	CapturedAt     time.Time `json:"captured_at"`
}

type TenantTableArtifact struct {
	Table           string         `json:"table"`
	OwnershipClass  OwnershipClass `json:"ownership_class"`
	SafeRestore     bool           `json:"safe_restore"`
	ObjectKey       string         `json:"object_key"`
	RecordCount     int64          `json:"record_count"`
	SizeBytes       int64          `json:"size_bytes"`
	SHA256          string         `json:"sha256"`
}

type TenantObjectArtifact struct {
	SourceBucket string `json:"source_bucket"`
	Tier         string `json:"tier"` // "active" or "archive"
	OriginalKey  string `json:"original_key"`
	BackupKey    string `json:"backup_key"`
	ContentType  string `json:"content_type"`
	SizeBytes    int64  `json:"size_bytes"`
	SHA256       string `json:"sha256"`
	IsShared     bool   `json:"is_shared"`
}

// TenantObjectCompleteness records object discovery, backup, and verification counts
// so operators can distinguish complete, genuinely empty, and incomplete backups.
type TenantObjectCompleteness struct {
	DomainDiscoveredCount   int      `json:"domain_discovered_count"`
	DomainReferencedCount   int      `json:"domain_referenced_count"`
	RegistryDiscoveredCount int      `json:"registry_discovered_count"`
	ArchiveDiscoveredCount  int      `json:"archive_discovered_count"`
	ExpectedUniqueCount     int      `json:"expected_unique_count"`
	BackedUpCount           int      `json:"backed_up_count"`
	MissingCount            int      `json:"missing_count"`
	FailedCount             int      `json:"failed_count"`
	VerifiedCount           int      `json:"verified_count"`
	CompletenessStatus      string   `json:"completeness_status"` // "complete", "empty", "incomplete"
	MissingKeys             []string `json:"missing_keys,omitempty"`
}

type TenantDependencyReferences struct {
	RTID          string   `json:"rt_id"`
	RWID          string   `json:"rw_id,omitempty"`
	UserIDs       []string `json:"user_ids"`
	MembershipIDs []string `json:"membership_ids"`
}

type TenantChecksumEntry struct {
	ObjectKey string `json:"object_key"`
	SizeBytes int64  `json:"size_bytes"`
	SHA256    string `json:"sha256"`
}

type TenantChecksumsFile struct {
	FormatVersion string                         `json:"format_version"`
	BackupID      string                         `json:"backup_id"`
	TenantID      string                         `json:"tenant_id"`
	RootSHA256    string                         `json:"root_sha256"`
	Artifacts     map[string]TenantChecksumEntry `json:"artifacts"`
}

// TenantRetentionConfig holds per-RT retention & schedule settings.
type TenantRetentionConfig struct {
	RTID                  string     `json:"rt_id"`
	MaxBackupSets         int        `json:"max_backup_sets"`
	RetentionDays         int        `json:"retention_days"`
	AutoPruneEnabled      bool       `json:"auto_prune_enabled"`
	ScheduleEnabled       bool       `json:"schedule_enabled"`
	ScheduleIntervalHours int        `json:"schedule_interval_hours"`
	ScheduleTimeWIB       string     `json:"schedule_time_wib"`
	LastScheduledRunAt    *time.Time `json:"last_scheduled_run_at,omitempty"`
	UpdatedAt             time.Time  `json:"updated_at"`
}

type TenantBackupService struct {
	repo    *Repository
	storage storage.MultiBucketService
	cfg     config.Config
}

func NewTenantBackupService(repo *Repository, store storage.MultiBucketService, cfg config.Config) *TenantBackupService {
	return &TenantBackupService{
		repo:    repo,
		storage: store,
		cfg:     cfg,
	}
}

// tenantAdvisoryLockKey computes a deterministic, tenant-scoped PostgreSQL advisory lock key
// so RT001 backup/restore NEVER blocks RT002 operations.
func tenantAdvisoryLockKey(namespace, rtID string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte("sf:" + namespace + ":" + rtID))
	// Keep positive int64 range distinct from global backup locks.
	return int64(h.Sum64() & 0x7fffffffffffffff)
}

func (s *TenantBackupService) signTenantRoot(backupID, rtID, rootSHA string) string {
	key := strings.TrimSpace(s.cfg.BackupSigningKey)
	if len([]byte(key)) < 32 {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte("tenant|" + backupID + "|" + rtID + "|" + rootSHA))
	return hex.EncodeToString(mac.Sum(nil))
}

func computeTenantRootSHA256(tables []TenantTableArtifact, objects []TenantObjectArtifact) string {
	h := sha256.New()
	tCopy := append([]TenantTableArtifact(nil), tables...)
	sort.Slice(tCopy, func(i, j int) bool { return tCopy[i].Table < tCopy[j].Table })
	for _, t := range tCopy {
		h.Write([]byte(fmt.Sprintf("table:%s:%d:%s\n", t.Table, t.RecordCount, t.SHA256)))
	}
	oCopy := append([]TenantObjectArtifact(nil), objects...)
	sort.Slice(oCopy, func(i, j int) bool { return oCopy[i].OriginalKey < oCopy[j].OriginalKey })
	for _, o := range oCopy {
		h.Write([]byte(fmt.Sprintf("object:%s:%d:%s:%t\n", o.OriginalKey, o.SizeBytes, o.SHA256, o.IsShared)))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// QueueTenantBackup validates RT existence, signing key, and idempotency, then creates a pending tenant backup record.
func (s *TenantBackupService) QueueTenantBackup(ctx context.Context, rtID, actorID, actorName, actorRole, triggerType, idempotencyKey, ipAddr, reqID string) (*TenantBackup, error) {
	if !validBackupSigningKey(s.cfg.BackupSigningKey) {
		return nil, fmt.Errorf("%w: BACKUP_SIGNING_KEY must be configured with at least 32 bytes", ErrValidation)
	}
	if _, err := uuid.Parse(rtID); err != nil {
		return nil, fmt.Errorf("%w: invalid rt_id", ErrValidation)
	}
	if triggerType == "" {
		triggerType = "manual"
	}
	if triggerType != "manual" && triggerType != "scheduled" {
		return nil, fmt.Errorf("%w: invalid trigger_type", ErrValidation)
	}

	var rtExists bool
	if err := s.repo.DB().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM rts WHERE id = $1::uuid)`, rtID).Scan(&rtExists); err != nil {
		return nil, err
	}
	if !rtExists {
		return nil, fmt.Errorf("%w: target RT not found", ErrNotFound)
	}

	if idempotencyKey != "" {
		var existingID string
		err := s.repo.DB().QueryRowContext(ctx, `
			SELECT id::text FROM tenant_backups WHERE idempotency_key = $1 AND rt_id = $2::uuid AND deleted_at IS NULL
		`, idempotencyKey, rtID).Scan(&existingID)
		if err == nil && existingID != "" {
			return s.GetTenantBackup(ctx, existingID)
		}
	}

	var activeRun bool
	_ = s.repo.DB().QueryRowContext(ctx, `
		SELECT EXISTS(SELECT 1 FROM tenant_backups WHERE rt_id = $1::uuid AND status = 'running' AND deleted_at IS NULL)
	`, rtID).Scan(&activeRun)
	if activeRun {
		return nil, ErrJobAlreadyRunning
	}

	now := time.Now().UTC()
	backupID := uuid.NewString()
	backupCode := fmt.Sprintf("sf-rtbkp-%s-%s", now.Format("20060102-150405"), backupID[:6])
	prefixKey := fmt.Sprintf("tenants/%s/%s", rtID, backupID)
	schemaVer := s.repo.GetDBSchemaVersion(ctx)
	appVer := s.cfg.AppVersion
	if appVer == "" {
		appVer = "urena-dev"
	}

	_, err := s.repo.DB().ExecContext(ctx, `
		INSERT INTO tenant_backups (
			id, idempotency_key, backup_code, scope, tenant_type, rt_id,
			trigger_type, triggered_by, app_version, db_schema_version,
			format_version, status, integrity_status, hmac_status,
			backup_bucket, prefix_key
		) VALUES (
			$1::uuid, NULLIF($2, ''), $3, 'tenant', 'rt', $4::uuid,
			$5, NULLIF($6, '')::uuid, $7, $8,
			$9, 'pending', 'pending', 'pending',
			$10, $11
		)
	`, backupID, idempotencyKey, backupCode, rtID, triggerType, actorID, appVer, schemaVer, TenantBackupFormatVersion, s.storage.BackupBucketName(), prefixKey)
	if err != nil {
		return nil, fmt.Errorf("queue tenant backup: %w", err)
	}

	s.repo.LogActivity(ctx, ActivityEntry{
		Category:    "tenant_backup",
		Action:      "tenant_backup.requested",
		ActorUserID: actorID,
		ActorName:   actorName,
		ActorRole:   actorRole,
		RTID:        rtID,
		TargetType:  "tenant_backup",
		TargetID:    backupID,
		Status:      "success",
		Details:     map[string]any{"backup_code": backupCode, "rt_id": rtID, "trigger_type": triggerType},
		IPAddress:   ipAddr,
		RequestID:   reqID,
	})

	return s.GetTenantBackup(ctx, backupID)
}

// ExecuteTenantBackup captures a consistent REPEATABLE READ PostgreSQL snapshot for one RT,
// backs up all referenced RustFS objects under social-finance-backups/tenants/{rt_id}/{backup_id}/,
// writes manifest.json + checksums.json, and performs mandatory post-upload readback verification.
func (s *TenantBackupService) ExecuteTenantBackup(ctx context.Context, backupID string) (*TenantBackup, error) {
	if !validBackupSigningKey(s.cfg.BackupSigningKey) {
		return s.failTenantBackup(ctx, backupID, "BACKUP_SIGNING_KEY must be configured with at least 32 bytes")
	}

	b, err := s.GetTenantBackup(ctx, backupID)
	if err != nil {
		return nil, err
	}

	conn, err := s.repo.DB().Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	lockKey := tenantAdvisoryLockKey("tenant_backup", b.RTID)
	var locked bool
	if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, lockKey).Scan(&locked); err != nil {
		return nil, fmt.Errorf("acquire tenant backup lock: %w", err)
	}
	if !locked {
		return nil, ErrJobAlreadyRunning
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, lockKey)
	}()

	startedAt := time.Now().UTC()
	res, err := s.repo.DB().ExecContext(ctx, `
		UPDATE tenant_backups
		SET status = 'running', started_at = $2, error_message = NULL, updated_at = now()
		WHERE id = $1::uuid AND status = 'pending'
	`, backupID, startedAt)
	if err != nil {
		return nil, err
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		return s.GetTenantBackup(ctx, backupID)
	}

	s.repo.LogActivity(ctx, ActivityEntry{
		Category:   "tenant_backup",
		Action:     "tenant_backup.started",
		ActorRole:  "backup_worker",
		RTID:       b.RTID,
		TargetType: "tenant_backup",
		TargetID:   backupID,
		Status:     "success",
		Details:    map[string]any{"backup_code": b.BackupCode, "rt_id": b.RTID},
	})

	// 1. Open a single READ ONLY REPEATABLE READ transaction for consistent MVCC snapshot across ALL RT tables.
	snapTx, err := s.repo.DB().BeginTx(ctx, &sql.TxOptions{
		Isolation: sql.LevelRepeatableRead,
		ReadOnly:  true,
	})
	if err != nil {
		return s.failTenantBackup(ctx, backupID, "begin consistent snapshot tx failed: "+sanitizeOperatorError(err))
	}
	defer func() { _ = snapTx.Rollback() }()

	var snapshotTxID string
	_ = snapTx.QueryRowContext(ctx, `SELECT txid_current_snapshot()::text`).Scan(&snapshotTxID)

	var rwID sql.NullString
	_ = snapTx.QueryRowContext(ctx, `SELECT rw_id::text FROM rts WHERE id = $1::uuid`, b.RTID).Scan(&rwID)

	tableInventory := make([]TenantTableArtifact, 0, len(TenantBackupTables()))
	tableCounts := make(map[string]int64)
	referencedUserIDs := make(map[string]struct{})
	referencedMembershipIDs := make(map[string]struct{})
	domainReferencedKeys := make(map[string]struct{})
	registryDiscoveredKeys := make(map[string]struct{})
	archiveDiscoveredKeys := make(map[string]struct{})
	referencedObjectKeys := make(map[string]struct{})
	var totalDBBytes int64
	checksums := make(map[string]TenantChecksumEntry)

	// 2. Export every RT-owned table from the same REPEATABLE READ snapshot.
	for _, spec := range TenantBackupTables() {
		exists, chkErr := tableExistsTx(ctx, snapTx, spec.Table)
		if chkErr != nil {
			return s.failTenantBackup(ctx, backupID, fmt.Sprintf("check table %s failed: %s", spec.Table, sanitizeOperatorError(chkErr)))
		}
		if !exists {
			continue
		}

		// Query rows as JSON objects using PostgreSQL row_to_json for lossless UUID/JSONB/Numeric/Enum/Timestamp fidelity.
		query := fmt.Sprintf("SELECT row_to_json(t)::text FROM (SELECT * FROM %s WHERE %s) t", spec.Table, spec.FilterSQL)
		rows, qErr := snapTx.QueryContext(ctx, query, b.RTID)
		if qErr != nil {
			return s.failTenantBackup(ctx, backupID, fmt.Sprintf("export table %s failed: %s", spec.Table, sanitizeOperatorError(qErr)))
		}

		var gzBuf bytes.Buffer
		gzw := gzip.NewWriter(&gzBuf)
		var rowCount int64
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				_ = rows.Close()
				_ = gzw.Close()
				return s.failTenantBackup(ctx, backupID, fmt.Sprintf("scan table %s failed: %s", spec.Table, sanitizeOperatorError(err)))
			}
			if _, err := gzw.Write([]byte(line + "\n")); err != nil {
				_ = rows.Close()
				_ = gzw.Close()
				return s.failTenantBackup(ctx, backupID, fmt.Sprintf("compress table %s failed: %s", spec.Table, sanitizeOperatorError(err)))
			}
			rowCount++

			// Extract dependency references (user_ids, membership_ids, object URLs) from row JSON.
			if len(spec.UserRefColumns) > 0 || len(spec.ObjectURLColumns) > 0 ||
				spec.Table == "user_rt_memberships" || spec.Table == "security_schedules" ||
				spec.Table == "activities" || spec.Table == "announcements" ||
				spec.Table == "banners" || spec.Table == "notification_logs" {
				var rowMap map[string]any
				if json.Unmarshal([]byte(line), &rowMap) == nil {
					for _, col := range spec.UserRefColumns {
						if v, ok := rowMap[col].(string); ok && strings.TrimSpace(v) != "" {
							referencedUserIDs[v] = struct{}{}
						}
					}
					if spec.Table == "user_rt_memberships" {
						if v, ok := rowMap["id"].(string); ok && v != "" {
							referencedMembershipIDs[v] = struct{}{}
						}
					}
					if spec.Table == "security_schedules" {
						if v, ok := rowMap["membership_id"].(string); ok && v != "" {
							referencedMembershipIDs[v] = struct{}{}
						}
					}
					for _, col := range spec.ObjectURLColumns {
						if v, ok := rowMap[col].(string); ok {
							if key := storage.NormalizeObjectKey(v); key != "" {
								domainReferencedKeys[key] = struct{}{}
								referencedObjectKeys[key] = struct{}{}
							}
						}
					}
					// Also extract nested JSONB image references consistent with BackfillExistingMetadata.
					for _, nestedRaw := range extractNestedObjectURLs(spec.Table, rowMap) {
						if key := storage.NormalizeObjectKey(nestedRaw); key != "" {
							domainReferencedKeys[key] = struct{}{}
							referencedObjectKeys[key] = struct{}{}
						}
					}
				}
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			_ = gzw.Close()
			return s.failTenantBackup(ctx, backupID, fmt.Sprintf("read table %s failed: %s", spec.Table, sanitizeOperatorError(err)))
		}
		_ = rows.Close()
		if err := gzw.Close(); err != nil {
			return s.failTenantBackup(ctx, backupID, fmt.Sprintf("close gzip for %s failed: %s", spec.Table, sanitizeOperatorError(err)))
		}

		data := gzBuf.Bytes()
		sha := storage.SHA256Hex(data)
		objKey := fmt.Sprintf("%s/database/%s.json.gz", b.PrefixKey, spec.Table)
		if err := s.storage.PutBucketObject(ctx, b.BackupBucket, objKey, "application/gzip", bytes.NewReader(data), int64(len(data)), nil); err != nil {
			return s.failTenantBackup(ctx, backupID, fmt.Sprintf("upload table %s failed: %s", spec.Table, sanitizeOperatorError(err)))
		}

		totalDBBytes += int64(len(data))
		tableCounts[spec.Table] = rowCount
		tableInventory = append(tableInventory, TenantTableArtifact{
			Table:          spec.Table,
			OwnershipClass: spec.Class,
			SafeRestore:    spec.SafeTenantRestore,
			ObjectKey:      objKey,
			RecordCount:    rowCount,
			SizeBytes:      int64(len(data)),
			SHA256:         sha,
		})
		checksums[objKey] = TenantChecksumEntry{
			ObjectKey: objKey,
			SizeBytes: int64(len(data)),
			SHA256:    sha,
		}
	}

	// 3. Discover additional RT-owned objects registered in storage_objects (active & archived)
	// and verified file_archives inside the same REPEATABLE READ snapshot.
	// Any enumeration error MUST fail the backup explicitly rather than producing an empty manifest.
	type archivedObjectLocation struct {
		ArchiveBucket    string
		ArchiveObjectKey string
		SHA256Checksum   string
		ActiveDeletedAt  *time.Time
	}
	archivedLocations := make(map[string]archivedObjectLocation)
	storageTierByKey := make(map[string]string)

	soRows, soErr := snapTx.QueryContext(ctx, `
		SELECT so.object_key,
		       so.storage_tier,
		       COALESCE(fa.archive_bucket, ''),
		       COALESCE(fa.archive_object_key, ''),
		       COALESCE(fa.sha256_checksum, ''),
		       fa.active_deleted_at
		FROM storage_objects so
		LEFT JOIN LATERAL (
			SELECT archive_bucket, archive_object_key, sha256_checksum, active_deleted_at
			FROM file_archives
			WHERE storage_object_id = so.id
			  AND verification_status = 'verified'
			ORDER BY created_at DESC
			LIMIT 1
		) fa ON true
		WHERE so.owner_scope = 'rt'
		  AND so.rt_id = $1::uuid
		  AND so.storage_tier IN ('active', 'archived')
	`, b.RTID)
	if soErr != nil {
		return s.failTenantBackup(ctx, backupID, fmt.Sprintf("enumerate storage_objects failed: %s", sanitizeOperatorError(soErr)))
	}
	for soRows.Next() {
		var rawKey, tier, archBucket, archKey, archSHA string
		var activeDeletedAt sql.NullTime
		if scanErr := soRows.Scan(&rawKey, &tier, &archBucket, &archKey, &archSHA, &activeDeletedAt); scanErr != nil {
			_ = soRows.Close()
			return s.failTenantBackup(ctx, backupID, fmt.Sprintf("scan storage_objects failed: %s", sanitizeOperatorError(scanErr)))
		}
		if key := storage.NormalizeObjectKey(rawKey); key != "" {
			registryDiscoveredKeys[key] = struct{}{}
			referencedObjectKeys[key] = struct{}{}
			storageTierByKey[key] = strings.TrimSpace(tier)
			if strings.TrimSpace(archBucket) != "" && strings.TrimSpace(archKey) != "" {
				var delPtr *time.Time
				if activeDeletedAt.Valid {
					t := activeDeletedAt.Time
					delPtr = &t
				}
				archivedLocations[key] = archivedObjectLocation{
					ArchiveBucket:    strings.TrimSpace(archBucket),
					ArchiveObjectKey: strings.TrimLeft(strings.TrimSpace(archKey), "/"),
					SHA256Checksum:   strings.TrimSpace(archSHA),
					ActiveDeletedAt:  delPtr,
				}
			}
		}
	}
	if rowsErr := soRows.Err(); rowsErr != nil {
		_ = soRows.Close()
		return s.failTenantBackup(ctx, backupID, fmt.Sprintf("iterate storage_objects failed: %s", sanitizeOperatorError(rowsErr)))
	}
	_ = soRows.Close()

	faRows, faErr := snapTx.QueryContext(ctx, `
		SELECT original_object_key, archive_bucket, archive_object_key, COALESCE(sha256_checksum, ''), active_deleted_at
		FROM file_archives
		WHERE owner_scope = 'rt'
		  AND rt_id = $1::uuid
		  AND verification_status = 'verified'
		ORDER BY created_at DESC
	`, b.RTID)
	if faErr != nil {
		return s.failTenantBackup(ctx, backupID, fmt.Sprintf("enumerate file_archives failed: %s", sanitizeOperatorError(faErr)))
	}
	for faRows.Next() {
		var rawOrigKey, archBucket, archKey, archSHA string
		var activeDeletedAt sql.NullTime
		if scanErr := faRows.Scan(&rawOrigKey, &archBucket, &archKey, &archSHA, &activeDeletedAt); scanErr != nil {
			_ = faRows.Close()
			return s.failTenantBackup(ctx, backupID, fmt.Sprintf("scan file_archives failed: %s", sanitizeOperatorError(scanErr)))
		}
		if key := storage.NormalizeObjectKey(rawOrigKey); key != "" {
			archiveDiscoveredKeys[key] = struct{}{}
			referencedObjectKeys[key] = struct{}{}
			if _, exists := archivedLocations[key]; !exists && strings.TrimSpace(archBucket) != "" && strings.TrimSpace(archKey) != "" {
				var delPtr *time.Time
				if activeDeletedAt.Valid {
					t := activeDeletedAt.Time
					delPtr = &t
				}
				archivedLocations[key] = archivedObjectLocation{
					ArchiveBucket:    strings.TrimSpace(archBucket),
					ArchiveObjectKey: strings.TrimLeft(strings.TrimSpace(archKey), "/"),
					SHA256Checksum:   strings.TrimSpace(archSHA),
					ActiveDeletedAt:  delPtr,
				}
			}
		}
	}
	if rowsErr := faRows.Err(); rowsErr != nil {
		_ = faRows.Close()
		return s.failTenantBackup(ctx, backupID, fmt.Sprintf("iterate file_archives failed: %s", sanitizeOperatorError(rowsErr)))
	}
	_ = faRows.Close()

	// Detect shared objects referenced by OTHER RTs or RW scope in storage_object_references / storage_objects.
	sharedObjectKeys := make(map[string]bool)
	shRows, shErr := snapTx.QueryContext(ctx, `
		SELECT DISTINCT so.object_key
		FROM storage_objects so
		JOIN storage_object_references sor ON sor.storage_object_id = so.id
		WHERE (sor.rt_id IS NULL OR sor.rt_id <> $1::uuid OR sor.rw_id IS NOT NULL)
	`, b.RTID)
	if shErr != nil {
		return s.failTenantBackup(ctx, backupID, fmt.Sprintf("enumerate shared object references failed: %s", sanitizeOperatorError(shErr)))
	}
	for shRows.Next() {
		var k string
		if scanErr := shRows.Scan(&k); scanErr != nil {
			_ = shRows.Close()
			return s.failTenantBackup(ctx, backupID, fmt.Sprintf("scan shared object references failed: %s", sanitizeOperatorError(scanErr)))
		}
		if key := storage.NormalizeObjectKey(k); key != "" {
			sharedObjectKeys[key] = true
		}
	}
	if rowsErr := shRows.Err(); rowsErr != nil {
		_ = shRows.Close()
		return s.failTenantBackup(ctx, backupID, fmt.Sprintf("iterate shared object references failed: %s", sanitizeOperatorError(rowsErr)))
	}
	_ = shRows.Close()

	// Snapshot transaction is no longer needed; release read snapshot cleanly.
	_ = snapTx.Rollback()

	// 4. Backup tenant RustFS objects into tenants/{rt_id}/{backup_id}/objects/<key> (NEVER deleting source objects!).
	sortedObjKeys := make([]string, 0, len(referencedObjectKeys))
	for k := range referencedObjectKeys {
		sortedObjKeys = append(sortedObjKeys, k)
	}
	sort.Strings(sortedObjKeys)

	objectInventory := make([]TenantObjectArtifact, 0, len(sortedObjKeys))
	missingKeys := make([]string, 0)
	var totalObjBytes int64
	sharedCount := 0

	for _, origKey := range sortedObjKeys {
		var (
			srcBucket string
			tier      string
			rd        *storage.ObjectReader
			gErr      error
		)

		archLoc, hasArchLoc := archivedLocations[origKey]
		if storageTierByKey[origKey] == "archived" && hasArchLoc {
			// Object is archived: read from verified archive bucket + archive_object_key first.
			srcBucket = archLoc.ArchiveBucket
			tier = "archive"
			rd, gErr = s.storage.GetBucketObject(ctx, srcBucket, archLoc.ArchiveObjectKey)
			if gErr != nil && errors.Is(gErr, storage.ErrNotFound) {
				if archLoc.ActiveDeletedAt != nil {
					// Active copy was already deleted per file_archives metadata: fail closed, NEVER fallback to active!
					slog.Error("tenant backup: archived object missing in archive bucket and already deleted from active bucket",
						"rt_id", b.RTID,
						"backup_id", backupID,
						"object_key", origKey,
						"archive_bucket", archLoc.ArchiveBucket,
						"archive_object_key", archLoc.ArchiveObjectKey,
					)
				} else {
					// Metadata proves active copy has NOT been deleted yet: allowed to fallback to active bucket.
					slog.Warn("tenant backup: archived object missing in archive bucket; falling back to active bucket because active_deleted_at is NULL",
						"rt_id", b.RTID,
						"backup_id", backupID,
						"object_key", origKey,
						"archive_bucket", archLoc.ArchiveBucket,
					)
					srcBucket = s.storage.ActiveBucketName()
					tier = "active"
					rd, gErr = s.storage.GetBucketObject(ctx, srcBucket, origKey)
				}
			}
		} else {
			// Active or domain-referenced object: read from active bucket first.
			srcBucket = s.storage.ActiveBucketName()
			tier = "active"
			rd, gErr = s.storage.GetBucketObject(ctx, srcBucket, origKey)
			if gErr != nil && errors.Is(gErr, storage.ErrNotFound) {
				// Fallback to verified archive location if known, else archive bucket under origKey.
				if hasArchLoc {
					srcBucket = archLoc.ArchiveBucket
					tier = "archive"
					rd, gErr = s.storage.GetBucketObject(ctx, srcBucket, archLoc.ArchiveObjectKey)
				} else if archBucket := s.storage.ArchiveBucketName(); archBucket != "" {
					srcBucket = archBucket
					tier = "archive"
					rd, gErr = s.storage.GetBucketObject(ctx, srcBucket, origKey)
				}
			}
		}

		if gErr != nil {
			if errors.Is(gErr, storage.ErrNotFound) {
				slog.Error("tenant backup: referenced object missing in active and archive buckets",
					"rt_id", b.RTID,
					"backup_id", backupID,
					"object_key", origKey,
				)
				missingKeys = append(missingKeys, origKey)
				continue
			}
			return s.failTenantBackup(ctx, backupID, fmt.Sprintf("read source object %s failed: %s", origKey, sanitizeOperatorError(gErr)))
		}
		rawBytes, readErr := io.ReadAll(io.LimitReader(rd.Body, 256<<20))
		_ = rd.Body.Close()
		if readErr != nil {
			return s.failTenantBackup(ctx, backupID, fmt.Sprintf("stream source object %s failed: %s", origKey, sanitizeOperatorError(readErr)))
		}

		objSHA := storage.SHA256Hex(rawBytes)
		// Validate archived object checksum against verified file_archives.sha256_checksum.
		if tier == "archive" && hasArchLoc && archLoc.SHA256Checksum != "" && !strings.EqualFold(objSHA, archLoc.SHA256Checksum) {
			slog.Error("tenant backup: archived object checksum mismatch",
				"rt_id", b.RTID,
				"backup_id", backupID,
				"object_key", origKey,
				"archive_bucket", srcBucket,
				"archive_object_key", archLoc.ArchiveObjectKey,
				"expected_sha256", archLoc.SHA256Checksum,
				"actual_sha256", objSHA,
			)
			return s.failTenantBackup(ctx, backupID, fmt.Sprintf("archived object %s checksum mismatch in %s (expected=%s actual=%s)", origKey, srcBucket, archLoc.SHA256Checksum[:12], objSHA[:12]))
		}
		dstKey := fmt.Sprintf("%s/objects/%s", b.PrefixKey, strings.TrimPrefix(origKey, "/"))
		ct := rd.ContentType
		if ct == "" {
			ct = "application/octet-stream"
		}
		if err := s.storage.PutBucketObject(ctx, b.BackupBucket, dstKey, ct, bytes.NewReader(rawBytes), int64(len(rawBytes)), nil); err != nil {
			return s.failTenantBackup(ctx, backupID, fmt.Sprintf("upload tenant object %s failed: %s", origKey, sanitizeOperatorError(err)))
		}

		isShared := sharedObjectKeys[origKey]
		if isShared {
			sharedCount++
		}
		totalObjBytes += int64(len(rawBytes))
		objectInventory = append(objectInventory, TenantObjectArtifact{
			SourceBucket: srcBucket,
			Tier:         tier,
			OriginalKey:  origKey,
			BackupKey:    dstKey,
			ContentType:  ct,
			SizeBytes:    int64(len(rawBytes)),
			SHA256:       objSHA,
			IsShared:     isShared,
		})
		checksums[dstKey] = TenantChecksumEntry{
			ObjectKey: dstKey,
			SizeBytes: int64(len(rawBytes)),
			SHA256:    objSHA,
		}
	}

	// Fail closed if ANY expected object was missing from both active and archive storage.
	// A backup with missing objects MUST NEVER be marked completed/verified.
	if len(missingKeys) > 0 {
		sample := missingKeys
		if len(sample) > 5 {
			sample = sample[:5]
		}
		msg := fmt.Sprintf(
			"tenant backup incomplete: %d of %d expected object(s) missing from active and archive storage (domain_refs=%d, registry=%d, archive=%d, backed_up=%d, missing=%d, sample=%s)",
			len(missingKeys), len(sortedObjKeys),
			len(domainReferencedKeys), len(registryDiscoveredKeys), len(archiveDiscoveredKeys),
			len(objectInventory), len(missingKeys),
			strings.Join(sample, ", "),
		)
		return s.failTenantBackup(ctx, backupID, msg)
	}

	// 5. Build Manifest & Checksums (versioned, HMAC-signed, zero secrets).
	finishedAt := time.Now().UTC()
	rootSHA := computeTenantRootSHA256(tableInventory, objectInventory)

	userIDList := mapKeysSorted(referencedUserIDs)
	membershipIDList := mapKeysSorted(referencedMembershipIDs)

	objectsComponentStatus := "verified"
	completenessStatus := "complete"
	if len(sortedObjKeys) == 0 {
		objectsComponentStatus = "empty"
		completenessStatus = "empty"
	}

	manifest := TenantBackupManifest{
		FormatVersion:   TenantBackupFormatVersion,
		BackupID:        backupID,
		BackupCode:      b.BackupCode,
		Scope:           "tenant",
		TenantType:      "rt",
		TenantID:        b.RTID,
		CreatedAt:       b.CreatedAt,
		StartedAt:       startedAt,
		FinishedAt:      finishedAt,
		AppVersion:      b.AppVersion,
		DBSchemaVersion: b.DBSchemaVersion,
		SnapshotMetadata: TenantSnapshotMetadata{
			IsolationLevel: "REPEATABLE READ",
			SnapshotTxID:   snapshotTxID,
			CapturedAt:     startedAt,
		},
		TableInventory:  tableInventory,
		ObjectInventory: objectInventory,
		ObjectCompleteness: &TenantObjectCompleteness{
			DomainDiscoveredCount:   len(domainReferencedKeys),
			DomainReferencedCount:   len(domainReferencedKeys),
			RegistryDiscoveredCount: len(registryDiscoveredKeys),
			ArchiveDiscoveredCount:  len(archiveDiscoveredKeys),
			ExpectedUniqueCount:     len(sortedObjKeys),
			BackedUpCount:           len(objectInventory),
			MissingCount:            0,
			FailedCount:             0,
			VerifiedCount:           len(objectInventory),
			CompletenessStatus:      completenessStatus,
		},
		DependencyReferences: TenantDependencyReferences{
			RTID:          b.RTID,
			RWID:          rwID.String,
			UserIDs:       userIDList,
			MembershipIDs: membershipIDList,
		},
		ComponentStatuses: map[string]string{
			"database": "verified",
			"objects":  objectsComponentStatus,
			"manifest": "verified",
		},
		RootSHA256:       rootSHA,
		ManifestHMAC:     s.signTenantRoot(backupID, b.RTID, rootSHA),
		CompletionStatus: "completed",
	}

	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return s.failTenantBackup(ctx, backupID, "marshal tenant manifest failed: "+err.Error())
	}
	manifestSHA := storage.SHA256Hex(manifestBytes)
	manifestKey := b.PrefixKey + "/manifest.json"
	if err := s.storage.PutBucketObject(ctx, b.BackupBucket, manifestKey, "application/json", bytes.NewReader(manifestBytes), int64(len(manifestBytes)), nil); err != nil {
		return s.failTenantBackup(ctx, backupID, "upload tenant manifest failed: "+sanitizeOperatorError(err))
	}
	checksums[manifestKey] = TenantChecksumEntry{
		ObjectKey: manifestKey,
		SizeBytes: int64(len(manifestBytes)),
		SHA256:    manifestSHA,
	}

	checksumDoc := TenantChecksumsFile{
		FormatVersion: TenantBackupFormatVersion,
		BackupID:      backupID,
		TenantID:      b.RTID,
		RootSHA256:    rootSHA,
		Artifacts:     checksums,
	}
	checksumBytes, err := json.MarshalIndent(checksumDoc, "", "  ")
	if err != nil {
		return s.failTenantBackup(ctx, backupID, "marshal tenant checksums failed: "+err.Error())
	}
	checksumsKey := b.PrefixKey + "/checksums.json"
	if err := s.storage.PutBucketObject(ctx, b.BackupBucket, checksumsKey, "application/json", bytes.NewReader(checksumBytes), int64(len(checksumBytes)), nil); err != nil {
		return s.failTenantBackup(ctx, backupID, "upload tenant checksums failed: "+sanitizeOperatorError(err))
	}

	// 6. Mandatory post-upload readback verification BEFORE marking status='completed'.
	for _, entry := range checksums {
		gotSize, gotSHA, vErr := storage.StreamBucketObjectSHA256(ctx, s.storage, b.BackupBucket, entry.ObjectKey)
		if vErr != nil || gotSize != entry.SizeBytes || gotSHA != entry.SHA256 {
			reason := fmt.Sprintf("post-upload verification failed for %s: %s", entry.ObjectKey, sanitizeOperatorError(vErr))
			if vErr == nil {
				reason = fmt.Sprintf("post-upload checksum mismatch for %s (size %d!=%d)", entry.ObjectKey, gotSize, entry.SizeBytes)
			}
			_, _ = s.repo.DB().ExecContext(ctx, `
				UPDATE tenant_backups
				SET status = 'corrupted', integrity_status = 'failed', hmac_status = 'failed',
				    error_message = $2, finished_at = now(), updated_at = now()
				WHERE id = $1::uuid
			`, backupID, reason)
			s.repo.LogActivity(ctx, ActivityEntry{
				Category:     "tenant_backup",
				Action:       "tenant_backup.integrity_failed",
				ActorRole:    "backup_worker",
				RTID:         b.RTID,
				TargetType:   "tenant_backup",
				TargetID:     backupID,
				Status:       "failed",
				ErrorMessage: reason,
			})
			return s.GetTenantBackup(ctx, backupID)
		}
	}

	tableCountsBytes, _ := json.Marshal(tableCounts)
	totalBytes := totalDBBytes + totalObjBytes + int64(len(manifestBytes)) + int64(len(checksumBytes))

	_, err = s.repo.DB().ExecContext(ctx, `
		UPDATE tenant_backups
		SET status = 'completed',
		    integrity_status = 'verified',
		    hmac_status = 'verified',
		    manifest_object_key = $2,
		    checksums_object_key = $3,
		    manifest_sha256 = $4,
		    root_sha256 = $5,
		    manifest_json = $6,
		    table_counts_json = $7,
		    object_count = $8,
		    shared_object_count = $9,
		    db_size_bytes = $10,
		    objects_size_bytes = $11,
		    total_size_bytes = $12,
		    finished_at = $13,
		    verified_at = $13,
		    updated_at = now()
		WHERE id = $1::uuid
	`, backupID, manifestKey, checksumsKey, manifestSHA, rootSHA, manifestBytes, tableCountsBytes,
		len(objectInventory), sharedCount, totalDBBytes, totalObjBytes, totalBytes, finishedAt)
	if err != nil {
		return s.failTenantBackup(ctx, backupID, "finalize tenant backup catalog failed: "+err.Error())
	}

	s.repo.LogActivity(ctx, ActivityEntry{
		Category:   "tenant_backup",
		Action:     "tenant_backup.completed",
		ActorRole:  "backup_worker",
		RTID:       b.RTID,
		TargetType: "tenant_backup",
		TargetID:   backupID,
		Status:     "success",
		Details: map[string]any{
			"backup_code":      b.BackupCode,
			"rt_id":            b.RTID,
			"tables":           len(tableInventory),
			"objects":          len(objectInventory),
			"shared_objects":   sharedCount,
			"total_size_bytes": totalBytes,
			"root_sha256":      rootSHA,
		},
	})

	return s.GetTenantBackup(ctx, backupID)
}

// VerifyTenantBackup recalculates SHA-256 for every artifact in RustFS and validates the manifest HMAC.
// Like SystemBackupService.VerifyBackupIntegrity, storage AccessDenied NEVER marks a healthy backup corrupted.
func (s *TenantBackupService) VerifyTenantBackup(ctx context.Context, backupID, actorID, actorName, actorRole, ipAddr, reqID string) (*TenantBackup, error) {
	b, err := s.GetTenantBackup(ctx, backupID)
	if err != nil {
		return nil, err
	}
	if b.Status != "completed" && b.Status != "corrupted" && b.Status != "restored" {
		return nil, fmt.Errorf("%w: cannot verify tenant backup with status %s", ErrConflict, b.Status)
	}
	if b.ManifestObjectKey == nil || b.ChecksumsObjectKey == nil {
		return nil, fmt.Errorf("%w: tenant backup missing manifest metadata", ErrIntegrityFailed)
	}

	manifest, checksumDoc, err := s.loadAndVerifyArtifacts(ctx, b)
	if err != nil {
		if isStorageAccessOrTransportError(err) {
			// Delegate to backup-worker; NEVER mark healthy backup corrupted!
			_, _ = s.repo.DB().ExecContext(ctx, `
				UPDATE tenant_backups SET verify_requested_at = now(), updated_at = now() WHERE id = $1::uuid
			`, backupID)
			s.repo.LogActivity(ctx, ActivityEntry{
				Category:    "tenant_backup",
				Action:      "tenant_backup.verify_delegated",
				ActorUserID: actorID,
				ActorName:   actorName,
				ActorRole:   actorRole,
				RTID:        b.RTID,
				TargetType:  "tenant_backup",
				TargetID:    backupID,
				Status:      "success",
				Details:     map[string]any{"backup_code": b.BackupCode, "reason": sanitizeOperatorError(err)},
				IPAddress:   ipAddr,
				RequestID:   reqID,
			})
			return s.GetTenantBackup(ctx, backupID)
		}

		reason := sanitizeOperatorError(err)
		_, _ = s.repo.DB().ExecContext(ctx, `
			UPDATE tenant_backups
			SET status = 'corrupted', integrity_status = 'failed', hmac_status = 'failed',
			    error_message = $2, verified_at = now(), verify_requested_at = NULL, updated_at = now()
			WHERE id = $1::uuid
		`, backupID, reason)
		s.repo.LogActivity(ctx, ActivityEntry{
			Category:     "tenant_backup",
			Action:       "tenant_backup.integrity_failed",
			ActorUserID:  actorID,
			ActorName:    actorName,
			ActorRole:    actorRole,
			RTID:         b.RTID,
			TargetType:   "tenant_backup",
			TargetID:     backupID,
			Status:       "failed",
			ErrorMessage: reason,
			IPAddress:    ipAddr,
			RequestID:    reqID,
		})
		return s.GetTenantBackup(ctx, backupID)
	}

	_ = manifest
	_ = checksumDoc
	newStatus := b.Status
	if newStatus == "corrupted" {
		newStatus = "completed"
	}
	_, err = s.repo.DB().ExecContext(ctx, `
		UPDATE tenant_backups
		SET status = $2, integrity_status = 'verified', hmac_status = 'verified',
		    error_message = NULL, verified_at = now(), verify_requested_at = NULL, updated_at = now()
		WHERE id = $1::uuid
	`, backupID, newStatus)
	if err != nil {
		return nil, err
	}

	s.repo.LogActivity(ctx, ActivityEntry{
		Category:    "tenant_backup",
		Action:      "tenant_backup.verified",
		ActorUserID: actorID,
		ActorName:   actorName,
		ActorRole:   actorRole,
		RTID:        b.RTID,
		TargetType:  "tenant_backup",
		TargetID:    backupID,
		Status:      "success",
		Details:     map[string]any{"backup_code": b.BackupCode, "integrity_status": "verified"},
		IPAddress:   ipAddr,
		RequestID:   reqID,
	})
	return s.GetTenantBackup(ctx, backupID)
}

func (s *TenantBackupService) loadAndVerifyArtifacts(ctx context.Context, b *TenantBackup) (*TenantBackupManifest, *TenantChecksumsFile, error) {
	if b.ManifestObjectKey == nil || b.ChecksumsObjectKey == nil {
		return nil, nil, fmt.Errorf("%w: missing manifest or checksums key", ErrIntegrityFailed)
	}

	// 1. Read and verify manifest.json
	mRd, err := s.storage.GetBucketObject(ctx, b.BackupBucket, *b.ManifestObjectKey)
	if err != nil {
		return nil, nil, err
	}
	mBytes, readErr := io.ReadAll(io.LimitReader(mRd.Body, 8<<20))
	_ = mRd.Body.Close()
	if readErr != nil {
		return nil, nil, readErr
	}
	if b.ManifestSHA256 != nil && *b.ManifestSHA256 != "" && storage.SHA256Hex(mBytes) != *b.ManifestSHA256 {
		return nil, nil, fmt.Errorf("%w: manifest SHA-256 mismatch", ErrIntegrityFailed)
	}
	var manifest TenantBackupManifest
	if err := json.Unmarshal(mBytes, &manifest); err != nil {
		return nil, nil, fmt.Errorf("%w: invalid manifest JSON: %v", ErrIntegrityFailed, err)
	}
	if manifest.Scope != "tenant" || manifest.TenantType != "rt" || manifest.TenantID != b.RTID || manifest.BackupID != b.ID {
		return nil, nil, fmt.Errorf("%w: manifest identity/tenant mismatch", ErrIntegrityFailed)
	}
	expectedRoot := computeTenantRootSHA256(manifest.TableInventory, manifest.ObjectInventory)
	if manifest.RootSHA256 == "" || manifest.RootSHA256 != expectedRoot {
		return nil, nil, fmt.Errorf("%w: manifest root_sha256 mismatch", ErrIntegrityFailed)
	}
	if !validBackupSigningKey(s.cfg.BackupSigningKey) {
		return nil, nil, fmt.Errorf("%w: BACKUP_SIGNING_KEY missing", ErrIntegrityFailed)
	}
	expectedHMAC := s.signTenantRoot(manifest.BackupID, manifest.TenantID, expectedRoot)
	if !hmac.Equal([]byte(manifest.ManifestHMAC), []byte(expectedHMAC)) {
		return nil, nil, fmt.Errorf("%w: manifest HMAC verification failed", ErrIntegrityFailed)
	}

	// 2. Read and verify checksums.json
	cRd, err := s.storage.GetBucketObject(ctx, b.BackupBucket, *b.ChecksumsObjectKey)
	if err != nil {
		return nil, nil, err
	}
	cBytes, readErr := io.ReadAll(io.LimitReader(cRd.Body, 8<<20))
	_ = cRd.Body.Close()
	if readErr != nil {
		return nil, nil, readErr
	}
	var checksumDoc TenantChecksumsFile
	if err := json.Unmarshal(cBytes, &checksumDoc); err != nil {
		return nil, nil, fmt.Errorf("%w: invalid checksums.json: %v", ErrIntegrityFailed, err)
	}
	if checksumDoc.BackupID != b.ID || checksumDoc.TenantID != b.RTID || checksumDoc.RootSHA256 != expectedRoot {
		return nil, nil, fmt.Errorf("%w: checksums.json root/tenant mismatch", ErrIntegrityFailed)
	}

	// 3. Verify every database table artifact and every object artifact byte-for-byte.
	for _, t := range manifest.TableInventory {
		gotSize, gotSHA, vErr := storage.StreamBucketObjectSHA256(ctx, s.storage, b.BackupBucket, t.ObjectKey)
		if vErr != nil {
			return nil, nil, fmt.Errorf("table artifact %s: %w", t.Table, vErr)
		}
		if gotSize != t.SizeBytes || gotSHA != t.SHA256 {
			return nil, nil, fmt.Errorf("%w: table artifact %s checksum/size mismatch", ErrIntegrityFailed, t.Table)
		}
	}
	for _, o := range manifest.ObjectInventory {
		gotSize, gotSHA, vErr := storage.StreamBucketObjectSHA256(ctx, s.storage, b.BackupBucket, o.BackupKey)
		if vErr != nil {
			return nil, nil, fmt.Errorf("object artifact %s: %w", o.OriginalKey, vErr)
		}
		if gotSize != o.SizeBytes || gotSHA != o.SHA256 {
			return nil, nil, fmt.Errorf("%w: object artifact %s checksum/size mismatch", ErrIntegrityFailed, o.OriginalKey)
		}
	}

	// 4. Validate object completeness metadata when present (additive; legacy format 2.0 manifests with nil ObjectCompleteness remain valid).
	if oc := manifest.ObjectCompleteness; oc != nil {
		if oc.MissingCount > 0 || oc.FailedCount > 0 || oc.CompletenessStatus == "incomplete" {
			return nil, nil, fmt.Errorf("%w: object inventory incomplete (missing=%d, failed=%d, status=%s)", ErrIntegrityFailed, oc.MissingCount, oc.FailedCount, oc.CompletenessStatus)
		}
		if oc.ExpectedUniqueCount != len(manifest.ObjectInventory) || oc.BackedUpCount != len(manifest.ObjectInventory) {
			return nil, nil, fmt.Errorf("%w: object completeness count mismatch (expected=%d, backed_up=%d, inventory=%d)", ErrIntegrityFailed, oc.ExpectedUniqueCount, oc.BackedUpCount, len(manifest.ObjectInventory))
		}
		if oc.ExpectedUniqueCount == 0 && oc.CompletenessStatus != "empty" {
			return nil, nil, fmt.Errorf("%w: empty object inventory must have completeness_status=empty (got %q)", ErrIntegrityFailed, oc.CompletenessStatus)
		}
	}
	return &manifest, &checksumDoc, nil
}

// TenantBackupDeleteResult reports the outcome of a tenant backup deletion request.
type TenantBackupDeleteResult struct {
	BackupID         string `json:"backup_id"`
	BackupCode       string `json:"backup_code"`
	RTID             string `json:"rt_id"`
	Status           string `json:"status"` // "deleted" or "deleting"
	ArtifactsDeleted int    `json:"artifacts_deleted"`
	FreedBytes       int64  `json:"freed_bytes"`
	Message          string `json:"message"`
}

// GetTenantBackupIncludingDeleted fetches a tenant backup regardless of deleted_at
// so idempotent DELETE requests and ownership checks can inspect already-deleted rows.
func (s *TenantBackupService) GetTenantBackupIncludingDeleted(ctx context.Context, backupID string) (*TenantBackup, error) {
	var b TenantBackup
	var rtName sql.NullString
	var manifestBytes, tableCountsBytes []byte
	err := s.repo.DB().QueryRowContext(ctx, `
		SELECT tb.id::text, tb.backup_code, tb.scope, tb.tenant_type, tb.rt_id::text, r.name,
		       tb.trigger_type, tb.triggered_by::text, tb.app_version, tb.db_schema_version,
		       tb.format_version, tb.status, tb.integrity_status, tb.hmac_status,
		       tb.backup_bucket, tb.prefix_key, tb.manifest_object_key, tb.checksums_object_key,
		       tb.manifest_sha256, tb.root_sha256, tb.manifest_json, tb.table_counts_json,
		       tb.object_count, tb.shared_object_count, tb.db_size_bytes, tb.objects_size_bytes,
		       tb.total_size_bytes, tb.retention_hold, tb.retention_hold_reason, tb.error_message,
		       tb.started_at, tb.finished_at, tb.verified_at, tb.created_at, tb.updated_at
		FROM tenant_backups tb
		JOIN rts r ON r.id = tb.rt_id
		WHERE tb.id = $1::uuid
	`, backupID).Scan(
		&b.ID, &b.BackupCode, &b.Scope, &b.TenantType, &b.RTID, &rtName,
		&b.TriggerType, &b.TriggeredBy, &b.AppVersion, &b.DBSchemaVersion,
		&b.FormatVersion, &b.Status, &b.IntegrityStatus, &b.HMACStatus,
		&b.BackupBucket, &b.PrefixKey, &b.ManifestObjectKey, &b.ChecksumsObjectKey,
		&b.ManifestSHA256, &b.RootSHA256, &manifestBytes, &tableCountsBytes,
		&b.ObjectCount, &b.SharedObjectCount, &b.DBSizeBytes, &b.ObjectsSizeBytes,
		&b.TotalSizeBytes, &b.RetentionHold, &b.RetentionHoldReason, &b.ErrorMessage,
		&b.StartedAt, &b.FinishedAt, &b.VerifiedAt, &b.CreatedAt, &b.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	b.RTName = rtName.String
	if len(manifestBytes) > 0 {
		b.ManifestJSON = json.RawMessage(manifestBytes)
	}
	if len(tableCountsBytes) > 0 {
		b.TableCountsJSON = json.RawMessage(tableCountsBytes)
	}
	return &b, nil
}

// DeleteTenantBackup safely validates guards, transitions the backup to status='deleting',
// and removes only the artifacts strictly owned by this backup ID in the backup bucket.
// Active Bucket, Archive Bucket, shared objects, and other RTs are NEVER touched.
// If called from sf-api (which lacks backup-bucket delete permission), it leaves status='deleting'
// so backup-worker reconciles the deletion asynchronously using sf-backup identity.
func (s *TenantBackupService) DeleteTenantBackup(ctx context.Context, backupID, actorID, actorName, actorRole, ipAddr, reqID string) (*TenantBackupDeleteResult, error) {
	if _, err := uuid.Parse(backupID); err != nil {
		return nil, fmt.Errorf("%w: invalid backup_id", ErrValidation)
	}

	tx, err := s.repo.DB().BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var (
		rtID          string
		backupCode    string
		status        string
		retentionHold bool
		backupBucket  string
		prefixKey     string
		totalSize     int64
	)
	err = tx.QueryRowContext(ctx, `
		SELECT rt_id::text, backup_code, status, retention_hold, backup_bucket, prefix_key, total_size_bytes
		FROM tenant_backups
		WHERE id = $1::uuid
		FOR UPDATE
	`, backupID).Scan(&rtID, &backupCode, &status, &retentionHold, &backupBucket, &prefixKey, &totalSize)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	// Idempotent: already deleted.
	if status == "deleted" {
		_ = tx.Commit()
		return &TenantBackupDeleteResult{
			BackupID:   backupID,
			BackupCode: backupCode,
			RTID:       rtID,
			Status:     "deleted",
			Message:    "Backup RT sudah dihapus.",
		}, nil
	}

	// Reject unsafe states.
	if status == "pending" || status == "running" || status == "restoring" {
		return nil, fmt.Errorf("%w: tidak dapat menghapus backup RT dengan status %s", ErrConflict, status)
	}
	if retentionHold {
		return nil, fmt.Errorf("%w: backup RT dilindungi oleh retention hold dan tidak dapat dihapus", ErrConflict)
	}

	// Reject if an active restore journal references this backup.
	var activeRestore bool
	if err := tx.QueryRowContext(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM tenant_restore_journals
			WHERE tenant_backup_id = $1::uuid
			  AND status IN ('pending', 'running', 'validating', 'indexing')
		)
	`, backupID).Scan(&activeRestore); err != nil {
		return nil, err
	}
	if activeRestore {
		return nil, fmt.Errorf("%w: backup RT sedang digunakan oleh proses restore aktif", ErrConflict)
	}

	// Reject if Historical Explorer is currently indexing this backup.
	var activeIndexing bool
	if err := tx.QueryRowContext(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM historical_explorer_snapshots
			WHERE backup_type = 'tenant'
			  AND backup_id = $1::uuid
			  AND status IN ('queued', 'indexing')
		)
	`, backupID).Scan(&activeIndexing); err != nil {
		return nil, err
	}
	if activeIndexing {
		return nil, fmt.Errorf("%w: backup RT sedang diindeks oleh Backup Explorer", ErrConflict)
	}

	// Strict artifact boundary validation BEFORE transitioning state.
	expectedPrefix := fmt.Sprintf("tenants/%s/%s", rtID, backupID)
	if strings.Trim(strings.TrimSpace(prefixKey), "/") != expectedPrefix {
		return nil, fmt.Errorf("%w: prefix artifact backup tidak valid untuk backup ini", ErrValidation)
	}
	if backupBucket == "" ||
		backupBucket == s.storage.ActiveBucketName() ||
		backupBucket == s.storage.ArchiveBucketName() {
		return nil, fmt.Errorf("%w: target bucket penghapusan tidak diizinkan", ErrValidation)
	}

	if status != "deleting" {
		if _, err := tx.ExecContext(ctx, `
			UPDATE tenant_backups
			SET status = 'deleting', error_message = NULL, updated_at = now()
			WHERE id = $1::uuid
		`, backupID); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	return s.ExecuteDeleteTenantBackup(ctx, backupID, actorID, actorName, actorRole, ipAddr, reqID)
}

// ExecuteDeleteTenantBackup deletes all backup-bucket artifacts strictly scoped to
// tenants/{rt_id}/{backup_id}/, leaving Active Bucket, Archive Bucket, shared objects,
// and other RTs untouched. Safe to retry on partial failure or worker reconciliation.
func (s *TenantBackupService) ExecuteDeleteTenantBackup(ctx context.Context, backupID, actorID, actorName, actorRole, ipAddr, reqID string) (*TenantBackupDeleteResult, error) {
	b, err := s.GetTenantBackupIncludingDeleted(ctx, backupID)
	if err != nil {
		return nil, err
	}
	if b.Status == "deleted" {
		return &TenantBackupDeleteResult{
			BackupID:   b.ID,
			BackupCode: b.BackupCode,
			RTID:       b.RTID,
			Status:     "deleted",
			Message:    "Backup RT sudah dihapus.",
		}, nil
	}
	if b.Status != "deleting" {
		return nil, fmt.Errorf("%w: backup RT tidak dalam status deleting (status=%s)", ErrConflict, b.Status)
	}
	if b.RetentionHold {
		return nil, fmt.Errorf("%w: backup RT dilindungi oleh retention hold dan tidak dapat dihapus", ErrConflict)
	}

	expectedPrefix := fmt.Sprintf("tenants/%s/%s", b.RTID, b.ID)
	if strings.Trim(strings.TrimSpace(b.PrefixKey), "/") != expectedPrefix {
		return nil, fmt.Errorf("%w: prefix artifact backup tidak valid", ErrValidation)
	}
	if b.BackupBucket == "" ||
		b.BackupBucket == s.storage.ActiveBucketName() ||
		b.BackupBucket == s.storage.ArchiveBucketName() {
		return nil, fmt.Errorf("%w: target bucket penghapusan tidak diizinkan", ErrValidation)
	}

	// Acquire per-RT advisory lock so concurrent backup/delete or duplicate workers on the same RT cannot race.
	lockConn, err := s.repo.DB().Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer lockConn.Close()
	lockKey := tenantAdvisoryLockKey("backup", b.RTID)
	var locked bool
	if err := lockConn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, lockKey).Scan(&locked); err != nil {
		return nil, err
	}
	if !locked {
		return &TenantBackupDeleteResult{
			BackupID:   b.ID,
			BackupCode: b.BackupCode,
			RTID:       b.RTID,
			Status:     "deleting",
			Message:    "Penghapusan backup RT sedang diproses oleh worker lain.",
		}, nil
	}
	defer func() { _, _ = lockConn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, lockKey) }()

	// Re-verify active restore journals and explorer indexing AFTER acquiring lock (worker defense-in-depth).
	var activeRestore bool
	if err := s.repo.DB().QueryRowContext(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM tenant_restore_journals
			WHERE tenant_backup_id = $1::uuid
			  AND status IN ('pending', 'running', 'validating', 'indexing')
		)
	`, b.ID).Scan(&activeRestore); err != nil {
		return nil, err
	}
	if activeRestore {
		return nil, fmt.Errorf("%w: backup RT sedang digunakan oleh proses restore aktif", ErrConflict)
	}
	var activeIndexing bool
	if err := s.repo.DB().QueryRowContext(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM historical_explorer_snapshots
			WHERE backup_type = 'tenant'
			  AND backup_id = $1::uuid
			  AND status IN ('queued', 'indexing')
		)
	`, b.ID).Scan(&activeIndexing); err != nil {
		return nil, err
	}
	if activeIndexing {
		return nil, fmt.Errorf("%w: backup RT sedang diindeks oleh Backup Explorer", ErrConflict)
	}

	// Build exact, verified artifact key set owned strictly by this Backup ID.
	strictPrefix := expectedPrefix + "/"
	artifactKeys := make(map[string]struct{})
	addIfOwned := func(raw string) {
		k := strings.TrimLeft(strings.TrimSpace(raw), "/")
		if k != "" && strings.HasPrefix(k, strictPrefix) && !strings.Contains(k, "..") {
			artifactKeys[k] = struct{}{}
		}
	}

	if len(b.ManifestJSON) > 0 {
		var manifest TenantBackupManifest
		if json.Unmarshal(b.ManifestJSON, &manifest) == nil {
			if manifest.BackupID == b.ID && manifest.TenantID == b.RTID {
				for _, t := range manifest.TableInventory {
					addIfOwned(t.ObjectKey)
				}
				for _, o := range manifest.ObjectInventory {
					// ONLY BackupKey (tenants/{rt_id}/{backup_id}/objects/...), NEVER OriginalKey!
					addIfOwned(o.BackupKey)
				}
			}
		}
	}
	if b.ManifestObjectKey != nil {
		addIfOwned(*b.ManifestObjectKey)
	}
	if b.ChecksumsObjectKey != nil {
		addIfOwned(*b.ChecksumsObjectKey)
	}

	// Also list objects strictly under tenants/{rt_id}/{backup_id}/ to catch partial/failed backup files.
	listed, listErr := s.storage.ListBucketObjects(ctx, b.BackupBucket, strictPrefix)
	if listErr != nil {
		if isStorageAccessOrTransportError(listErr) {
			// Delegate to backup-worker (sf-backup has Delete permission on backup bucket).
			s.repo.LogActivity(ctx, ActivityEntry{
				Category:    "tenant_backup",
				Action:      "tenant_backup.delete_queued",
				ActorUserID: actorID,
				ActorName:   actorName,
				ActorRole:   actorRole,
				RTID:        b.RTID,
				TargetType:  "tenant_backup",
				TargetID:    b.ID,
				Status:      "success",
				Details:     map[string]any{"backup_code": b.BackupCode, "reason": sanitizeOperatorError(listErr)},
				IPAddress:   ipAddr,
				RequestID:   reqID,
			})
			return &TenantBackupDeleteResult{
				BackupID:   b.ID,
				BackupCode: b.BackupCode,
				RTID:       b.RTID,
				Status:     "deleting",
				Message:    "Penghapusan backup RT masuk antrean backup-worker.",
			}, nil
		}
		reason := fmt.Sprintf("list backup artifacts failed: %s", sanitizeOperatorError(listErr))
		_, _ = s.repo.DB().ExecContext(ctx, `UPDATE tenant_backups SET error_message = $2, updated_at = now() WHERE id = $1::uuid`, b.ID, reason)
		s.repo.LogActivity(ctx, ActivityEntry{
			Category:     "tenant_backup",
			Action:       "tenant_backup.delete_failed",
			ActorUserID:  actorID,
			ActorName:    actorName,
			ActorRole:    actorRole,
			RTID:         b.RTID,
			TargetType:   "tenant_backup",
			TargetID:     b.ID,
			Status:       "failed",
			ErrorMessage: reason,
			IPAddress:    ipAddr,
			RequestID:    reqID,
		})
		return nil, fmt.Errorf("delete tenant backup %s: %w", b.ID, listErr)
	}
	for _, obj := range listed {
		addIfOwned(obj.Key)
	}

	sortedKeys := make([]string, 0, len(artifactKeys))
	for k := range artifactKeys {
		sortedKeys = append(sortedKeys, k)
	}
	sort.Strings(sortedKeys)

	deletedCount := 0
	var failedKeys []string
	for _, k := range sortedKeys {
		if delErr := s.storage.RemoveBucketObject(ctx, b.BackupBucket, k); delErr != nil && !errors.Is(delErr, storage.ErrNotFound) {
			if isStorageAccessOrTransportError(delErr) {
				s.repo.LogActivity(ctx, ActivityEntry{
					Category:    "tenant_backup",
					Action:      "tenant_backup.delete_queued",
					ActorUserID: actorID,
					ActorName:   actorName,
					ActorRole:   actorRole,
					RTID:        b.RTID,
					TargetType:  "tenant_backup",
					TargetID:    b.ID,
					Status:      "success",
					Details:     map[string]any{"backup_code": b.BackupCode, "reason": sanitizeOperatorError(delErr)},
					IPAddress:   ipAddr,
					RequestID:   reqID,
				})
				return &TenantBackupDeleteResult{
					BackupID:         b.ID,
					BackupCode:       b.BackupCode,
					RTID:             b.RTID,
					Status:           "deleting",
					ArtifactsDeleted: deletedCount,
					Message:          "Penghapusan backup RT masuk antrean backup-worker.",
				}, nil
			}
			slog.Warn("delete tenant backup artifact failed", "backup_id", b.ID, "object_key", k, "error", delErr)
			failedKeys = append(failedKeys, k)
			continue
		}
		deletedCount++
	}

	// Partial failure: NEVER mark status='deleted'; keep status='deleting' for automatic worker retry/reconciliation.
	if len(failedKeys) > 0 {
		reason := fmt.Sprintf("partial artifact deletion failure: %d of %d artifact(s) failed to delete (will retry)", len(failedKeys), len(sortedKeys))
		_, _ = s.repo.DB().ExecContext(ctx, `UPDATE tenant_backups SET error_message = $2, updated_at = now() WHERE id = $1::uuid`, b.ID, reason)
		s.repo.LogActivity(ctx, ActivityEntry{
			Category:     "tenant_backup",
			Action:       "tenant_backup.delete_partial_failed",
			ActorUserID:  actorID,
			ActorName:    actorName,
			ActorRole:    actorRole,
			RTID:         b.RTID,
			TargetType:   "tenant_backup",
			TargetID:     b.ID,
			Status:       "failed",
			ErrorMessage: reason,
			Details: map[string]any{
				"backup_code":       b.BackupCode,
				"artifacts_deleted": deletedCount,
				"artifacts_failed":  len(failedKeys),
			},
			IPAddress: ipAddr,
			RequestID: reqID,
		})
		return &TenantBackupDeleteResult{
			BackupID:         b.ID,
			BackupCode:       b.BackupCode,
			RTID:             b.RTID,
			Status:           "deleting",
			ArtifactsDeleted: deletedCount,
			Message:          reason,
		}, errors.New(reason)
	}

	if _, err := s.repo.DB().ExecContext(ctx, `
		UPDATE tenant_backups
		SET status = 'deleted', deleted_at = now(), error_message = NULL, updated_at = now()
		WHERE id = $1::uuid
	`, b.ID); err != nil {
		return nil, err
	}

	s.repo.LogActivity(ctx, ActivityEntry{
		Category:    "tenant_backup",
		Action:      "tenant_backup.deleted",
		ActorUserID: actorID,
		ActorName:   actorName,
		ActorRole:   actorRole,
		RTID:        b.RTID,
		TargetType:  "tenant_backup",
		TargetID:    b.ID,
		Status:      "success",
		Details: map[string]any{
			"backup_code":       b.BackupCode,
			"artifacts_deleted": deletedCount,
			"freed_bytes":       b.TotalSizeBytes,
		},
		IPAddress: ipAddr,
		RequestID: reqID,
	})

	return &TenantBackupDeleteResult{
		BackupID:         b.ID,
		BackupCode:       b.BackupCode,
		RTID:             b.RTID,
		Status:           "deleted",
		ArtifactsDeleted: deletedCount,
		FreedBytes:       b.TotalSizeBytes,
		Message:          "Backup RT dan seluruh artifact-nya berhasil dihapus.",
	}, nil
}

// EnforceTenantRetention prunes expired backups for one RT while strictly protecting:
//   - backups with retention_hold = true
//   - backups referenced by an active restore journal (status IN ('pending','running'))
//   - unverified backups (integrity_status != 'verified')
// Source objects in active/archive buckets are NEVER touched.
func (s *TenantBackupService) EnforceTenantRetention(ctx context.Context, rtID string) (int, error) {
	cfg, err := s.GetTenantRetentionConfig(ctx, rtID)
	if err != nil {
		return 0, err
	}
	if !cfg.AutoPruneEnabled {
		return 0, nil
	}

	rows, err := s.repo.DB().QueryContext(ctx, `
		SELECT tb.id::text, tb.backup_code, tb.backup_bucket, tb.prefix_key, tb.created_at
		FROM tenant_backups tb
		WHERE tb.rt_id = $1::uuid
		  AND tb.deleted_at IS NULL
		  AND tb.status IN ('completed', 'restored')
		  AND tb.integrity_status = 'verified'
		  AND tb.retention_hold = false
		  AND NOT EXISTS (
		      SELECT 1 FROM tenant_restore_journals j
		      WHERE j.tenant_backup_id = tb.id AND j.status IN ('pending', 'running')
		  )
		ORDER BY tb.created_at DESC
	`, rtID)
	if err != nil {
		return 0, err
	}
	type candidate struct {
		id, code, bucket, prefix string
		createdAt                time.Time
	}
	var all []candidate
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.id, &c.code, &c.bucket, &c.prefix, &c.createdAt); err != nil {
			_ = rows.Close()
			return 0, err
		}
		all = append(all, c)
	}
	_ = rows.Close()

	cutoff := time.Now().UTC().AddDate(0, 0, -cfg.RetentionDays)
	pruned := 0
	for i, c := range all {
		overCount := i >= cfg.MaxBackupSets
		overAge := c.createdAt.Before(cutoff)
		if !overCount && !overAge {
			continue
		}
		if objs, lErr := s.storage.ListBucketObjects(ctx, c.bucket, strings.TrimRight(c.prefix, "/")+"/"); lErr == nil {
			for _, obj := range objs {
				_ = s.storage.RemoveBucketObject(ctx, c.bucket, obj.Key)
			}
		}
		_, err := s.repo.DB().ExecContext(ctx, `
			UPDATE tenant_backups SET status = 'deleted', deleted_at = now(), updated_at = now() WHERE id = $1::uuid
		`, c.id)
		if err != nil {
			return pruned, err
		}
		pruned++
		s.repo.LogActivity(ctx, ActivityEntry{
			Category:   "retention",
			Action:     "tenant_backup.retention_deleted",
			ActorRole:  "backup_worker",
			RTID:       rtID,
			TargetType: "tenant_backup",
			TargetID:   c.id,
			Status:     "success",
			Details:    map[string]any{"backup_code": c.code, "over_count": overCount, "over_age": overAge},
		})
	}
	return pruned, nil
}

func (s *TenantBackupService) GetTenantRetentionConfig(ctx context.Context, rtID string) (*TenantRetentionConfig, error) {
	var cfg TenantRetentionConfig
	err := s.repo.DB().QueryRowContext(ctx, `
		SELECT rt_id::text, max_backup_sets, retention_days, auto_prune_enabled,
		       schedule_enabled, schedule_interval_hours, schedule_time_wib, last_scheduled_run_at, updated_at
		FROM tenant_retention_configs
		WHERE rt_id = $1::uuid
	`, rtID).Scan(
		&cfg.RTID, &cfg.MaxBackupSets, &cfg.RetentionDays, &cfg.AutoPruneEnabled,
		&cfg.ScheduleEnabled, &cfg.ScheduleIntervalHours, &cfg.ScheduleTimeWIB, &cfg.LastScheduledRunAt, &cfg.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return &TenantRetentionConfig{
			RTID:                  rtID,
			MaxBackupSets:         7,
			RetentionDays:         90,
			AutoPruneEnabled:      false,
			ScheduleEnabled:       false,
			ScheduleIntervalHours: 24,
			ScheduleTimeWIB:       "03:00",
			UpdatedAt:             time.Now().UTC(),
		}, nil
	}
	if err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (s *TenantBackupService) GetTenantBackup(ctx context.Context, backupID string) (*TenantBackup, error) {
	var b TenantBackup
	var rtName sql.NullString
	var manifestBytes, tableCountsBytes []byte
	err := s.repo.DB().QueryRowContext(ctx, `
		SELECT tb.id::text, tb.backup_code, tb.scope, tb.tenant_type, tb.rt_id::text, r.name,
		       tb.trigger_type, tb.triggered_by::text, tb.app_version, tb.db_schema_version,
		       tb.format_version, tb.status, tb.integrity_status, tb.hmac_status,
		       tb.backup_bucket, tb.prefix_key, tb.manifest_object_key, tb.checksums_object_key,
		       tb.manifest_sha256, tb.root_sha256, tb.manifest_json, tb.table_counts_json,
		       tb.object_count, tb.shared_object_count, tb.db_size_bytes, tb.objects_size_bytes,
		       tb.total_size_bytes, tb.retention_hold, tb.retention_hold_reason, tb.error_message,
		       tb.started_at, tb.finished_at, tb.verified_at, tb.created_at, tb.updated_at
		FROM tenant_backups tb
		JOIN rts r ON r.id = tb.rt_id
		WHERE tb.id = $1::uuid AND tb.deleted_at IS NULL
	`, backupID).Scan(
		&b.ID, &b.BackupCode, &b.Scope, &b.TenantType, &b.RTID, &rtName,
		&b.TriggerType, &b.TriggeredBy, &b.AppVersion, &b.DBSchemaVersion,
		&b.FormatVersion, &b.Status, &b.IntegrityStatus, &b.HMACStatus,
		&b.BackupBucket, &b.PrefixKey, &b.ManifestObjectKey, &b.ChecksumsObjectKey,
		&b.ManifestSHA256, &b.RootSHA256, &manifestBytes, &tableCountsBytes,
		&b.ObjectCount, &b.SharedObjectCount, &b.DBSizeBytes, &b.ObjectsSizeBytes,
		&b.TotalSizeBytes, &b.RetentionHold, &b.RetentionHoldReason, &b.ErrorMessage,
		&b.StartedAt, &b.FinishedAt, &b.VerifiedAt, &b.CreatedAt, &b.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	b.RTName = rtName.String
	if len(manifestBytes) > 0 {
		b.ManifestJSON = json.RawMessage(manifestBytes)
	}
	if len(tableCountsBytes) > 0 {
		b.TableCountsJSON = json.RawMessage(tableCountsBytes)
	}
	return &b, nil
}

func (s *TenantBackupService) ListTenantBackups(ctx context.Context, rtID, statusFilter, dateFrom, dateTo string, page, perPage int) ([]TenantBackup, int, error) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 || perPage > 100 {
		perPage = 20
	}
	conds := []string{"tb.deleted_at IS NULL"}
	args := []any{}
	idx := 1
	if rtID != "" {
		conds = append(conds, fmt.Sprintf("tb.rt_id = $%d::uuid", idx))
		args = append(args, rtID)
		idx++
	}
	if statusFilter != "" {
		conds = append(conds, fmt.Sprintf("tb.status = $%d", idx))
		args = append(args, statusFilter)
		idx++
	}
	if dateFrom != "" {
		conds = append(conds, fmt.Sprintf("tb.created_at >= $%d::timestamptz", idx))
		args = append(args, dateFrom)
		idx++
	}
	if dateTo != "" {
		conds = append(conds, fmt.Sprintf("tb.created_at <= $%d::timestamptz", idx))
		args = append(args, dateTo)
		idx++
	}
	where := strings.Join(conds, " AND ")

	var total int
	if err := s.repo.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM tenant_backups tb WHERE "+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	args = append(args, perPage, (page-1)*perPage)
	query := fmt.Sprintf(`
		SELECT tb.id::text, tb.backup_code, tb.scope, tb.tenant_type, tb.rt_id::text, r.name,
		       tb.trigger_type, tb.triggered_by::text, tb.app_version, tb.db_schema_version,
		       tb.format_version, tb.status, tb.integrity_status, tb.hmac_status,
		       tb.backup_bucket, tb.prefix_key, tb.manifest_object_key, tb.checksums_object_key,
		       tb.manifest_sha256, tb.root_sha256, tb.table_counts_json,
		       tb.object_count, tb.shared_object_count, tb.db_size_bytes, tb.objects_size_bytes,
		       tb.total_size_bytes, tb.retention_hold, tb.retention_hold_reason, tb.error_message,
		       tb.started_at, tb.finished_at, tb.verified_at, tb.created_at, tb.updated_at
		FROM tenant_backups tb
		JOIN rts r ON r.id = tb.rt_id
		WHERE %s
		ORDER BY tb.created_at DESC
		LIMIT $%d OFFSET $%d
	`, where, idx, idx+1)

	rows, err := s.repo.DB().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	items := make([]TenantBackup, 0)
	for rows.Next() {
		var b TenantBackup
		var rtName sql.NullString
		var tableCountsBytes []byte
		if err := rows.Scan(
			&b.ID, &b.BackupCode, &b.Scope, &b.TenantType, &b.RTID, &rtName,
			&b.TriggerType, &b.TriggeredBy, &b.AppVersion, &b.DBSchemaVersion,
			&b.FormatVersion, &b.Status, &b.IntegrityStatus, &b.HMACStatus,
			&b.BackupBucket, &b.PrefixKey, &b.ManifestObjectKey, &b.ChecksumsObjectKey,
			&b.ManifestSHA256, &b.RootSHA256, &tableCountsBytes,
			&b.ObjectCount, &b.SharedObjectCount, &b.DBSizeBytes, &b.ObjectsSizeBytes,
			&b.TotalSizeBytes, &b.RetentionHold, &b.RetentionHoldReason, &b.ErrorMessage,
			&b.StartedAt, &b.FinishedAt, &b.VerifiedAt, &b.CreatedAt, &b.UpdatedAt,
		); err != nil {
			return nil, 0, err
		}
		b.RTName = rtName.String
		if len(tableCountsBytes) > 0 {
			b.TableCountsJSON = json.RawMessage(tableCountsBytes)
		}
		items = append(items, b)
	}
	return items, total, rows.Err()
}

func (s *TenantBackupService) failTenantBackup(ctx context.Context, backupID, msg string) (*TenantBackup, error) {
	_, _ = s.repo.DB().ExecContext(ctx, `
		UPDATE tenant_backups
		SET status = 'failed', integrity_status = 'failed', error_message = $2, finished_at = now(), updated_at = now()
		WHERE id = $1::uuid
	`, backupID, msg)
	var rtID string
	_ = s.repo.DB().QueryRowContext(ctx, `SELECT rt_id::text FROM tenant_backups WHERE id = $1::uuid`, backupID).Scan(&rtID)
	s.repo.LogActivity(ctx, ActivityEntry{
		Category:     "tenant_backup",
		Action:       "tenant_backup.failed",
		ActorRole:    "backup_worker",
		RTID:         rtID,
		TargetType:   "tenant_backup",
		TargetID:     backupID,
		Status:       "failed",
		ErrorMessage: msg,
	})
	return s.GetTenantBackup(ctx, backupID)
}

func tableExistsTx(ctx context.Context, tx *sql.Tx, table string) (bool, error) {
	var exists bool
	err := tx.QueryRowContext(ctx, `
		SELECT EXISTS(SELECT 1 FROM information_schema.tables WHERE table_schema = 'public' AND table_name = $1)
	`, table).Scan(&exists)
	return exists, err
}

func mapKeysSorted(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// extractNestedObjectURLs extracts RustFS object URLs stored inside JSONB columns
// (consistent with storage.Registry.BackfillExistingMetadata).
func extractNestedObjectURLs(table string, rowMap map[string]any) []string {
	var out []string
	switch table {
	case "activities", "announcements", "banners":
		if sc, ok := rowMap["style_config"].(map[string]any); ok {
			if img, ok := sc["image"].(map[string]any); ok {
				if u, ok := img["url"].(string); ok && strings.TrimSpace(u) != "" {
					out = append(out, u)
				}
			}
		}
	case "notification_logs":
		if payload, ok := rowMap["payload"].(map[string]any); ok {
			if u, ok := payload["image_url"].(string); ok && strings.TrimSpace(u) != "" {
				out = append(out, u)
			}
		}
	}
	return out
}

func readGzipLines(data []byte) ([]string, error) {
	gzr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer gzr.Close()
	sc := bufio.NewScanner(gzr)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	var lines []string
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line != "" {
			lines = append(lines, line)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return lines, nil
}
