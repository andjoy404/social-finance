package backup

import (
	"encoding/json"
	"errors"
	"time"

	"social-finance/internal/storage"
)

const (
	AdvisoryLockArchiveWorker int64 = 91420261
	AdvisoryLockSystemBackup  int64 = storage.BackupConsistencyAdvisoryLock
	AdvisoryLockSystemRecovery int64 = 91420262

	MaxRestoreBatchSize      = 50
	DefaultRestoreSessionTTL = 24 * time.Hour
	DefaultImportSessionTTL  = 24 * time.Hour
	DefaultRecoveryPlanTTL   = 10 * time.Minute
	MaxImportChunkBytes      = 8 * 1024 * 1024         // 8 MB (< Nginx 10 MB limit)
	MaxImportManifestBytes   = 5 * 1024 * 1024         // 5 MB
	MaxImportBundleBytes     = 20 * 1024 * 1024 * 1024 // 20 GB absolute staging limit
	MaxInnerArchiveEntries   = 100000
	MaxInnerArchiveExpandCap = 20 * 1024 * 1024 * 1024 // 20 GB anti-bomb cap
)

var (
	ErrNotFound          = errors.New("backup: resource not found")
	ErrForbidden         = errors.New("backup: access forbidden")
	ErrValidation        = errors.New("backup: validation error")
	ErrConflict          = errors.New("backup: conflict")
	ErrCapacityFull      = errors.New("backup: system backup capacity full")
	ErrJobAlreadyRunning = errors.New("backup: another job is already running")
	ErrIntegrityFailed   = errors.New("backup: integrity verification failed")
	ErrSessionExpired    = errors.New("backup: restore session expired or revoked")
	ErrDuplicateBackupID = errors.New("backup: duplicate backup ID detected")
	ErrInvalidArchive    = errors.New("backup: invalid or unsafe backup archive")
)

type RetentionConfig struct {
	ID                       string     `json:"id"`
	Scope                    string     `json:"scope"`
	RetentionDays            int        `json:"retention_days"`
	SchedulerEnabled         bool       `json:"scheduler_enabled"`
	SchedulerIntervalHours   int        `json:"scheduler_interval_hours"`
	ScheduleTimeWIB          string     `json:"schedule_time_wib"`
	BatchSize                int        `json:"batch_size"`
	PermanentArchiveEnabled  bool       `json:"permanent_archive_enabled"`
	ImageOptimizationEnabled bool       `json:"image_optimization_enabled"`
	ExemptActiveProfiles     bool       `json:"exempt_active_profiles"`
	ExemptActiveTemplates    bool       `json:"exempt_active_templates"`
	ExemptActiveBanners      bool       `json:"exempt_active_banners"`
	ExemptActiveActivities   bool       `json:"exempt_active_activities"`
	ExemptPendingTx          bool       `json:"exempt_pending_transactions"`
	ExemptActivePackages     bool       `json:"exempt_active_packages"`
	LastScheduledRunAt       *time.Time `json:"last_scheduled_run_at,omitempty"`
	UpdatedBy                *string    `json:"updated_by,omitempty"`
	UpdatedAt                time.Time  `json:"updated_at"`
}

type UpdateRetentionConfigRequest struct {
	RetentionDays            int    `json:"retention_days"`
	SchedulerEnabled         bool   `json:"scheduler_enabled"`
	SchedulerIntervalHours   int    `json:"scheduler_interval_hours"`
	ScheduleTimeWIB          string `json:"schedule_time_wib"`
	BatchSize                int    `json:"batch_size"`
	ImageOptimizationEnabled bool   `json:"image_optimization_enabled"`
	ExemptActiveProfiles     bool   `json:"exempt_active_profiles"`
	ExemptActiveTemplates    bool   `json:"exempt_active_templates"`
	ExemptActiveBanners      bool   `json:"exempt_active_banners"`
	ExemptActiveActivities   bool   `json:"exempt_active_activities"`
	ExemptPendingTx          bool   `json:"exempt_pending_transactions"`
	ExemptActivePackages     bool   `json:"exempt_active_packages"`
}

