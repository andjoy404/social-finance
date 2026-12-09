package backup

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"social-finance/internal/auth"
	httpx "social-finance/internal/http"
)

// SetTenantServices attaches the Tenant Backup & Restore engines to Handler
// without breaking existing NewHandler callers.
func (h *Handler) SetTenantServices(tb *TenantBackupService, tr *TenantRestoreService) {
	h.tenantBkpSvc = tb
	h.tenantRestoreSvc = tr
}

// resolveTenantBackupActor enforces strict server-side RBAC:
//   - SuperAdmin: returns isSuperAdmin=true, allowedRTs/allowedRWs from scopingCfg.
//   - Ketua RT: verifies ACTIVE membership in user_rt_memberships (position='ketua', is_active=true)
//     for JWT user_id + JWT rt_id. NEVER trusts client-supplied rt_id.
//   - Any other role, revoked membership, or non-ketua user: returns ErrForbidden.
func (h *Handler) resolveTenantBackupActor(ctx context.Context, ac *auth.AuthContext) (isSuperAdmin bool, verifiedRTID string, actorRole string, err error) {
	if ac == nil || ac.UserID == "" {
		return false, "", "", ErrForbidden
	}
	if ac.SystemRole == auth.SystemRoleSuperAdmin {
		return true, "", string(auth.SystemRoleSuperAdmin), nil
	}
	if ac.RTID == "" {
		return false, "", "", ErrForbidden
	}
	// Verify live active Ketua RT membership directly in PostgreSQL (catches revoked/demoted memberships immediately).
	var isActiveKetua bool
	err = h.repo.DB().QueryRowContext(ctx, `
		SELECT EXISTS(
			SELECT 1
			FROM user_rt_memberships
			WHERE user_id = $1::uuid
			  AND rt_id = $2::uuid
			  AND jabatan = 'ketua'
			  AND is_active = true
		)
	`, ac.UserID, ac.RTID).Scan(&isActiveKetua)
	if err != nil {
		return false, "", "", err
	}
	if !isActiveKetua {
		return false, "", "", ErrForbidden
	}
	return false, ac.RTID, "ketua", nil
}

// ListTenantBackupRTs returns the list of RTs selectable by SuperAdmin (and own RT for Ketua RT).
func (h *Handler) ListTenantBackupRTs(w http.ResponseWriter, r *http.Request) {
	ac := auth.GetAuthContext(r)
	isSuper, verifiedRTID, _, err := h.resolveTenantBackupActor(r.Context(), ac)
	if err != nil {
		writeBackupError(w, err)
		return
	}

	type rtOption struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	var opts []rtOption
	if !isSuper {
		var opt rtOption
		if err := h.repo.DB().QueryRowContext(r.Context(), `SELECT id::text, name FROM rts WHERE id = $1::uuid`, verifiedRTID).Scan(&opt.ID, &opt.Name); err != nil {
			writeBackupError(w, err)
			return
		}
		opts = append(opts, opt)
	} else {
		rows, err := h.repo.DB().QueryContext(r.Context(), `SELECT id::text, name FROM rts WHERE is_active = true ORDER BY name ASC`)
		if err != nil {
			writeBackupError(w, err)
			return
		}
		defer rows.Close()
		allowedRTs, allowedRWs := h.allowedScopeLists()
		for rows.Next() {
			var opt rtOption
			if err := rows.Scan(&opt.ID, &opt.Name); err != nil {
				writeBackupError(w, err)
				return
			}
			if h.scopingCfg != nil {
				ok, sErr := h.repo.IsRTInScope(r.Context(), opt.ID, allowedRTs, allowedRWs)
				if sErr != nil || !ok {
					continue
				}
			}
			opts = append(opts, opt)
		}
	}
	writeJSONResp(w, http.StatusOK, map[string]any{"data": opts})
}

