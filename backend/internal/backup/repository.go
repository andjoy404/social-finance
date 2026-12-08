package backup

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"social-finance/internal/database"
)

type Repository struct {
	pool *database.Pool
}

func NewRepository(pool *database.Pool) *Repository {
	return &Repository{pool: pool}
}

func (r *Repository) DB() *sql.DB {
	return r.pool.Raw()
}

func (r *Repository) IsRTInScope(ctx context.Context, rtID string, allowedRTIDs, allowedRWIDs []string) (bool, error) {
	if rtID == "" || (len(allowedRTIDs) == 0 && len(allowedRWIDs) == 0) {
		return false, nil
	}
	var rwID sql.NullString
	var active bool
	err := r.DB().QueryRowContext(ctx, `
		SELECT rt.rw_id, rt.is_active
		FROM rts rt
		WHERE rt.id = $1::uuid
	`, rtID).Scan(&rwID, &active)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !active {
		return false, nil
	}
	if containsUUID(allowedRTIDs, rtID) {
		return true, nil
	}
	return rwID.Valid && containsUUID(allowedRWIDs, rwID.String), nil
}

// --- Retention Config ---

func (r *Repository) GetRetentionConfig(ctx context.Context) (*RetentionConfig, error) {
	var c RetentionConfig
	err := r.DB().QueryRowContext(ctx, `
		SELECT id, scope, retention_days, scheduler_enabled, scheduler_interval_hours,
		       schedule_time_wib, batch_size, permanent_archive_enabled, image_optimization_enabled,
		       exempt_active_profiles, exempt_active_templates, exempt_active_banners,
		       exempt_active_activities, exempt_pending_transactions, exempt_active_packages,
		       last_scheduled_run_at, updated_by, updated_at
		FROM storage_retention_configs
		WHERE scope = 'global'
	`).Scan(
		&c.ID, &c.Scope, &c.RetentionDays, &c.SchedulerEnabled, &c.SchedulerIntervalHours,
		&c.ScheduleTimeWIB, &c.BatchSize, &c.PermanentArchiveEnabled, &c.ImageOptimizationEnabled,
		&c.ExemptActiveProfiles, &c.ExemptActiveTemplates, &c.ExemptActiveBanners,
		&c.ExemptActiveActivities, &c.ExemptPendingTx, &c.ExemptActivePackages,
		&c.LastScheduledRunAt, &c.UpdatedBy, &c.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get retention config: %w", err)
	}
	return &c, nil
}

func (r *Repository) UpdateRetentionConfig(ctx context.Context, req UpdateRetentionConfigRequest, updatedBy string) (*RetentionConfig, error) {
	_, err := r.DB().ExecContext(ctx, `
		UPDATE storage_retention_configs
		SET retention_days = $1,
		    scheduler_enabled = $2,
		    scheduler_interval_hours = $3,
		    schedule_time_wib = $4,
		    batch_size = $5,
		    image_optimization_enabled = $6,
		    exempt_active_profiles = $7,
		    exempt_active_templates = $8,
		    exempt_active_banners = $9,
		    exempt_active_activities = $10,
		    exempt_pending_transactions = $11,
		    exempt_active_packages = $12,
		    updated_by = NULLIF($13, '')::uuid,
		    updated_at = now()
		WHERE scope = 'global'
	`,
		req.RetentionDays, req.SchedulerEnabled, req.SchedulerIntervalHours,
		req.ScheduleTimeWIB, req.BatchSize, req.ImageOptimizationEnabled,
		req.ExemptActiveProfiles, req.ExemptActiveTemplates, req.ExemptActiveBanners,
		req.ExemptActiveActivities, req.ExemptPendingTx, req.ExemptActivePackages,
		updatedBy,
	)
	if err != nil {
		return nil, fmt.Errorf("update retention config: %w", err)
	}
	return r.GetRetentionConfig(ctx)
}

func (r *Repository) TouchRetentionLastRun(ctx context.Context, t time.Time) error {
	_, err := r.DB().ExecContext(ctx, `
		UPDATE storage_retention_configs SET last_scheduled_run_at = $1, updated_at = now() WHERE scope = 'global'
	`, t)
	return err
}

// --- System Backup Config ---

func (r *Repository) GetSystemBackupConfig(ctx context.Context) (*SystemBackupConfig, error) {
	var c SystemBackupConfig
	err := r.DB().QueryRowContext(ctx, `
		SELECT id, scope, max_backup_sets, max_backup_storage_gb, warning_threshold_percent,
		       min_free_disk_gb, count_imported_toward_set_limit, auto_prune_enabled,
		       schedule_enabled, schedule_interval_hours, schedule_time_wib,
		       last_scheduled_run_at, updated_by, updated_at
		FROM system_backup_configs
		WHERE scope = 'global'
	`).Scan(
		&c.ID, &c.Scope, &c.MaxBackupSets, &c.MaxBackupStorageGB, &c.WarningThresholdPercent,
		&c.MinFreeDiskGB, &c.CountImportedTowardSetLimit, &c.AutoPruneEnabled,
		&c.ScheduleEnabled, &c.ScheduleIntervalHours, &c.ScheduleTimeWIB,
		&c.LastScheduledRunAt, &c.UpdatedBy, &c.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get system backup config: %w", err)
	}
	return &c, nil
}

func (r *Repository) UpdateSystemBackupConfig(ctx context.Context, req UpdateSystemBackupConfigRequest, updatedBy string) (*SystemBackupConfig, error) {
	// Policy decision: auto_prune_enabled MUST remain false.
	if req.AutoPruneEnabled {
		return nil, fmt.Errorf("%w: auto_prune_enabled must remain false", ErrValidation)
	}
	if req.ScheduleIntervalHours < 1 || req.ScheduleIntervalHours > 168 {
		req.ScheduleIntervalHours = 24
	}
	if req.ScheduleTimeWIB == "" {
		req.ScheduleTimeWIB = "03:00"
	}
	_, err := r.DB().ExecContext(ctx, `
		UPDATE system_backup_configs
		SET max_backup_sets = $1,
		    max_backup_storage_gb = $2,
		    warning_threshold_percent = $3,
		    min_free_disk_gb = $4,
		    count_imported_toward_set_limit = $5,
		    auto_prune_enabled = false,
		    schedule_enabled = $6,
		    schedule_interval_hours = $7,
		    schedule_time_wib = $8,
		    updated_by = NULLIF($9, '')::uuid,
		    updated_at = now()
		WHERE scope = 'global'
	`,
		req.MaxBackupSets, req.MaxBackupStorageGB, req.WarningThresholdPercent,
		req.MinFreeDiskGB, req.CountImportedTowardSetLimit,
		req.ScheduleEnabled, req.ScheduleIntervalHours, req.ScheduleTimeWIB,
		updatedBy,
	)
	if err != nil {
		return nil, fmt.Errorf("update system backup config: %w", err)
	}
	return r.GetSystemBackupConfig(ctx)
}