type SystemBackupConfig struct {
	ID                          string     `json:"id"`
	Scope                       string     `json:"scope"`
	MaxBackupSets               *int       `json:"max_backup_sets"` // nil = Unlimited
	MaxBackupStorageGB          *int       `json:"max_backup_storage_gb"`
	WarningThresholdPercent     int        `json:"warning_threshold_percent"`
	MinFreeDiskGB               int        `json:"min_free_disk_gb"`
	CountImportedTowardSetLimit bool       `json:"count_imported_toward_set_limit"`
	AutoPruneEnabled            bool       `json:"auto_prune_enabled"` // always false
	ScheduleEnabled             bool       `json:"schedule_enabled"`
	ScheduleIntervalHours       int        `json:"schedule_interval_hours"`
	ScheduleTimeWIB             string     `json:"schedule_time_wib"`
	LastScheduledRunAt          *time.Time `json:"last_scheduled_run_at,omitempty"`
	UpdatedBy                   *string    `json:"updated_by,omitempty"`
	UpdatedAt                   time.Time  `json:"updated_at"`
}

type UpdateSystemBackupConfigRequest struct {
	MaxBackupSets               *int   `json:"max_backup_sets"`
	MaxBackupStorageGB          *int   `json:"max_backup_storage_gb"`
	WarningThresholdPercent     int    `json:"warning_threshold_percent"`
	MinFreeDiskGB               int    `json:"min_free_disk_gb"`
	CountImportedTowardSetLimit bool   `json:"count_imported_toward_set_limit"`
	AutoPruneEnabled            bool   `json:"auto_prune_enabled"`
	ScheduleEnabled             bool   `json:"schedule_enabled"`
	ScheduleIntervalHours       int    `json:"schedule_interval_hours"`
	ScheduleTimeWIB             string `json:"schedule_time_wib"`
}

type CapacityStatus struct {
	Status                string   `json:"status"` // "ok", "warning", "full"
	CanCreateBackup       bool     `json:"can_create_backup"`
	CanImportBackup       bool     `json:"can_import_backup"`
	GeneratedSetsUsed     int      `json:"generated_sets_used"`
	ImportedSetsCount     int      `json:"imported_sets_count"`
	SetsCountedTowardCap  int      `json:"sets_counted_toward_cap"`
	MaxBackupSets         *int     `json:"max_backup_sets"`
	SetsPercent           float64  `json:"sets_percent"`
	BackupStorageUsedByte int64    `json:"backup_storage_used_bytes"`
	MaxBackupStorageBytes *int64   `json:"max_backup_storage_bytes"`
	StoragePercent        float64  `json:"storage_percent"`
	HostDiskTotalBytes    int64    `json:"host_disk_total_bytes"`
	HostDiskFreeBytes     int64    `json:"host_disk_free_bytes"`
	HostDiskUsedPercent   float64  `json:"host_disk_used_percent"`
	MinFreeDiskBytes      int64    `json:"min_free_disk_bytes"`
	WarningThresholdPct   int      `json:"warning_threshold_percent"`
	Reasons               []string `json:"reasons"`
}

type OverviewResponse struct {
	Scope                    string          `json:"scope"`
	RTID                     *string         `json:"rt_id,omitempty"`
	ActiveStorageBytes       int64           `json:"active_storage_bytes"`
	ActiveFilesCount         int64           `json:"active_files_count"`
	ArchiveStorageBytes      int64           `json:"archive_storage_bytes"`
	ArchiveFilesCount        int64           `json:"archive_files_count"`
	BackupStorageBytes       *int64          `json:"backup_storage_bytes,omitempty"`
	GeneratedBackupCount     *int            `json:"generated_backup_count,omitempty"`
	ImportedBackupCount      *int            `json:"imported_backup_count,omitempty"`
	BytesFreedByArchive      int64           `json:"bytes_freed_by_archive"`
	BytesSavedByOptimization int64           `json:"bytes_saved_by_optimization"`
	EligibleForArchiveCount  int64           `json:"eligible_for_archive_count"`
	EligibleForArchiveBytes  int64           `json:"eligible_for_archive_bytes"`
	LatestSuccessfulBackup   *SystemBackup   `json:"latest_successful_backup,omitempty"`
	LatestArchiveJob         *ArchiveJob     `json:"latest_archive_job,omitempty"`
	CapacityStatus           *CapacityStatus `json:"capacity_status,omitempty"`
	IsSameHostWarning        bool            `json:"is_same_host_warning"`
	SameHostWarningMessage   string          `json:"same_host_warning_message"`
}

