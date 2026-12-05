package security

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"social-finance/internal/auth"
	httpx "social-finance/internal/http"
)

// GuestBookAccessStatus represents the backend-authoritative access evaluation
// for Buku Tamu for the authenticated user within their RT.
type GuestBookAccessStatus struct {
	ActiveMethod    string  `json:"active_method"`
	CanAccess       bool    `json:"can_access"`
	CanWrite        bool    `json:"can_write"`
	IsOnDuty        bool    `json:"is_on_duty"`
	AccessMode      string  `json:"access_mode"` // "manager" | "gps_officer" | "denied"
	Reason          string  `json:"reason,omitempty"`
	Message         string  `json:"message,omitempty"`
	ActiveSessionID *string `json:"active_session_id,omitempty"`
}

// queryActiveDutySessionIDTx checks PostgreSQL for an open, valid attendance session
// belonging strictly to (rtID, userID).
//
// An officer is considered AKTIF JAGA if and only if there is a record in
// security_attendance_records where:
//   - rt_id = $1 AND user_id = $2
//   - checked_in_at IS NOT NULL
//   - checked_out_at IS NULL
//   - status IN ('hadir', 'terlambat')
//   - marked_missing_checkout_at IS NULL
func (r *Repository) queryActiveDutySessionIDTx(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, rtID, userID string) (string, bool, error) {
	var sessionID string
	err := q.QueryRowContext(ctx, `
		SELECT id
		FROM security_attendance_records
		WHERE rt_id = $1
		  AND user_id = $2
		  AND checked_in_at IS NOT NULL
		  AND checked_out_at IS NULL
		  AND status IN ('hadir', 'terlambat')
		  AND marked_missing_checkout_at IS NULL
		ORDER BY checked_in_at DESC
		LIMIT 1
	`, rtID, userID).Scan(&sessionID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", false, nil
		}
		return "", false, err
	}
	return sessionID, true, nil
}

// authorizeGPSOfficerDutyTx enforces inside an active transaction that:
//  1. The RT's attendance_method_configs row is locked (FOR UPDATE) so this check
//     serializes with GPS Check-Out and Attendance Method Switching.
//  2. active_method == "gps" (QR Code mode never grants user-account Buku Tamu access).
//  3. The user is an active `keamanan` officer in this RT.
//  4. The user currently has an open, valid Check-In session in this RT.
func (r *Repository) authorizeGPSOfficerDutyTx(ctx context.Context, tx *sql.Tx, rtID, userID string) (string, error) {
	cfg, err := r.lockRTAttendanceConfigTx(ctx, tx, rtID, nil)
	if err != nil {
		return "", err
	}
	if cfg.ActiveMethod != AttendanceMethodGPS {
		return "", newAppError(
			http.StatusForbidden,
			"guest_book_qr_mode_only",
			"Buku Tamu hanya tersedia di perangkat absensi POS saat metode absensi QR Code aktif.",
			ErrForbidden,
		)
	}
	if _, err := r.ValidateActiveOfficer(ctx, tx, rtID, userID); err != nil {
		if errors.Is(err, ErrForbidden) {
			return "", newAppError(
				http.StatusForbidden,
				"guest_book_officer_required",
				"Akses Buku Tamu GPS hanya diperbolehkan untuk petugas Keamanan aktif di RT ini.",
				ErrForbidden,
			)
		}
		return "", err
	}
	sessionID, onDuty, err := r.queryActiveDutySessionIDTx(ctx, tx, rtID, userID)
	if err != nil {
		return "", err
	}
	if !onDuty {
		return "", newAppError(
			http.StatusForbidden,
			"guest_book_duty_required",
			"Anda belum aktif jaga. Silakan lakukan Check-In GPS terlebih dahulu untuk mengakses Buku Tamu.",
			ErrForbidden,
		)
	}
	return sessionID, nil
}

