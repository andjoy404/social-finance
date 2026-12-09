package security

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ── Common RT Configuration Lock Protocol ────────────────────────────────────

// lockRTAttendanceConfigTx provisions (if absent) and acquires a row-level
// FOR UPDATE lock on attendance_method_configs for the given rtID.
//
// Global lock acquisition order across all attendance & config transactions:
//  1. attendance_method_configs (this function)
//  2. security_gps_locations (ORDER BY id ASC FOR UPDATE, when needed)
//  3. security_qr_tokens (FOR UPDATE OF q, QR path only)
//  4. security_schedules (ORDER BY id ASC FOR UPDATE OF s, when needed)
//  5. pg_advisory_xact_lock(rtID:scheduleID:shiftDate)
//  6. security_attendance_records / security_attendance_corrections (FOR UPDATE)
//
// actorID may be nil when called from attendance/correction paths that should
// not fabricate a creator identity.
func (r *Repository) lockRTAttendanceConfigTx(
	ctx context.Context,
	tx *sql.Tx,
	rtID string,
	actorID *string,
) (*AttendanceMethodConfig, error) {
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO attendance_method_configs (rt_id, active_method, max_gps_accuracy_meters, created_by)
		SELECT id, $2, $3, $4
		FROM rts
		WHERE id = $1
		ON CONFLICT (rt_id) DO NOTHING
	`, rtID, AttendanceMethodQR, DefaultMaxGPSAccuracyMeters, actorID); err != nil {
		return nil, fmt.Errorf("provision rt attendance method config: %w", err)
	}

	var cfg AttendanceMethodConfig
	var createdBy, updatedBy sql.NullString
	err := tx.QueryRowContext(ctx, `
		SELECT rt_id, active_method, max_gps_accuracy_meters, created_by, updated_by, created_at, updated_at
		FROM attendance_method_configs
		WHERE rt_id = $1
		FOR UPDATE
	`, rtID).Scan(
		&cfg.RTID,
		&cfg.ActiveMethod,
		&cfg.MaxGPSAccuracyMeters,
		&createdBy,
		&updatedBy,
		&cfg.CreatedAt,
		&cfg.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, newAppError(404, "not_found", "RT attendance configuration not found", ErrNotFound)
		}
		return nil, err
	}
	if createdBy.Valid {
		v := createdBy.String
		cfg.CreatedBy = &v
	}
	if updatedBy.Valid {
		v := updatedBy.String
		cfg.UpdatedBy = &v
	}
	return &cfg, nil
}

// GetAttendanceMethodConfig returns the current RT attendance configuration,
// idempotently provisioning default QR config if the RT was created after migration.
func (r *Repository) GetAttendanceMethodConfig(ctx context.Context, rtID string) (*AttendanceMethodConfig, error) {
	tx, err := r.pool.BeginTx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	cfg, err := r.lockRTAttendanceConfigTx(ctx, tx, rtID, nil)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// SwitchAttendanceMethod atomically switches an RT between qr_code and gps.
// Enforces:
//  - Common RT config lock (FOR UPDATE)
//  - Zero open attendance sessions across all dates (including cross-midnight shifts)
//  - At least 1 active GPS location when switching to gps
//  - Atomic invalidation of all unused QR tokens when switching to gps
//  - Audit log entry with actor, target RT, previous/new values, and IP
func (r *Repository) SwitchAttendanceMethod(
	ctx context.Context,
	rtID, actorID, targetMethod string,
	now time.Time,
	ip string,
) (*AttendanceMethodConfig, error) {
	if !ValidAttendanceMethod(targetMethod) {
		return nil, newAppError(400, "invalid_attendance_method", "active_method must be 'qr_code' or 'gps'", ErrValidation)
	}

	tx, err := r.pool.BeginTx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	cfg, err := r.lockRTAttendanceConfigTx(ctx, tx, rtID, &actorID)
	if err != nil {
		return nil, err
	}

	// Idempotent no-op evaluated AFTER acquiring the RT lock.
	if cfg.ActiveMethod == targetMethod {
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return cfg, nil
	}

	// Check for any open attendance session across ALL dates (handles cross-midnight shifts).
	var openSessionCount int
	if err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM security_attendance_records
		WHERE rt_id = $1
		  AND checked_in_at IS NOT NULL
		  AND checked_out_at IS NULL
		  AND status IN ('hadir', 'terlambat')
	`, rtID).Scan(&openSessionCount); err != nil {
		return nil, err
	}
	if openSessionCount > 0 {
		return nil, newAppError(
			409,
			"open_attendance_session_exists",
			fmt.Sprintf("tidak dapat mengganti metode absensi karena masih terdapat %d sesi absensi aktif yang belum check-out", openSessionCount),
			ErrConflict,
		)
	}

	var invalidatedQRCount int64
	if targetMethod == AttendanceMethodGPS {
		// Lock RT GPS location rows in consistent ID order and verify >= 1 active location exists.
		rows, err := tx.QueryContext(ctx, `
			SELECT id
			FROM security_gps_locations
			WHERE rt_id = $1 AND is_active = true
			ORDER BY id ASC
			FOR UPDATE
		`, rtID)
		if err != nil {
			return nil, err
		}
		activeLocations := 0
		for rows.Next() {
			var locID string
			if err := rows.Scan(&locID); err != nil {
				rows.Close()
				return nil, err
			}
			activeLocations++
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		if activeLocations == 0 {
			return nil, newAppError(
				409,
				"no_active_gps_location",
				"tambahkan minimal satu lokasi GPS aktif sebelum mengaktifkan metode absensi GPS",
				ErrConflict,
			)
		}

		// Atomically invalidate all unused QR tokens for this RT.
		res, err := tx.ExecContext(ctx, `
			UPDATE security_qr_tokens
			SET invalidated_at = $2
			WHERE rt_id = $1
			  AND used_at IS NULL
			  AND invalidated_at IS NULL
		`, rtID, now)
		if err != nil {
			return nil, fmt.Errorf("invalidate unused qr tokens on switch to gps: %w", err)
		}
		invalidatedQRCount, _ = res.RowsAffected()
	}

	prevMethod := cfg.ActiveMethod
	if _, err := tx.ExecContext(ctx, `
		UPDATE attendance_method_configs
		SET active_method = $2, updated_by = $3, updated_at = $4
		WHERE rt_id = $1
	`, rtID, targetMethod, actorID, now); err != nil {
		return nil, err
	}

	if err := insertAuditLog(
		ctx, tx, rtID, &actorID,
		"security_attendance_method_switched",
		"attendance_method_config",
		rtID,
		map[string]any{"active_method": prevMethod},
		map[string]any{"active_method": targetMethod, "invalidated_qr_tokens": invalidatedQRCount},
		ip,
	); err != nil {
		return nil, fmt.Errorf("insert method switch audit log: %w", err)
	}

	cfg.ActiveMethod = targetMethod
	cfg.UpdatedBy = &actorID
	cfg.UpdatedAt = now

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// UpdateGPSAccuracy updates RT-level max_gps_accuracy_meters under the common RT config lock.
func (r *Repository) UpdateGPSAccuracy(
	ctx context.Context,
	rtID, actorID string,
	maxAccuracyMeters int,
	now time.Time,
	ip string,
) (*AttendanceMethodConfig, error) {
	if maxAccuracyMeters <= 0 {
		return nil, newAppError(400, "validation_error", "max_gps_accuracy_meters must be greater than 0", ErrValidation)
	}

	tx, err := r.pool.BeginTx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	cfg, err := r.lockRTAttendanceConfigTx(ctx, tx, rtID, &actorID)
	if err != nil {
		return nil, err
	}

	prevAcc := cfg.MaxGPSAccuracyMeters
	if _, err := tx.ExecContext(ctx, `
		UPDATE attendance_method_configs
		SET max_gps_accuracy_meters = $2, updated_by = $3, updated_at = $4
		WHERE rt_id = $1
	`, rtID, maxAccuracyMeters, actorID, now); err != nil {
		return nil, err
	}

	if err := insertAuditLog(
		ctx, tx, rtID, &actorID,
		"security_gps_accuracy_updated",
		"attendance_method_config",
		rtID,
		map[string]any{"max_gps_accuracy_meters": prevAcc},
		map[string]any{"max_gps_accuracy_meters": maxAccuracyMeters},
		ip,
	); err != nil {
		return nil, fmt.Errorf("insert gps accuracy audit log: %w", err)
	}

	cfg.MaxGPSAccuracyMeters = maxAccuracyMeters
	cfg.UpdatedBy = &actorID
	cfg.UpdatedAt = now

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// ── GPS Location Management (RT-scoped + Common RT Lock) ─────────────────────

func (r *Repository) ListGPSLocations(ctx context.Context, rtID string, activeOnly bool) ([]SecurityGPSLocation, error) {
	q := `
		SELECT id, rt_id, name, latitude, longitude, radius_meters, is_active,
		       created_by, updated_by, created_at, updated_at
		FROM security_gps_locations
		WHERE rt_id = $1
	`
	if activeOnly {
		q += ` AND is_active = true`
	}
	q += ` ORDER BY is_active DESC, created_at ASC, id ASC`

	rows, err := r.pool.Raw().QueryContext(ctx, q, rtID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := []SecurityGPSLocation{}
	for rows.Next() {
		var loc SecurityGPSLocation
		var updatedBy sql.NullString
		if err := rows.Scan(
			&loc.ID, &loc.RTID, &loc.Name, &loc.Latitude, &loc.Longitude,
			&loc.RadiusMeters, &loc.IsActive, &loc.CreatedBy, &updatedBy,
			&loc.CreatedAt, &loc.UpdatedAt,
		); err != nil {
			return nil, err
		}
		if updatedBy.Valid {
			v := updatedBy.String
			loc.UpdatedBy = &v
		}
		list = append(list, loc)
	}
	return list, rows.Err()
}

func (r *Repository) CreateGPSLocation(
	ctx context.Context,
	rtID, actorID string,
	req CreateGPSLocationRequest,
	now time.Time,
	ip string,
) (*SecurityGPSLocation, error) {
	name := strings.TrimSpace(req.Name)
	if len(name) < 2 || len(name) > 120 {
		return nil, newAppError(400, "validation_error", "location name must be between 2 and 120 characters", ErrValidation)
	}
	if err := ValidateCoordinates(req.Latitude, req.Longitude); err != nil {
		return nil, err
	}
	if req.RadiusMeters <= 0 {
		return nil, newAppError(400, "validation_error", "radius_meters must be greater than 0", ErrValidation)
	}
	isActive := true
	if req.IsActive != nil {
		isActive = *req.IsActive
	}

	tx, err := r.pool.BeginTx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := r.lockRTAttendanceConfigTx(ctx, tx, rtID, &actorID); err != nil {
		return nil, err
	}

	var loc SecurityGPSLocation
	err = tx.QueryRowContext(ctx, `
		INSERT INTO security_gps_locations (
			rt_id, name, latitude, longitude, radius_meters, is_active,
			created_by, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8)
		RETURNING id, rt_id, name, latitude, longitude, radius_meters, is_active, created_by, created_at, updated_at
	`, rtID, name, req.Latitude, req.Longitude, req.RadiusMeters, isActive, actorID, now).Scan(
		&loc.ID, &loc.RTID, &loc.Name, &loc.Latitude, &loc.Longitude,
		&loc.RadiusMeters, &loc.IsActive, &loc.CreatedBy, &loc.CreatedAt, &loc.UpdatedAt,
	)
	if err != nil {
		if isPgUniqueConstraint(err, "uniq_security_gps_locations_rt_name_active") {
			return nil, newAppError(409, "duplicate_gps_location_name", "nama lokasi GPS aktif sudah digunakan pada RT ini", ErrConflict)
		}
		return nil, err
	}

	if err := insertAuditLog(
		ctx, tx, rtID, &actorID,
		"security_gps_location_created",
		"security_gps_location",
		loc.ID,
		nil,
		map[string]any{
			"name":          loc.Name,
			"latitude":      loc.Latitude,
			"longitude":     loc.Longitude,
			"radius_meters": loc.RadiusMeters,
			"is_active":     loc.IsActive,
		},
		ip,
	); err != nil {
		return nil, fmt.Errorf("insert gps location create audit log: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &loc, nil
}

func (r *Repository) UpdateGPSLocation(
	ctx context.Context,
	rtID, locationID, actorID string,
	req UpdateGPSLocationRequest,
	now time.Time,
	ip string,
) (*SecurityGPSLocation, error) {
	return r.updateGPSLocationWithAction(ctx, rtID, locationID, actorID, req, "", now, ip)
}

func (r *Repository) updateGPSLocationWithAction(
	ctx context.Context,
	rtID, locationID, actorID string,
	req UpdateGPSLocationRequest,
	auditActionOverride string,
	now time.Time,
	ip string,
) (*SecurityGPSLocation, error) {
	tx, err := r.pool.BeginTx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	cfg, err := r.lockRTAttendanceConfigTx(ctx, tx, rtID, &actorID)
	if err != nil {
		return nil, err
	}

	// Lock all RT GPS locations in consistent ID order to prevent races with concurrent
	// deactivations and GPS attendance reads.
	rows, err := tx.QueryContext(ctx, `
		SELECT id, rt_id, name, latitude, longitude, radius_meters, is_active,
		       created_by, updated_by, created_at, updated_at
		FROM security_gps_locations
		WHERE rt_id = $1
		ORDER BY id ASC
		FOR UPDATE
	`, rtID)
	if err != nil {
		return nil, err
	}
	var target *SecurityGPSLocation
	otherActiveCount := 0
	for rows.Next() {
		var loc SecurityGPSLocation
		var updatedBy sql.NullString
		if err := rows.Scan(
			&loc.ID, &loc.RTID, &loc.Name, &loc.Latitude, &loc.Longitude,
			&loc.RadiusMeters, &loc.IsActive, &loc.CreatedBy, &updatedBy,
			&loc.CreatedAt, &loc.UpdatedAt,
		); err != nil {
			rows.Close()
			return nil, err
		}
		if updatedBy.Valid {
			v := updatedBy.String
			loc.UpdatedBy = &v
		}
		if loc.ID == locationID {
			copyLoc := loc
			target = &copyLoc
		} else if loc.IsActive {
			otherActiveCount++
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if target == nil {
		return nil, newAppError(404, "not_found", "GPS location not found", ErrNotFound)
	}

	prev := *target
	nextName := target.Name
	if req.Name != nil {
		nextName = strings.TrimSpace(*req.Name)
		if len(nextName) < 2 || len(nextName) > 120 {
			return nil, newAppError(400, "validation_error", "location name must be between 2 and 120 characters", ErrValidation)
		}
	}
	nextLat := target.Latitude
	if req.Latitude != nil {
		nextLat = *req.Latitude
	}
	nextLon := target.Longitude
	if req.Longitude != nil {
		nextLon = *req.Longitude
	}
	if err := ValidateCoordinates(nextLat, nextLon); err != nil {
		return nil, err
	}
	nextRadius := target.RadiusMeters
	if req.RadiusMeters != nil {
		if *req.RadiusMeters <= 0 {
			return nil, newAppError(400, "validation_error", "radius_meters must be greater than 0", ErrValidation)
		}
		nextRadius = *req.RadiusMeters
	}
	nextActive := target.IsActive
	if req.IsActive != nil {
		nextActive = *req.IsActive
	}

	// Guard: cannot leave an RT in active GPS mode with zero active locations.
	if cfg.ActiveMethod == AttendanceMethodGPS && !nextActive && otherActiveCount == 0 {
		return nil, newAppError(
			409,
			"last_active_gps_location_locked",
			"tidak dapat menonaktifkan lokasi GPS aktif terakhir saat metode GPS sedang aktif; pindahkan ke QR terlebih dahulu",
			ErrConflict,
		)
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE security_gps_locations
		SET name = $2, latitude = $3, longitude = $4, radius_meters = $5,
		    is_active = $6, updated_by = $7, updated_at = $8
		WHERE id = $1 AND rt_id = $9
	`, locationID, nextName, nextLat, nextLon, nextRadius, nextActive, actorID, now, rtID); err != nil {
		if isPgUniqueConstraint(err, "uniq_security_gps_locations_rt_name_active") {
			return nil, newAppError(409, "duplicate_gps_location_name", "nama lokasi GPS aktif sudah digunakan pada RT ini", ErrConflict)
		}
		return nil, err
	}

	action := "security_gps_location_updated"
	if auditActionOverride != "" {
		action = auditActionOverride
	} else if prev.IsActive && !nextActive {
		action = "security_gps_location_deactivated"
	} else if !prev.IsActive && nextActive {
		action = "security_gps_location_activated"
	}

	if err := insertAuditLog(
		ctx, tx, rtID, &actorID,
		action,
		"security_gps_location",
		locationID,
		map[string]any{
			"name":          prev.Name,
			"latitude":      prev.Latitude,
			"longitude":     prev.Longitude,
			"radius_meters": prev.RadiusMeters,
			"is_active":     prev.IsActive,
		},
		map[string]any{
			"name":          nextName,
			"latitude":      nextLat,
			"longitude":     nextLon,
			"radius_meters": nextRadius,
			"is_active":     nextActive,
		},
		ip,
	); err != nil {
		return nil, fmt.Errorf("insert gps location update audit log: %w", err)
	}

	target.Name = nextName
	target.Latitude = nextLat
	target.Longitude = nextLon
	target.RadiusMeters = nextRadius
	target.IsActive = nextActive
	target.UpdatedBy = &actorID
	target.UpdatedAt = now

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return target, nil
}

// DeleteGPSLocation performs audit-safe soft deactivation under the common RT lock.
func (r *Repository) DeleteGPSLocation(
	ctx context.Context,
	rtID, locationID, actorID string,
	now time.Time,
	ip string,
) (*SecurityGPSLocation, error) {
	inactive := false
	return r.updateGPSLocationWithAction(ctx, rtID, locationID, actorID, UpdateGPSLocationRequest{
		IsActive: &inactive,
	}, "security_gps_location_deleted", now, ip)
}

// ── Shared Attendance Business Flow (Used by BOTH QR & GPS Adapters) ─────────

func (r *Repository) recordAttendanceCoreTx(
	ctx context.Context,
	tx *sql.Tx,
	rtID, userID, attendanceMethod, action, shiftConfigID string,
	deviceID, qrTokenID *string,
	now time.Time,
) (*AttendanceRecord, string, string, error) {
	if _, err := r.ValidateActiveOfficer(ctx, tx, rtID, userID); err != nil {
		return nil, "", "", err
	}

	// Find candidate active schedules for this officer near server `now`.
	// Locked in deterministic ID order (FOR UPDATE OF s) to prevent deadlocks.
	nowJkt := now.In(JakartaLoc)
	todayStr := nowJkt.Format("2006-01-02")
	yestStr := nowJkt.AddDate(0, 0, -1).Format("2006-01-02")
	windowStartUpper := now.Add(12 * time.Hour)
	windowEndLower := now.Add(-14 * time.Hour)
	rows, err := tx.QueryContext(ctx, `
		SELECT s.id, s.shift_config_id, s.shift_version, to_char(s.shift_date, 'YYYY-MM-DD'), to_char(ar.shift_date, 'YYYY-MM-DD'),
		       s.shift_name_snapshot, to_char(s.start_time_snapshot, 'HH24:MI'), to_char(s.end_time_snapshot, 'HH24:MI'),
		       s.crosses_midnight_snapshot, s.lateness_tolerance_minutes,
		       s.check_in_window_before_minutes, s.check_in_window_after_minutes,
		       s.absent_cutoff_minutes, s.missing_checkout_cutoff_minutes,
		       s.scheduled_start_at, s.scheduled_end_at,
		       ar.id, ar.status, ar.checked_in_at, ar.checked_out_at,
		       COALESCE(sc.is_active, true)
		FROM security_schedules s
		LEFT JOIN security_shift_configs sc ON sc.id = s.shift_config_id
		LEFT JOIN LATERAL (
			SELECT id, shift_date, status, checked_in_at, checked_out_at
			FROM security_attendance_records
			WHERE schedule_id = s.id
			  AND (
			        (s.shift_date IS NOT NULL AND shift_date = s.shift_date)
			        OR (s.shift_date IS NULL AND shift_date IN ($5::date, $6::date))
			      )
			ORDER BY checked_in_at DESC NULLS LAST, created_at DESC
			LIMIT 1
		) ar ON true
		WHERE s.rt_id = $1
		  AND s.user_id = $2
		  AND s.status = 'scheduled'
		  AND s.is_active = true
		  AND (
		        s.scheduled_start_at IS NULL
		        OR (s.scheduled_start_at <= $3 AND s.scheduled_end_at >= $4)
		      )
		ORDER BY s.id ASC
		FOR UPDATE OF s
	`, rtID, userID, windowStartUpper, windowEndLower, todayStr, yestStr)
	if err != nil {
		return nil, "", "", err
	}

	type candidate struct {
		scheduleID, shiftConfigID, shiftDate, shiftName, startTime, endTime string
		shiftVersion, tolMin, winBefore, winAfter, absentMin, missOutMin    int
		crossesMidnight, isContinuous, shiftConfigActive                    bool
		schedStart, schedEnd                                                time.Time
		attID, attStatus                                                    sql.NullString
		checkedIn, checkedOut                                               sql.NullTime
	}
	var candidates []candidate
	for rows.Next() {
		var c candidate
		var schedDateNull, arDateNull sql.NullString
		var schedStartNull, schedEndNull sql.NullTime
		if err := rows.Scan(
			&c.scheduleID, &c.shiftConfigID, &c.shiftVersion, &schedDateNull, &arDateNull,
			&c.shiftName, &c.startTime, &c.endTime, &c.crossesMidnight,
			&c.tolMin, &c.winBefore, &c.winAfter, &c.absentMin, &c.missOutMin,
			&schedStartNull, &schedEndNull,
			&c.attID, &c.attStatus, &c.checkedIn, &c.checkedOut,
			&c.shiftConfigActive,
		); err != nil {
			rows.Close()
			return nil, "", "", err
		}
		c.isContinuous = !schedDateNull.Valid
		if schedDateNull.Valid {
			c.shiftDate = schedDateNull.String
		} else if arDateNull.Valid {
			c.shiftDate = arDateNull.String
		}
		if schedStartNull.Valid && schedEndNull.Valid {
			c.schedStart = schedStartNull.Time
			c.schedEnd = schedEndNull.Time
		} else {
			var cinPtr, coutPtr *time.Time
			if c.checkedIn.Valid {
				t := c.checkedIn.Time
				cinPtr = &t
			}
			if c.checkedOut.Valid {
				t := c.checkedOut.Time
				coutPtr = &t
			}
			if occ, occErr := ResolveOperationalShiftOccurrence(
				now,
				c.startTime,
				c.endTime,
				c.crossesMidnight,
				c.winBefore,
				c.winAfter,
				c.missOutMin,
				cinPtr,
				coutPtr,
			); occErr == nil {
				c.schedStart = occ.ShiftStart
				c.schedEnd = occ.ShiftEnd
				c.shiftDate = occ.ShiftDate
				c.crossesMidnight = occ.IsOvernight
			}
		}

		if c.isContinuous && arDateNull.Valid && arDateNull.String != c.shiftDate {
			c.attID = sql.NullString{}
			c.attStatus = sql.NullString{}
			c.checkedIn = sql.NullTime{}
			c.checkedOut = sql.NullTime{}
		}

		candidates = append(candidates, c)
	}
	rows.Close()
	if len(candidates) == 0 {
		return nil, "", "", newAppError(400, "no_matching_schedule", "you do not have an active scheduled shift right now", ErrNoActiveSchedule)
	}

	targetShiftConfigID := strings.TrimSpace(shiftConfigID)
	if targetShiftConfigID != "" {
		var filtered []candidate
		for _, c := range candidates {
			if c.shiftConfigID == targetShiftConfigID || c.scheduleID == targetShiftConfigID {
				filtered = append(filtered, c)
			}
		}
		if len(filtered) > 0 {
			candidates = filtered
		}
	}

	reqAction := strings.ToLower(strings.TrimSpace(action))
	if reqAction == "" {
		reqAction = "auto"
	}
	if reqAction != "auto" && reqAction != "check_in" && reqAction != "check_out" {
		return nil, "", "", newAppError(400, "validation_error", "action must be check_in, check_out, or auto", ErrValidation)
	}

	var chosen *candidate
	resolvedAction := reqAction

	findOpenForCheckout := func() *candidate {
		for i := range candidates {
			c := &candidates[i]
			st := StatusBelumHadir
			if c.attStatus.Valid {
				st = c.attStatus.String
			}
			if c.checkedIn.Valid && !c.checkedOut.Valid && (st == StatusHadir || st == StatusTerlambat) {
				maxOut := c.schedEnd.Add(time.Duration(c.missOutMin) * time.Minute)
				if !now.After(maxOut) {
					return c
				}
			}
		}
		return nil
	}

	findOpenForCheckin := func() *candidate {
		for i := range candidates {
			c := &candidates[i]
			if !c.shiftConfigActive {
				continue
			}
			st := StatusBelumHadir
			if c.attStatus.Valid {
				st = c.attStatus.String
			}
			if c.checkedIn.Valid || st != StatusBelumHadir {
				continue
			}
			openAt, closeAt := ComputeCheckInWindow(c.schedStart, c.winBefore, c.winAfter)
			if EvaluateCheckInTime(now, openAt, closeAt) == CheckInWindowOpen {
				return c
			}
		}
		return nil
	}

	switch reqAction {
	case "check_out":
		chosen = findOpenForCheckout()
		if chosen == nil {
			for i := range candidates {
				c := &candidates[i]
				if c.checkedOut.Valid || (c.attStatus.Valid && c.attStatus.String == StatusSudahAbsenPulang) {
					return nil, "", "", newAppError(409, "already_checked_out", "you have already checked out for this shift", ErrAlreadyCheckedOut)
				}
			}
			return nil, "", "", newAppError(400, "checkout_before_checkin", "cannot check out before checking in", ErrCheckoutBeforeIn)
		}
	case "check_in":
		chosen = findOpenForCheckin()
		if chosen == nil {
			var sawTooEarly, sawInactive bool
			for i := range candidates {
				c := &candidates[i]
				if !c.shiftConfigActive {
					sawInactive = true
					continue
				}
				openAt, closeAt := ComputeCheckInWindow(c.schedStart, c.winBefore, c.winAfter)
				verdict := EvaluateCheckInTime(now, openAt, closeAt)
				if verdict == CheckInWindowTooEarly {
					sawTooEarly = true
				}
				if verdict == CheckInWindowOpen {
					if c.checkedIn.Valid && !c.checkedOut.Valid {
						return nil, "", "", newAppError(409, "already_checked_in", "you have already checked in for this shift", ErrAlreadyCheckedIn)
					}
					if c.attStatus.Valid && c.attStatus.String == StatusSudahAbsenPulang {
						return nil, "", "", newAppError(409, "already_checked_out", "shift attendance is already completed", ErrAlreadyCheckedOut)
					}
					if c.attStatus.Valid && c.attStatus.String == StatusTidakHadir {
						return nil, "", "", newAppError(400, "check_in_window_closed", "shift was already marked absent", ErrWindowClosed)
					}
				}
			}
			if sawInactive && !sawTooEarly {
				return nil, "", "", newAppError(400, "shift_inactive", "konfigurasi shift sedang nonaktif", ErrWindowClosed)
			}
			if sawTooEarly {
				return nil, "", "", newAppError(400, "check_in_window_closed", "waktu check-in belum dibuka untuk shift ini", ErrWindowClosed)
			}
			return nil, "", "", newAppError(400, "check_in_window_closed", "waktu check-in sudah berakhir untuk shift ini", ErrWindowClosed)
		}
	case "auto":
		if c := findOpenForCheckout(); c != nil {
			chosen = c
			resolvedAction = "check_out"
		} else if c := findOpenForCheckin(); c != nil {
			chosen = c
			resolvedAction = "check_in"
		} else {
			var sawTooEarly, sawInactive bool
			for i := range candidates {
				c := &candidates[i]
				if !c.shiftConfigActive {
					sawInactive = true
					continue
				}
				openAt, closeAt := ComputeCheckInWindow(c.schedStart, c.winBefore, c.winAfter)
				verdict := EvaluateCheckInTime(now, openAt, closeAt)
				if verdict == CheckInWindowTooEarly {
					sawTooEarly = true
				}
				if verdict == CheckInWindowOpen && c.attStatus.Valid && c.attStatus.String == StatusSudahAbsenPulang {
					return nil, "", "", newAppError(409, "already_checked_out", "you have already completed attendance for this shift", ErrAlreadyCheckedOut)
				}
			}
			if sawInactive && !sawTooEarly {
				return nil, "", "", newAppError(400, "shift_inactive", "konfigurasi shift sedang nonaktif", ErrWindowClosed)
			}
			if sawTooEarly {
				return nil, "", "", newAppError(400, "check_in_window_closed", "waktu check-in belum dibuka untuk shift ini", ErrWindowClosed)
			}
			return nil, "", "", newAppError(400, "check_in_window_closed", "waktu check-in sudah berakhir untuk shift ini", ErrWindowClosed)
		}
	}

	// Step 5: Advisory lock per (rtID, scheduleID, shiftDate).
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1 || ':' || $2 || ':' || $3))`, rtID, chosen.scheduleID, chosen.shiftDate); err != nil {
		return nil, "", "", err
	}

	// Step 6: Ensure attendance row exists, lock FOR UPDATE, and re-verify state.
	if !chosen.attID.Valid {
		var insertedID string
		err := tx.QueryRowContext(ctx, `
			INSERT INTO security_attendance_records (
				rt_id, schedule_id, user_id, shift_config_id, shift_version, shift_date, status, created_at, updated_at
			) VALUES ($1, $2, $3, $4, $5, $6::date, 'belum_hadir', $7, $7)
			ON CONFLICT (schedule_id, shift_date) DO UPDATE SET updated_at = security_attendance_records.updated_at
			RETURNING id
		`, rtID, chosen.scheduleID, userID, chosen.shiftConfigID, chosen.shiftVersion, chosen.shiftDate, now).Scan(&insertedID)
		if err != nil {
			return nil, "", "", err
		}
		chosen.attID = sql.NullString{String: insertedID, Valid: true}
	}

	var lockedStatus string
	var lockedCin, lockedCout sql.NullTime
	if err := tx.QueryRowContext(ctx, `
		SELECT status, checked_in_at, checked_out_at
		FROM security_attendance_records
		WHERE id = $1
		FOR UPDATE
	`, chosen.attID.String).Scan(&lockedStatus, &lockedCin, &lockedCout); err != nil {
		return nil, "", "", err
	}
	if resolvedAction == "check_in" {
		if lockedCin.Valid || lockedStatus != StatusBelumHadir {
			return nil, "", "", newAppError(409, "already_checked_in", "you have already checked in for this shift", ErrAlreadyCheckedIn)
		}
	} else {
		if !lockedCin.Valid || (lockedStatus != StatusHadir && lockedStatus != StatusTerlambat) {
			return nil, "", "", newAppError(400, "checkout_before_checkin", "cannot check out before checking in", ErrCheckoutBeforeIn)
		}
		if lockedCout.Valid {
			return nil, "", "", newAppError(409, "already_checked_out", "you have already checked out for this shift", ErrAlreadyCheckedOut)
		}
	}

	if resolvedAction == "check_in" {
		if err := reconcileExpiredOpenSessionsTx(ctx, tx, rtID, userID, chosen.attID.String, now); err != nil {
			return nil, "", "", fmt.Errorf("reconcile expired open sessions before check-in: %w", err)
		}

		deadline := chosen.schedStart.Add(time.Duration(chosen.tolMin) * time.Minute)
		status := StatusHadir
		arrival := StatusHadir
		lateMinutes := 0
		if now.After(deadline) {
			status = StatusTerlambat
			arrival = StatusTerlambat
			lateMinutes = int(now.Sub(chosen.schedStart) / time.Minute)
			if lateMinutes < 1 {
				lateMinutes = 1
			}
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE security_attendance_records
			SET status = $2,
			    arrival_status = $3,
			    late_minutes = $4,
			    attendance_method = $5,
			    check_in_device_id = $6,
			    check_in_qr_token_id = $7,
			    checked_in_at = $8,
			    updated_at = $8
			WHERE id = $1
		`, chosen.attID.String, status, arrival, lateMinutes, attendanceMethod, deviceID, qrTokenID, now); err != nil {
			if isPgUniqueConstraint(err, "uniq_security_attendance_user_open_session") {
				return nil, "", "", newAppError(409, "active_open_session_exists", "petugas masih memiliki sesi absensi aktif pada shift lain yang belum absen pulang", ErrConflict)
			}
			return nil, "", "", err
		}
	} else {
		if _, err := tx.ExecContext(ctx, `
			UPDATE security_attendance_records
			SET status = 'sudah_absen_pulang',
			    attendance_method = COALESCE(attendance_method, $2),
			    check_out_device_id = $3,
			    check_out_qr_token_id = $4,
			    checked_out_at = $5,
			    updated_at = $5
			WHERE id = $1
		`, chosen.attID.String, attendanceMethod, deviceID, qrTokenID, now); err != nil {
			return nil, "", "", err
		}
	}

	rec, err := r.getAttendanceByIDTx(ctx, tx, rtID, chosen.attID.String)
	if err != nil {
		return nil, "", "", err
	}

	msg := "Check-in berhasil dicatat"
	if resolvedAction == "check_out" {
		msg = "Check-out berhasil dicatat"
	} else if rec.Status == StatusTerlambat {
		msg = fmt.Sprintf("Check-in tercatat (Terlambat %d menit)", rec.LateMinutes)
	}
	return rec, resolvedAction, msg, nil
}

// ── GPS Attendance Adapter ───────────────────────────────────────────────────

// RecordGPSAttendance validates GPS coordinates, accuracy, freshness, and active
// RT GPS locations under the common RT configuration lock, then delegates to the
// shared attendance business flow. Never touches QR token validation.
func (r *Repository) RecordGPSAttendance(
	ctx context.Context,
	rtID, userID string,
	req GPSAttendanceRequest,
	maxAge, futureTolerance time.Duration,
	idemKey string,
	now time.Time,
) (*GPSAttendanceResult, error) {
	tx, err := r.pool.BeginTx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	// Step 1: Common RT configuration lock FIRST.
	cfg, err := r.lockRTAttendanceConfigTx(ctx, tx, rtID, nil)
	if err != nil {
		return nil, err
	}
	if cfg.ActiveMethod != AttendanceMethodGPS {
		return nil, newAppError(
			409,
			"wrong_attendance_method",
			"metode absensi aktif RT saat ini adalah QR Code; absensi GPS tidak diizinkan",
			ErrConflict,
		)
	}

	// Idempotency replay guard AFTER acquiring RT lock.
	var scopedIdemKey string
	if strings.TrimSpace(idemKey) != "" {
		scopedIdemKey = "secgps:" + userID + ":" + strings.TrimSpace(idemKey)
		var respCode int
		var respBody string
		err := tx.QueryRowContext(ctx, `
			SELECT response_code, response_body
			FROM idempotency_keys
			WHERE rt_id = $1 AND key = $2
		`, rtID, scopedIdemKey).Scan(&respCode, &respBody)
		if err == nil && respCode >= 200 && respCode < 300 {
			var cached GPSAttendanceResult
			if uErr := json.Unmarshal([]byte(respBody), &cached); uErr == nil {
				return &cached, nil
			}
		} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}

	// Step 2: Lock active GPS locations in deterministic ID order.
	rows, err := tx.QueryContext(ctx, `
		SELECT id, rt_id, name, latitude, longitude, radius_meters, is_active,
		       created_by, updated_by, created_at, updated_at
		FROM security_gps_locations
		WHERE rt_id = $1 AND is_active = true
		ORDER BY id ASC
		FOR UPDATE
	`, rtID)
	if err != nil {
		return nil, err
	}
	var activeLocs []SecurityGPSLocation
	for rows.Next() {
		var loc SecurityGPSLocation
		var updatedBy sql.NullString
		if err := rows.Scan(
			&loc.ID, &loc.RTID, &loc.Name, &loc.Latitude, &loc.Longitude,
			&loc.RadiusMeters, &loc.IsActive, &loc.CreatedBy, &updatedBy,
			&loc.CreatedAt, &loc.UpdatedAt,
		); err != nil {
			rows.Close()
			return nil, err
		}
		if updatedBy.Valid {
			v := updatedBy.String
			loc.UpdatedBy = &v
		}
		activeLocs = append(activeLocs, loc)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Validate GPS fix server-side (coordinates, accuracy, freshness, Haversine OR logic).
	match, err := ValidateGPSFix(req, cfg.MaxGPSAccuracyMeters, maxAge, futureTolerance, now, activeLocs)
	if err != nil {
		return nil, err
	}

	// Delegate to shared attendance business flow (nil deviceID, nil qrTokenID).
	rec, resolvedAction, msg, err := r.recordAttendanceCoreTx(
		ctx, tx, rtID, userID, AttendanceMethodGPS, req.Action, req.ShiftConfigID, nil, nil, now,
	)
	if err != nil {
		return nil, err
	}

	res := &GPSAttendanceResult{
		Success:          true,
		AttendanceMethod: AttendanceMethodGPS,
		Action:           resolvedAction,
		DistanceMeters:   match.DistanceMeters,
		LocationID:       match.Location.ID,
		LocationName:     match.Location.Name,
		AttendanceStatus: rec.Status,
		Record:           *rec,
		ServerTime:       now.In(JakartaLoc),
		Message:          msg,
	}

	if scopedIdemKey != "" {
		if bodyBytes, mErr := json.Marshal(res); mErr == nil {
			reqHash := HashToken(fmt.Sprintf("%s:%.6f:%.6f:%s", resolvedAction, req.Latitude, req.Longitude, req.CapturedAt))
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO idempotency_keys (rt_id, key, user_id, request_path, request_hash, response_code, response_body)
				VALUES ($1, $2, $3, '/api/v1/security/attendance/gps', $4, 200, $5)
				ON CONFLICT (rt_id, key) DO NOTHING
			`, rtID, scopedIdemKey, userID, reqHash, string(bodyBytes)); err != nil {
				return nil, err
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return res, nil
}