type ArchiveStorageSettingsResponse struct {
	ActiveBucket             string            `json:"active_bucket"`
	ArchiveBucket            string            `json:"archive_bucket"`
	BackupBucket             string            `json:"backup_bucket,omitempty"`
	StorageHealthy           bool              `json:"storage_healthy"`
	ActiveBucketExists       bool              `json:"active_bucket_exists"`
	ArchiveBucketExists      bool              `json:"archive_bucket_exists"`
	BackupBucketExists       *bool             `json:"backup_bucket_exists,omitempty"`
	PermanentArchiveEnabled  bool              `json:"permanent_archive_enabled"`
	AutoDeleteArchive        bool              `json:"auto_delete_archive"`
	ArchiveTotalFiles        int64             `json:"archive_total_files"`
	ArchiveTotalBytes        int64             `json:"archive_total_bytes"`
	ImageOptimizationEnabled bool              `json:"image_optimization_enabled"`
	OptimizationProfiles     []map[string]any  `json:"optimization_profiles"`
	ModuleBreakdown          []ArchiveTreeNode `json:"module_breakdown"`
}

type ArchiveTreeNode struct {
	ModuleCode  string `json:"module_code"`
	ModuleLabel string `json:"module_label"`
	SubmenuCode string `json:"submenu_code,omitempty"`
	SubmenuName string `json:"submenu_label,omitempty"`
	FileCount   int64  `json:"file_count"`
	TotalBytes  int64  `json:"total_bytes"`
}

type ArchiveTransactionRef struct {
	Found       bool       `json:"found"`
	EntityType  string     `json:"entity_type"`
	EntityID    string     `json:"entity_id,omitempty"`
	ReferenceNo string     `json:"reference_no,omitempty"`
	Description string     `json:"description,omitempty"`
	Amount      string     `json:"amount,omitempty"`
	Status      string     `json:"status,omitempty"`
	OccurredAt  *time.Time `json:"occurred_at,omitempty"`
}

type FileArchive struct {
	ID                 string                 `json:"id"`
	StorageObjectID    string                 `json:"storage_object_id"`
	OwnerScope         string                 `json:"owner_scope"`
	RTID               *string                `json:"rt_id,omitempty"`
	RTName             string                 `json:"rt_name,omitempty"`
	RWID               *string                `json:"rw_id,omitempty"`
	ModuleCode         string                 `json:"module_code"`
	SubmenuCode        string                 `json:"submenu_code"`
	Category           string                 `json:"category"`
	EntityType         string                 `json:"entity_type"`
	EntityID           *string                `json:"entity_id,omitempty"`
	EntityLabel        *string                `json:"entity_label,omitempty"`
	OriginalBucket     string                 `json:"original_bucket"`
	OriginalObjectKey  string                 `json:"original_object_key"`
	ArchiveBucket      string                 `json:"archive_bucket"`
	ArchiveObjectKey   string                 `json:"archive_object_key"`
	OriginalFilename   string                 `json:"original_filename"`
	MimeType           string                 `json:"mime_type"`
	SizeBytes          int64                  `json:"size_bytes"`
	SHA256Checksum     string                 `json:"sha256_checksum"`
	UploadedAt         time.Time              `json:"uploaded_at"`
	ArchivedAt         time.Time              `json:"archived_at"`
	ActiveDeletedAt    *time.Time             `json:"active_deleted_at,omitempty"`
	VerificationStatus string                 `json:"verification_status"`
	StorageTier        string                 `json:"storage_tier"`
	Previewable        bool                   `json:"previewable"`
	TransactionRef     *ArchiveTransactionRef `json:"transaction_ref,omitempty"`
}

