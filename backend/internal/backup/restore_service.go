package backup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"social-finance/internal/auth"
	"social-finance/internal/storage"
)

// RestoreService manages Read-Only Archive Restore sessions.
// Files ALWAYS remain inside the archive bucket (never copied back to active bucket,
// never overwrite active files, never mutate transactions).
type RestoreService struct {
	repo       *Repository
	storage    storage.MultiBucketService
	scopingCfg *auth.ScopingConfig
}

func NewRestoreService(repo *Repository, store storage.MultiBucketService, scopingCfg *auth.ScopingConfig) *RestoreService {
	return &RestoreService{
		repo:       repo,
		storage:    store,
		scopingCfg: scopingCfg,
	}
}

func containsUUID(list []string, target string) bool {
	for _, id := range list {
		if strings.EqualFold(id, target) {
			return true
		}
	}
	return false
}

func (s *RestoreService) isArchiveAuthorized(ac *auth.AuthContext, fa *FileArchive) bool {
	if ac == nil || fa == nil {
		return false
	}
	if ac.SystemRole == auth.SystemRoleSuperAdmin {
		if s.scopingCfg == nil {
			return false
		}
		switch fa.OwnerScope {
		case "rt":
			if fa.RTID == nil {
				return false
			}
			return containsUUID(s.scopingCfg.RTIDs, *fa.RTID) ||
				(fa.RWID != nil && containsUUID(s.scopingCfg.RWIDs, *fa.RWID))
		case "rw":
			return fa.RWID != nil && containsUUID(s.scopingCfg.RWIDs, *fa.RWID)
		case "system":
			return false
		default:
			return false
		}
	}
	// Ketua RT: strictly own RT archives only!
	if fa.OwnerScope != "rt" || fa.RTID == nil || ac.RTID == "" {
		return false
	}
	return *fa.RTID == ac.RTID
}

func buildRestoreSessionScope(cfg *auth.ScopingConfig, firstArg int) (string, []any) {
	if cfg == nil {
		return "FALSE", nil
	}
	if len(cfg.RTIDs) == 0 && len(cfg.RWIDs) == 0 {
		return "FALSE", nil
	}

	var parts []string
	var args []any
	if len(cfg.RTIDs) > 0 {
		rtArg := firstArg + len(args)
		args = append(args, cfg.RTIDs)
		parts = append(parts, fmt.Sprintf(`(
			(ars.owner_scope = 'rt' AND ars.rt_id::text = ANY($%d))
			OR EXISTS (
				SELECT 1
				FROM archive_restore_items ari
				LEFT JOIN file_archives fa ON fa.id = ari.file_archive_id
				WHERE ari.session_id = ars.id
				  AND (ari.rt_id::text = ANY($%d) OR fa.rt_id::text = ANY($%d))
			)
		)`, rtArg, rtArg, rtArg))
	}
	if len(cfg.RWIDs) > 0 {
		rwArg := firstArg + len(args)
		args = append(args, cfg.RWIDs)
		parts = append(parts, `EXISTS (
			SELECT 1
			FROM archive_restore_items ari
			JOIN file_archives fa ON fa.id = ari.file_archive_id
			WHERE ari.session_id = ars.id AND fa.rw_id::text = ANY($`+fmt.Sprint(rwArg)+`)
		)`)
	}
	return "(" + strings.Join(parts, " OR ") + ")", args
}

func buildRestoreItemScope(cfg *auth.ScopingConfig, firstArg int) (string, []any) {
	if cfg == nil || (len(cfg.RTIDs) == 0 && len(cfg.RWIDs) == 0) {
		return "FALSE", nil
	}
	var parts []string
	var args []any
	if len(cfg.RTIDs) > 0 {
		rtArg := firstArg + len(args)
		args = append(args, cfg.RTIDs)
		parts = append(parts, fmt.Sprintf(`(
			ari.rt_id::text = ANY($%d)
			OR fa.rt_id::text = ANY($%d)
		)`, rtArg, rtArg))
	}
	if len(cfg.RWIDs) > 0 {
		rwArg := firstArg + len(args)
		args = append(args, cfg.RWIDs)
		parts = append(parts, fmt.Sprintf(`fa.rw_id::text = ANY($%d)`, rwArg))
	}
	return "(" + strings.Join(parts, " OR ") + ")", args
}

