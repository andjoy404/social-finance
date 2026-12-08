package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
	"social-finance/internal/config"
	"social-finance/internal/storage"
)

// RecoveryService implements the separated System Recovery foundation (SuperAdmin only).
// Production recovery is NEVER triggered automatically via HTTP upload or Archive Restore.
// HTTP provides Preflight + Integrity Verification + short-lived plan token + CLI runbook command;
// actual restoration runs strictly via explicit CLI maintenance procedure against an isolated or
// maintenance-mode target database.
type RecoveryService struct {
	repo               *Repository
	storage            storage.MultiBucketService
	targetStorage      storage.MultiBucketService
	capacity           *CapacityService
	sysBkp             *SystemBackupService
	cfg                config.Config
	pgRestore          func(context.Context, string, string) error
	targetDBEmptyCheck func(context.Context, config.Config, string) error
}

func NewRecoveryService(repo *Repository, store storage.MultiBucketService, capSvc *CapacityService, sysBkp *SystemBackupService, cfg config.Config) *RecoveryService {
	return &RecoveryService{
		repo:               repo,
		storage:            store,
		targetStorage:      store,
		capacity:           capSvc,
		sysBkp:             sysBkp,
		cfg:                cfg,
		targetDBEmptyCheck: checkRecoveryTargetDatabaseEmpty,
	}
}

func (s *RecoveryService) SetTargetStorage(store storage.MultiBucketService) {
	s.targetStorage = store
}

// AcquireRecoveryExecutionLock serializes CLI restores with stale-execution
// reconciliation. The caller must unlock before closing the returned Conn.
func (s *RecoveryService) AcquireRecoveryExecutionLock(ctx context.Context) (*sql.Conn, error) {
	conn, err := s.repo.DB().Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("acquire recovery database connection: %w", err)
	}
	var locked bool
	if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, AdvisoryLockSystemRecovery).Scan(&locked); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("acquire recovery advisory lock: %w", err)
	}
	if !locked {
		_ = conn.Close()
		return nil, ErrJobAlreadyRunning
	}
	return conn, nil
}

// ReconcileInterruptedExecutions marks plans whose CLI process ended before
// recording a terminal result. It deliberately requests target-state review
// instead of guessing whether the PostgreSQL transaction or bucket writes won.
func (s *RecoveryService) ReconcileInterruptedExecutions(ctx context.Context) error {
	conn, err := s.AcquireRecoveryExecutionLock(ctx)
	if errors.Is(err, ErrJobAlreadyRunning) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, AdvisoryLockSystemRecovery)
		_ = conn.Close()
	}()

	return s.ReconcileInterruptedExecutionsLocked(ctx)
}

// ReconcileInterruptedExecutionsLocked must only be called while holding
// AdvisoryLockSystemRecovery.
func (s *RecoveryService) ReconcileInterruptedExecutionsLocked(ctx context.Context) error {
	_, err := s.repo.DB().ExecContext(ctx, `
		UPDATE system_recovery_plans
		SET preflight_report = preflight_report || jsonb_build_object(
			'execution_status', 'interrupted_reconciliation_required',
			'reconciliation_required_at', now(),
			'reconciliation_reason', 'recovery CLI ended before terminal state was recorded'
		)
		WHERE status = 'cancelled'
		  AND preflight_report->>'execution_status' = 'running'
	`)
	if err != nil {
		return fmt.Errorf("mark interrupted recovery plans for reconciliation: %w", err)
	}
	return nil
}

func checkRecoveryTargetDatabaseEmpty(ctx context.Context, cfg config.Config, dbName string) error {
	if cfg.RecoveryDBHost == "" || cfg.RecoveryDBPort == "" || cfg.RecoveryDBUser == "" ||
		cfg.RecoveryDBPassword == "" || cfg.RecoveryDBSSLMode == "" {
		return fmt.Errorf("%w: dedicated recovery database credentials are not configured", ErrValidation)
	}
	dsn := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(cfg.RecoveryDBUser, cfg.RecoveryDBPassword),
		Host:   net.JoinHostPort(cfg.RecoveryDBHost, cfg.RecoveryDBPort),
		Path:   "/" + dbName,
	}
	query := dsn.Query()
	query.Set("sslmode", cfg.RecoveryDBSSLMode)
	dsn.RawQuery = query.Encode()
	db, err := sql.Open("pgx", dsn.String())
	if err != nil {
		return fmt.Errorf("%w: recovery database cannot be verified", ErrValidation)
	}
	defer db.Close()

	checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var hasUserObjects bool
	err = db.QueryRowContext(checkCtx, `
		SELECT EXISTS (
			SELECT 1
			FROM pg_class c
			JOIN pg_namespace n ON n.oid = c.relnamespace
			WHERE n.nspname NOT IN ('pg_catalog', 'information_schema')
			  AND n.nspname NOT LIKE 'pg_toast%'
			  AND c.relkind IN ('r', 'p', 'v', 'm', 'S', 'f')
		)
	`).Scan(&hasUserObjects)
	if err != nil {
		return fmt.Errorf("%w: recovery target database cannot be verified", ErrValidation)
	}
	if hasUserObjects {
		return fmt.Errorf("%w: recovery target database must be empty", ErrValidation)
	}
	return nil
}