func (r *Repository) TouchBackupScheduleLastRun(ctx context.Context, t time.Time) error {
	_, err := r.DB().ExecContext(ctx, `
		UPDATE system_backup_configs SET last_scheduled_run_at = $1, updated_at = now() WHERE scope = 'global'
	`, t)
	return err
}

// --- Activity Log ---

type ActivityEntry struct {
	Category     string
	Action       string
	ActorUserID  string
	ActorName    string
	ActorRole    string
	RTID         string
	RWID         string
	TargetType   string
	TargetID     string
	Status       string
	Details      any
	ErrorMessage string
	IPAddress    string
	RequestID    string
}

func (r *Repository) LogActivity(ctx context.Context, e ActivityEntry) {
	if r == nil || r.pool == nil {
		return
	}
	var detailsJSON []byte
	if e.Details != nil {
		detailsJSON, _ = json.Marshal(e.Details)
	}
	if e.Status == "" {
		e.Status = "success"
	}
	_, _ = r.DB().ExecContext(ctx, `
		INSERT INTO backup_activity_logs (
			category, action, actor_user_id, actor_name, actor_role,
			rt_id, rw_id, target_type, target_id, status,
			details, error_message, ip_address, request_id
		) VALUES (
			$1, $2, NULLIF($3, '')::uuid, NULLIF($4, ''), NULLIF($5, ''),
			NULLIF($6, '')::uuid, NULLIF($7, '')::uuid, $8, $9, $10,
			$11, NULLIF($12, ''), NULLIF($13, ''), NULLIF($14, '')
		)
	`,
		e.Category, e.Action, e.ActorUserID, e.ActorName, e.ActorRole,
		e.RTID, e.RWID, e.TargetType, e.TargetID, e.Status,
		detailsJSON, e.ErrorMessage, e.IPAddress, e.RequestID,
	)
}

func (r *Repository) ListActivityLogs(ctx context.Context, f ActivityFilter) ([]ActivityLog, int, error) {
	if f.Page < 1 {
		f.Page = 1
	}
	if f.PerPage < 1 || f.PerPage > 100 {
		f.PerPage = 20
	}

	var conds []string
	var args []any
	idx := 1

	if !f.IsSuperAdmin {
		conds = append(conds, fmt.Sprintf("rt_id = $%d::uuid", idx))
		args = append(args, f.RTID)
		idx++
	} else if f.RTID != "" {
		conds = append(conds, fmt.Sprintf("rt_id = $%d::uuid", idx))
		args = append(args, f.RTID)
		idx++
	} else if f.AllowedRTIDs != nil || f.AllowedRWIDs != nil {
		var scopeParts []string
		if len(f.AllowedRTIDs) > 0 {
			scopeParts = append(scopeParts, fmt.Sprintf("rt_id::text = ANY($%d)", idx))
			args = append(args, f.AllowedRTIDs)
			idx++
		}
		if len(f.AllowedRWIDs) > 0 {
			rwArg := idx
			scopeParts = append(scopeParts, fmt.Sprintf(`(
				rw_id::text = ANY($%d)
				OR EXISTS (
					SELECT 1 FROM rts r
					WHERE r.id = backup_activity_logs.rt_id
					  AND r.rw_id::text = ANY($%d)
				)
			)`, rwArg, rwArg))
			args = append(args, f.AllowedRWIDs)
			idx++
		}
		if f.AllowGlobal {
			scopeParts = append(scopeParts, "(rt_id IS NULL AND rw_id IS NULL)")
		}
		if len(scopeParts) == 0 {
			conds = append(conds, "FALSE")
		} else {
			conds = append(conds, "("+strings.Join(scopeParts, " OR ")+")")
		}
	}
	if f.Category != "" {
		conds = append(conds, fmt.Sprintf("category = $%d", idx))
		args = append(args, f.Category)
		idx++
	}
	if f.Status != "" {
		conds = append(conds, fmt.Sprintf("status = $%d", idx))
		args = append(args, f.Status)
		idx++
	}
	if f.Query != "" {
		conds = append(conds, fmt.Sprintf("(action ILIKE $%d OR target_id ILIKE $%d OR COALESCE(actor_name,'') ILIKE $%d OR COALESCE(error_message,'') ILIKE $%d)", idx, idx, idx, idx))
		args = append(args, "%"+f.Query+"%")
		idx++
	}
	if f.From != nil {
		conds = append(conds, fmt.Sprintf("created_at >= $%d", idx))
		args = append(args, *f.From)
		idx++
	}
	if f.To != nil {
		conds = append(conds, fmt.Sprintf("created_at <= $%d", idx))
		args = append(args, *f.To)
		idx++
	}

	where := ""
	if len(conds) > 0 {
		where = "WHERE " + strings.Join(conds, " AND ")
	}

	var total int
	if err := r.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM backup_activity_logs "+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	offset := (f.Page - 1) * f.PerPage
	query := fmt.Sprintf(`
		SELECT id, category, action, actor_user_id, actor_name, actor_role,
		       rt_id, rw_id, target_type, target_id, status, details,
		       error_message, ip_address, request_id, created_at
		FROM backup_activity_logs
		%s
		ORDER BY created_at DESC
		LIMIT $%d OFFSET $%d
	`, where, idx, idx+1)
	args = append(args, f.PerPage, offset)

	rows, err := r.DB().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := make([]ActivityLog, 0)
	for rows.Next() {
		var a ActivityLog
		var details []byte
		if err := rows.Scan(
			&a.ID, &a.Category, &a.Action, &a.ActorUserID, &a.ActorName, &a.ActorRole,
			&a.RTID, &a.RWID, &a.TargetType, &a.TargetID, &a.Status, &details,
			&a.ErrorMessage, &a.IPAddress, &a.RequestID, &a.CreatedAt,
		); err != nil {
			return nil, 0, err
		}
		if len(details) > 0 {
			a.Details = json.RawMessage(details)
		}
		out = append(out, a)
	}
	return out, total, rows.Err()
}