// CreateRestoreSession creates a multi-select Read-Only Restore session with
// per-user Idempotency-Key and per-item partial failure tracking.
func (s *RestoreService) CreateRestoreSession(ctx context.Context, ac *auth.AuthContext, req CreateRestoreRequest, idempotencyKey, ipAddr, reqID string) (*RestoreSession, error) {
	if ac == nil || ac.UserID == "" {
		return nil, ErrForbidden
	}
	if len(req.ArchiveIDs) == 0 {
		return nil, fmt.Errorf("%w: archive_ids must not be empty", ErrValidation)
	}
	if len(req.ArchiveIDs) > MaxRestoreBatchSize {
		return nil, fmt.Errorf("%w: maximum %d archive_ids per restore session", ErrValidation, MaxRestoreBatchSize)
	}

	// Deduplicate requested IDs preserving order
	seen := make(map[string]struct{}, len(req.ArchiveIDs))
	uniqueIDs := make([]string, 0, len(req.ArchiveIDs))
	for _, raw := range req.ArchiveIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		uniqueIDs = append(uniqueIDs, id)
	}
	if len(uniqueIDs) == 0 {
		return nil, fmt.Errorf("%w: archive_ids must contain at least one valid ID", ErrValidation)
	}

	// Idempotency replay for same user + key
	if idempotencyKey != "" {
		var existingID string
		err := s.repo.DB().QueryRowContext(ctx, `
			SELECT id FROM archive_restore_sessions
			WHERE requested_by = $1::uuid AND idempotency_key = $2
		`, ac.UserID, idempotencyKey).Scan(&existingID)
		if err == nil && existingID != "" {
			return s.GetRestoreSession(ctx, ac, existingID)
		}
	}

	ownerScope := "rt"
	rtID := ac.RTID
	if ac.SystemRole == auth.SystemRoleSuperAdmin {
		if rtID == "" {
			ownerScope = "mixed"
		}
	}

	expiresAt := time.Now().UTC().Add(DefaultRestoreSessionTTL)
	var sessionID string
	err := s.repo.DB().QueryRowContext(ctx, `
		INSERT INTO archive_restore_sessions (
			idempotency_key, requested_by, owner_scope, rt_id, reason,
			access_mode, status, total_requested, expires_at
		) VALUES (
			NULLIF($1, ''), $2::uuid, $3, NULLIF($4, '')::uuid, NULLIF($5, ''),
			'read_only', 'pending', $6, $7
		) RETURNING id
	`, idempotencyKey, ac.UserID, ownerScope, rtID, strings.TrimSpace(req.Reason), len(uniqueIDs), expiresAt).Scan(&sessionID)
	if err != nil {
		return nil, fmt.Errorf("create restore session: %w", err)
	}

	restoredCount := 0
	failedCount := 0

	for _, refID := range uniqueIDs {
		fa, err := s.repo.GetArchiveByID(ctx, refID)
		if err != nil {
			failedCount++
			errCode := "not_found"
			errMsg := "Arsip tidak ditemukan"
			if !errors.Is(err, ErrNotFound) {
				errCode = "invalid_id"
				errMsg = "ID arsip tidak valid"
			}
			_, _ = s.repo.DB().ExecContext(ctx, `
				INSERT INTO archive_restore_items (session_id, file_archive_id, requested_ref_id, status, error_code, error_message)
				VALUES ($1::uuid, NULL, $2, 'failed', $3, $4)
			`, sessionID, refID, errCode, errMsg)
			continue
		}

		if !s.isArchiveAuthorized(ac, fa) {
			failedCount++
			_, _ = s.repo.DB().ExecContext(ctx, `
				INSERT INTO archive_restore_items (session_id, file_archive_id, requested_ref_id, status, error_code, error_message)
				VALUES ($1::uuid, NULL, $2, 'denied', 'forbidden', 'Tidak berwenang mengakses arsip ini')
			`, sessionID, refID)
			s.repo.LogActivity(ctx, ActivityEntry{
				Category:    "restore",
				Action:      "archive.restore.denied",
				ActorUserID: ac.UserID,
				ActorRole:   actorRoleString(ac),
				RTID:        ac.RTID,
				TargetType:  "file_archive",
				TargetID:    refID,
				Status:      "denied",
				IPAddress:   ipAddr,
				RequestID:   reqID,
			})
			continue
		}

		// Verify object exists in archive bucket (and remains in archive bucket — NO copy to active!).
		stat, statErr := s.storage.StatBucketObject(ctx, fa.ArchiveBucket, fa.ArchiveObjectKey)
		if statErr != nil || stat.Size != fa.SizeBytes {
			failedCount++
			msg := "Objek arsip tidak tersedia di bucket arsip"
			if statErr == nil && stat.Size != fa.SizeBytes {
				msg = "Ukuran objek arsip tidak sesuai metadata"
			}
			var faRT string
			if fa.RTID != nil {
				faRT = *fa.RTID
			}
			_, _ = s.repo.DB().ExecContext(ctx, `
				INSERT INTO archive_restore_items (session_id, file_archive_id, requested_ref_id, rt_id, status, error_code, error_message)
				VALUES ($1::uuid, $2::uuid, $3, NULLIF($4, '')::uuid, 'failed', 'object_unavailable', $5)
			`, sessionID, fa.ID, refID, faRT, msg)
			continue
		}

		var faRT string
		if fa.RTID != nil {
			faRT = *fa.RTID
		}
		_, insErr := s.repo.DB().ExecContext(ctx, `
			INSERT INTO archive_restore_items (session_id, file_archive_id, requested_ref_id, rt_id, status, checksum_verified)
			VALUES ($1::uuid, $2::uuid, $3, NULLIF($4, '')::uuid, 'ready', true)
		`, sessionID, fa.ID, refID, faRT)
		if insErr != nil {
			failedCount++
			continue
		}
		restoredCount++
	}

	sessionStatus := "ready"
	logStatus := "success"
	if restoredCount > 0 && failedCount > 0 {
		sessionStatus = "partial_ready"
		logStatus = "partial"
	} else if restoredCount == 0 {
		sessionStatus = "failed"
		logStatus = "failed"
	}

	_, _ = s.repo.DB().ExecContext(ctx, `
		UPDATE archive_restore_sessions
		SET status = $2, restored_count = $3, failed_count = $4, updated_at = now()
		WHERE id = $1::uuid
	`, sessionID, sessionStatus, restoredCount, failedCount)

	s.repo.LogActivity(ctx, ActivityEntry{
		Category:    "restore",
		Action:      "archive.restore.created",
		ActorUserID: ac.UserID,
		ActorRole:   actorRoleString(ac),
		RTID:        rtID,
		TargetType:  "restore_session",
		TargetID:    sessionID,
		Status:      logStatus,
		Details: map[string]any{
			"total_requested": len(uniqueIDs),
			"restored_count":  restoredCount,
			"failed_count":    failedCount,
			"access_mode":     "read_only",
		},
		IPAddress: ipAddr,
		RequestID: reqID,
	})

	return s.GetRestoreSession(ctx, ac, sessionID)
}