type recoveryManifestSnapshot struct {
	SHA256 string `json:"sha256"`
	Root   string `json:"root_sha256"`
	HMAC   string `json:"hmac"`
}

type recoveryPreflightReport struct {
	Passed            bool                     `json:"passed"`
	BackupCode        string                   `json:"backup_code"`
	BackupSource      string                   `json:"backup_source"`
	OriginalBackupAt  time.Time                `json:"original_backup_at"`
	DBSchemaVersion   int                      `json:"db_schema_version"`
	LiveSchemaVersion int                      `json:"live_schema_version"`
	Checks            []map[string]any         `json:"checks"`
	Procedure         []string                 `json:"procedure"`
	RecoveryTarget    RecoveryTarget           `json:"recovery_target"`
	ManifestSnapshot  recoveryManifestSnapshot `json:"manifest_snapshot,omitempty"`
	TokenConsumed     bool                     `json:"token_consumed,omitempty"`
	ExecutionStatus   string                   `json:"execution_status,omitempty"`
}

func validateRecoveryTarget(target RecoveryTarget, cfg config.Config, store storage.MultiBucketService) error {
	if store == nil {
		return fmt.Errorf("%w: live storage configuration is unavailable", ErrValidation)
	}
	if target.DBName == "" || target.ActiveBucket == "" || target.ArchiveBucket == "" {
		return fmt.Errorf("%w: target database and both target buckets are required", ErrValidation)
	}
	if target.DBName != strings.TrimSpace(target.DBName) ||
		target.ActiveBucket != strings.TrimSpace(target.ActiveBucket) ||
		target.ArchiveBucket != strings.TrimSpace(target.ArchiveBucket) {
		return fmt.Errorf("%w: recovery targets must not contain surrounding whitespace", ErrValidation)
	}
	if !validRecoveryIdentifier(target.DBName) || !validRecoveryBucket(target.ActiveBucket) || !validRecoveryBucket(target.ArchiveBucket) {
		return fmt.Errorf("%w: invalid recovery target name", ErrValidation)
	}
	if cfg.RecoveryTargetDBName == "" || cfg.RecoveryTargetActiveBucket == "" || cfg.RecoveryTargetArchiveBucket == "" {
		return fmt.Errorf("%w: dedicated recovery targets are not configured", ErrValidation)
	}
	if target.DBName != cfg.RecoveryTargetDBName ||
		target.ActiveBucket != cfg.RecoveryTargetActiveBucket ||
		target.ArchiveBucket != cfg.RecoveryTargetArchiveBucket {
		return fmt.Errorf("%w: recovery target does not match the configured dedicated target", ErrValidation)
	}
	liveDBName := strings.TrimSpace(cfg.DBName)
	if liveDBName == "" {
		return fmt.Errorf("%w: live database name is not configured", ErrValidation)
	}
	if strings.EqualFold(target.DBName, liveDBName) {
		return fmt.Errorf("%w: recovery target database must differ from the live database", ErrValidation)
	}
	if cfg.RecoveryDBHost == "" || cfg.RecoveryDBPort == "" || cfg.RecoveryDBUser == "" ||
		cfg.RecoveryDBPassword == "" || cfg.RecoveryDBSSLMode == "" {
		return fmt.Errorf("%w: dedicated recovery database credentials are not configured", ErrValidation)
	}
	if cfg.RecoveryDBUser == cfg.DBUser || cfg.RecoveryDBPassword == cfg.DBPassword {
		return fmt.Errorf("%w: recovery database credentials must be distinct from live credentials", ErrValidation)
	}
	if target.ActiveBucket == target.ArchiveBucket {
		return fmt.Errorf("%w: active and archive recovery buckets must differ", ErrValidation)
	}
	liveBuckets := []string{store.ActiveBucketName(), store.ArchiveBucketName(), store.BackupBucketName()}
	for _, liveBucket := range liveBuckets {
		if !validRecoveryBucket(liveBucket) {
			return fmt.Errorf("%w: live storage bucket configuration is unavailable", ErrValidation)
		}
	}
	for _, targetBucket := range []string{target.ActiveBucket, target.ArchiveBucket} {
		for _, liveBucket := range liveBuckets {
			if targetBucket == liveBucket {
				return fmt.Errorf("%w: recovery target bucket must differ from all live storage buckets", ErrValidation)
			}
		}
	}
	return nil
}