// --- Retention Eligibility Scanner ---

// activeExemptionSQL builds the live multi-reference + domain-table exemption check
// so active avatars, active templates, active banners, permanent announcements,
// ongoing activities, pending payments, draft RW transactions, and held packages
// are NEVER archived while still operationally active.
func buildEligibilityConditions(cfg *RetentionConfig, rtFilter string, allowedRTIDs, allowedRWIDs []string, moduleCode, submenuCode, category string) (string, []any) {
	var conds []string
	var args []any
	idx := 1

	conds = append(conds, "so.storage_tier = 'active'")
	conds = append(conds, "so.is_archive_exempt = false")
	conds = append(conds, fmt.Sprintf("so.uploaded_at <= NOW() - make_interval(days => $%d)", idx))
	args = append(args, cfg.RetentionDays)
	idx++

	// Never archive an object that still has an active reference in storage_object_references.
	conds = append(conds, `NOT EXISTS (
		SELECT 1 FROM storage_object_references sor
		WHERE sor.storage_object_id = so.id
		  AND CASE sor.entity_type
			WHEN 'payment' THEN EXISTS (
				SELECT 1 FROM payments p
				WHERE p.id = sor.entity_id AND p.status = 'PENDING'
			)
			WHEN 'rw_transaction' THEN EXISTS (
				SELECT 1 FROM rw_transactions rwt
				WHERE rwt.id = sor.entity_id AND rwt.status = 'draft'
			)
			WHEN 'resident' THEN EXISTS (
				SELECT 1 FROM residents res
				WHERE res.id = sor.entity_id AND res.is_active = true
			)
			WHEN 'notification_template' THEN EXISTS (
				SELECT 1 FROM notification_templates nt
				WHERE nt.id = sor.entity_id AND nt.is_active = true
			)
			WHEN 'banner_template' THEN EXISTS (
				SELECT 1 FROM banner_templates bt
				WHERE bt.id = sor.entity_id AND bt.is_active = true
			)
			WHEN 'banner' THEN EXISTS (
				SELECT 1 FROM banners b
				WHERE b.id = sor.entity_id AND b.is_active = true
			)
			WHEN 'activity' THEN EXISTS (
				SELECT 1 FROM activities act
				WHERE act.id = sor.entity_id
				  AND (act.status IN ('upcoming', 'ongoing') OR act.publication_status = 'draft')
			)
			WHEN 'announcement' THEN EXISTS (
				SELECT 1 FROM announcements a
				WHERE a.id = sor.entity_id
				  AND (a.is_permanent = true OR a.status IN ('draft', 'scheduled', 'active'))
			)
			WHEN 'paket_photo' THEN EXISTS (
				SELECT 1 FROM paket_photos pp
				JOIN paket_items pi ON pi.id = pp.paket_item_id
				WHERE pp.id = sor.entity_id AND pi.status = 'dititipkan'
			)
			ELSE sor.is_active_ref
		  END
	)`)

	if cfg.ExemptActiveProfiles {
		conds = append(conds, `NOT EXISTS (
			SELECT 1 FROM residents res
			WHERE res.is_active = true AND (res.avatar_path = so.object_key OR res.avatar_thumb_path = so.object_key)
		)`)
	}
	if cfg.ExemptActiveTemplates {
		conds = append(conds, `NOT EXISTS (
			SELECT 1 FROM notification_templates nt
			WHERE nt.is_active = true AND nt.image_url LIKE '%' || so.object_key
		)`)
		conds = append(conds, `NOT EXISTS (
			SELECT 1 FROM banner_templates bt
			WHERE bt.is_active = true AND bt.image_url LIKE '%' || so.object_key
		)`)
	}
	if cfg.ExemptActiveBanners {
		conds = append(conds, `NOT EXISTS (
			SELECT 1 FROM banners b
			WHERE b.is_active = true AND (
				COALESCE(b.image_url, '') LIKE '%' || so.object_key
				OR COALESCE(b.style_config->'image'->>'url', '') LIKE '%' || so.object_key
			)
		)`)
		conds = append(conds, `NOT EXISTS (
			SELECT 1 FROM announcements a
			WHERE (a.is_permanent = true OR a.status IN ('draft', 'scheduled', 'active'))
			  AND (
				COALESCE(a.image_url, '') LIKE '%' || so.object_key
				OR COALESCE(a.style_config->'image'->>'url', '') LIKE '%' || so.object_key
			  )
		)`)
	}
	if cfg.ExemptActiveActivities {
		conds = append(conds, `NOT EXISTS (
			SELECT 1 FROM activities act
			WHERE (act.status IN ('upcoming', 'ongoing') OR act.publication_status = 'draft')
			  AND (
				COALESCE(act.poster_url, '') LIKE '%' || so.object_key
				OR COALESCE(act.style_config->'image'->>'url', '') LIKE '%' || so.object_key
			  )
		)`)
	}
	if cfg.ExemptPendingTx {
		conds = append(conds, `NOT EXISTS (
			SELECT 1 FROM payments p
			WHERE p.status = 'PENDING' AND p.proof_path = so.object_key
		)`)
		conds = append(conds, `NOT EXISTS (
			SELECT 1 FROM rw_transactions rwt
			WHERE rwt.status = 'draft' AND rwt.proof_path = so.object_key
		)`)
	}
	if cfg.ExemptActivePackages {
		conds = append(conds, `NOT EXISTS (
			SELECT 1 FROM paket_photos pp
			JOIN paket_items pi ON pi.id = pp.paket_item_id
			WHERE pi.status = 'dititipkan' AND pp.image_key = so.object_key
		)`)
	}

	if rtFilter != "" {
		conds = append(conds, fmt.Sprintf("so.owner_scope = 'rt' AND so.rt_id = $%d::uuid", idx))
		args = append(args, rtFilter)
		idx++
	} else if allowedRTIDs != nil || allowedRWIDs != nil {
		var scopeParts []string
		if len(allowedRTIDs) > 0 {
			scopeParts = append(scopeParts, fmt.Sprintf("(so.owner_scope = 'rt' AND so.rt_id::text = ANY($%d))", idx))
			args = append(args, allowedRTIDs)
			idx++
		}
		if len(allowedRWIDs) > 0 {
			scopeParts = append(scopeParts, fmt.Sprintf("((so.owner_scope = 'rt' OR so.owner_scope = 'rw') AND so.rw_id::text = ANY($%d))", idx))
			args = append(args, allowedRWIDs)
			idx++
		}
		if len(scopeParts) == 0 {
			conds = append(conds, "FALSE")
		} else {
			conds = append(conds, "("+strings.Join(scopeParts, " OR ")+")")
		}
	}

	if moduleCode != "" {
		conds = append(conds, fmt.Sprintf("so.module_code = $%d", idx))
		args = append(args, moduleCode)
		idx++
	}
	if submenuCode != "" {
		conds = append(conds, fmt.Sprintf("so.submenu_code = $%d", idx))
		args = append(args, submenuCode)
		idx++
	}
	if category != "" {
		conds = append(conds, fmt.Sprintf("so.category = $%d", idx))
		args = append(args, category)
		idx++
	}

	return strings.Join(conds, " AND "), args
}

