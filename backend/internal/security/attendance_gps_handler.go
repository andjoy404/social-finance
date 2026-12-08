package security

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	httpx "social-finance/internal/http"
)

// ── Attendance Settings & Method Switching Handlers ──────────────────────────

// GetAttendanceSettings handles GET /api/v1/security/settings.
// Returns the active attendance method and RT GPS accuracy threshold for the
// authenticated user's validated RT scope.
func (h *Handler) GetAttendanceSettings(w http.ResponseWriter, r *http.Request) {
	_, rtID, ok := h.authAndRT(w, r)
	if !ok {
		return
	}
	cfg, err := h.svc.GetAttendanceSettings(r.Context(), rtID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

// SwitchAttendanceMethod handles PATCH /api/v1/security/settings/method.
// Requires security.device.manage permission via the official PermissionResolver.
func (h *Handler) SwitchAttendanceMethod(w http.ResponseWriter, r *http.Request) {
	ac, rtID, ok := h.authAndRT(w, r)
	if !ok {
		return
	}
	allowed, err := h.hasAnyPermission(r.Context(), ac, "security.device.manage")
	if err != nil {
		writeServiceError(w, err)
		return
	}
	if !allowed {
		httpx.WriteForbidden(w, "forbidden: missing security.device.manage permission")
		return
	}

	var req UpdateAttendanceMethodRequest
	if err := decodeJSON(r, &req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", "invalid JSON payload")
		return
	}
	cfg, err := h.svc.SwitchAttendanceMethod(r.Context(), rtID, ac.UserID, req, r.RemoteAddr)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

// UpdateGPSAccuracy handles PATCH /api/v1/security/settings/gps-accuracy.
// Requires security.device.manage permission via the official PermissionResolver.
func (h *Handler) UpdateGPSAccuracy(w http.ResponseWriter, r *http.Request) {
	ac, rtID, ok := h.authAndRT(w, r)
	if !ok {
		return
	}
	allowed, err := h.hasAnyPermission(r.Context(), ac, "security.device.manage")
	if err != nil {
		writeServiceError(w, err)
		return
	}
	if !allowed {
		httpx.WriteForbidden(w, "forbidden: missing security.device.manage permission")
		return
	}

	var req UpdateGPSAccuracyRequest
	if err := decodeJSON(r, &req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", "invalid JSON payload")
		return
	}
	cfg, err := h.svc.UpdateGPSAccuracy(r.Context(), rtID, ac.UserID, req, r.RemoteAddr)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

// ── GPS Location Management Handlers ─────────────────────────────────────────

// ListGPSLocations handles GET /api/v1/security/gps-locations.
// Managers with security.device.manage receive all RT locations (active + inactive).
// Other authenticated RT members (e.g. security officers in GPS mode) receive active locations only.
func (h *Handler) ListGPSLocations(w http.ResponseWriter, r *http.Request) {
	ac, rtID, ok := h.authAndRT(w, r)
	if !ok {
		return
	}
	isManager, err := h.hasAnyPermission(r.Context(), ac, "security.device.manage")
	if err != nil {
		writeServiceError(w, err)
		return
	}
	activeOnly := !isManager || r.URL.Query().Get("active_only") == "true"
	locs, err := h.svc.ListGPSLocations(r.Context(), rtID, activeOnly)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": locs})
}

// CreateGPSLocation handles POST /api/v1/security/gps-locations.
func (h *Handler) CreateGPSLocation(w http.ResponseWriter, r *http.Request) {
	ac, rtID, ok := h.authAndRT(w, r)
	if !ok {
		return
	}
	allowed, err := h.hasAnyPermission(r.Context(), ac, "security.device.manage")
	if err != nil {
		writeServiceError(w, err)
		return
	}
	if !allowed {
		httpx.WriteForbidden(w, "forbidden: missing security.device.manage permission")
		return
	}

	var req CreateGPSLocationRequest
	if err := decodeJSON(r, &req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", "invalid JSON payload")
		return
	}
	loc, err := h.svc.CreateGPSLocation(r.Context(), rtID, ac.UserID, req, r.RemoteAddr)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, loc)
}

// UpdateGPSLocation handles PATCH /api/v1/security/gps-locations/{id}.
func (h *Handler) UpdateGPSLocation(w http.ResponseWriter, r *http.Request) {
	ac, rtID, ok := h.authAndRT(w, r)
	if !ok {
		return
	}
	allowed, err := h.hasAnyPermission(r.Context(), ac, "security.device.manage")
	if err != nil {
		writeServiceError(w, err)
		return
	}
	if !allowed {
		httpx.WriteForbidden(w, "forbidden: missing security.device.manage permission")
		return
	}

	var req UpdateGPSLocationRequest
	if err := decodeJSON(r, &req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", "invalid JSON payload")
		return
	}
	loc, err := h.svc.UpdateGPSLocation(r.Context(), rtID, chi.URLParam(r, "id"), ac.UserID, req, r.RemoteAddr)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, loc)
}

// DeleteGPSLocation handles DELETE /api/v1/security/gps-locations/{id} (audit-safe soft deactivation).
func (h *Handler) DeleteGPSLocation(w http.ResponseWriter, r *http.Request) {
	ac, rtID, ok := h.authAndRT(w, r)
	if !ok {
		return
	}
	allowed, err := h.hasAnyPermission(r.Context(), ac, "security.device.manage")
	if err != nil {
		writeServiceError(w, err)
		return
	}
	if !allowed {
		httpx.WriteForbidden(w, "forbidden: missing security.device.manage permission")
		return
	}

	loc, err := h.svc.DeleteGPSLocation(r.Context(), rtID, chi.URLParam(r, "id"), ac.UserID, r.RemoteAddr)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, loc)
}

// ── GPS Attendance Handler ───────────────────────────────────────────────────

// RecordGPSAttendance handles POST /api/v1/security/attendance/gps.
// Identity (user_id) and tenant (rt_id) are strictly derived from the auth context;
// unknown fields (including user_id, officer_id, rt_id, attendance_method) are rejected.
func (h *Handler) RecordGPSAttendance(w http.ResponseWriter, r *http.Request) {
	ac, rtID, ok := h.authAndRT(w, r)
	if !ok {
		return
	}
	var req GPSAttendanceRequest
	if err := decodeJSON(r, &req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", "invalid JSON payload")
		return
	}
	res, err := h.svc.RecordGPSAttendance(r.Context(), rtID, ac.UserID, req, r.Header.Get("Idempotency-Key"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