func validRecoveryIdentifier(value string) bool {
	if len(value) == 0 || len(value) > 63 {
		return false
	}
	for i, r := range value {
		if (r >= 'a' && r <= 'z') || r == '_' || (i > 0 && ((r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-')) {
			continue
		}
		return false
	}
	return true
}

func validRecoveryBucket(value string) bool {
	if len(value) < 3 || len(value) > 63 {
		return false
	}
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '.' {
			continue
		}
		return false
	}
	return value[0] != '-' && value[0] != '.' && value[len(value)-1] != '-' && value[len(value)-1] != '.'
}

func (s *RecoveryService) validateRecoveryBucketsEmpty(ctx context.Context, target RecoveryTarget) error {
	if s.targetStorage == nil {
		return fmt.Errorf("%w: dedicated recovery object-store credentials are not configured", ErrValidation)
	}
	for _, bucket := range []string{target.ActiveBucket, target.ArchiveBucket} {
		exists, err := s.targetStorage.BucketExists(ctx, bucket)
		if err != nil || !exists {
			return fmt.Errorf("%w: dedicated recovery bucket is unavailable", ErrValidation)
		}
		objects, err := s.targetStorage.ListBucketObjects(ctx, bucket, "")
		if err != nil {
			return fmt.Errorf("%w: dedicated recovery bucket cannot be verified", ErrValidation)
		}
		if len(objects) != 0 {
			return fmt.Errorf("%w: recovery target buckets must be empty", ErrValidation)
		}
	}
	return nil
}

func recoveryCLIValue(value string) bool {
	if value == "" || len(value) > 128 {
		return false
	}
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			continue
		}
		return false
	}
	return true
}

func buildRecoveryCLICommand(backupCode, planID, actorID string, target RecoveryTarget) (string, error) {
	for _, value := range []string{backupCode, planID, actorID, target.DBName, target.ActiveBucket, target.ArchiveBucket} {
		if !recoveryCLIValue(value) {
			return "", fmt.Errorf("%w: recovery command contains an invalid argument", ErrValidation)
		}
	}
	return fmt.Sprintf(
		"docker compose run --rm --entrypoint server backup-worker --restore-backup=%s --recovery-plan-id=%s --recovery-actor-id=%s --confirm-token-stdin --target-db=%s --target-active-bucket=%s --target-archive-bucket=%s",
		backupCode, planID, actorID, target.DBName, target.ActiveBucket, target.ArchiveBucket,
	), nil
}

func (s *RecoveryService) verifyRecoveryManifest(ctx context.Context, b *SystemBackup) (recoveryManifestSnapshot, error) {
	if b == nil || b.Status != "completed" || b.IntegrityStatus != "verified" || b.HMACStatus != "verified" {
		return recoveryManifestSnapshot{}, ErrIntegrityFailed
	}
	if b.ManifestObjectKey == nil || b.ManifestSHA256 == nil || b.RootSHA256 == nil {
		return recoveryManifestSnapshot{}, ErrIntegrityFailed
	}
	if !validBackupSigningKey(s.sysBkp.cfg.BackupSigningKey) {
		return recoveryManifestSnapshot{}, fmt.Errorf("%w: BACKUP_SIGNING_KEY is not configured with at least 32 bytes", ErrIntegrityFailed)
	}
	reader, err := s.storage.GetBucketObject(ctx, b.BackupBucket, *b.ManifestObjectKey)
	if err != nil {
		return recoveryManifestSnapshot{}, fmt.Errorf("%w: read backup manifest", ErrIntegrityFailed)
	}
	defer reader.Body.Close()
	const maxManifestBytes = 4 << 20
	manifestBytes, err := io.ReadAll(io.LimitReader(reader.Body, maxManifestBytes+1))
	if err != nil || len(manifestBytes) > maxManifestBytes {
		return recoveryManifestSnapshot{}, fmt.Errorf("%w: invalid backup manifest size", ErrIntegrityFailed)
	}
	manifestSHA := storage.SHA256Hex(manifestBytes)
	if !hmac.Equal([]byte(manifestSHA), []byte(*b.ManifestSHA256)) {
		return recoveryManifestSnapshot{}, fmt.Errorf("%w: backup manifest checksum changed", ErrIntegrityFailed)
	}
	var manifest BackupManifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return recoveryManifestSnapshot{}, fmt.Errorf("%w: invalid backup manifest", ErrIntegrityFailed)
	}
	if manifest.Status != "completed" || manifest.BackupID != b.ID || manifest.BackupCode != b.BackupCode ||
		manifest.RootSHA256 != *b.RootSHA256 || computeRootSHA256(manifest.Components) != manifest.RootSHA256 {
		return recoveryManifestSnapshot{}, fmt.Errorf("%w: backup manifest metadata mismatch", ErrIntegrityFailed)
	}
	signature, err := hex.DecodeString(manifest.ManifestHMAC)
	if err != nil {
		return recoveryManifestSnapshot{}, fmt.Errorf("%w: invalid backup manifest signature", ErrIntegrityFailed)
	}
	expectedSignature, err := hex.DecodeString(s.sysBkp.signRoot(b.ID, b.BackupCode, manifest.RootSHA256))
	if err != nil || !hmac.Equal(signature, expectedSignature) {
		return recoveryManifestSnapshot{}, fmt.Errorf("%w: backup manifest signature mismatch", ErrIntegrityFailed)
	}
	if !recoveryComponentsMatch(manifest.Components, b.Components) {
		return recoveryManifestSnapshot{}, fmt.Errorf("%w: backup manifest component metadata mismatch", ErrIntegrityFailed)
	}
	return recoveryManifestSnapshot{
		SHA256: manifestSHA,
		Root:   manifest.RootSHA256,
		HMAC:   manifest.ManifestHMAC,
	}, nil
}