func (r *Repository) PreviewEligibleFiles(ctx context.Context, cfg *RetentionConfig, rtFilter string, allowedRTIDs, allowedRWIDs []string, moduleCode, submenuCode, category string, page, perPage int) ([]EligibleFilePreview, int, int64, error) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 || perPage > 100 {
		perPage = 20
	}

	where, args := buildEligibilityConditions(cfg, rtFilter, allowedRTIDs, allowedRWIDs, moduleCode, submenuCode, category)

	var total int
	var totalBytes int64
	if err := r.DB().QueryRowContext(ctx, `
		SELECT COUNT(*), COALESCE(SUM(so.size_bytes), 0)
		FROM storage_objects so
		WHERE `+where, args...,
	).Scan(&total, &totalBytes); err != nil {
		return nil, 0, 0, fmt.Errorf("count eligible files: %w", err)
	}

	offset := (page - 1) * perPage
	argsWithLimit := append(append([]any(nil), args...), perPage, offset)
	query := fmt.Sprintf(`
		SELECT so.id, so.owner_scope, so.rt_id, so.rw_id, so.module_code, so.submenu_code,
		       so.category, so.entity_type, so.entity_id, so.entity_label,
		       so.object_key, so.original_filename, so.mime_type, so.size_bytes,
		       so.sha256_checksum, so.uploaded_at,
		       GREATEST(0, EXTRACT(DAY FROM (NOW() - so.uploaded_at))::int) AS age_days
		FROM storage_objects so
		WHERE %s
		ORDER BY so.uploaded_at ASC
		LIMIT $%d OFFSET $%d
	`, where, len(args)+1, len(args)+2)

	rows, err := r.DB().QueryContext(ctx, query, argsWithLimit...)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("list eligible files: %w", err)
	}
	defer rows.Close()

	out := make([]EligibleFilePreview, 0)
	for rows.Next() {
		var p EligibleFilePreview
		if err := rows.Scan(
			&p.StorageObjectID, &p.OwnerScope, &p.RTID, &p.RWID, &p.ModuleCode, &p.SubmenuCode,
			&p.Category, &p.EntityType, &p.EntityID, &p.EntityLabel,
			&p.ObjectKey, &p.OriginalFilename, &p.MimeType, &p.SizeBytes,
			&p.SHA256Checksum, &p.UploadedAt, &p.AgeDays,
		); err != nil {
			return nil, 0, 0, err
		}
		out = append(out, p)
	}
	return out, total, totalBytes, rows.Err()
}

// --- Archive Explorer & Search ---

func buildArchiveTenantScope(alias, rtFilter string, allowedRTIDs, allowedRWIDs []string, allowSystem bool) (string, []any) {
	if rtFilter != "" {
		return alias + ".owner_scope = 'rt' AND " + alias + ".rt_id = $1::uuid", []any{rtFilter}
	}
	if allowedRTIDs == nil && allowedRWIDs == nil {
		if allowSystem {
			return "TRUE", nil
		}
		return "FALSE", nil
	}

	var parts []string
	var args []any
	if len(allowedRTIDs) > 0 {
		args = append(args, allowedRTIDs)
		parts = append(parts, fmt.Sprintf("(%s.owner_scope = 'rt' AND %s.rt_id::text = ANY($%d))", alias, alias, len(args)))
	}
	if len(allowedRWIDs) > 0 {
		args = append(args, allowedRWIDs)
		parts = append(parts, fmt.Sprintf("((%s.owner_scope = 'rt' OR %s.owner_scope = 'rw') AND %s.rw_id::text = ANY($%d))", alias, alias, alias, len(args)))
	}
	if allowSystem {
		parts = append(parts, alias+".owner_scope = 'system'")
	}
	if len(parts) == 0 {
		return "FALSE", nil
	}
	return "(" + strings.Join(parts, " OR ") + ")", args
}