// ListTenantBackups lists tenant backups:
//   - Ketua RT: strictly own RT (rejects any attempt to query another rt_id with 403).
//   - SuperAdmin: all RTs in scope, with optional rt_id, status, date_from, date_to filters.
func (h *Handler) ListTenantBackups(w http.ResponseWriter, r *http.Request) {
	if h.tenantBkpSvc == nil {
		writeBackupError(w, fmt.Errorf("%w: tenant backup service unavailable", ErrConflict))
		return
	}
	ac := auth.GetAuthContext(r)
	isSuper, verifiedRTID, _, err := h.resolveTenantBackupActor(r.Context(), ac)
	if err != nil {
		writeBackupError(w, err)
		return
	}

	qRT := strings.TrimSpace(r.URL.Query().Get("rt_id"))
	targetRT := verifiedRTID
	if !isSuper {
		// Anti-IDOR: if Ketua RT supplies a different rt_id, reject with 403.
		if qRT != "" && qRT != verifiedRTID {
			writeBackupError(w, ErrForbidden)
			return
		}
	} else {
		targetRT = qRT
		if targetRT != "" {
			if _, err := uuid.Parse(targetRT); err != nil {
				writeBackupError(w, fmt.Errorf("%w: invalid rt_id", ErrValidation))
				return
			}
		}
	}

	statusFilter := strings.TrimSpace(r.URL.Query().Get("status"))
	dateFrom := strings.TrimSpace(r.URL.Query().Get("date_from"))
	dateTo := strings.TrimSpace(r.URL.Query().Get("date_to"))
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	perPage, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
	if page < 1 {
		page = 1
	}
	if perPage < 1 || perPage > 100 {
		perPage = 20
	}

	items, total, err := h.tenantBkpSvc.ListTenantBackups(r.Context(), targetRT, statusFilter, dateFrom, dateTo, page, perPage)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	totalPages := (total + perPage - 1) / perPage
	writeJSONResp(w, http.StatusOK, map[string]any{
		"data": items,
		"pagination": map[string]any{
			"page":        page,
			"per_page":    perPage,
			"total":       total,
			"total_pages": totalPages,
		},
	})
}

