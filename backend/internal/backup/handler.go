package backup

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"social-finance/internal/auth"
	httpx "social-finance/internal/http"
	"social-finance/internal/storage"
)

type Handler struct {
	repo             *Repository
	storage          storage.MultiBucketService
	archiveWorker    *ArchiveWorker
	restoreSvc       *RestoreService
	capacitySvc      *CapacityService
	sysBackupSvc     *SystemBackupService
	importSvc        *ImportService
	recoverySvc      *RecoveryService
	tenantBkpSvc     *TenantBackupService
	tenantRestoreSvc *TenantRestoreService
	explorerSvc      *HistoricalExplorerService
	scopingCfg       *auth.ScopingConfig
}

func NewHandler(
	repo *Repository,
	store storage.MultiBucketService,
	archW *ArchiveWorker,
	restoreSvc *RestoreService,
	capSvc *CapacityService,
	sysBkp *SystemBackupService,
	impSvc *ImportService,
	recSvc *RecoveryService,
	scopingCfg *auth.ScopingConfig,
) *Handler {
	return &Handler{
		repo:          repo,
		storage:       store,
		archiveWorker: archW,
		restoreSvc:    restoreSvc,
		capacitySvc:   capSvc,
		sysBackupSvc:  sysBkp,
		importSvc:     impSvc,
		recoverySvc:   recSvc,
		scopingCfg:    scopingCfg,
	}
}

func (h *Handler) allowedScopeLists() (rtIDs, rwIDs []string) {
	if h.scopingCfg == nil {
		return []string{}, []string{}
	}
	return append([]string{}, h.scopingCfg.RTIDs...), append([]string{}, h.scopingCfg.RWIDs...)
}

func (h *Handler) resolveRTFilter(r *http.Request, ac *auth.AuthContext) (ownerScope, rtID string, allowedRTs, allowedRWs []string, err error) {
	if ac == nil {
		return "", "", nil, nil, ErrForbidden
	}
	if ac.SystemRole == auth.SystemRoleSuperAdmin {
		allowedRTs, allowedRWs = h.allowedScopeLists()
		qRT := strings.TrimSpace(r.URL.Query().Get("rt_id"))
		if qRT != "" {
			allowed, scopeErr := h.repo.IsRTInScope(r.Context(), qRT, allowedRTs, allowedRWs)
			if scopeErr != nil {
				return "", "", nil, nil, scopeErr
			}
			if !allowed {
				return "", "", nil, nil, ErrForbidden
			}
			return "", qRT, allowedRTs, allowedRWs, nil
		}
		return "", "", allowedRTs, allowedRWs, nil
	}
	// Non-SuperAdmin (Ketua RT): NEVER trust client rt_id; derive strictly from JWT!
	if ac.RTID == "" {
		return "", "", nil, nil, ErrForbidden
	}
	return "rt", ac.RTID, nil, nil, nil
}