func buildArchiveWhere(f ArchiveFilter) (string, []any) {
	var conds []string
	var args []any
	idx := 1

	if f.OwnerScope == "rt" {
		conds = append(conds, fmt.Sprintf("fa.owner_scope = 'rt' AND fa.rt_id = $%d::uuid", idx))
		args = append(args, f.RTID)
		idx++
	} else {
		// SuperAdmin scope enforcement
		if f.RTID != "" {
			conds = append(conds, fmt.Sprintf("fa.owner_scope = 'rt' AND fa.rt_id = $%d::uuid", idx))
			args = append(args, f.RTID)
			idx++
		} else if f.AllowedRTIDs != nil || f.AllowedRWIDs != nil {
			var parts []string
			if len(f.AllowedRTIDs) > 0 {
				parts = append(parts, fmt.Sprintf("(fa.owner_scope = 'rt' AND fa.rt_id::text = ANY($%d))", idx))
				args = append(args, f.AllowedRTIDs)
				idx++
			}
			if len(f.AllowedRWIDs) > 0 {
				rwArg := idx
				parts = append(parts, fmt.Sprintf("((fa.owner_scope = 'rt' OR fa.owner_scope = 'rw') AND fa.rw_id::text = ANY($%d))", rwArg))
				args = append(args, f.AllowedRWIDs)
				idx++
			}
			if f.AllowSystem {
				parts = append(parts, "fa.owner_scope = 'system'")
			}
			if len(parts) == 0 {
				conds = append(conds, "FALSE")
			} else {
				conds = append(conds, "("+strings.Join(parts, " OR ")+")")
			}
		}
	}

	if f.ModuleCode != "" {
		conds = append(conds, fmt.Sprintf("fa.module_code = $%d", idx))
		args = append(args, f.ModuleCode)
		idx++
	}
	if f.SubmenuCode != "" {
		conds = append(conds, fmt.Sprintf("fa.submenu_code = $%d", idx))
		args = append(args, f.SubmenuCode)
		idx++
	}
	if f.Category != "" {
		conds = append(conds, fmt.Sprintf("fa.category = $%d", idx))
		args = append(args, f.Category)
		idx++
	}
	if f.Query != "" {
		conds = append(conds, fmt.Sprintf("(fa.original_filename ILIKE $%d OR COALESCE(fa.entity_label,'') ILIKE $%d OR fa.original_object_key ILIKE $%d)", idx, idx, idx))
		args = append(args, "%"+f.Query+"%")
		idx++
	}
	if f.UploadedFrom != nil {
		conds = append(conds, fmt.Sprintf("fa.uploaded_at >= $%d", idx))
		args = append(args, *f.UploadedFrom)
		idx++
	}
	if f.UploadedTo != nil {
		conds = append(conds, fmt.Sprintf("fa.uploaded_at <= $%d", idx))
		args = append(args, *f.UploadedTo)
		idx++
	}
	if f.ArchivedFrom != nil {
		conds = append(conds, fmt.Sprintf("fa.archived_at >= $%d", idx))
		args = append(args, *f.ArchivedFrom)
		idx++
	}
	if f.ArchivedTo != nil {
		conds = append(conds, fmt.Sprintf("fa.archived_at <= $%d", idx))
		args = append(args, *f.ArchivedTo)
		idx++
	}
	if f.MinSize != nil {
		conds = append(conds, fmt.Sprintf("fa.size_bytes >= $%d", idx))
		args = append(args, *f.MinSize)
		idx++
	}
	if f.MaxSize != nil {
		conds = append(conds, fmt.Sprintf("fa.size_bytes <= $%d", idx))
		args = append(args, *f.MaxSize)
		idx++
	}

	if len(conds) == 0 {
		return "1=1", args
	}
	return strings.Join(conds, " AND "), args
}