// CreateTenantBackup queues a new RT-isolated backup.
//   - Ketua RT: always uses verified JWT RT; rejects any mismatched rt_id in body with 403.
//   - SuperAdmin: MUST explicitly provide rt_id in request body.
func (h *Handler) CreateTenantBackup(w http.ResponseWriter, r *http.Request) {
	if h.tenantBkpSvc == nil {
		writeBackupError(w, fmt.Errorf("%w: tenant backup service unavailable", ErrConflict))
		return
	}
	ac := auth.GetAuthContext(r)
	isSuper, verifiedRTID, actorRole, err := h.resolveTenantBackupActor(r.Context(), ac)
	if err != nil {
		writeBackupError(w, err)
		return
	}

	var req struct {
		RTID string `json:"rt_id"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	reqRT := strings.TrimSpace(req.RTID)

	targetRT := verifiedRTID
	if !isSuper {
		if reqRT != "" && reqRT != verifiedRTID {
			writeBackupError(w, ErrForbidden)
			return
		}
	} else {
		if reqRT == "" {
			writeBackupError(w, fmt.Errorf("%w: SuperAdmin must explicitly select target rt_id", ErrValidation))
			return
		}
		if _, err := uuid.Parse(reqRT); err != nil {
			writeBackupError(w, fmt.Errorf("%w: invalid rt_id", ErrValidation))
			return
		}
		if h.scopingCfg != nil {
			allowedRTs, allowedRWs := h.allowedScopeLists()
			ok, sErr := h.repo.IsRTInScope(r.Context(), reqRT, allowedRTs, allowedRWs)
			if sErr != nil || !ok {
				writeBackupError(w, ErrForbidden)
				return
			}
		}
		targetRT = reqRT
	}

	idemKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	bkp, err := h.tenantBkpSvc.QueueTenantBackup(r.Context(), targetRT, ac.UserID, "", actorRole, "manual", idemKey, clientIP(r), httpx.GetRequestID(r.Context()))
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writeJSONResp(w, http.StatusCreated, bkp)
}

// GetTenantBackupDetail returns a single tenant backup with strict tenant ownership check.
func (h *Handler) GetTenantBackupDetail(w http.ResponseWriter, r *http.Request) {
	if h.tenantBkpSvc == nil {
		writeBackupError(w, fmt.Errorf("%w: tenant backup service unavailable", ErrConflict))
		return
	}
	ac := auth.GetAuthContext(r)
	isSuper, verifiedRTID, _, err := h.resolveTenantBackupActor(r.Context(), ac)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	backupID := chi.URLParam(r, "backupId")
	if _, err := uuid.Parse(backupID); err != nil {
		writeBackupError(w, fmt.Errorf("%w: invalid backupId", ErrValidation))
		return
	}
	bkp, err := h.tenantBkpSvc.GetTenantBackup(r.Context(), backupID)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	if !isSuper && bkp.RTID != verifiedRTID {
		writeBackupError(w, ErrForbidden)
		return
	}
	writeJSONResp(w, http.StatusOK, bkp)
}

// DeleteTenantBackup safely removes a single RT backup and its backup-bucket artifacts
// after strict server-side RBAC, RT ownership, and active-process validation.
func (h *Handler) DeleteTenantBackup(w http.ResponseWriter, r *http.Request) {
	if h.tenantBkpSvc == nil {
		writeBackupError(w, fmt.Errorf("%w: tenant backup service unavailable", ErrConflict))
		return
	}
	ac := auth.GetAuthContext(r)
	isSuper, verifiedRTID, actorRole, err := h.resolveTenantBackupActor(r.Context(), ac)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	backupID := chi.URLParam(r, "backupId")
	if _, err := uuid.Parse(backupID); err != nil {
		writeBackupError(w, fmt.Errorf("%w: invalid backupId", ErrValidation))
		return
	}
	bkp, err := h.tenantBkpSvc.GetTenantBackupIncludingDeleted(r.Context(), backupID)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	if !isSuper && bkp.RTID != verifiedRTID {
		writeBackupError(w, ErrForbidden)
		return
	}
	if isSuper && h.scopingCfg != nil {
		allowedRTs, allowedRWs := h.allowedScopeLists()
		ok, sErr := h.repo.IsRTInScope(r.Context(), bkp.RTID, allowedRTs, allowedRWs)
		if sErr != nil || !ok {
			writeBackupError(w, ErrForbidden)
			return
		}
	}

	res, err := h.tenantBkpSvc.DeleteTenantBackup(r.Context(), backupID, ac.UserID, "", actorRole, clientIP(r), httpx.GetRequestID(r.Context()))
	if err != nil {
		writeBackupError(w, err)
		return
	}
	if res.Status == "deleting" {
		writeJSONResp(w, http.StatusAccepted, res)
		return
	}
	writeJSONResp(w, http.StatusOK, res)
}

// VerifyTenantBackup verifies integrity of a tenant backup (delegates to worker if API lacks backup-bucket access).
func (h *Handler) VerifyTenantBackup(w http.ResponseWriter, r *http.Request) {
	if h.tenantBkpSvc == nil {
		writeBackupError(w, fmt.Errorf("%w: tenant backup service unavailable", ErrConflict))
		return
	}
	ac := auth.GetAuthContext(r)
	isSuper, verifiedRTID, actorRole, err := h.resolveTenantBackupActor(r.Context(), ac)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	backupID := chi.URLParam(r, "backupId")
	if _, err := uuid.Parse(backupID); err != nil {
		writeBackupError(w, fmt.Errorf("%w: invalid backupId", ErrValidation))
		return
	}
	bkp, err := h.tenantBkpSvc.GetTenantBackup(r.Context(), backupID)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	if !isSuper && bkp.RTID != verifiedRTID {
		writeBackupError(w, ErrForbidden)
		return
	}
	updated, err := h.tenantBkpSvc.VerifyTenantBackup(r.Context(), backupID, ac.UserID, "", actorRole, clientIP(r), httpx.GetRequestID(r.Context()))
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writeJSONResp(w, http.StatusOK, updated)
}

// RequestTenantRestore queues an isolated RT restore journal after explicit confirmation and ownership check.
func (h *Handler) RequestTenantRestore(w http.ResponseWriter, r *http.Request) {
	if h.tenantRestoreSvc == nil || h.tenantBkpSvc == nil {
		writeBackupError(w, fmt.Errorf("%w: tenant restore service unavailable", ErrConflict))
		return
	}
	ac := auth.GetAuthContext(r)
	isSuper, verifiedRTID, actorRole, err := h.resolveTenantBackupActor(r.Context(), ac)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	backupID := chi.URLParam(r, "backupId")
	if _, err := uuid.Parse(backupID); err != nil {
		writeBackupError(w, fmt.Errorf("%w: invalid backupId", ErrValidation))
		return
	}

	var req struct {
		RTID    string `json:"rt_id"`
		Confirm bool   `json:"confirm"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !req.Confirm {
		writeBackupError(w, fmt.Errorf("%w: explicit confirmation (confirm=true) is required for tenant restore", ErrValidation))
		return
	}

	bkp, err := h.tenantBkpSvc.GetTenantBackup(r.Context(), backupID)
	if err != nil {
		writeBackupError(w, err)
		return
	}

	targetRT := verifiedRTID
	if !isSuper {
		if req.RTID != "" && req.RTID != verifiedRTID {
			writeBackupError(w, ErrForbidden)
			return
		}
		if bkp.RTID != verifiedRTID {
			writeBackupError(w, ErrForbidden)
			return
		}
	} else {
		if strings.TrimSpace(req.RTID) == "" {
			writeBackupError(w, fmt.Errorf("%w: SuperAdmin must explicitly confirm target rt_id", ErrValidation))
			return
		}
		if req.RTID != bkp.RTID {
			writeBackupError(w, fmt.Errorf("%w: target rt_id does not match backup tenant ownership", ErrForbidden))
			return
		}
		targetRT = req.RTID
	}

	journal, err := h.tenantRestoreSvc.RequestTenantRestore(r.Context(), backupID, targetRT, ac.UserID, "", actorRole, clientIP(r), httpx.GetRequestID(r.Context()))
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writeJSONResp(w, http.StatusAccepted, journal)
}

// ListTenantRestoreJournals lists restore journals scoped strictly by RBAC.
func (h *Handler) ListTenantRestoreJournals(w http.ResponseWriter, r *http.Request) {
	if h.tenantRestoreSvc == nil {
		writeBackupError(w, fmt.Errorf("%w: tenant restore service unavailable", ErrConflict))
		return
	}
	ac := auth.GetAuthContext(r)
	isSuper, verifiedRTID, _, err := h.resolveTenantBackupActor(r.Context(), ac)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	qRT := strings.TrimSpace(r.URL.Query().Get("rt_id"))
	targetRT := verifiedRTID
	if !isSuper {
		if qRT != "" && qRT != verifiedRTID {
			writeBackupError(w, ErrForbidden)
			return
		}
	} else {
		targetRT = qRT
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	perPage, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
	if page < 1 {
		page = 1
	}
	if perPage < 1 || perPage > 100 {
		perPage = 20
	}
	items, total, err := h.tenantRestoreSvc.ListRestoreJournals(r.Context(), targetRT, page, perPage)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writeJSONResp(w, http.StatusOK, map[string]any{
		"data": items,
		"pagination": map[string]any{
			"page":        page,
			"per_page":    perPage,
			"total":       total,
			"total_pages": (total + perPage - 1) / perPage,
		},
	})
}

// GetTenantRestoreJournal returns one restore journal with strict tenant ownership check.
func (h *Handler) GetTenantRestoreJournal(w http.ResponseWriter, r *http.Request) {
	if h.tenantRestoreSvc == nil {
		writeBackupError(w, fmt.Errorf("%w: tenant restore service unavailable", ErrConflict))
		return
	}
	ac := auth.GetAuthContext(r)
	isSuper, verifiedRTID, _, err := h.resolveTenantBackupActor(r.Context(), ac)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	journalID := chi.URLParam(r, "journalId")
	if _, err := uuid.Parse(journalID); err != nil {
		writeBackupError(w, fmt.Errorf("%w: invalid journalId", ErrValidation))
		return
	}
	j, err := h.tenantRestoreSvc.GetRestoreJournal(r.Context(), journalID)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	if !isSuper && j.RTID != verifiedRTID {
		writeBackupError(w, ErrForbidden)
		return
	}
	writeJSONResp(w, http.StatusOK, j)
}

// RetryTenantRestore queues an eligible restore journal for asynchronous non-destructive
// Historical Explorer indexing by backup-worker (sf-api never accesses backupBucket or writes
// to archiveBucket). Legacy 'needs_recovery' journals require explicit
// {"acknowledge_legacy_recovery": true} after forensic review.
func (h *Handler) RetryTenantRestore(w http.ResponseWriter, r *http.Request) {
	if h.tenantRestoreSvc == nil {
		writeBackupError(w, fmt.Errorf("%w: tenant restore service unavailable", ErrConflict))
		return
	}
	ac := auth.GetAuthContext(r)
	isSuper, verifiedRTID, actorRole, err := h.resolveTenantBackupActor(r.Context(), ac)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	journalID := chi.URLParam(r, "journalId")
	if _, err := uuid.Parse(journalID); err != nil {
		writeBackupError(w, fmt.Errorf("%w: invalid journalId", ErrValidation))
		return
	}
	var req struct {
		AcknowledgeLegacyRecovery bool `json:"acknowledge_legacy_recovery"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	j, err := h.tenantRestoreSvc.GetRestoreJournal(r.Context(), journalID)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	targetRT := verifiedRTID
	if !isSuper {
		if j.RTID != verifiedRTID {
			h.repo.LogActivity(r.Context(), ActivityEntry{
				Category:    "tenant_restore",
				Action:      "tenant_restore.unauthorized_access",
				ActorUserID: ac.UserID,
				ActorRole:   actorRole,
				RTID:        j.RTID,
				TargetType:  "tenant_restore_journal",
				TargetID:    journalID,
				Status:      "denied",
				IPAddress:   clientIP(r),
				RequestID:   httpx.GetRequestID(r.Context()),
			})
			writeBackupError(w, ErrForbidden)
			return
		}
	} else {
		targetRT = j.RTID
	}
	queued, err := h.tenantRestoreSvc.QueueRetryTenantRestore(
		r.Context(), journalID, targetRT, ac.UserID, "", actorRole, clientIP(r), httpx.GetRequestID(r.Context()),
		req.AcknowledgeLegacyRecovery,
	)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writeJSONResp(w, http.StatusAccepted, queued)
}

// GetTenantOwnershipRegistry returns the read-only table ownership & dependency registry (SuperAdmin only).
func (h *Handler) GetTenantOwnershipRegistry(w http.ResponseWriter, r *http.Request) {
	writeJSONResp(w, http.StatusOK, map[string]any{
		"data": TenantOwnershipRegistry(),
	})
}