func (h *Handler) hasFullTenantScope(ctx context.Context) (bool, error) {
	if h.scopingCfg == nil || (len(h.scopingCfg.RTIDs) == 0 && len(h.scopingCfg.RWIDs) == 0) {
		return false, nil
	}
	rows, err := h.repo.DB().QueryContext(ctx, `SELECT id::text, COALESCE(rw_id::text, '') FROM rts`)
	if err != nil {
		return false, err
	}
	rtCount := 0
	for rows.Next() {
		var rtID, rwID string
		if err := rows.Scan(&rtID, &rwID); err != nil {
			rows.Close()
			return false, err
		}
		rtCount++
		if !containsUUID(h.scopingCfg.RTIDs, rtID) && !containsUUID(h.scopingCfg.RWIDs, rwID) {
			rows.Close()
			return false, nil
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return false, err
	}
	rows.Close()

	rows, err = h.repo.DB().QueryContext(ctx, `SELECT id::text FROM rws`)
	if err != nil {
		return false, err
	}
	rwCount := 0
	for rows.Next() {
		var rwID string
		if err := rows.Scan(&rwID); err != nil {
			rows.Close()
			return false, err
		}
		rwCount++
		if !containsUUID(h.scopingCfg.RWIDs, rwID) {
			rows.Close()
			return false, nil
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return false, err
	}
	rows.Close()
	return rtCount > 0 && (rwCount == 0 || len(h.scopingCfg.RWIDs) > 0), nil
}

func (h *Handler) RequireFullTenantScope(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ac := auth.GetAuthContext(r)
		if ac == nil || ac.SystemRole != auth.SystemRoleSuperAdmin {
			writeBackupError(w, ErrForbidden)
			return
		}
		full, err := h.hasFullTenantScope(r.Context())
		if err != nil {
			httpx.ErrorJSON(w, http.StatusInternalServerError, "internal_error", "failed to validate administrative scope")
			return
		}
		if !full {
			writeBackupError(w, ErrForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeBackupError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		httpx.ErrorJSON(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, ErrForbidden):
		httpx.ErrorJSON(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, ErrValidation):
		httpx.ErrorJSON(w, http.StatusBadRequest, "validation_error", err.Error())
	case errors.Is(err, ErrCapacityFull):
		httpx.ErrorJSON(w, http.StatusConflict, "backup_capacity_full", err.Error())
	case errors.Is(err, ErrJobAlreadyRunning), errors.Is(err, ErrConflict), errors.Is(err, ErrDuplicateBackupID):
		httpx.ErrorJSON(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, ErrSessionExpired):
		httpx.ErrorJSON(w, http.StatusGone, "session_expired", err.Error())
	case errors.Is(err, ErrIntegrityFailed), errors.Is(err, ErrInvalidArchive):
		httpx.ErrorJSON(w, http.StatusUnprocessableEntity, "integrity_error", err.Error())
	default:
		httpx.ErrorJSON(w, http.StatusInternalServerError, "internal_error", "internal backup service error")
	}
}

func writeJSONResp(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writePaginated(w http.ResponseWriter, data any, page, perPage, total int) {
	totalPages := 0
	if perPage > 0 && total > 0 {
		totalPages = (total + perPage - 1) / perPage
	}
	writeJSONResp(w, http.StatusOK, map[string]any{
		"data": data,
		"pagination": map[string]any{
			"page":        page,
			"per_page":    perPage,
			"total":       total,
			"total_pages": totalPages,
		},
	})
}

func parsePageParams(r *http.Request) (int, int) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	perPage, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
	if perPage < 1 || perPage > 100 {
		perPage = 20
	}
	return page, perPage
}

func parseTimeParam(r *http.Request, name string) *time.Time {
	v := strings.TrimSpace(r.URL.Query().Get(name))
	if v == "" {
		return nil
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return &t
	}
	if t, err := time.Parse("2006-01-02", v); err == nil {
		return &t
	}
	return nil
}

func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		return strings.TrimSpace(strings.Split(xff, ",")[0])
	}
	return r.RemoteAddr
}

func (h *Handler) actorName(ctx context.Context, ac *auth.AuthContext) string {
	if ac == nil || ac.UserID == "" {
		return "System"
	}
	var name string
	if err := h.repo.DB().QueryRowContext(ctx, `SELECT full_name FROM users WHERE id = $1::uuid`, ac.UserID).Scan(&name); err == nil && name != "" {
		return name
	}
	return ac.UserID
}

// --- 1. Overview ---

func (h *Handler) GetOverview(w http.ResponseWriter, r *http.Request) {
	ac := auth.GetAuthContext(r)
	_, rtID, allowedRTs, allowedRWs, err := h.resolveRTFilter(r, ac)
	if err != nil {
		writeBackupError(w, err)
		return
	}

	allowSystem := false
	if ac.SystemRole == auth.SystemRoleSuperAdmin {
		allowSystem, err = h.hasFullTenantScope(r.Context())
		if err != nil {
			writeBackupError(w, err)
			return
		}
	}

	activeBytes, activeCount, archiveBytes, archiveCount, bytesSavedOpt, err := h.repo.GetStorageOverviewAggregatesScoped(r.Context(), rtID, allowedRTs, allowedRWs, allowSystem)
	if err != nil {
		writeBackupError(w, err)
		return
	}

	latestJob, bytesFreed, err := h.repo.GetArchiveJobSummaryScoped(r.Context(), rtID, allowedRTs, allowedRWs, allowSystem)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	rCfg, _ := h.repo.GetRetentionConfig(r.Context())

	var eligCount int
	var eligBytes int64
	if rCfg != nil {
		_, eligCount, eligBytes, _ = h.repo.PreviewEligibleFiles(r.Context(), rCfg, rtID, allowedRTs, allowedRWs, "", "", "", 1, 1)
	}

	resp := OverviewResponse{
		Scope:                    "rt",
		ActiveStorageBytes:       activeBytes,
		ActiveFilesCount:         activeCount,
		ArchiveStorageBytes:      archiveBytes,
		ArchiveFilesCount:        archiveCount,
		BytesFreedByArchive:      bytesFreed,
		BytesSavedByOptimization: bytesSavedOpt,
		EligibleForArchiveCount:  int64(eligCount),
		EligibleForArchiveBytes:  eligBytes,
		LatestArchiveJob:         latestJob,
		IsSameHostWarning:        true,
		SameHostWarningMessage:   "Bucket backup berada pada VPS dan disk yang sama dengan PostgreSQL & RustFS aktif. Ini bukan disaster recovery off-site independen — unduh salinan backup secara berkala ke penyimpanan eksternal.",
	}
	if rtID != "" {
		resp.RTID = &rtID
	}

	if ac.SystemRole == auth.SystemRoleSuperAdmin && allowSystem {
		resp.Scope = "global"
		genCount, impCount, bkpBytes, _ := h.repo.GetActiveBackupCountsAndBytes(r.Context())
		resp.BackupStorageBytes = &bkpBytes
		resp.GeneratedBackupCount = &genCount
		resp.ImportedBackupCount = &impCount
		if latestBkp, err := h.repo.GetLatestSuccessfulBackup(r.Context()); err == nil {
			resp.LatestSuccessfulBackup = latestBkp
		}
		if capSt, err := h.capacitySvc.Evaluate(r.Context()); err == nil {
			resp.CapacityStatus = capSt
		}
	}

	writeJSONResp(w, http.StatusOK, resp)
}

// --- 2. Retention Settings ---

func (h *Handler) GetRetentionConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.repo.GetRetentionConfig(r.Context())
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writeJSONResp(w, http.StatusOK, cfg)
}