// GetGuestBookAccessStatus computes the authoritative Buku Tamu access status
// for the given user in the given RT directly from PostgreSQL state.
func (r *Repository) GetGuestBookAccessStatus(
	ctx context.Context,
	rtID, userID string,
	hasManagerPerm bool,
) (*GuestBookAccessStatus, error) {
	tx, err := r.pool.BeginTx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	cfg, err := r.lockRTAttendanceConfigTx(ctx, tx, rtID, nil)
	if err != nil {
		return nil, err
	}

	// Determine whether this user is an active Keamanan officer in this RT.
	_, officerErr := r.ValidateActiveOfficer(ctx, tx, rtID, userID)
	isActiveOfficer := officerErr == nil
	if officerErr != nil && !errors.Is(officerErr, ErrForbidden) {
		return nil, officerErr
	}

	// Non-officer managers with security.guest_book permission retain read-only monitoring access
	// in both QR Code and GPS modes.
	if hasManagerPerm && !isActiveOfficer {
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return &GuestBookAccessStatus{
			ActiveMethod: cfg.ActiveMethod,
			CanAccess:    true,
			CanWrite:     false,
			IsOnDuty:     false,
			AccessMode:   "manager",
		}, nil
	}

	if !isActiveOfficer {
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return &GuestBookAccessStatus{
			ActiveMethod: cfg.ActiveMethod,
			CanAccess:    false,
			CanWrite:     false,
			IsOnDuty:     false,
			AccessMode:   "denied",
			Reason:       "forbidden",
			Message:      "Anda tidak memiliki izin untuk mengakses Buku Tamu.",
		}, nil
	}

	// Active Keamanan officer:
	if cfg.ActiveMethod != AttendanceMethodGPS {
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return &GuestBookAccessStatus{
			ActiveMethod: cfg.ActiveMethod,
			CanAccess:    false,
			CanWrite:     false,
			IsOnDuty:     false,
			AccessMode:   "denied",
			Reason:       "qr_mode_pos_only",
			Message:      "Buku Tamu hanya tersedia di perangkat absensi POS saat metode absensi QR Code aktif.",
		}, nil
	}

	sessionID, onDuty, err := r.queryActiveDutySessionIDTx(ctx, tx, rtID, userID)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	if !onDuty {
		return &GuestBookAccessStatus{
			ActiveMethod: cfg.ActiveMethod,
			CanAccess:    false,
			CanWrite:     false,
			IsOnDuty:     false,
			AccessMode:   "denied",
			Reason:       "not_on_duty",
			Message:      "Anda belum aktif jaga. Silakan lakukan Check-In GPS terlebih dahulu untuk mengakses Buku Tamu.",
		}, nil
	}

	sid := sessionID
	return &GuestBookAccessStatus{
		ActiveMethod:    cfg.ActiveMethod,
		CanAccess:       true,
		CanWrite:        true,
		IsOnDuty:        true,
		AccessMode:      "gps_officer",
		ActiveSessionID: &sid,
	}, nil
}

// AuthorizeGPSOfficerDuty verifies in a locked transaction that the user is an
// active Keamanan officer currently on duty in GPS mode for rtID.
func (r *Repository) AuthorizeGPSOfficerDuty(ctx context.Context, rtID, userID string) (string, error) {
	tx, err := r.pool.BeginTx(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()

	sessionID, err := r.authorizeGPSOfficerDutyTx(ctx, tx, rtID, userID)
	if err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return sessionID, nil
}

// CreateGuestBookAsGPSOfficer atomically verifies GPS active-duty authorization
// (serialized with GPS Check-Out via lockRTAttendanceConfigTx) and inserts the
// guest book entry with NULL device_id.
func (r *Repository) CreateGuestBookAsGPSOfficer(
	ctx context.Context,
	rtID, officerUserID string,
	req CreateGuestBookRequest,
	now time.Time,
) (*GuestBookEntry, error) {
	tx, err := r.pool.BeginTx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := r.authorizeGPSOfficerDutyTx(ctx, tx, rtID, officerUserID); err != nil {
		return nil, err
	}
	if err := validateGuestBookRequest(&req); err != nil {
		return nil, err
	}

	if req.HostHouseholdID != nil && strings.TrimSpace(*req.HostHouseholdID) != "" {
		var cnt int
		if err := tx.QueryRowContext(ctx, `
			SELECT COUNT(*)
			FROM household_occupancies ho
			JOIN households h ON h.id = ho.household_id
			WHERE ho.id = $1 AND h.rt_id = $2
		`, strings.TrimSpace(*req.HostHouseholdID), rtID).Scan(&cnt); err != nil {
			return nil, err
		}
		if cnt == 0 {
			return nil, newAppError(http.StatusBadRequest, "invalid_household", "host household does not exist in this RT", ErrValidation)
		}
	}

	var id string
	err = tx.QueryRowContext(ctx, `
		INSERT INTO security_guest_books (
			rt_id, device_id, guest_name, phone, purpose, host_household_id,
			destination_label, vehicle_plate, notes, photo_key, checked_in_at, created_at, updated_at
		) VALUES ($1, NULL, $2, $3, $4, $5, $6, $7, $8, $9, $10, $10, $10)
		RETURNING id
	`, rtID, strings.TrimSpace(req.GuestName), req.Phone, strings.TrimSpace(req.Purpose),
		req.HostHouseholdID, strings.TrimSpace(req.DestinationLabel), req.VehiclePlate, req.Notes, req.PhotoKey, now).Scan(&id)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return r.GetGuestBookByID(ctx, rtID, id)
}

// CheckoutGuestBookAsGPSOfficer atomically verifies GPS active-duty authorization
// (serialized with GPS Check-Out via lockRTAttendanceConfigTx) and checks out the
// guest book entry belonging to rtID.
func (r *Repository) CheckoutGuestBookAsGPSOfficer(
	ctx context.Context,
	rtID, officerUserID, entryID string,
	now time.Time,
) (*GuestBookEntry, error) {
	tx, err := r.pool.BeginTx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := r.authorizeGPSOfficerDutyTx(ctx, tx, rtID, officerUserID); err != nil {
		return nil, err
	}

	var checkedOut sql.NullTime
	err = tx.QueryRowContext(ctx, `
		SELECT checked_out_at
		FROM security_guest_books
		WHERE id = $1 AND rt_id = $2
		FOR UPDATE
	`, entryID, rtID).Scan(&checkedOut)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, newAppError(http.StatusNotFound, "not_found", "guest book entry not found", ErrNotFound)
		}
		return nil, err
	}
	if checkedOut.Valid {
		return nil, newAppError(http.StatusConflict, "already_checked_out", "guest has already checked out", ErrConflict)
	}

	_, err = tx.ExecContext(ctx, `
		UPDATE security_guest_books
		SET checked_out_at = $2, checkout_device_id = NULL, updated_at = $2
		WHERE id = $1 AND rt_id = $3
	`, entryID, now, rtID)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return r.GetGuestBookByID(ctx, rtID, entryID)
}