type EligibleFilePreview struct {
	StorageObjectID  string    `json:"storage_object_id"`
	OwnerScope       string    `json:"owner_scope"`
	RTID             *string   `json:"rt_id,omitempty"`
	RWID             *string   `json:"rw_id,omitempty"`
	ModuleCode       string    `json:"module_code"`
	SubmenuCode      string    `json:"submenu_code"`
	Category         string    `json:"category"`
	EntityType       string    `json:"entity_type"`
	EntityID         *string   `json:"entity_id,omitempty"`
	EntityLabel      *string   `json:"entity_label,omitempty"`
	ObjectKey        string    `json:"object_key"`
	OriginalFilename string    `json:"original_filename"`
	MimeType         string    `json:"mime_type"`
	SizeBytes        int64     `json:"size_bytes"`
	SHA256Checksum   string    `json:"sha256_checksum"`
	UploadedAt       time.Time `json:"uploaded_at"`
	AgeDays          int       `json:"age_days"`
}

type ArchiveJob struct {
	ID                    string           `json:"id"`
	IdempotencyKey        *string          `json:"idempotency_key,omitempty"`
	TriggerType           string           `json:"trigger_type"`
	TriggeredBy           *string          `json:"triggered_by,omitempty"`
	ScopeRTID             *string          `json:"scope_rt_id,omitempty"`
	DryRun                bool             `json:"dry_run"`
	RetentionDaysSnapshot int              `json:"retention_days_snapshot"`
	BatchSizeSnapshot     int              `json:"batch_size_snapshot"`
	Status                string           `json:"status"`
	TotalCandidates       int              `json:"total_candidates"`
	SucceededCount        int              `json:"succeeded_count"`
	FailedCount           int              `json:"failed_count"`
	SkippedCount          int              `json:"skipped_count"`
	BytesFreed            int64            `json:"bytes_freed"`
	ErrorSummary          *string          `json:"error_summary,omitempty"`
	StartedAt             *time.Time       `json:"started_at,omitempty"`
	FinishedAt            *time.Time       `json:"finished_at,omitempty"`
	CreatedAt             time.Time        `json:"created_at"`
	Items                 []ArchiveJobItem `json:"items,omitempty"`
}

type ArchiveJobItem struct {
	ID                string     `json:"id"`
	JobID             string     `json:"job_id"`
	StorageObjectID   string     `json:"storage_object_id"`
	RTID              *string    `json:"rt_id,omitempty"`
	OriginalObjectKey string     `json:"original_object_key"`
	ArchiveObjectKey  *string    `json:"archive_object_key,omitempty"`
	StepReached       string     `json:"step_reached"`
	Status            string     `json:"status"`
	SizeBytes         int64      `json:"size_bytes"`
	ChecksumVerified  bool       `json:"checksum_verified"`
	SkipReason        *string    `json:"skip_reason,omitempty"`
	ErrorMessage      *string    `json:"error_message,omitempty"`
	ProcessedAt       *time.Time `json:"processed_at,omitempty"`
}

type CreateRestoreRequest struct {
	ArchiveIDs []string `json:"archive_ids"`
	Reason     string   `json:"reason"`
}

type RestoreSession struct {
	ID             string        `json:"id"`
	IdempotencyKey *string       `json:"idempotency_key,omitempty"`
	RequestedBy    string        `json:"requested_by"`
	OwnerScope     string        `json:"owner_scope"`
	RTID           *string       `json:"rt_id,omitempty"`
	Reason         *string       `json:"reason,omitempty"`
	AccessMode     string        `json:"access_mode"`
	Status         string        `json:"status"`
	TotalRequested int           `json:"total_requested"`
	RestoredCount  int           `json:"restored_count"`
	FailedCount    int           `json:"failed_count"`
	ExpiresAt      time.Time     `json:"expires_at"`
	RevokedAt      *time.Time    `json:"revoked_at,omitempty"`
	CreatedAt      time.Time     `json:"created_at"`
	Items          []RestoreItem `json:"items,omitempty"`
}