func (h *Handler) UpdateRetentionConfig(w http.ResponseWriter, r *http.Request) {
	ac := auth.GetAuthContext(r)
	var req UpdateRetentionConfigRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpx.WriteValidationError(w, "invalid JSON payload", nil)
		return
	}
	if req.RetentionDays < 1 || req.RetentionDays > 3650 {
		httpx.WriteValidationError(w, "retention_days must be between 1 and 3650", nil)
		return
	}
	if req.SchedulerIntervalHours < 1 || req.SchedulerIntervalHours > 168 {
		httpx.WriteValidationError(w, "scheduler_interval_hours must be between 1 and 168", nil)
		return
	}
	if req.BatchSize < 1 || req.BatchSize > 500 {
		httpx.WriteValidationError(w, "batch_size must be between 1 and 500", nil)
		return
	}
	if req.ScheduleTimeWIB == "" {
		req.ScheduleTimeWIB = "02:00"
	}
	if _, err := time.Parse("15:04", req.ScheduleTimeWIB); err != nil {
		httpx.WriteValidationError(w, "schedule_time_wib must use HH:MM in 24-hour time", nil)
		return
	}

	updated, err := h.repo.UpdateRetentionConfig(r.Context(), req, ac.UserID)
	if err != nil {
		writeBackupError(w, err)
		return
	}

	h.repo.LogActivity(r.Context(), ActivityEntry{
		Category:    "settings",
		Action:      "retention.config.updated",
		ActorUserID: ac.UserID,
		ActorName:   h.actorName(r.Context(), ac),
		ActorRole:   "super_admin",
		TargetType:  "retention_config",
		TargetID:    updated.ID,
		Status:      "success",
		Details: map[string]any{
			"retention_days":           updated.RetentionDays,
			"scheduler_enabled":        updated.SchedulerEnabled,
			"scheduler_interval_hours": updated.SchedulerIntervalHours,
			"schedule_time_wib":        updated.ScheduleTimeWIB,
			"batch_size":               updated.BatchSize,
		},
		IPAddress: clientIP(r),
		RequestID: httpx.GetRequestID(r.Context()),
	})

	writeJSONResp(w, http.StatusOK, updated)
}

func (h *Handler) PreviewEligibleFiles(w http.ResponseWriter, r *http.Request) {
	ac := auth.GetAuthContext(r)
	_, rtID, allowedRTs, allowedRWs, err := h.resolveRTFilter(r, ac)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	cfg, err := h.repo.GetRetentionConfig(r.Context())
	if err != nil {
		writeBackupError(w, err)
		return
	}
	page, perPage := parsePageParams(r)
	mod := strings.TrimSpace(r.URL.Query().Get("module"))
	sub := strings.TrimSpace(r.URL.Query().Get("submenu"))
	cat := strings.TrimSpace(r.URL.Query().Get("category"))

	items, total, totalBytes, err := h.repo.PreviewEligibleFiles(r.Context(), cfg, rtID, allowedRTs, allowedRWs, mod, sub, cat, page, perPage)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	totalPages := 0
	if total > 0 {
		totalPages = (total + perPage - 1) / perPage
	}
	writeJSONResp(w, http.StatusOK, map[string]any{
		"data":                  items,
		"estimated_bytes_freed": totalBytes,
		"retention_days":        cfg.RetentionDays,
		"pagination": map[string]any{
			"page":        page,
			"per_page":    perPage,
			"total":       total,
			"total_pages": totalPages,
		},
	})
}