func (r *Repository) GetArchiveTree(ctx context.Context, f ArchiveFilter) ([]ArchiveTreeNode, error) {
	where, args := buildArchiveWhere(f)
	rows, err := r.DB().QueryContext(ctx, `
		SELECT fa.module_code, fa.submenu_code, COUNT(*), COALESCE(SUM(fa.size_bytes), 0)
		FROM file_archives fa
		WHERE `+where+`
		GROUP BY fa.module_code, fa.submenu_code
		ORDER BY fa.module_code, fa.submenu_code
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ArchiveTreeNode, 0)
	for rows.Next() {
		var n ArchiveTreeNode
		if err := rows.Scan(&n.ModuleCode, &n.SubmenuCode, &n.FileCount, &n.TotalBytes); err != nil {
			return nil, err
		}
		n.ModuleLabel = ModuleLabel(n.ModuleCode)
		n.SubmenuName = SubmenuLabel(n.SubmenuCode)
		out = append(out, n)
	}
	return out, rows.Err()
}

func (r *Repository) ListArchives(ctx context.Context, f ArchiveFilter) ([]FileArchive, int, error) {
	if f.Page < 1 {
		f.Page = 1
	}
	if f.PerPage < 1 || f.PerPage > 100 {
		f.PerPage = 20
	}
	where, args := buildArchiveWhere(f)

	var total int
	if err := r.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM file_archives fa WHERE "+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	offset := (f.Page - 1) * f.PerPage
	argsWithLimit := append(append([]any(nil), args...), f.PerPage, offset)
	query := fmt.Sprintf(`
		SELECT fa.id, fa.storage_object_id, fa.owner_scope, fa.rt_id, fa.rw_id,
		       fa.module_code, fa.submenu_code, fa.category, fa.entity_type, fa.entity_id,
		       fa.entity_label, fa.original_bucket, fa.original_object_key,
		       fa.archive_bucket, fa.archive_object_key, fa.original_filename,
		       fa.mime_type, fa.size_bytes, fa.sha256_checksum, fa.uploaded_at,
		       fa.archived_at, fa.active_deleted_at, fa.verification_status
		FROM file_archives fa
		WHERE %s
		ORDER BY fa.archived_at DESC
		LIMIT $%d OFFSET $%d
	`, where, len(args)+1, len(args)+2)

	rows, err := r.DB().QueryContext(ctx, query, argsWithLimit...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := make([]FileArchive, 0)
	for rows.Next() {
		var a FileArchive
		if err := rows.Scan(
			&a.ID, &a.StorageObjectID, &a.OwnerScope, &a.RTID, &a.RWID,
			&a.ModuleCode, &a.SubmenuCode, &a.Category, &a.EntityType, &a.EntityID,
			&a.EntityLabel, &a.OriginalBucket, &a.OriginalObjectKey,
			&a.ArchiveBucket, &a.ArchiveObjectKey, &a.OriginalFilename,
			&a.MimeType, &a.SizeBytes, &a.SHA256Checksum, &a.UploadedAt,
			&a.ArchivedAt, &a.ActiveDeletedAt, &a.VerificationStatus,
		); err != nil {
			return nil, 0, err
		}
		a.StorageTier = "archived"
		out = append(out, a)
	}
	return out, total, rows.Err()
}

func (r *Repository) GetArchiveByID(ctx context.Context, archiveID string) (*FileArchive, error) {
	var a FileArchive
	err := r.DB().QueryRowContext(ctx, `
		SELECT id, storage_object_id, owner_scope, rt_id, rw_id,
		       module_code, submenu_code, category, entity_type, entity_id,
		       entity_label, original_bucket, original_object_key,
		       archive_bucket, archive_object_key, original_filename,
		       mime_type, size_bytes, sha256_checksum, uploaded_at,
		       archived_at, active_deleted_at, verification_status
		FROM file_archives
		WHERE id = $1::uuid
	`, archiveID).Scan(
		&a.ID, &a.StorageObjectID, &a.OwnerScope, &a.RTID, &a.RWID,
		&a.ModuleCode, &a.SubmenuCode, &a.Category, &a.EntityType, &a.EntityID,
		&a.EntityLabel, &a.OriginalBucket, &a.OriginalObjectKey,
		&a.ArchiveBucket, &a.ArchiveObjectKey, &a.OriginalFilename,
		&a.MimeType, &a.SizeBytes, &a.SHA256Checksum, &a.UploadedAt,
		&a.ArchivedAt, &a.ActiveDeletedAt, &a.VerificationStatus,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	a.StorageTier = "archived"
	return &a, nil
}

// --- Overview & Storage Aggregates ---

func (r *Repository) GetStorageOverviewAggregates(ctx context.Context, rtFilter string) (activeBytes, activeCount, archiveBytes, archiveCount, bytesSavedOpt int64, err error) {
	return r.GetStorageOverviewAggregatesScoped(ctx, rtFilter, nil, nil, true)
}

func buildStorageObjectScope(rtFilter string, allowedRTIDs, allowedRWIDs []string, allowSystem bool) (string, []any) {
	if rtFilter != "" {
		return "so.owner_scope = 'rt' AND so.rt_id = $1::uuid", []any{rtFilter}
	}
	if allowedRTIDs == nil && allowedRWIDs == nil {
		return "TRUE", nil
	}
	var parts []string
	var args []any
	if len(allowedRTIDs) > 0 {
		args = append(args, allowedRTIDs)
		parts = append(parts, fmt.Sprintf("(so.owner_scope = 'rt' AND so.rt_id::text = ANY($%d))", len(args)))
	}
	if len(allowedRWIDs) > 0 {
		args = append(args, allowedRWIDs)
		parts = append(parts, fmt.Sprintf("((so.owner_scope = 'rt' OR so.owner_scope = 'rw') AND so.rw_id::text = ANY($%d))", len(args)))
	}
	if allowSystem {
		parts = append(parts, "so.owner_scope = 'system'")
	}
	if len(parts) == 0 {
		return "FALSE", nil
	}
	return "(" + strings.Join(parts, " OR ") + ")", args
}

func (r *Repository) GetStorageOverviewAggregatesScoped(ctx context.Context, rtFilter string, allowedRTIDs, allowedRWIDs []string, allowSystem bool) (activeBytes, activeCount, archiveBytes, archiveCount, bytesSavedOpt int64, err error) {
	where, args := buildStorageObjectScope(rtFilter, allowedRTIDs, allowedRWIDs, allowSystem)
	err = r.DB().QueryRowContext(ctx, `
		SELECT
			COALESCE(SUM(CASE WHEN storage_tier = 'active' THEN size_bytes ELSE 0 END), 0),
			COUNT(*) FILTER (WHERE storage_tier = 'active'),
			COALESCE(SUM(CASE WHEN storage_tier = 'archived' THEN size_bytes ELSE 0 END), 0),
			COUNT(*) FILTER (WHERE storage_tier = 'archived'),
			COALESCE(SUM(CASE WHEN is_optimized = true AND original_size_bytes > size_bytes THEN original_size_bytes - size_bytes ELSE 0 END), 0)
		FROM storage_objects so
		WHERE `+where, args...).Scan(&activeBytes, &activeCount, &archiveBytes, &archiveCount, &bytesSavedOpt)
	return
}

func (r *Repository) GetArchiveJobSummary(ctx context.Context, rtFilter string) (*ArchiveJob, int64, error) {
	return r.GetArchiveJobSummaryScoped(ctx, rtFilter, nil, nil, true)
}

func buildArchiveJobScope(rtFilter string, allowedRTIDs, allowedRWIDs []string, allowGlobal bool) (string, []any) {
	if rtFilter != "" {
		return "aj.scope_rt_id = $1::uuid", []any{rtFilter}
	}
	if allowedRTIDs == nil && allowedRWIDs == nil {
		return "TRUE", nil
	}
	var parts []string
	var args []any
	if len(allowedRTIDs) > 0 {
		args = append(args, allowedRTIDs)
		parts = append(parts, fmt.Sprintf("aj.scope_rt_id::text = ANY($%d)", len(args)))
	}
	if len(allowedRWIDs) > 0 {
		args = append(args, allowedRWIDs)
		parts = append(parts, fmt.Sprintf(`EXISTS (
			SELECT 1 FROM rts r WHERE r.id = aj.scope_rt_id
			  AND r.rw_id::text = ANY($%d)
		)`, len(args)))
	}
	if allowGlobal {
		parts = append(parts, "aj.scope_rt_id IS NULL")
	}
	if len(parts) == 0 {
		return "FALSE", nil
	}
	return "(" + strings.Join(parts, " OR ") + ")", args
}

func (r *Repository) GetArchiveJobSummaryScoped(ctx context.Context, rtFilter string, allowedRTIDs, allowedRWIDs []string, allowGlobal bool) (*ArchiveJob, int64, error) {
	var totalFreed int64
	archiveScope, archiveArgs := buildArchiveTenantScope("fa", rtFilter, allowedRTIDs, allowedRWIDs, allowGlobal)
	if err := r.DB().QueryRowContext(ctx, `
		SELECT COALESCE(SUM(fa.size_bytes), 0)
		FROM file_archives fa
		WHERE fa.active_deleted_at IS NOT NULL AND `+archiveScope, archiveArgs...).Scan(&totalFreed); err != nil {
		return nil, 0, err
	}

	var j ArchiveJob
	jobScope, jobArgs := buildArchiveJobScope(rtFilter, allowedRTIDs, allowedRWIDs, allowGlobal)
	err := r.DB().QueryRowContext(ctx, `
		SELECT aj.id, aj.trigger_type, aj.triggered_by, aj.scope_rt_id, aj.dry_run,
		       aj.retention_days_snapshot, aj.batch_size_snapshot, aj.status,
		       aj.total_candidates, aj.succeeded_count, aj.failed_count, aj.skipped_count,
		       aj.bytes_freed, aj.error_summary, aj.started_at, aj.finished_at, aj.created_at
		FROM archive_jobs aj
		WHERE `+jobScope+`
		ORDER BY aj.created_at DESC LIMIT 1
	`, jobArgs...).Scan(
		&j.ID, &j.TriggerType, &j.TriggeredBy, &j.ScopeRTID, &j.DryRun,
		&j.RetentionDaysSnapshot, &j.BatchSizeSnapshot, &j.Status,
		&j.TotalCandidates, &j.SucceededCount, &j.FailedCount, &j.SkippedCount,
		&j.BytesFreed, &j.ErrorSummary, &j.StartedAt, &j.FinishedAt, &j.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, totalFreed, nil
	}
	if err != nil {
		return nil, totalFreed, err
	}
	return &j, totalFreed, nil
}

func (r *Repository) ListArchiveJobs(ctx context.Context, page, perPage int) ([]ArchiveJob, int, error) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 || perPage > 100 {
		perPage = 20
	}
	var total int
	if err := r.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM archive_jobs`).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := r.DB().QueryContext(ctx, `
		SELECT id, idempotency_key, trigger_type, triggered_by, scope_rt_id, dry_run,
		       retention_days_snapshot, batch_size_snapshot, status,
		       total_candidates, succeeded_count, failed_count, skipped_count,
		       bytes_freed, error_summary, started_at, finished_at, created_at
		FROM archive_jobs
		ORDER BY created_at DESC
		LIMIT $1 OFFSET $2
	`, perPage, (page-1)*perPage)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]ArchiveJob, 0)
	for rows.Next() {
		var j ArchiveJob
		if err := rows.Scan(
			&j.ID, &j.IdempotencyKey, &j.TriggerType, &j.TriggeredBy, &j.ScopeRTID, &j.DryRun,
			&j.RetentionDaysSnapshot, &j.BatchSizeSnapshot, &j.Status,
			&j.TotalCandidates, &j.SucceededCount, &j.FailedCount, &j.SkippedCount,
			&j.BytesFreed, &j.ErrorSummary, &j.StartedAt, &j.FinishedAt, &j.CreatedAt,
		); err != nil {
			return nil, 0, err
		}
		out = append(out, j)
	}
	return out, total, rows.Err()
}