func recoveryComponentsMatch(manifestComponents []BackupManifestComponent, components []SystemBackupComponent) bool {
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
		if !ok || component.ObjectKey != manifestComponent.ObjectKey ||
			component.SizeBytes != manifestComponent.SizeBytes || component.SHA256 != manifestComponent.SHA256 {
			return false
		}
		if component.ObjectCount != nil && *component.ObjectCount != manifestComponent.ObjectCount {
			return false
		}
	}
	return true
}

func (s *RecoveryService) RunPreflight(ctx context.Context, backupID, actorID, actorName string, target RecoveryTarget, ipAddr, reqID string) (*RecoveryPlan, error) {
	if err := s.ReconcileInterruptedExecutions(ctx); err != nil {
		return nil, err
	}
	if err := validateRecoveryTarget(target, s.cfg, s.storage); err != nil {
		return nil, err
	}
	if s.targetDBEmptyCheck == nil {
		return nil, fmt.Errorf("%w: recovery database validation is unavailable", ErrValidation)
	}
	if err := s.targetDBEmptyCheck(ctx, s.cfg, target.DBName); err != nil {
		return nil, err
	}
	if err := s.validateRecoveryBucketsEmpty(ctx, target); err != nil {
		return nil, err
	}
	if _, err := s.repo.GetSystemBackup(ctx, backupID); err != nil {
		return nil, err
	}

	// Re-verify full SHA-256 integrity across every component in RustFS.
	verified, err := s.sysBkp.VerifyBackupIntegrity(ctx, backupID, actorID, actorName, ipAddr, reqID)
	if err != nil {
		return nil, err
	}

	capSt, _ := s.capacity.Evaluate(ctx)
	liveSchemaVer := s.repo.GetDBSchemaVersion(ctx)

	var checks []map[string]any
	passed := true

	integrityOK := verified.Status == "completed" && verified.IntegrityStatus == "verified"
	if !integrityOK {
		passed = false
	}
	checks = append(checks, map[string]any{
		"name":   "component_sha256_integrity",
		"passed": integrityOK,
		"detail": fmt.Sprintf("status=%s, integrity=%s", verified.Status, verified.IntegrityStatus),
	})

	hmacOK := verified.HMACStatus == "verified"
	if !hmacOK {
		passed = false
	}
	checks = append(checks, map[string]any{
		"name":   "manifest_hmac_signature",
		"passed": hmacOK,
		"detail": fmt.Sprintf("hmac_status=%s", verified.HMACStatus),
	})

	manifestSnapshot, manifestErr := s.verifyRecoveryManifest(ctx, verified)
	manifestOK := manifestErr == nil
	if !manifestOK {
		passed = false
	}
	manifestDetail := "manifest checksum, component metadata, root digest, and HMAC verified"
	if manifestErr != nil {
		manifestDetail = manifestErr.Error()
	}
	checks = append(checks, map[string]any{
		"name":   "manifest_snapshot_and_signature",
		"passed": manifestOK,
		"detail": manifestDetail,
	})

	schemaCompatible := verified.DBSchemaVersion <= liveSchemaVer || liveSchemaVer == 0
	checks = append(checks, map[string]any{
		"name":   "schema_version_compatibility",
		"passed": schemaCompatible,
		"detail": fmt.Sprintf("backup_schema=%d, live_schema=%d", verified.DBSchemaVersion, liveSchemaVer),
	})
	if !schemaCompatible {
		passed = false
	}

	diskOK := true
	requiredBytes := verified.TotalSizeBytes*2 + (2 * bytesPerGB)
	diskDetail := "disk stats unavailable"
	if capSt != nil && capSt.HostDiskTotalBytes > 0 {
		diskOK = capSt.HostDiskFreeBytes >= requiredBytes
		diskDetail = fmt.Sprintf("free=%.2f GB, estimated_required=%.2f GB",
			float64(capSt.HostDiskFreeBytes)/float64(bytesPerGB),
			float64(requiredBytes)/float64(bytesPerGB))
	}
	if !diskOK {
		passed = false
	}
	checks = append(checks, map[string]any{
		"name":   "host_disk_headroom",
		"passed": diskOK,
		"detail": diskDetail,
	})

	tokBytes := make([]byte, 32)
	if _, err := rand.Read(tokBytes); err != nil {
		return nil, fmt.Errorf("generate recovery token: %w", err)
	}
	rawToken := hex.EncodeToString(tokBytes)
	tokenHash := storage.SHA256Hex([]byte(rawToken))

	status := "preflight_passed"
	planID := uuid.NewString()
	cliCmd, err := buildRecoveryCLICommand(verified.BackupCode, planID, actorID, target)
	if err != nil {
		return nil, err
	}
	if !passed {
		status = "preflight_failed"
		cliCmd = ""
		rawToken = ""
	}

	report := recoveryPreflightReport{
		Passed:            passed,
		BackupCode:        verified.BackupCode,
		BackupSource:      verified.Source,
		OriginalBackupAt:  verified.OriginalBackupAt,
		DBSchemaVersion:   verified.DBSchemaVersion,
		LiveSchemaVersion: liveSchemaVer,
		Checks:            checks,
		Procedure: []string{
			"1. Aktifkan Maintenance Mode dan hentikan trafik tulis aplikasi.",
			"2. Ambil Pre-Recovery Safety Snapshot (contingency rollback).",
			"3. Siapkan database dan dua bucket terisolasi yang tercantum pada recovery_target.",
			"4. Jalankan CLI; masukkan plan_token pada prompt stdin, bukan sebagai argumen shell.",
			"5. Lakukan smoke test kesehatan DB, RustFS, dan saldo ledger sebelum membuka trafik kembali.",
		},
		RecoveryTarget:   target,
		ManifestSnapshot: manifestSnapshot,
	}
	reportJSON, err := json.Marshal(report)
	if err != nil {
		return nil, fmt.Errorf("encode recovery preflight report: %w", err)
	}

	expiresAt := time.Now().UTC().Add(DefaultRecoveryPlanTTL)
	err = s.repo.DB().QueryRowContext(ctx, `
		INSERT INTO system_recovery_plans (
			id, backup_id, requested_by, plan_token_hash, status, preflight_report, cli_command, expires_at
		) VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7, $8)
		RETURNING id
	`, planID, backupID, actorID, tokenHash, status, reportJSON, cliCmd, expiresAt).Scan(&planID)
	if err != nil {
		return nil, fmt.Errorf("store recovery preflight plan: %w", err)
	}

	logStatus := "success"
	if !passed {
		logStatus = "failed"
	}
	s.repo.LogActivity(ctx, ActivityEntry{
		Category:    "system_recovery",
		Action:      "system_recovery.preflight",
		ActorUserID: actorID,
		ActorName:   actorName,
		ActorRole:   "super_admin",
		TargetType:  "system_backup",
		TargetID:    backupID,
		Status:      logStatus,
		Details:     map[string]any{"plan_id": planID, "backup_code": verified.BackupCode, "passed": passed},
		IPAddress:   ipAddr,
		RequestID:   reqID,
	})

	return &RecoveryPlan{
		ID:              planID,
		BackupID:        backupID,
		BackupCode:      verified.BackupCode,
		Status:          status,
		PlanToken:       rawToken,
		PreflightReport: json.RawMessage(reportJSON),
		CLICommand:      cliCmd,
		ExpiresAt:       expiresAt,
		CreatedAt:       time.Now().UTC(),
	}, nil
}