func (h *Handler) TriggerArchiveJob(w http.ResponseWriter, r *http.Request) {
	ac := auth.GetAuthContext(r)
	var req struct {
		DryRun    bool   `json:"dry_run"`
		ScopeRTID string `json:"rt_id"`
		RunSync   bool   `json:"run_sync"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if req.ScopeRTID != "" {
		if _, err := uuid.Parse(req.ScopeRTID); err != nil {
			httpx.WriteValidationError(w, "rt_id must be a valid UUID", nil)
			return
		}
	}
	if req.ScopeRTID != "" && h.scopingCfg != nil && !containsUUID(h.scopingCfg.RTIDs, req.ScopeRTID) {
		writeBackupError(w, ErrForbidden)
		return
	}

	idemKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	job, err := h.archiveWorker.QueueManualJob(r.Context(), ac.UserID, h.actorName(r.Context(), ac), req.ScopeRTID, idemKey, req.DryRun)
	if err != nil {
		writeBackupError(w, err)
		return
	}

	if req.RunSync {
		job, err = h.archiveWorker.RunJob(r.Context(), job.ID, "manual")
		if err != nil {
			writeBackupError(w, err)
			return
		}
		writeJSONResp(w, http.StatusOK, job)
		return
	}

	writeJSONResp(w, http.StatusAccepted, job)
}

func (h *Handler) ListArchiveJobs(w http.ResponseWriter, r *http.Request) {
	page, perPage := parsePageParams(r)
	jobs, total, err := h.repo.ListArchiveJobs(r.Context(), page, perPage)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writePaginated(w, jobs, page, perPage, total)
}

func (h *Handler) GetArchiveJob(w http.ResponseWriter, r *http.Request) {
	jobID := chi.URLParam(r, "jobId")
	job, err := h.repo.GetArchiveJob(r.Context(), jobID)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writeJSONResp(w, http.StatusOK, job)
}

// --- 3. Archive Storage Settings ---

func (h *Handler) GetArchiveStorageSettings(w http.ResponseWriter, r *http.Request) {
	ac := auth.GetAuthContext(r)
	ownerScope, rtID, allowedRTs, allowedRWs, err := h.resolveRTFilter(r, ac)
	if err != nil {
		writeBackupError(w, err)
		return
	}

	rCfg, err := h.repo.GetRetentionConfig(r.Context())
	if err != nil {
		writeBackupError(w, err)
		return
	}
	allowSystem := false
	if ac.SystemRole == auth.SystemRoleSuperAdmin {
		allowSystem, err = h.hasFullTenantScope(r.Context())
		if err != nil {
			writeBackupError(w, err)
			return
		}
	}

	_, _, archBytes, archCount, _, err := h.repo.GetStorageOverviewAggregatesScoped(r.Context(), rtID, allowedRTs, allowedRWs, allowSystem)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	tree, err := h.repo.GetArchiveTree(r.Context(), ArchiveFilter{
		OwnerScope: ownerScope, RTID: rtID, AllowedRTIDs: allowedRTs, AllowedRWIDs: allowedRWs,
	})
	if err != nil {
		writeBackupError(w, err)
		return
	}

	healthy := h.storage.Ping(r.Context()) == nil
	activeExists, _ := h.storage.BucketExists(r.Context(), h.storage.ActiveBucketName())
	archiveExists, _ := h.storage.BucketExists(r.Context(), h.storage.ArchiveBucketName())

	resp := ArchiveStorageSettingsResponse{
		ActiveBucket:             h.storage.ActiveBucketName(),
		ArchiveBucket:            h.storage.ArchiveBucketName(),
		StorageHealthy:           healthy,
		ActiveBucketExists:       activeExists,
		ArchiveBucketExists:      archiveExists,
		PermanentArchiveEnabled:  rCfg.PermanentArchiveEnabled,
		AutoDeleteArchive:        false,
		ArchiveTotalFiles:        archCount,
		ArchiveTotalBytes:        archBytes,
		ImageOptimizationEnabled: rCfg.ImageOptimizationEnabled,
		OptimizationProfiles: []map[string]any{
			{"category": "Profil Warga", "max_dimension": "800x800", "thumbnail": "400x400", "format": "JPEG q82 / PNG (alpha)"},
			{"category": "Pengumuman / Kegiatan / Banner", "max_dimension": "1600x1600", "thumbnail": "-", "format": "JPEG q82 / PNG (alpha)"},
			{"category": "Bukti Pembayaran RT & KAS RW", "max_dimension": "1600x1600", "thumbnail": "-", "format": "JPEG q85 / PNG (alpha)"},
			{"category": "Patroli / Paket / Buku Tamu / Notifikasi / Sampah", "max_dimension": "1280x1280", "thumbnail": "-", "format": "JPEG q80 / PNG (alpha)"},
		},
		ModuleBreakdown: tree,
	}

	if ac.SystemRole == auth.SystemRoleSuperAdmin {
		resp.BackupBucket = h.storage.BackupBucketName()
		bkpExists, _ := h.storage.BucketExists(r.Context(), h.storage.BackupBucketName())
		resp.BackupBucketExists = &bkpExists
	}

	writeJSONResp(w, http.StatusOK, resp)
}

// --- 4. File Archive Explorer & Read-Only Restore ---

func (h *Handler) GetArchiveTree(w http.ResponseWriter, r *http.Request) {
	ac := auth.GetAuthContext(r)
	ownerScope, rtID, allowedRTs, allowedRWs, err := h.resolveRTFilter(r, ac)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	tree, err := h.repo.GetArchiveTree(r.Context(), ArchiveFilter{
		OwnerScope: ownerScope, RTID: rtID, AllowedRTIDs: allowedRTs, AllowedRWIDs: allowedRWs,
	})
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writeJSONResp(w, http.StatusOK, map[string]any{"data": tree})
}

func (h *Handler) ListArchives(w http.ResponseWriter, r *http.Request) {
	ac := auth.GetAuthContext(r)
	ownerScope, rtID, allowedRTs, allowedRWs, err := h.resolveRTFilter(r, ac)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	page, perPage := parsePageParams(r)

	var minSize, maxSize *int64
	if v, err := strconv.ParseInt(r.URL.Query().Get("min_size"), 10, 64); err == nil && v >= 0 {
		minSize = &v
	}
	if v, err := strconv.ParseInt(r.URL.Query().Get("max_size"), 10, 64); err == nil && v >= 0 {
		maxSize = &v
	}

	items, total, err := h.repo.ListArchives(r.Context(), ArchiveFilter{
		OwnerScope:   ownerScope,
		RTID:         rtID,
		AllowedRTIDs: allowedRTs,
		AllowedRWIDs: allowedRWs,
		ModuleCode:   strings.TrimSpace(r.URL.Query().Get("module")),
		SubmenuCode:  strings.TrimSpace(r.URL.Query().Get("submenu")),
		Category:     strings.TrimSpace(r.URL.Query().Get("category")),
		Query:        strings.TrimSpace(r.URL.Query().Get("q")),
		UploadedFrom: parseTimeParam(r, "uploaded_from"),
		UploadedTo:   parseTimeParam(r, "uploaded_to"),
		ArchivedFrom: parseTimeParam(r, "archived_from"),
		ArchivedTo:   parseTimeParam(r, "archived_to"),
		MinSize:      minSize,
		MaxSize:      maxSize,
		Page:         page,
		PerPage:      perPage,
	})
	if err != nil {
		writeBackupError(w, err)
		return
	}
	for i := range items {
		h.enrichArchiveMetadata(r.Context(), &items[i])
	}
	writePaginated(w, items, page, perPage, total)
}

func isPreviewableMime(mime string) bool {
	m := strings.ToLower(strings.TrimSpace(mime))
	return strings.HasPrefix(m, "image/") || m == "application/pdf"
}

func (h *Handler) enrichArchiveMetadata(ctx context.Context, fa *FileArchive) {
	if fa == nil {
		return
	}
	fa.Previewable = isPreviewableMime(fa.MimeType)
	if fa.RTID != nil && *fa.RTID != "" {
		var rtName string
		if err := h.repo.DB().QueryRowContext(ctx, `SELECT name FROM rts WHERE id = $1::uuid`, *fa.RTID).Scan(&rtName); err == nil {
			fa.RTName = rtName
		}
	}
	if fa.EntityID == nil || strings.TrimSpace(*fa.EntityID) == "" {
		fa.TransactionRef = &ArchiveTransactionRef{Found: false, EntityType: fa.EntityType}
		return
	}
	ref := &ArchiveTransactionRef{Found: false, EntityType: fa.EntityType, EntityID: *fa.EntityID}
	switch strings.ToLower(strings.TrimSpace(fa.EntityType)) {
	case "payment", "payments":
		var amount, status string
		var refNo, notes sql.NullString
		var createdAt time.Time
		err := h.repo.DB().QueryRowContext(ctx, `
			SELECT amount::text, status, reference_no, notes, created_at
			FROM payments WHERE id = $1::uuid
		`, *fa.EntityID).Scan(&amount, &status, &refNo, &notes, &createdAt)
		if err == nil {
			ref.Found = true
			ref.Amount = amount
			ref.Status = status
			ref.ReferenceNo = refNo.String
			ref.Description = notes.String
			ref.OccurredAt = &createdAt
		}
	case "transaction", "transactions":
		var amount, status, desc string
		var refNo sql.NullString
		var occurredAt time.Time
		err := h.repo.DB().QueryRowContext(ctx, `
			SELECT amount::text, status, description, reference_no, occurred_at
			FROM transactions WHERE id = $1::uuid
		`, *fa.EntityID).Scan(&amount, &status, &desc, &refNo, &occurredAt)
		if err == nil {
			ref.Found = true
			ref.Amount = amount
			ref.Status = status
			ref.Description = desc
			ref.ReferenceNo = refNo.String
			ref.OccurredAt = &occurredAt
		}
	case "rw_transaction", "rw_transactions":
		var amount, status, desc string
		var refNo sql.NullString
		var occurredAt time.Time
		err := h.repo.DB().QueryRowContext(ctx, `
			SELECT amount::text, status, description, reference_no, occurred_at
			FROM rw_transactions WHERE id = $1::uuid
		`, *fa.EntityID).Scan(&amount, &status, &desc, &refNo, &occurredAt)
		if err == nil {
			ref.Found = true
			ref.Amount = amount
			ref.Status = status
			ref.Description = desc
			ref.ReferenceNo = refNo.String
			ref.OccurredAt = &occurredAt
		}
	}
	fa.TransactionRef = ref
}

func (h *Handler) GetArchiveDetail(w http.ResponseWriter, r *http.Request) {
	ac := auth.GetAuthContext(r)
	archiveID := chi.URLParam(r, "archiveId")
	fa, err := h.repo.GetArchiveByID(r.Context(), archiveID)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	if !h.restoreSvc.isArchiveAuthorized(ac, fa) {
		writeBackupError(w, ErrForbidden)
		return
	}
	h.enrichArchiveMetadata(r.Context(), fa)
	writeJSONResp(w, http.StatusOK, fa)
}

// StreamArchiveContent serves verified archived image/document content directly from
// Archive Storage (read-only) after enforcing RBAC and tenant ownership.
func (h *Handler) StreamArchiveContent(isDownload bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ac := auth.GetAuthContext(r)
		archiveID := chi.URLParam(r, "archiveId")
		fa, err := h.repo.GetArchiveByID(r.Context(), archiveID)
		if err != nil {
			writeBackupError(w, err)
			return
		}
		if !h.restoreSvc.isArchiveAuthorized(ac, fa) {
			writeBackupError(w, ErrForbidden)
			return
		}
		if fa.VerificationStatus != "verified" {
			writeBackupError(w, fmt.Errorf("%w: archive object is not verified (%s)", ErrIntegrityFailed, fa.VerificationStatus))
			return
		}

		rd, err := h.storage.GetBucketObject(r.Context(), fa.ArchiveBucket, fa.ArchiveObjectKey)
		if err != nil {
			writeBackupError(w, err)
			return
		}
		defer rd.Body.Close()

		data, err := io.ReadAll(io.LimitReader(rd.Body, 50<<20))
		if err != nil {
			writeBackupError(w, err)
			return
		}
		if len(data) == 0 {
			writeBackupError(w, fmt.Errorf("%w: archived object is empty", ErrIntegrityFailed))
			return
		}
		if fa.SHA256Checksum != "" && storage.SHA256Hex(data) != fa.SHA256Checksum {
			writeBackupError(w, fmt.Errorf("%w: archive checksum mismatch on read", ErrIntegrityFailed))
			return
		}

		ct := fa.MimeType
		if ct == "" {
			ct = rd.ContentType
		}
		if ct == "" {
			ct = "application/octet-stream"
		}
		disposition := "inline"
		action := "archive.previewed"
		if isDownload || strings.EqualFold(r.URL.Query().Get("download"), "true") {
			disposition = "attachment"
			action = "archive.downloaded"
		}
		safeName := strings.NewReplacer(`"`, "", "\r", "", "\n", "").Replace(fa.OriginalFilename)
		if safeName == "" {
			safeName = "archive-file"
		}

		rtID := ""
		if fa.RTID != nil {
			rtID = *fa.RTID
		}
		h.repo.LogActivity(r.Context(), ActivityEntry{
			Category:    "archive",
			Action:      action,
			ActorUserID: ac.UserID,
			ActorName:   h.actorName(r.Context(), ac),
			ActorRole:   string(ac.SystemRole),
			RTID:        rtID,
			TargetType:  "file_archive",
			TargetID:    fa.ID,
			Status:      "success",
			Details:     map[string]any{"original_filename": fa.OriginalFilename, "mime_type": ct, "size_bytes": len(data)},
			IPAddress:   clientIP(r),
			RequestID:   httpx.GetRequestID(r.Context()),
		})

		w.Header().Set("Content-Type", ct)
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`%s; filename="%s"`, disposition, safeName))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	}
}