func (r *Repository) GuestBookPhotoBelongsToRT(ctx context.Context, rtID, photoKey string) (bool, error) {
	var exists bool
	err := r.pool.Raw().QueryRowContext(ctx, `
		SELECT EXISTS(
			SELECT 1
			FROM security_guest_books
			WHERE rt_id = $1 AND photo_key = $2
		)
	`, rtID, photoKey).Scan(&exists)
	if err != nil {
		return false, err
	}
	return exists, nil
}

// ── Service Methods ──────────────────────────────────────────────────────────

func (s *Service) GuestBookPhotoBelongsToRT(ctx context.Context, rtID, photoKey string) (bool, error) {
	if strings.TrimSpace(photoKey) == "" || strings.Contains(photoKey, "..") {
		return false, nil
	}
	return s.repo.GuestBookPhotoBelongsToRT(ctx, rtID, photoKey)
}

func (s *Service) GetGuestBookAccessStatus(ctx context.Context, rtID, userID string, hasManagerPerm bool) (*GuestBookAccessStatus, error) {
	return s.repo.GetGuestBookAccessStatus(ctx, rtID, userID, hasManagerPerm)
}

func (s *Service) AuthorizeGPSOfficerDuty(ctx context.Context, rtID, userID string) (string, error) {
	return s.repo.AuthorizeGPSOfficerDuty(ctx, rtID, userID)
}

func (s *Service) GetGuestBookByID(ctx context.Context, rtID, entryID string) (*GuestBookEntry, error) {
	if _, err := uuid.Parse(entryID); err != nil {
		return nil, newAppError(http.StatusBadRequest, "validation_error", "invalid guest book entry id", ErrValidation)
	}
	return s.repo.GetGuestBookByID(ctx, rtID, entryID)
}

func validateGuestBookRequest(req *CreateGuestBookRequest) error {
	if len(strings.TrimSpace(req.GuestName)) < 2 || len(req.GuestName) > 120 {
		return newAppError(http.StatusBadRequest, "validation_error", "guest_name must be 2..120 characters", ErrValidation)
	}
	if len(strings.TrimSpace(req.Purpose)) < 2 || len(req.Purpose) > 250 {
		return newAppError(http.StatusBadRequest, "validation_error", "purpose must be 2..250 characters", ErrValidation)
	}
	if len(strings.TrimSpace(req.DestinationLabel)) < 1 || len(req.DestinationLabel) > 120 {
		return newAppError(http.StatusBadRequest, "validation_error", "destination_label is required", ErrValidation)
	}
	if req.Phone != nil {
		p := strings.TrimSpace(*req.Phone)
		if p == "" {
			req.Phone = nil
		} else if len(p) > 25 {
			return newAppError(http.StatusBadRequest, "validation_error", "phone number too long", ErrValidation)
		} else {
			req.Phone = &p
		}
	}
	if req.HostHouseholdID != nil {
		h := strings.TrimSpace(*req.HostHouseholdID)
		if h == "" {
			req.HostHouseholdID = nil
		} else if _, err := uuid.Parse(h); err != nil {
			return newAppError(http.StatusBadRequest, "validation_error", "invalid host_household_id", ErrValidation)
		} else {
			req.HostHouseholdID = &h
		}
	}
	return nil
}