// ExecuteIsolatedRestore restores a verified backup's PostgreSQL custom dump and
// active/archive RustFS tar.gz snapshots into an explicitly specified target DB and buckets.
// Used for isolated staging/test restore drills and CLI maintenance recovery.
func (s *RecoveryService) ExecuteIsolatedRestore(ctx context.Context, backupCode, planID, actorID, confirmToken string, target RecoveryTarget) error {
	if strings.TrimSpace(backupCode) == "" || strings.TrimSpace(planID) == "" || strings.TrimSpace(actorID) == "" || strings.TrimSpace(confirmToken) == "" {
		return fmt.Errorf("%w: backup_code, recovery_plan_id, recovery_actor_id, and confirm_token are required", ErrValidation)
	}
	if err := validateRecoveryTarget(target, s.cfg, s.storage); err != nil {
		return err
	}
	b, err := s.repo.GetSystemBackupByCode(ctx, backupCode)
	if err != nil {
		return err
	}
	tokenHash := storage.SHA256Hex([]byte(confirmToken))
	var requestedBy, planStatus string
	var expiresAt time.Time
	var reportBytes []byte
	err = s.repo.DB().QueryRowContext(ctx, `
		SELECT requested_by::text, status, expires_at, preflight_report
		FROM system_recovery_plans
		WHERE id = $1::uuid AND backup_id = $2::uuid AND plan_token_hash = $3
	`, planID, b.ID, tokenHash).Scan(&requestedBy, &planStatus, &expiresAt, &reportBytes)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: invalid recovery confirm token", ErrForbidden)
	}
	if err != nil {
		return err
	}
	if requestedBy != actorID {
		return fmt.Errorf("%w: recovery plan belongs to a different actor", ErrForbidden)
	}
	if planStatus != "preflight_passed" || !time.Now().UTC().Before(expiresAt) {
		return fmt.Errorf("%w: recovery plan expired or already used", ErrSessionExpired)
	}
	var preflight recoveryPreflightReport
	if err := json.Unmarshal(reportBytes, &preflight); err != nil || !preflight.Passed ||
		preflight.RecoveryTarget != target || preflight.BackupCode != backupCode {
		return fmt.Errorf("%w: recovery plan binding does not match request", ErrForbidden)
	}

	// Re-verify all components, manifest checksum, root digest, and signature before consuming the token.
	verified, err := s.sysBkp.VerifyBackupIntegrity(ctx, b.ID, "", "cli_recovery", "", "")
	if err != nil || verified.IntegrityStatus != "verified" || verified.HMACStatus != "verified" || verified.Status != "completed" {
		return fmt.Errorf("%w: backup failed integrity check before restore", ErrIntegrityFailed)
	}
	currentSnapshot, err := s.verifyRecoveryManifest(ctx, verified)
	if err != nil || currentSnapshot != preflight.ManifestSnapshot {
		return fmt.Errorf("%w: backup manifest changed or failed validation after preflight", ErrIntegrityFailed)
	}
	if err := s.validateRecoveryBucketsEmpty(ctx, target); err != nil {
		return err
	}
	if s.targetDBEmptyCheck == nil {
		return fmt.Errorf("%w: recovery database validation is unavailable", ErrValidation)
	}
	if err := s.targetDBEmptyCheck(ctx, s.cfg, target.DBName); err != nil {
		return err
	}

	compByType := make(map[string]SystemBackupComponent)
	for _, c := range verified.Components {
		compByType[c.ComponentType] = c
	}
	var consumedPlanID string
	err = s.repo.DB().QueryRowContext(ctx, `
		UPDATE system_recovery_plans
		SET status = 'cancelled',
		    preflight_report = preflight_report || '{"token_consumed":true,"execution_status":"running"}'::jsonb
		WHERE id = $1::uuid AND backup_id = $2::uuid AND requested_by = $3::uuid
		  AND plan_token_hash = $4 AND status = 'preflight_passed' AND expires_at > now()
		RETURNING id
	`, planID, b.ID, actorID, tokenHash).Scan(&consumedPlanID)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: recovery token is expired, revoked, or already consumed", ErrSessionExpired)
	}
	if err != nil {
		return fmt.Errorf("consume recovery token: %w", err)
	}

	restoreErr := s.validateRecoveryBucketsEmpty(ctx, target)
	if restoreErr == nil {
		restoreErr = s.targetDBEmptyCheck(ctx, s.cfg, target.DBName)
	}
	if restoreErr == nil {
		restoreErr = s.restoreBackup(ctx, verified, compByType, target)
	}
	if restoreErr != nil {
		_, updateErr := s.repo.DB().ExecContext(ctx, `
			UPDATE system_recovery_plans
			SET status = 'preflight_failed',
			    executed_at = now(),
			    preflight_report = preflight_report || '{"execution_status":"failed"}'::jsonb
			WHERE id = $1::uuid AND status = 'cancelled'
		`, consumedPlanID)
		if updateErr != nil {
			return fmt.Errorf("recovery failed (%v) and token state update failed: %w", restoreErr, updateErr)
		}
		s.repo.LogActivity(ctx, ActivityEntry{
			Category: "system_recovery", Action: "system_recovery.failed", ActorUserID: actorID,
			ActorRole: "super_admin_cli", TargetType: "system_backup", TargetID: b.ID,
			Status: "failed", Details: map[string]any{"backup_code": backupCode, "target_db": target.DBName},
		})
		return restoreErr
	}
	res, err := s.repo.DB().ExecContext(ctx, `
		UPDATE system_recovery_plans
		SET status = 'executed', executed_at = now(),
		    preflight_report = preflight_report || '{"execution_status":"completed"}'::jsonb
		WHERE id = $1::uuid AND status = 'cancelled'
	`, consumedPlanID)
	if err != nil {
		return fmt.Errorf("mark recovery plan executed: %w", err)
	}
	if affected, _ := res.RowsAffected(); affected != 1 {
		return fmt.Errorf("recovery completed but recovery plan state was not updated")
	}
	s.repo.LogActivity(ctx, ActivityEntry{
		Category: "system_recovery", Action: "system_recovery.executed", ActorUserID: actorID,
		ActorRole: "super_admin_cli", TargetType: "system_backup", TargetID: b.ID,
		Status: "success", Details: map[string]any{
			"backup_code": backupCode, "target_db": target.DBName,
			"target_active_bucket": target.ActiveBucket, "target_archive_bucket": target.ArchiveBucket,
		},
	})
	return nil
}