type RestoreItem struct {
	ID               string       `json:"id"`
	SessionID        string       `json:"session_id"`
	FileArchiveID    *string      `json:"file_archive_id,omitempty"`
	RequestedRefID   string       `json:"requested_ref_id"`
	RTID             *string      `json:"rt_id,omitempty"`
	Status           string       `json:"status"` // ready, failed, denied
	ChecksumVerified bool         `json:"checksum_verified"`
	ErrorCode        *string      `json:"error_code,omitempty"`
	ErrorMessage     *string      `json:"error_message,omitempty"`
	ViewCount        int          `json:"view_count"`
	DownloadCount    int          `json:"download_count"`
	LastAccessedAt   *time.Time   `json:"last_accessed_at,omitempty"`
	Archive          *FileArchive `json:"archive,omitempty"`
}

type SystemBackup struct {
	ID                      string                  `json:"id"`
	BackupCode              string                  `json:"backup_code"`
	Source                  string                  `json:"source"` // generated, imported
	OriginalBackupID        string                  `json:"original_backup_id"`
	DuplicateOfBackupID     *string                 `json:"duplicate_of_backup_id,omitempty"`
	TriggerType             string                  `json:"trigger_type"`
	TriggeredBy             *string                 `json:"triggered_by,omitempty"`
	AppVersion              string                  `json:"app_version"`
	DBSchemaVersion         int                     `json:"db_schema_version"`
	Status                  string                  `json:"status"`
	IntegrityStatus         string                  `json:"integrity_status"`
	HMACStatus              string                  `json:"hmac_status"`
	BackupBucket            string                  `json:"backup_bucket"`
	PrefixKey               string                  `json:"prefix_key"`
	ManifestObjectKey       *string                 `json:"manifest_object_key,omitempty"`
	ManifestSHA256          *string                 `json:"manifest_sha256,omitempty"`
	RootSHA256              *string                 `json:"root_sha256,omitempty"`
	Manifest                json.RawMessage         `json:"manifest,omitempty"`
	DBSummary               json.RawMessage         `json:"db_summary,omitempty"`
	DBSizeBytes             int64                   `json:"db_size_bytes"`
	ActiveStorageSizeBytes  int64                   `json:"active_storage_size_bytes"`
	ArchiveStorageSizeBytes int64                   `json:"archive_storage_size_bytes"`
	TotalSizeBytes          int64                   `json:"total_size_bytes"`
	IsSameHostWarning       bool                    `json:"is_same_host_warning"`
	DownloadCount           int                     `json:"download_count"`
	LastDownloadedAt        *time.Time              `json:"last_downloaded_at,omitempty"`
	ErrorMessage            *string                 `json:"error_message,omitempty"`
	OriginalBackupAt        time.Time               `json:"original_backup_at"`
	ImportedAt              *time.Time              `json:"imported_at,omitempty"`
	ImportedBy              *string                 `json:"imported_by,omitempty"`
	StartedAt               *time.Time              `json:"started_at,omitempty"`
	FinishedAt              *time.Time              `json:"finished_at,omitempty"`
	VerifiedAt              *time.Time              `json:"verified_at,omitempty"`
	CreatedAt               time.Time               `json:"created_at"`
	Components              []SystemBackupComponent `json:"components,omitempty"`
}

type SystemBackupComponent struct {
	ID            string     `json:"id"`
	BackupID      string     `json:"backup_id"`
	ComponentType string     `json:"component_type"`
	ObjectKey     string     `json:"object_key"`
	SizeBytes     int64      `json:"size_bytes"`
	ObjectCount   *int       `json:"object_count,omitempty"`
	SHA256        string     `json:"sha256_checksum"`
	Status        string     `json:"status"`
	ErrorMessage  *string    `json:"error_message,omitempty"`
	StartedAt     *time.Time `json:"started_at,omitempty"`
	FinishedAt    *time.Time `json:"finished_at,omitempty"`
}