func (h *Handler) CreateRestoreSession(w http.ResponseWriter, r *http.Request) {
	ac := auth.GetAuthContext(r)
	var req CreateRestoreRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpx.WriteValidationError(w, "invalid JSON payload", nil)
		return
	}
	idemKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	rs, err := h.restoreSvc.CreateRestoreSession(r.Context(), ac, req, idemKey, clientIP(r), httpx.GetRequestID(r.Context()))
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writeJSONResp(w, http.StatusCreated, rs)
}

func (h *Handler) ListRestoreSessions(w http.ResponseWriter, r *http.Request) {
	ac := auth.GetAuthContext(r)
	page, perPage := parsePageParams(r)
	items, total, err := h.restoreSvc.ListRestoreSessions(r.Context(), ac, page, perPage)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writePaginated(w, items, page, perPage, total)
}

func (h *Handler) GetRestoreSession(w http.ResponseWriter, r *http.Request) {
	ac := auth.GetAuthContext(r)
	sessionID := chi.URLParam(r, "sessionId")
	rs, err := h.restoreSvc.GetRestoreSession(r.Context(), ac, sessionID)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writeJSONResp(w, http.StatusOK, rs)
}

func (h *Handler) RevokeRestoreSession(w http.ResponseWriter, r *http.Request) {
	ac := auth.GetAuthContext(r)
	sessionID := chi.URLParam(r, "sessionId")
	if err := h.restoreSvc.RevokeRestoreSession(r.Context(), ac, sessionID, clientIP(r), httpx.GetRequestID(r.Context())); err != nil {
		writeBackupError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) StreamRestoredItem(isDownload bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ac := auth.GetAuthContext(r)
		sessionID := chi.URLParam(r, "sessionId")
		itemID := chi.URLParam(r, "itemId")
		fa, reader, err := h.restoreSvc.OpenRestoredItem(r.Context(), ac, sessionID, itemID, isDownload, clientIP(r), httpx.GetRequestID(r.Context()))
		if err != nil {
			writeBackupError(w, err)
			return
		}
		defer reader.Body.Close()

		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Archive-Access-Mode", "read-only")
		ct := fa.MimeType
		if ct == "" {
			ct = reader.ContentType
		}
		w.Header().Set("Content-Type", ct)
		safeName := sanitizeFilename(fa.OriginalFilename)
		if isDownload {
			w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, safeName))
		} else {
			w.Header().Set("Content-Security-Policy", "sandbox")
			w.Header().Set("Content-Disposition", fmt.Sprintf(`inline; filename="%s"`, safeName))
		}
		if reader.Size > 0 {
			w.Header().Set("Content-Length", strconv.FormatInt(reader.Size, 10))
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.Copy(w, reader.Body)
	}
}