func (r *Repository) GetArchiveJob(ctx context.Context, jobID string) (*ArchiveJob, error) {
	var j ArchiveJob
	err := r.DB().QueryRowContext(ctx, `
		SELECT id, idempotency_key, trigger_type, triggered_by, scope_rt_id, dry_run,
		       retention_days_snapshot, batch_size_snapshot, status,
		       total_candidates, succeeded_count, failed_count, skipped_count,
		       bytes_freed, error_summary, started_at, finished_at, created_at
		FROM archive_jobs
		WHERE id = $1::uuid
	`, jobID).Scan(
		&j.ID, &j.IdempotencyKey, &j.TriggerType, &j.TriggeredBy, &j.ScopeRTID, &j.DryRun,
		&j.RetentionDaysSnapshot, &j.BatchSizeSnapshot, &j.Status,
		&j.TotalCandidates, &j.SucceededCount, &j.FailedCount, &j.SkippedCount,
		&j.BytesFreed, &j.ErrorSummary, &j.StartedAt, &j.FinishedAt, &j.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	rows, err := r.DB().QueryContext(ctx, `
		SELECT id, job_id, storage_object_id, rt_id, original_object_key, archive_object_key,
		       step_reached, status, size_bytes, checksum_verified, skip_reason, error_message, processed_at
		FROM archive_job_items
		WHERE job_id = $1::uuid
		ORDER BY created_at ASC
	`, jobID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var it ArchiveJobItem
		if err := rows.Scan(
			&it.ID, &it.JobID, &it.StorageObjectID, &it.RTID, &it.OriginalObjectKey, &it.ArchiveObjectKey,
			&it.StepReached, &it.Status, &it.SizeBytes, &it.ChecksumVerified, &it.SkipReason, &it.ErrorMessage, &it.ProcessedAt,
		); err != nil {
			return nil, err
		}
		j.Items = append(j.Items, it)
	}
	return &j, rows.Err()
}

// --- System Backup Queries ---

func (r *Repository) GetActiveBackupCountsAndBytes(ctx context.Context) (generatedCount, importedCount int, totalBytes int64, err error) {
	err = r.DB().QueryRowContext(ctx, `
		SELECT
			COUNT(*) FILTER (WHERE source = 'generated' AND status IN ('queued','running','completed')),
			COUNT(*) FILTER (WHERE source = 'imported' AND status = 'completed'),
			COALESCE(SUM(total_size_bytes) FILTER (WHERE status IN ('completed','corrupted')), 0)
		FROM system_backups
		WHERE deleted_at IS NULL AND status <> 'deleted'
	`).Scan(&generatedCount, &importedCount, &totalBytes)
	return
}

func (r *Repository) GetLatestSuccessfulBackup(ctx context.Context) (*SystemBackup, error) {
	var b SystemBackup
	err := r.DB().QueryRowContext(ctx, `
		SELECT id, backup_code, source, original_backup_id, duplicate_of_backup_id,
		       trigger_type, triggered_by, app_version, db_schema_version,
		       status, integrity_status, hmac_status, backup_bucket, prefix_key,
		       manifest_object_key, manifest_sha256, root_sha256,
		       db_size_bytes, active_storage_size_bytes, archive_storage_size_bytes, total_size_bytes,
		       is_same_host_warning, download_count, last_downloaded_at, error_message,
		       original_backup_at, imported_at, imported_by, started_at, finished_at, verified_at, created_at
		FROM system_backups
		WHERE status = 'completed' AND deleted_at IS NULL
		ORDER BY original_backup_at DESC
		LIMIT 1
	`).Scan(
		&b.ID, &b.BackupCode, &b.Source, &b.OriginalBackupID, &b.DuplicateOfBackupID,
		&b.TriggerType, &b.TriggeredBy, &b.AppVersion, &b.DBSchemaVersion,
		&b.Status, &b.IntegrityStatus, &b.HMACStatus, &b.BackupBucket, &b.PrefixKey,
		&b.ManifestObjectKey, &b.ManifestSHA256, &b.RootSHA256,
		&b.DBSizeBytes, &b.ActiveStorageSizeBytes, &b.ArchiveStorageSizeBytes, &b.TotalSizeBytes,
		&b.IsSameHostWarning, &b.DownloadCount, &b.LastDownloadedAt, &b.ErrorMessage,
		&b.OriginalBackupAt, &b.ImportedAt, &b.ImportedBy, &b.StartedAt, &b.FinishedAt, &b.VerifiedAt, &b.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &b, nil
}

func (r *Repository) ListSystemBackups(ctx context.Context, source, status, integrity string, page, perPage int) ([]SystemBackup, int, error) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 || perPage > 100 {
		perPage = 20
	}
	conds := []string{"deleted_at IS NULL", "status <> 'deleted'"}
	var args []any
	idx := 1
	if source != "" {
		conds = append(conds, fmt.Sprintf("source = $%d", idx))
		args = append(args, source)
		idx++
	}
	if status != "" {
		conds = append(conds, fmt.Sprintf("status = $%d", idx))
		args = append(args, status)
		idx++
	}
	if integrity != "" {
		conds = append(conds, fmt.Sprintf("integrity_status = $%d", idx))
		args = append(args, integrity)
		idx++
	}
	where := strings.Join(conds, " AND ")

	var total int
	if err := r.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM system_backups WHERE "+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	args = append(args, perPage, (page-1)*perPage)
	query := fmt.Sprintf(`
		SELECT id, backup_code, source, original_backup_id, duplicate_of_backup_id,
		       trigger_type, triggered_by, app_version, db_schema_version,
		       status, integrity_status, hmac_status, backup_bucket, prefix_key,
		       manifest_object_key, manifest_sha256, root_sha256,
		       db_size_bytes, active_storage_size_bytes, archive_storage_size_bytes, total_size_bytes,
		       is_same_host_warning, download_count, last_downloaded_at, error_message,
		       original_backup_at, imported_at, imported_by, started_at, finished_at, verified_at, created_at
		FROM system_backups
		WHERE %s
		ORDER BY created_at DESC
		LIMIT $%d OFFSET $%d
	`, where, idx, idx+1)

	rows, err := r.DB().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := make([]SystemBackup, 0)
	for rows.Next() {
		var b SystemBackup
		if err := rows.Scan(
			&b.ID, &b.BackupCode, &b.Source, &b.OriginalBackupID, &b.DuplicateOfBackupID,
			&b.TriggerType, &b.TriggeredBy, &b.AppVersion, &b.DBSchemaVersion,
			&b.Status, &b.IntegrityStatus, &b.HMACStatus, &b.BackupBucket, &b.PrefixKey,
			&b.ManifestObjectKey, &b.ManifestSHA256, &b.RootSHA256,
			&b.DBSizeBytes, &b.ActiveStorageSizeBytes, &b.ArchiveStorageSizeBytes, &b.TotalSizeBytes,
			&b.IsSameHostWarning, &b.DownloadCount, &b.LastDownloadedAt, &b.ErrorMessage,
			&b.OriginalBackupAt, &b.ImportedAt, &b.ImportedBy, &b.StartedAt, &b.FinishedAt, &b.VerifiedAt, &b.CreatedAt,
		); err != nil {
			return nil, 0, err
		}
		out = append(out, b)
	}
	return out, total, rows.Err()
}

func (r *Repository) GetSystemBackup(ctx context.Context, id string) (*SystemBackup, error) {
	var b SystemBackup
	var manifestBytes, summaryBytes []byte
	err := r.DB().QueryRowContext(ctx, `
		SELECT id, backup_code, source, original_backup_id, duplicate_of_backup_id,
		       trigger_type, triggered_by, app_version, db_schema_version,
		       status, integrity_status, hmac_status, backup_bucket, prefix_key,
		       manifest_object_key, manifest_sha256, root_sha256, manifest_json, db_summary_json,
		       db_size_bytes, active_storage_size_bytes, archive_storage_size_bytes, total_size_bytes,
		       is_same_host_warning, download_count, last_downloaded_at, error_message,
		       original_backup_at, imported_at, imported_by, started_at, finished_at, verified_at, created_at
		FROM system_backups
		WHERE id = $1::uuid AND deleted_at IS NULL
	`, id).Scan(
		&b.ID, &b.BackupCode, &b.Source, &b.OriginalBackupID, &b.DuplicateOfBackupID,
		&b.TriggerType, &b.TriggeredBy, &b.AppVersion, &b.DBSchemaVersion,
		&b.Status, &b.IntegrityStatus, &b.HMACStatus, &b.BackupBucket, &b.PrefixKey,
		&b.ManifestObjectKey, &b.ManifestSHA256, &b.RootSHA256, &manifestBytes, &summaryBytes,
		&b.DBSizeBytes, &b.ActiveStorageSizeBytes, &b.ArchiveStorageSizeBytes, &b.TotalSizeBytes,
		&b.IsSameHostWarning, &b.DownloadCount, &b.LastDownloadedAt, &b.ErrorMessage,
		&b.OriginalBackupAt, &b.ImportedAt, &b.ImportedBy, &b.StartedAt, &b.FinishedAt, &b.VerifiedAt, &b.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if len(manifestBytes) > 0 {
		b.Manifest = json.RawMessage(manifestBytes)
	}
	if len(summaryBytes) > 0 {
		b.DBSummary = json.RawMessage(summaryBytes)
	}

	rows, err := r.DB().QueryContext(ctx, `
		SELECT id, backup_id, component_type, object_key, size_bytes, object_count,
		       sha256_checksum, status, error_message, started_at, finished_at
		FROM system_backup_components
		WHERE backup_id = $1::uuid
		ORDER BY component_type ASC
	`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var c SystemBackupComponent
		if err := rows.Scan(
			&c.ID, &c.BackupID, &c.ComponentType, &c.ObjectKey, &c.SizeBytes, &c.ObjectCount,
			&c.SHA256, &c.Status, &c.ErrorMessage, &c.StartedAt, &c.FinishedAt,
		); err != nil {
			return nil, err
		}
		b.Components = append(b.Components, c)
	}
	return &b, rows.Err()
}

func (r *Repository) GetSystemBackupByCode(ctx context.Context, code string) (*SystemBackup, error) {
	var id string
	err := r.DB().QueryRowContext(ctx, `SELECT id FROM system_backups WHERE backup_code = $1 AND deleted_at IS NULL`, code).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return r.GetSystemBackup(ctx, id)
}

func (r *Repository) GetDBSchemaVersion(ctx context.Context) int {
	var v int
	_ = r.DB().QueryRowContext(ctx, `SELECT COALESCE(version, 0) FROM schema_migrations LIMIT 1`).Scan(&v)
	return v
}