type BackupManifest struct {
	FormatVersion    string                    `json:"manifest_format_version"`
	BackupID         string                    `json:"backup_id"`
	BackupCode       string                    `json:"backup_code"`
	Source           string                    `json:"source"`
	OriginalBackupAt time.Time                 `json:"original_backup_at"`
	StartedAt        time.Time                 `json:"started_at"`
	FinishedAt       time.Time                 `json:"finished_at"`
	AppVersion       string                    `json:"app_version"`
	DBSchemaVersion  int                       `json:"db_schema_version"`
	ActiveBucket     string                    `json:"active_bucket"`
	ArchiveBucket    string                    `json:"archive_bucket"`
	ConsistencyNote  string                    `json:"consistency_note"`
	Components       []BackupManifestComponent `json:"components"`
	RootSHA256       string                    `json:"root_sha256"`
	ManifestHMAC     string                    `json:"manifest_hmac,omitempty"`
	Status           string                    `json:"status"`
	ErrorMessage     string                    `json:"error_message,omitempty"`
}

type BackupManifestComponent struct {
	Type        string `json:"type"`
	Filename    string `json:"filename"`
	ObjectKey   string `json:"object_key"`
	SizeBytes   int64  `json:"size_bytes"`
	ObjectCount int    `json:"object_count,omitempty"`
	SHA256      string `json:"sha256"`
}

type DBSummary struct {
	GeneratedAt     time.Time        `json:"generated_at"`
	DBSchemaVersion int              `json:"db_schema_version"`
	RTCount         int64            `json:"rt_count"`
	RWCount         int64            `json:"rw_count"`
	TableCounts     map[string]int64 `json:"table_counts"`
}

type ObjectIndexEntry struct {
	Bucket       string    `json:"bucket"`
	Tier         string    `json:"tier"` // active, archive
	ObjectKey    string    `json:"object_key"`
	OwnerScope   string    `json:"owner_scope,omitempty"`
	RTID         string    `json:"rt_id,omitempty"`
	ModuleCode   string    `json:"module_code,omitempty"`
	SubmenuCode  string    `json:"submenu_code,omitempty"`
	Category     string    `json:"category,omitempty"`
	EntityLabel  string    `json:"entity_label,omitempty"`
	Filename     string    `json:"filename,omitempty"`
	MimeType     string    `json:"mime_type,omitempty"`
	SizeBytes    int64     `json:"size_bytes"`
	SHA256       string    `json:"sha256,omitempty"`
	LastModified time.Time `json:"last_modified"`
}

type ImportChunkRecord struct {
	PartNumber int    `json:"part_number"`
	ETag       string `json:"etag"`
	SizeBytes  int64  `json:"size_bytes"`
	SHA256     string `json:"sha256,omitempty"`
}

type ImportSession struct {
	ID                 string              `json:"id"`
	UploadedBy         string              `json:"uploaded_by"`
	OriginalFilename   string              `json:"original_filename"`
	ExpectedSizeBytes  int64               `json:"expected_size_bytes"`
	ChunkSizeBytes     int                 `json:"chunk_size_bytes"`
	TotalChunks        int                 `json:"total_chunks"`
	UploadedChunks     []ImportChunkRecord `json:"uploaded_chunks"`
	StagingBucket      string              `json:"staging_bucket"`
	StagingObjectKey   string              `json:"staging_object_key"`
	S3UploadID         string              `json:"-"`
	DetectedBackupID   *string             `json:"detected_backup_id,omitempty"`
	DetectedBackupCode *string             `json:"detected_backup_code,omitempty"`
	DetectedRootSHA256 *string             `json:"detected_root_sha256,omitempty"`
	DetectedManifest   json.RawMessage     `json:"detected_manifest,omitempty"`
	ConflictBackupID   *string             `json:"conflict_backup_id,omitempty"`
	ConflictSameHash   bool                `json:"conflict_same_hash"`
	ConflictResolution *string             `json:"conflict_resolution,omitempty"`
	ResultBackupID     *string             `json:"result_backup_id,omitempty"`
	Status             string              `json:"status"`
	ValidationErrors   []string            `json:"validation_errors"`
	ErrorMessage       *string             `json:"error_message,omitempty"`
	ExpiresAt          time.Time           `json:"expires_at"`
	CreatedAt          time.Time           `json:"created_at"`
	UpdatedAt          time.Time           `json:"updated_at"`
}