// --- 5. System Backup & Capacity Config (SuperAdmin Only) ---

func (h *Handler) GetSystemBackupConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.repo.GetSystemBackupConfig(r.Context())
	if err != nil {
		writeBackupError(w, err)
		return
	}
	capSt, _ := h.capacitySvc.Evaluate(r.Context())
	writeJSONResp(w, http.StatusOK, map[string]any{
		"config":          cfg,
		"capacity_status": capSt,
	})
}

func (h *Handler) UpdateSystemBackupConfig(w http.ResponseWriter, r *http.Request) {
	ac := auth.GetAuthContext(r)
	var req UpdateSystemBackupConfigRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpx.WriteValidationError(w, "invalid JSON payload", nil)
		return
	}
	if req.AutoPruneEnabled {
		httpx.WriteValidationError(w, "auto_prune_enabled must remain false per policy", nil)
		return
	}
	if req.MaxBackupSets != nil && *req.MaxBackupSets < 1 {
		httpx.WriteValidationError(w, "max_backup_sets must be >= 1 or null for Unlimited", nil)
		return
	}
	if req.MaxBackupStorageGB != nil && *req.MaxBackupStorageGB < 1 {
		httpx.WriteValidationError(w, "max_backup_storage_gb must be >= 1 or null", nil)
		return
	}
	if req.WarningThresholdPercent < 50 || req.WarningThresholdPercent > 99 {
		httpx.WriteValidationError(w, "warning_threshold_percent must be between 50 and 99", nil)
		return
	}
	if req.MinFreeDiskGB < 1 {
		httpx.WriteValidationError(w, "min_free_disk_gb must be >= 1", nil)
		return
	}
	if req.ScheduleIntervalHours < 1 || req.ScheduleIntervalHours > 168 {
		req.ScheduleIntervalHours = 24
	}
	if req.ScheduleTimeWIB == "" {
		req.ScheduleTimeWIB = "03:00"
	}

	updated, err := h.repo.UpdateSystemBackupConfig(r.Context(), req, ac.UserID)
	if err != nil {
		writeBackupError(w, err)
		return
	}

	h.repo.LogActivity(r.Context(), ActivityEntry{
		Category:    "settings",
		Action:      "system_backup.config.updated",
		ActorUserID: ac.UserID,
		ActorName:   h.actorName(r.Context(), ac),
		ActorRole:   "super_admin",
		TargetType:  "system_backup_config",
		TargetID:    updated.ID,
		Status:      "success",
		Details: map[string]any{
			"max_backup_sets":           updated.MaxBackupSets,
			"max_backup_storage_gb":     updated.MaxBackupStorageGB,
			"warning_threshold_percent": updated.WarningThresholdPercent,
			"min_free_disk_gb":          updated.MinFreeDiskGB,
		},
		IPAddress: clientIP(r),
		RequestID: httpx.GetRequestID(r.Context()),
	})

	capSt, _ := h.capacitySvc.Evaluate(r.Context())
	writeJSONResp(w, http.StatusOK, map[string]any{
		"config":          updated,
		"capacity_status": capSt,
	})
}