func (s *RestoreService) ListRestoreSessions(ctx context.Context, ac *auth.AuthContext, page, perPage int) ([]RestoreSession, int, error) {
	if ac == nil {
		return nil, 0, ErrForbidden
	}
	if page < 1 {
		page = 1
	}
	if perPage < 1 || perPage > 100 {
		perPage = 20
	}

	var total int
	var rows *sql.Rows
	var err error

	if ac.SystemRole == auth.SystemRoleSuperAdmin {
		scope, scopeArgs := buildRestoreSessionScope(s.scopingCfg, 1)
		if err = s.repo.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM archive_restore_sessions ars WHERE `+scope, scopeArgs...).Scan(&total); err != nil {
			return nil, 0, err
		}
		args := append(append([]any(nil), scopeArgs...), perPage, (page-1)*perPage)
		rows, err = s.repo.DB().QueryContext(ctx, `
			SELECT ars.id, ars.idempotency_key, ars.requested_by, ars.owner_scope, ars.rt_id, ars.reason, ars.access_mode,
			       ars.status, ars.total_requested, ars.restored_count, ars.failed_count, ars.expires_at, ars.revoked_at, ars.created_at
			FROM archive_restore_sessions ars
			WHERE `+scope+`
			ORDER BY ars.created_at DESC
			LIMIT $`+fmt.Sprint(len(scopeArgs)+1)+` OFFSET $`+fmt.Sprint(len(scopeArgs)+2), args...)
	} else {
		if ac.RTID == "" {
			return nil, 0, ErrForbidden
		}
		if err = s.repo.DB().QueryRowContext(ctx, `
			SELECT COUNT(*) FROM archive_restore_sessions WHERE owner_scope = 'rt' AND rt_id = $1::uuid
		`, ac.RTID).Scan(&total); err != nil {
			return nil, 0, err
		}
		rows, err = s.repo.DB().QueryContext(ctx, `
			SELECT id, idempotency_key, requested_by, owner_scope, rt_id, reason, access_mode,
			       status, total_requested, restored_count, failed_count, expires_at, revoked_at, created_at
			FROM archive_restore_sessions
			WHERE owner_scope = 'rt' AND rt_id = $1::uuid
			ORDER BY created_at DESC
			LIMIT $2 OFFSET $3
		`, ac.RTID, perPage, (page-1)*perPage)
	}
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := make([]RestoreSession, 0)
	for rows.Next() {
		var rs RestoreSession
		if err := rows.Scan(
			&rs.ID, &rs.IdempotencyKey, &rs.RequestedBy, &rs.OwnerScope, &rs.RTID, &rs.Reason, &rs.AccessMode,
			&rs.Status, &rs.TotalRequested, &rs.RestoredCount, &rs.FailedCount, &rs.ExpiresAt, &rs.RevokedAt, &rs.CreatedAt,
		); err != nil {
			return nil, 0, err
		}
		if rs.RevokedAt == nil && time.Now().UTC().After(rs.ExpiresAt) && (rs.Status == "ready" || rs.Status == "partial_ready") {
			rs.Status = "expired"
		}
		out = append(out, rs)
	}
	return out, total, rows.Err()
}

func (s *RestoreService) GetRestoreSession(ctx context.Context, ac *auth.AuthContext, sessionID string) (*RestoreSession, error) {
	if ac == nil {
		return nil, ErrForbidden
	}
	var rs RestoreSession
	queryArgs := []any{sessionID}
	where := "ars.id = $1::uuid"
	if ac.SystemRole == auth.SystemRoleSuperAdmin {
		scope, args := buildRestoreSessionScope(s.scopingCfg, 2)
		where += " AND " + scope
		queryArgs = append(queryArgs, args...)
	} else {
		if ac.RTID == "" {
			return nil, ErrForbidden
		}
		where += " AND ars.owner_scope = 'rt' AND ars.rt_id = $2::uuid"
		queryArgs = append(queryArgs, ac.RTID)
	}
	err := s.repo.DB().QueryRowContext(ctx, `
		SELECT ars.id, ars.idempotency_key, ars.requested_by, ars.owner_scope, ars.rt_id, ars.reason, ars.access_mode,
		       ars.status, ars.total_requested, ars.restored_count, ars.failed_count, ars.expires_at, ars.revoked_at, ars.created_at
		FROM archive_restore_sessions ars
		WHERE `+where, queryArgs...).Scan(
		&rs.ID, &rs.IdempotencyKey, &rs.RequestedBy, &rs.OwnerScope, &rs.RTID, &rs.Reason, &rs.AccessMode,
		&rs.Status, &rs.TotalRequested, &rs.RestoredCount, &rs.FailedCount, &rs.ExpiresAt, &rs.RevokedAt, &rs.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	if rs.RevokedAt == nil && time.Now().UTC().After(rs.ExpiresAt) && (rs.Status == "ready" || rs.Status == "partial_ready") {
		rs.Status = "expired"
	}

	itemScope, itemScopeArgs := "TRUE", []any(nil)
	if ac.SystemRole == auth.SystemRoleSuperAdmin {
		itemScope, itemScopeArgs = buildRestoreItemScope(s.scopingCfg, 2)
	}
	itemArgs := append([]any{sessionID}, itemScopeArgs...)
	rows, err := s.repo.DB().QueryContext(ctx, `
		SELECT ari.id, ari.session_id, ari.file_archive_id, ari.requested_ref_id, ari.rt_id, ari.status,
		       ari.checksum_verified, ari.error_code, ari.error_message, ari.view_count, ari.download_count, ari.last_accessed_at
		FROM archive_restore_items ari
		LEFT JOIN file_archives fa ON fa.id = ari.file_archive_id
		WHERE ari.session_id = $1::uuid AND `+itemScope+`
		ORDER BY ari.created_at ASC
	`, itemArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var it RestoreItem
		if err := rows.Scan(
			&it.ID, &it.SessionID, &it.FileArchiveID, &it.RequestedRefID, &it.RTID, &it.Status,
			&it.ChecksumVerified, &it.ErrorCode, &it.ErrorMessage, &it.ViewCount, &it.DownloadCount, &it.LastAccessedAt,
		); err != nil {
			return nil, err
		}
		if it.FileArchiveID != nil {
			if fa, faErr := s.repo.GetArchiveByID(ctx, *it.FileArchiveID); faErr == nil && s.isArchiveAuthorized(ac, fa) {
				it.Archive = fa
			}
		}
		rs.Items = append(rs.Items, it)
	}
	return &rs, rows.Err()
}

// OpenRestoredItem validates strict session binding (requested_by == ac.UserID + RT/ScopingConfig + non-expired/non-revoked),
// opens a Read-Only stream directly from the archive bucket, and records access counts & audit log.
func (s *RestoreService) OpenRestoredItem(ctx context.Context, ac *auth.AuthContext, sessionID, itemID string, isDownload bool, ipAddr, reqID string) (*FileArchive, *storage.ObjectReader, error) {
	rs, err := s.GetRestoreSession(ctx, ac, sessionID)
	if err != nil {
		return nil, nil, err
	}
	// Strict session binding: prevent session hijacking by another user!
	if ac.SystemRole != auth.SystemRoleSuperAdmin && rs.RequestedBy != ac.UserID {
		s.repo.LogActivity(ctx, ActivityEntry{
			Category:    "restore",
			Action:      "archive.restore.session_hijack_blocked",
			ActorUserID: ac.UserID,
			ActorRole:   actorRoleString(ac),
			RTID:        ac.RTID,
			TargetType:  "restore_session",
			TargetID:    sessionID,
			Status:      "denied",
			IPAddress:   ipAddr,
			RequestID:   reqID,
		})
		return nil, nil, ErrForbidden
	}
	if rs.RevokedAt != nil || rs.Status == "revoked" || time.Now().UTC().After(rs.ExpiresAt) {
		return nil, nil, ErrSessionExpired
	}

	var matched *RestoreItem
	for i := range rs.Items {
		if rs.Items[i].ID == itemID {
			matched = &rs.Items[i]
			break
		}
	}
	if matched == nil || matched.Status != "ready" || matched.Archive == nil {
		return nil, nil, ErrNotFound
	}
	if !s.isArchiveAuthorized(ac, matched.Archive) {
		return nil, nil, ErrForbidden
	}

	reader, err := s.storage.GetBucketObject(ctx, matched.Archive.ArchiveBucket, matched.Archive.ArchiveObjectKey)
	if err != nil {
		return nil, nil, err
	}

	if isDownload {
		_, _ = s.repo.DB().ExecContext(ctx, `
			UPDATE archive_restore_items SET download_count = download_count + 1, last_accessed_at = now() WHERE id = $1::uuid
		`, itemID)
	} else {
		_, _ = s.repo.DB().ExecContext(ctx, `
			UPDATE archive_restore_items SET view_count = view_count + 1, last_accessed_at = now() WHERE id = $1::uuid
		`, itemID)
	}

	action := "archive.file.previewed"
	if isDownload {
		action = "archive.file.downloaded"
	}
	var faRT string
	if matched.Archive.RTID != nil {
		faRT = *matched.Archive.RTID
	}
	s.repo.LogActivity(ctx, ActivityEntry{
		Category:    "restore",
		Action:      action,
		ActorUserID: ac.UserID,
		ActorRole:   actorRoleString(ac),
		RTID:        faRT,
		TargetType:  "file_archive",
		TargetID:    matched.Archive.ID,
		Status:      "success",
		Details:     map[string]any{"session_id": sessionID, "item_id": itemID, "filename": matched.Archive.OriginalFilename},
		IPAddress:   ipAddr,
		RequestID:   reqID,
	})

	return matched.Archive, reader, nil
}

// RevokeRestoreSession revokes an active restore session immediately.
func (s *RestoreService) RevokeRestoreSession(ctx context.Context, ac *auth.AuthContext, sessionID, ipAddr, reqID string) error {
	rs, err := s.GetRestoreSession(ctx, ac, sessionID)
	if err != nil {
		return err
	}
	if ac.SystemRole != auth.SystemRoleSuperAdmin && rs.RequestedBy != ac.UserID {
		return ErrForbidden
	}
	_, err = s.repo.DB().ExecContext(ctx, `
		UPDATE archive_restore_sessions
		SET status = 'revoked', revoked_at = now(), revoked_by = $2::uuid, updated_at = now()
		WHERE id = $1::uuid
	`, sessionID, ac.UserID)
	if err != nil {
		return err
	}
	s.repo.LogActivity(ctx, ActivityEntry{
		Category:    "restore",
		Action:      "archive.restore.revoked",
		ActorUserID: ac.UserID,
		ActorRole:   actorRoleString(ac),
		RTID:        ac.RTID,
		TargetType:  "restore_session",
		TargetID:    sessionID,
		Status:      "success",
		IPAddress:   ipAddr,
		RequestID:   reqID,
	})
	return nil
}

func actorRoleString(ac *auth.AuthContext) string {
	if ac == nil {
		return "system"
	}
	if ac.SystemRole == auth.SystemRoleSuperAdmin {
		return "super_admin"
	}
	if ac.Jabatan != "" {
		return string(ac.Jabatan)
	}
	return string(ac.TenantRole)
}
