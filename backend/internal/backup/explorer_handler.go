package backup

import (
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"

	"github.com/go-chi/chi/v5"
	"social-finance/internal/auth"
	httpx "social-finance/internal/http"
)

// SetExplorerService attaches the HistoricalExplorerService to Handler.
func (h *Handler) SetExplorerService(exp *HistoricalExplorerService) {
	h.explorerSvc = exp
}

// ListExplorerSnapshots returns all registered historical snapshots visible to the caller.
//   - Ketua RT: strictly own RT snapshots only.
//   - SuperAdmin: RT snapshots & System Backup snapshots (optional ?scope=rt|system).
func (h *Handler) ListExplorerSnapshots(w http.ResponseWriter, r *http.Request) {
	if h.explorerSvc == nil {
		writeBackupError(w, fmt.Errorf("%w: backup explorer service unavailable", ErrConflict))
		return
	}
	ac := auth.GetAuthContext(r)
	isSuper, verifiedRTID, _, err := h.resolveTenantBackupActor(r.Context(), ac)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	scope := strings.TrimSpace(r.URL.Query().Get("scope"))
	items, err := h.explorerSvc.ListExplorerSnapshots(r.Context(), isSuper, verifiedRTID, scope)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writeJSONResp(w, http.StatusOK, map[string]any{"data": items})
}

// GetExplorerSnapshot returns one historical snapshot with its financial summary & module tree.
func (h *Handler) GetExplorerSnapshot(w http.ResponseWriter, r *http.Request) {
	if h.explorerSvc == nil {
		writeBackupError(w, fmt.Errorf("%w: backup explorer service unavailable", ErrConflict))
		return
	}
	ac := auth.GetAuthContext(r)
	isSuper, verifiedRTID, _, err := h.resolveTenantBackupActor(r.Context(), ac)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	snap, err := h.explorerSvc.GetExplorerSnapshot(r.Context(), chi.URLParam(r, "snapshotId"), isSuper, verifiedRTID)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writeJSONResp(w, http.StatusOK, snap)
}

// GetExplorerTableRecords returns paginated read-only historical rows for one table in a snapshot,
// optionally filtered by universal search query (?q=) strictly within the indexed snapshot data.
func (h *Handler) GetExplorerTableRecords(w http.ResponseWriter, r *http.Request) {
	if h.explorerSvc == nil {
		writeBackupError(w, fmt.Errorf("%w: backup explorer service unavailable", ErrConflict))
		return
	}
	ac := auth.GetAuthContext(r)
	isSuper, verifiedRTID, _, err := h.resolveTenantBackupActor(r.Context(), ac)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	page, perPage := parsePageParams(r)
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	rows, total, err := h.explorerSvc.SearchExplorerTableRecords(
		r.Context(),
		chi.URLParam(r, "snapshotId"),
		chi.URLParam(r, "tableName"),
		query,
		page, perPage,
		isSuper, verifiedRTID,
	)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writePaginated(w, rows, page, perPage, total)
}

// ListExplorerObjects returns paginated historical file objects belonging strictly to the selected snapshot.
func (h *Handler) ListExplorerObjects(w http.ResponseWriter, r *http.Request) {
	if h.explorerSvc == nil {
		writeBackupError(w, fmt.Errorf("%w: backup explorer service unavailable", ErrConflict))
		return
	}
	ac := auth.GetAuthContext(r)
	isSuper, verifiedRTID, _, err := h.resolveTenantBackupActor(r.Context(), ac)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	page, perPage := parsePageParams(r)
	items, total, err := h.explorerSvc.ListExplorerObjects(
		r.Context(),
		chi.URLParam(r, "snapshotId"),
		strings.TrimSpace(r.URL.Query().Get("module")),
		strings.TrimSpace(r.URL.Query().Get("q")),
		page, perPage,
		isSuper, verifiedRTID,
	)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writePaginated(w, items, page, perPage, total)
}

// StreamExplorerObject streams a historical file from the read-only Explorer (Archive) bucket.
// Enforces snapshot RBAC, object membership, and NEVER serves from Active operational bucket.
func (h *Handler) StreamExplorerObject(download bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.explorerSvc == nil {
			writeBackupError(w, fmt.Errorf("%w: backup explorer service unavailable", ErrConflict))
			return
		}
		ac := auth.GetAuthContext(r)
		isSuper, verifiedRTID, _, err := h.resolveTenantBackupActor(r.Context(), ac)
		if err != nil {
			writeBackupError(w, err)
			return
		}
		rc, obj, err := h.explorerSvc.OpenExplorerObject(
			r.Context(),
			chi.URLParam(r, "snapshotId"),
			chi.URLParam(r, "objectId"),
			isSuper, verifiedRTID,
		)
		if err != nil {
			writeBackupError(w, err)
			return
		}
		defer rc.Close()

		ct := obj.ContentType
		if ct == "" {
			ct = "application/octet-stream"
		}
		fileName := path.Base(obj.OriginalKey)
		if fileName == "" || fileName == "." || fileName == "/" {
			fileName = "historical-file"
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "private, no-store")
		if download {
			w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, strings.ReplaceAll(fileName, `"`, "")))
		} else {
			w.Header().Set("Content-Disposition", fmt.Sprintf(`inline; filename="%s"`, strings.ReplaceAll(fileName, `"`, "")))
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.Copy(w, rc)
	}
}

// ArchiveTenantBackup queues an archive request for a verified RT backup set.
// Execution runs asynchronously inside backup-worker (using sf-backup IAM identity)
// so sf-api never accesses backupBucket or writes to archiveBucket.
func (h *Handler) ArchiveTenantBackup(w http.ResponseWriter, r *http.Request) {
	if h.explorerSvc == nil || h.tenantBkpSvc == nil {
		writeBackupError(w, fmt.Errorf("%w: backup archive service unavailable", ErrConflict))
		return
	}
	ac := auth.GetAuthContext(r)
	isSuper, verifiedRTID, actorRole, err := h.resolveTenantBackupActor(r.Context(), ac)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	backupID := chi.URLParam(r, "backupId")
	b, err := h.tenantBkpSvc.GetTenantBackup(r.Context(), backupID)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	if !isSuper && b.RTID != verifiedRTID {
		writeBackupError(w, ErrForbidden)
		return
	}
	queued, err := h.explorerSvc.RequestArchiveTenantBackup(
		r.Context(), backupID, ac.UserID, h.actorName(r.Context(), ac), actorRole, clientIP(r), httpx.GetRequestID(r.Context()),
	)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writeJSONResp(w, http.StatusAccepted, queued)
}

// RestoreSystemBackupToExplorer queues a System Backup snapshot for read-only indexing
// in Backup Explorer (SuperAdmin only; executed asynchronously by backup-worker;
// NEVER touches operational DB or active storage).
func (h *Handler) RestoreSystemBackupToExplorer(w http.ResponseWriter, r *http.Request) {
	if h.explorerSvc == nil {
		writeBackupError(w, fmt.Errorf("%w: backup explorer service unavailable", ErrConflict))
		return
	}
	ac := auth.GetAuthContext(r)
	if ac == nil || ac.SystemRole != auth.SystemRoleSuperAdmin {
		writeBackupError(w, ErrForbidden)
		return
	}
	snap, err := h.explorerSvc.QueueSystemBackupForExplorer(
		r.Context(),
		chi.URLParam(r, "backupId"),
		ac.UserID,
		h.actorName(r.Context(), ac),
		string(auth.SystemRoleSuperAdmin),
		httpx.GetRequestID(r.Context()),
	)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writeJSONResp(w, http.StatusAccepted, snap)
}