func (h *Handler) ListSystemBackups(w http.ResponseWriter, r *http.Request) {
	page, perPage := parsePageParams(r)
	src := strings.TrimSpace(r.URL.Query().Get("source"))
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	integrity := strings.TrimSpace(r.URL.Query().Get("integrity_status"))
	items, total, err := h.repo.ListSystemBackups(r.Context(), src, status, integrity, page, perPage)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writePaginated(w, items, page, perPage, total)
}

func (h *Handler) CreateSystemBackup(w http.ResponseWriter, r *http.Request) {
	ac := auth.GetAuthContext(r)
	var req struct {
		RunSync bool `json:"run_sync"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		httpx.WriteValidationError(w, "invalid JSON payload", nil)
		return
	}
	if req.RunSync {
		writeBackupError(w, fmt.Errorf("%w: synchronous System Backup is unsupported; request an asynchronous backup", ErrValidation))
		return
	}
	idemKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	b, err := h.sysBackupSvc.QueueBackup(r.Context(), ac.UserID, h.actorName(r.Context(), ac), "manual", idemKey, clientIP(r), httpx.GetRequestID(r.Context()))
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writeJSONResp(w, http.StatusAccepted, b)
}

func (h *Handler) GetSystemBackupDetail(w http.ResponseWriter, r *http.Request) {
	b, err := h.repo.GetSystemBackup(r.Context(), chi.URLParam(r, "backupId"))
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writeJSONResp(w, http.StatusOK, b)
}

func (h *Handler) VerifySystemBackup(w http.ResponseWriter, r *http.Request) {
	ac := auth.GetAuthContext(r)
	b, err := h.sysBackupSvc.VerifyBackupIntegrity(r.Context(), chi.URLParam(r, "backupId"), ac.UserID, h.actorName(r.Context(), ac), clientIP(r), httpx.GetRequestID(r.Context()))
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writeJSONResp(w, http.StatusOK, b)
}

func (h *Handler) DownloadSystemBackup(w http.ResponseWriter, r *http.Request) {
	ac := auth.GetAuthContext(r)
	backupID := chi.URLParam(r, "backupId")
	target := strings.TrimSpace(r.URL.Query().Get("target"))
	if target == "" {
		target = "full"
	}

	// Lift server WriteTimeout for large streaming backup downloads.
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})

	headersWritten := false
	err := h.sysBackupSvc.StreamDownload(r.Context(), backupID, target, ac.UserID, h.actorName(r.Context(), ac), clientIP(r), httpx.GetRequestID(r.Context()), func(filename, contentType string) {
		headersWritten = true
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, sanitizeFilename(filename)))
		w.WriteHeader(http.StatusOK)
	}, w)
	if err != nil && !headersWritten {
		writeBackupError(w, err)
	}
}

func (h *Handler) DeleteSystemBackup(w http.ResponseWriter, r *http.Request) {
	ac := auth.GetAuthContext(r)
	backupID := chi.URLParam(r, "backupId")
	var req struct {
		ConfirmBackupCode string `json:"confirm_backup_code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpx.WriteValidationError(w, "confirm_backup_code is required", nil)
		return
	}
	if err := h.sysBackupSvc.DeleteServerBackup(r.Context(), backupID, req.ConfirmBackupCode, ac.UserID, h.actorName(r.Context(), ac), clientIP(r), httpx.GetRequestID(r.Context())); err != nil {
		writeBackupError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- 6. Import for Browsing (Tier 1 — SuperAdmin Only) ---

func (h *Handler) BrowseBackupSummary(w http.ResponseWriter, r *http.Request) {
	b, err := h.repo.GetSystemBackup(r.Context(), chi.URLParam(r, "backupId"))
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writeJSONResp(w, http.StatusOK, map[string]any{
		"backup_id":          b.ID,
		"backup_code":        b.BackupCode,
		"source":             b.Source,
		"original_backup_at": b.OriginalBackupAt,
		"imported_at":        b.ImportedAt,
		"db_schema_version":  b.DBSchemaVersion,
		"app_version":        b.AppVersion,
		"db_summary":         b.DBSummary,
		"manifest":           b.Manifest,
	})
}

func (h *Handler) BrowseBackupObjects(w http.ResponseWriter, r *http.Request) {
	page, perPage := parsePageParams(r)
	items, total, err := h.importSvc.BrowseObjectsIndex(
		r.Context(),
		chi.URLParam(r, "backupId"),
		strings.TrimSpace(r.URL.Query().Get("tier")),
		strings.TrimSpace(r.URL.Query().Get("module")),
		strings.TrimSpace(r.URL.Query().Get("q")),
		page, perPage,
	)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writePaginated(w, items, page, perPage, total)
}

func (h *Handler) InitImportSession(w http.ResponseWriter, r *http.Request) {
	ac := auth.GetAuthContext(r)
	var req InitImportRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpx.WriteValidationError(w, "invalid JSON payload", nil)
		return
	}
	sess, err := h.importSvc.InitImportSession(r.Context(), ac.UserID, h.actorName(r.Context(), ac), req, clientIP(r), httpx.GetRequestID(r.Context()))
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writeJSONResp(w, http.StatusCreated, sess)
}

func (h *Handler) UploadImportChunk(w http.ResponseWriter, r *http.Request) {
	sessionID := chi.URLParam(r, "uploadId")
	partNum, err := strconv.Atoi(chi.URLParam(r, "partNumber"))
	if err != nil {
		httpx.WriteValidationError(w, "invalid partNumber", nil)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, int64(MaxImportChunkBytes)+1024)
	expectedSHA := r.Header.Get("X-Chunk-SHA256")
	sess, err := h.importSvc.UploadChunk(r.Context(), sessionID, partNum, expectedSHA, r.Body)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writeJSONResp(w, http.StatusOK, sess)
}

func (h *Handler) CompleteImportSession(w http.ResponseWriter, r *http.Request) {
	ac := auth.GetAuthContext(r)
	sessionID := chi.URLParam(r, "uploadId")
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(5 * time.Minute))
	sess, err := h.importSvc.CompleteAndValidate(r.Context(), sessionID, ac.UserID, h.actorName(r.Context(), ac), clientIP(r), httpx.GetRequestID(r.Context()))
	if err != nil {
		writeBackupError(w, err)
		return
	}
	if sess.Status == "conflict" {
		writeJSONResp(w, http.StatusConflict, sess)
		return
	}
	if sess.Status == "failed" {
		writeJSONResp(w, http.StatusUnprocessableEntity, sess)
		return
	}
	writeJSONResp(w, http.StatusOK, sess)
}