type InitImportRequest struct {
	Filename       string `json:"filename"`
	TotalSizeBytes int64  `json:"total_size_bytes"`
	ChunkSizeBytes int    `json:"chunk_size_bytes"`
}

type ResolveImportConflictRequest struct {
	Action string `json:"action"` // "skip" or "import_as_new_copy"
}

type RecoveryPreflightRequest struct {
	BackupID            string `json:"backup_id"`
	TargetDBName        string `json:"target_db"`
	TargetActiveBucket  string `json:"target_active_bucket"`
	TargetArchiveBucket string `json:"target_archive_bucket"`
}

type RecoveryTarget struct {
	DBName        string `json:"target_db"`
	ActiveBucket  string `json:"target_active_bucket"`
	ArchiveBucket string `json:"target_archive_bucket"`
}

type RecoveryPlan struct {
	ID              string          `json:"id"`
	BackupID        string          `json:"backup_id"`
	BackupCode      string          `json:"backup_code,omitempty"`
	Status          string          `json:"status"`
	PlanToken       string          `json:"plan_token,omitempty"` // returned ONCE on preflight creation
	PreflightReport json.RawMessage `json:"preflight_report"`
	CLICommand      string          `json:"cli_command"`
	ExpiresAt       time.Time       `json:"expires_at"`
	CreatedAt       time.Time       `json:"created_at"`
}

type ActivityLog struct {
	ID           string          `json:"id"`
	Category     string          `json:"category"`
	Action       string          `json:"action"`
	ActorUserID  *string         `json:"actor_user_id,omitempty"`
	ActorName    *string         `json:"actor_name,omitempty"`
	ActorRole    *string         `json:"actor_role,omitempty"`
	RTID         *string         `json:"rt_id,omitempty"`
	RWID         *string         `json:"rw_id,omitempty"`
	TargetType   string          `json:"target_type"`
	TargetID     string          `json:"target_id"`
	Status       string          `json:"status"`
	Details      json.RawMessage `json:"details,omitempty"`
	ErrorMessage *string         `json:"error_message,omitempty"`
	IPAddress    *string         `json:"ip_address,omitempty"`
	RequestID    *string         `json:"request_id,omitempty"`
	CreatedAt    time.Time       `json:"created_at"`
}

type ArchiveFilter struct {
	OwnerScope   string // "rt" for Ketua RT; "" for SuperAdmin
	RTID         string // enforced for Ketua RT or optional filter for SuperAdmin
	AllowedRTIDs []string
	AllowedRWIDs []string
	AllowSystem  bool
	ModuleCode   string
	SubmenuCode  string
	Category     string
	Query        string
	UploadedFrom *time.Time
	UploadedTo   *time.Time
	ArchivedFrom *time.Time
	ArchivedTo   *time.Time
	MinSize      *int64
	MaxSize      *int64
	Page         int
	PerPage      int
}

type ActivityFilter struct {
	RTID         string
	AllowedRTIDs []string
	AllowedRWIDs []string
	IsSuperAdmin bool
	AllowGlobal  bool
	Category     string
	Status       string
	Query        string
	From         *time.Time
	To           *time.Time
	Page         int
	PerPage      int
}

func ModuleLabel(code string) string {
	switch code {
	case "keuangan":
		return "Keuangan"
	case "warga":
		return "Warga"
	case "keamanan":
		return "Keamanan"
	case "komunikasi":
		return "Komunikasi"
	case "operasional":
		return "Operasional"
	case "rw":
		return "RW"
	default:
		return "Sistem"
	}
}

func SubmenuLabel(code string) string {
	switch code {
	case "iuran":
		return "Iuran"
	case "kas_rw":
		return "Kas RW"
	case "profil_warga":
		return "Profil Warga"
	case "patroli":
		return "Patroli"
	case "buku_tamu":
		return "Buku Tamu"
	case "pengumuman":
		return "Pengumuman"
	case "kegiatan":
		return "Kegiatan"
	case "notifikasi":
		return "Notifikasi"
	case "template_banner":
		return "Template Banner"
	case "paket":
		return "Paket"
	case "sampah":
		return "Sampah"
	default:
		return "Umum"
	}
}