func (s *RecoveryService) restoreBackup(ctx context.Context, verified *SystemBackup, compByType map[string]SystemBackupComponent, target RecoveryTarget) error {
	staged := make(map[string]string, 3)
	for _, componentType := range []string{"postgres", "rustfs_active", "rustfs_archive"} {
		component, ok := compByType[componentType]
		if !ok {
			return fmt.Errorf("%w: required component %s is missing", ErrIntegrityFailed, componentType)
		}
		path, err := s.stageVerifiedComponent(ctx, verified.BackupBucket, component)
		if err != nil {
			for _, stagedPath := range staged {
				_ = os.Remove(stagedPath)
			}
			return fmt.Errorf("stage %s: %w", componentType, err)
		}
		staged[componentType] = path
	}
	defer func() {
		for _, path := range staged {
			_ = os.Remove(path)
		}
	}()

	created := make([]restoreObjectRef, 0)
	fail := func(cause error) error {
		cleanupErr := s.cleanupRestoreObjects(created)
		if cleanupErr != nil {
			return errors.Join(cause, fmt.Errorf("cleanup partially restored objects: %w", cleanupErr))
		}
		return cause
	}
	restoreBucket := func(componentType, bucket string) error {
		component := compByType[componentType]
		keys, err := s.extractTarGzToBucket(ctx, staged[componentType], bucket, component.ObjectCount)
		for _, key := range keys {
			created = append(created, restoreObjectRef{bucket: bucket, key: key})
		}
		if err != nil {
			return fmt.Errorf("restore %s bucket: %w", componentType, err)
		}
		return nil
	}
	if err := restoreBucket("rustfs_active", target.ActiveBucket); err != nil {
		return fail(err)
	}
	if err := restoreBucket("rustfs_archive", target.ArchiveBucket); err != nil {
		return fail(err)
	}

	// Restore PostgreSQL last; the CLI uses a single transaction to avoid partial database state.
	pgPath := staged["postgres"]
	if s.pgRestore != nil {
		if err := s.pgRestore(ctx, pgPath, target.DBName); err != nil {
			return fail(err)
		}
	} else {
		if err := s.targetDBEmptyCheck(ctx, s.cfg, target.DBName); err != nil {
			return fail(err)
		}
		cmd := exec.CommandContext(ctx, "pg_restore",
			"--exit-on-error", "--single-transaction", "--no-owner", "--no-privileges",
			"-h", s.cfg.RecoveryDBHost, "-p", s.cfg.RecoveryDBPort, "-U", s.cfg.RecoveryDBUser, "-d", target.DBName,
			pgPath,
		)
		cmd.Env = append(os.Environ(), "PGPASSWORD="+s.cfg.RecoveryDBPassword, "PGSSLMODE="+s.cfg.RecoveryDBSSLMode)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			return fail(fmt.Errorf("pg_restore failed: %w (%s)", err, strings.TrimSpace(stderr.String())))
		}
	}
	return nil
}