func (s *Service) CreateGuestBookAsGPSOfficer(ctx context.Context, rtID, officerUserID string, req CreateGuestBookRequest) (*GuestBookEntry, error) {
	return s.repo.CreateGuestBookAsGPSOfficer(ctx, rtID, officerUserID, req, s.NowUTC())
}

func (s *Service) CheckoutGuestBookAsGPSOfficer(ctx context.Context, rtID, officerUserID, entryID string) (*GuestBookEntry, error) {
	if _, err := uuid.Parse(entryID); err != nil {
		return nil, newAppError(http.StatusBadRequest, "validation_error", "invalid guest book entry id", ErrValidation)
	}
	return s.repo.CheckoutGuestBookAsGPSOfficer(ctx, rtID, officerUserID, entryID, s.NowUTC())
}

// ── HTTP Handlers ────────────────────────────────────────────────────────────

// authorizeGuestBookRead enforces centralized read authorization for user-authenticated
// Buku Tamu endpoints:
//   - Non-Keamanan managers with `security.guest_book` permission: allowed (both QR & GPS modes).
//   - Active Keamanan officers: allowed ONLY when RT active_method == "gps" AND currently on duty.
//   - Everyone else: denied with 403.
func (h *Handler) authorizeGuestBookRead(ctx context.Context, ac *auth.AuthContext, rtID string) (*GuestBookAccessStatus, error) {
	hasManagerPerm, err := h.hasAnyPermission(ctx, ac, "security.guest_book")
	if err != nil {
		return nil, err
	}
	status, err := h.svc.GetGuestBookAccessStatus(ctx, rtID, ac.UserID, hasManagerPerm)
	if err != nil {
		return nil, err
	}
	if !status.CanAccess {
		code := "forbidden"
		switch status.Reason {
		case "qr_mode_pos_only":
			code = "guest_book_qr_mode_only"
		case "not_on_duty":
			code = "guest_book_duty_required"
		}
		msg := status.Message
		if msg == "" {
			msg = "forbidden: Buku Tamu access denied"
		}
		return nil, newAppError(http.StatusForbidden, code, msg, ErrForbidden)
	}
	return status, nil
}

// GetGuestBookAccess handles GET /api/v1/security/guest-books/access.
func (h *Handler) GetGuestBookAccess(w http.ResponseWriter, r *http.Request) {
	ac, rtID, ok := h.authAndRT(w, r)
	if !ok {
		return
	}
	hasManagerPerm, err := h.hasAnyPermission(r.Context(), ac, "security.guest_book")
	if err != nil {
		httpx.WriteInternalServerError(w, "permission check failed")
		return
	}
	status, err := h.svc.GetGuestBookAccessStatus(r.Context(), rtID, ac.UserID, hasManagerPerm)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

// GetGuestBookDetail handles GET /api/v1/security/guest-books/{id}.
func (h *Handler) GetGuestBookDetail(w http.ResponseWriter, r *http.Request) {
	ac, rtID, ok := h.authAndRT(w, r)
	if !ok {
		return
	}
	if _, err := h.authorizeGuestBookRead(r.Context(), ac, rtID); err != nil {
		writeServiceError(w, err)
		return
	}
	entryID := chi.URLParam(r, "id")
	entry, err := h.svc.GetGuestBookByID(r.Context(), rtID, entryID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, entry)
}

// CreateGuestBookOfficer handles POST /api/v1/security/guest-books.
// Strictly requires GPS mode + active Keamanan officer currently on duty.
func (h *Handler) CreateGuestBookOfficer(w http.ResponseWriter, r *http.Request) {
	ac, rtID, ok := h.authAndRT(w, r)
	if !ok {
		return
	}
	var req CreateGuestBookRequest
	if err := decodeJSON(r, &req); err != nil {
		httpx.WriteValidationError(w, "invalid request body", nil)
		return
	}
	created, err := h.svc.CreateGuestBookAsGPSOfficer(r.Context(), rtID, ac.UserID, req)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

// CheckoutGuestBookOfficer handles POST /api/v1/security/guest-books/{id}/checkout.
// Strictly requires GPS mode + active Keamanan officer currently on duty.
func (h *Handler) CheckoutGuestBookOfficer(w http.ResponseWriter, r *http.Request) {
	ac, rtID, ok := h.authAndRT(w, r)
	if !ok {
		return
	}
	entryID := chi.URLParam(r, "id")
	updated, err := h.svc.CheckoutGuestBookAsGPSOfficer(r.Context(), rtID, ac.UserID, entryID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}