func (h *Handler) ResolveImportConflict(w http.ResponseWriter, r *http.Request) {
	ac := auth.GetAuthContext(r)
	sessionID := chi.URLParam(r, "uploadId")
	var req ResolveImportConflictRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpx.WriteValidationError(w, "invalid JSON payload", nil)
		return
	}
	sess, err := h.importSvc.ResolveConflict(r.Context(), sessionID, req.Action, ac.UserID, h.actorName(r.Context(), ac), clientIP(r), httpx.GetRequestID(r.Context()))
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writeJSONResp(w, http.StatusOK, sess)
}

func (h *Handler) GetImportSession(w http.ResponseWriter, r *http.Request) {
	sess, err := h.importSvc.GetImportSession(r.Context(), chi.URLParam(r, "uploadId"))
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writeJSONResp(w, http.StatusOK, sess)
}

func (h *Handler) ListImportSessions(w http.ResponseWriter, r *http.Request) {
	page, perPage := parsePageParams(r)
	items, total, err := h.importSvc.ListImportSessions(r.Context(), page, perPage)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writePaginated(w, items, page, perPage, total)
}

func (h *Handler) AbortImportSession(w http.ResponseWriter, r *http.Request) {
	ac := auth.GetAuthContext(r)
	if err := h.importSvc.AbortImportSession(r.Context(), chi.URLParam(r, "uploadId"), ac.UserID, h.actorName(r.Context(), ac)); err != nil {
		writeBackupError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- 7. Recovery Preflight (SuperAdmin Only) ---

func (h *Handler) RecoveryPreflight(w http.ResponseWriter, r *http.Request) {
	ac := auth.GetAuthContext(r)
	var req RecoveryPreflightRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil ||
		strings.TrimSpace(req.BackupID) == "" || strings.TrimSpace(req.TargetDBName) == "" ||
		strings.TrimSpace(req.TargetActiveBucket) == "" || strings.TrimSpace(req.TargetArchiveBucket) == "" {
		httpx.WriteValidationError(w, "backup_id and isolated recovery target names are required", nil)
		return
	}
	plan, err := h.recoverySvc.RunPreflight(
		r.Context(), req.BackupID, ac.UserID, h.actorName(r.Context(), ac),
		RecoveryTarget{
			DBName:        req.TargetDBName,
			ActiveBucket:  req.TargetActiveBucket,
			ArchiveBucket: req.TargetArchiveBucket,
		},
		clientIP(r), httpx.GetRequestID(r.Context()),
	)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writeJSONResp(w, http.StatusOK, plan)
}

func (h *Handler) RevokeRecoveryPreflight(w http.ResponseWriter, r *http.Request) {
	ac := auth.GetAuthContext(r)
	if err := h.recoverySvc.RevokePreflightPlan(
		r.Context(), chi.URLParam(r, "planId"), ac.UserID, h.actorName(r.Context(), ac),
		clientIP(r), httpx.GetRequestID(r.Context()),
	); err != nil {
		writeBackupError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- 8. Activity Log ---

func (h *Handler) ListActivityLogs(w http.ResponseWriter, r *http.Request) {
	ac := auth.GetAuthContext(r)
	_, rtID, allowedRTs, allowedRWs, err := h.resolveRTFilter(r, ac)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	page, perPage := parsePageParams(r)
	items, total, err := h.repo.ListActivityLogs(r.Context(), ActivityFilter{
		RTID:         rtID,
		AllowedRTIDs: allowedRTs,
		AllowedRWIDs: allowedRWs,
		IsSuperAdmin: ac.SystemRole == auth.SystemRoleSuperAdmin,
		Category:     strings.TrimSpace(r.URL.Query().Get("category")),
		Status:       strings.TrimSpace(r.URL.Query().Get("status")),
		Query:        strings.TrimSpace(r.URL.Query().Get("q")),
		From:         parseTimeParam(r, "from"),
		To:           parseTimeParam(r, "to"),
		Page:         page,
		PerPage:      perPage,
	})
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writePaginated(w, items, page, perPage, total)
}