func (s *RecoveryService) RevokePreflightPlan(ctx context.Context, planID, actorID, actorName, ipAddr, reqID string) error {
	res, err := s.repo.DB().ExecContext(ctx, `
		UPDATE system_recovery_plans
		SET status = 'cancelled'
		WHERE id = $1::uuid AND requested_by = $2::uuid
		  AND status = 'preflight_passed' AND expires_at > now()
	`, planID, actorID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected != 1 {
		return ErrSessionExpired
	}
	s.repo.LogActivity(ctx, ActivityEntry{
		Category: "system_recovery", Action: "system_recovery.preflight_revoked",
		ActorUserID: actorID, ActorName: actorName, ActorRole: "super_admin",
		TargetType: "recovery_plan", TargetID: planID, Status: "success",
		IPAddress: ipAddr, RequestID: reqID,
	})
	return nil
}

type restoreObjectRef struct {
	bucket string
	key    string
}

func (s *RecoveryService) stageVerifiedComponent(ctx context.Context, bucket string, component SystemBackupComponent) (string, error) {
	if component.SizeBytes < 0 || component.SizeBytes == int64(^uint64(0)>>1) || len(component.SHA256) != sha256.Size*2 {
		return "", fmt.Errorf("%w: invalid component metadata", ErrIntegrityFailed)
	}
	rd, err := s.storage.GetBucketObject(ctx, bucket, component.ObjectKey)
	if err != nil {
		return "", err
	}
	defer rd.Body.Close()

	tmpFile, err := os.CreateTemp("", "sf-restore-verified-*")
	if err != nil {
		return "", err
	}
	tmpPath := tmpFile.Name()
	removeOnError := true
	defer func() {
		if removeOnError {
			_ = os.Remove(tmpPath)
		}
	}()

	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmpFile, h), io.LimitReader(rd.Body, component.SizeBytes+1))
	if err != nil {
		_ = tmpFile.Close()
		return "", err
	}
	if n != component.SizeBytes || !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), component.SHA256) {
		_ = tmpFile.Close()
		return "", fmt.Errorf("%w: component %s changed after integrity verification", ErrIntegrityFailed, component.ComponentType)
	}
	if err := tmpFile.Close(); err != nil {
		return "", err
	}
	removeOnError = false
	return tmpPath, nil
}

func (s *RecoveryService) cleanupRestoreObjects(objects []restoreObjectRef) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var cleanupErr error
	for i := len(objects) - 1; i >= 0; i-- {
		object := objects[i]
		if err := s.targetStorage.RemoveBucketObject(ctx, object.bucket, object.key); err != nil && !errors.Is(err, storage.ErrNotFound) {
			cleanupErr = errors.Join(cleanupErr, fmt.Errorf("remove %s/%s: %w", object.bucket, object.key, err))
		}
	}
	return cleanupErr
}

func (s *RecoveryService) extractTarGzToBucket(ctx context.Context, srcPath, dstBucket string, expectedCount *int) ([]string, error) {
	srcFile, err := os.Open(srcPath)
	if err != nil {
		return nil, err
	}
	defer srcFile.Close()

	gz, err := gzip.NewReader(srcFile)
	if err != nil {
		return nil, err
	}
	defer gz.Close()

	var created []string
	seen := make(map[string]struct{})
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return created, err
		}
		if hdr.Typeflag != tar.TypeReg {
			return created, fmt.Errorf("unsupported tar entry type %d", hdr.Typeflag)
		}
		if hdr.Name == "" || strings.HasPrefix(hdr.Name, "/") || strings.Contains(hdr.Name, "\\") ||
			strings.ContainsRune(hdr.Name, '\x00') || strings.Contains(hdr.Name, "../") ||
			strings.HasPrefix(hdr.Name, "../") || strings.Contains(hdr.Name, "/..") {
			return created, fmt.Errorf("unsafe object path %q", hdr.Name)
		}
		if _, ok := seen[hdr.Name]; ok {
			return created, fmt.Errorf("duplicate object path %q", hdr.Name)
		}
		seen[hdr.Name] = struct{}{}
		if hdr.Size < 0 {
			return created, fmt.Errorf("invalid size for object %q", hdr.Name)
		}
		if err := s.targetStorage.PutBucketObject(ctx, dstBucket, hdr.Name, "application/octet-stream", io.LimitReader(tr, hdr.Size), hdr.Size, nil); err != nil {
			return created, err
		}
		created = append(created, hdr.Name)
	}
	if expectedCount != nil && len(created) != *expectedCount {
		return created, fmt.Errorf("restored %d objects, expected %d", len(created), *expectedCount)
	}
	return created, nil
}
