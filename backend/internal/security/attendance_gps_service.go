package security

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ── Attendance Method Settings & GPS Location Management ─────────────────────

func (s *Service) GetAttendanceSettings(ctx context.Context, rtID string) (*AttendanceMethodConfig, error) {
	return s.repo.GetAttendanceMethodConfig(ctx, rtID)
}

func (s *Service) SwitchAttendanceMethod(
	ctx context.Context,
	rtID, actorID string,
	req UpdateAttendanceMethodRequest,
	ip string,
) (*AttendanceMethodConfig, error) {
	target := strings.ToLower(strings.TrimSpace(req.ActiveMethod))
	if !ValidAttendanceMethod(target) {
		return nil, newAppError(400, "invalid_attendance_method", "active_method must be 'qr_code' or 'gps'", ErrValidation)
	}
	return s.repo.SwitchAttendanceMethod(ctx, rtID, actorID, target, s.NowUTC(), ip)
}

func (s *Service) UpdateGPSAccuracy(
	ctx context.Context,
	rtID, actorID string,
	req UpdateGPSAccuracyRequest,
	ip string,
) (*AttendanceMethodConfig, error) {
	if req.MaxGPSAccuracyMeters <= 0 {
		return nil, newAppError(400, "validation_error", "max_gps_accuracy_meters must be greater than 0", ErrValidation)
	}
	return s.repo.UpdateGPSAccuracy(ctx, rtID, actorID, req.MaxGPSAccuracyMeters, s.NowUTC(), ip)
}

func (s *Service) ListGPSLocations(ctx context.Context, rtID string, activeOnly bool) ([]SecurityGPSLocation, error) {
	return s.repo.ListGPSLocations(ctx, rtID, activeOnly)
}

func (s *Service) CreateGPSLocation(
	ctx context.Context,
	rtID, actorID string,
	req CreateGPSLocationRequest,
	ip string,
) (*SecurityGPSLocation, error) {
	return s.repo.CreateGPSLocation(ctx, rtID, actorID, req, s.NowUTC(), ip)
}

func (s *Service) UpdateGPSLocation(
	ctx context.Context,
	rtID, locationID, actorID string,
	req UpdateGPSLocationRequest,
	ip string,
) (*SecurityGPSLocation, error) {
	if _, err := uuid.Parse(locationID); err != nil {
		return nil, newAppError(400, "validation_error", "invalid gps location id", ErrValidation)
	}
	return s.repo.UpdateGPSLocation(ctx, rtID, locationID, actorID, req, s.NowUTC(), ip)
}

func (s *Service) DeleteGPSLocation(
	ctx context.Context,
	rtID, locationID, actorID string,
	ip string,
) (*SecurityGPSLocation, error) {
	if _, err := uuid.Parse(locationID); err != nil {
		return nil, newAppError(400, "validation_error", "invalid gps location id", ErrValidation)
	}
	return s.repo.DeleteGPSLocation(ctx, rtID, locationID, actorID, s.NowUTC(), ip)
}

// RecordGPSAttendance processes GPS check-in/check-out using the officer's own authenticated
// identity and server-resolved RT scope. Uses proposed configurable defaults for GPS fix
// freshness (30s) and future timestamp tolerance (5s).
func (s *Service) RecordGPSAttendance(
	ctx context.Context,
	rtID, userID string,
	req GPSAttendanceRequest,
	idemKey string,
) (*GPSAttendanceResult, error) {
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action == "" {
		action = "auto"
	}
	if action != "auto" && action != "check_in" && action != "check_out" {
		return nil, newAppError(400, "validation_error", "action must be check_in, check_out, or auto", ErrValidation)
	}
	req.Action = action
	return s.repo.RecordGPSAttendance(
		ctx,
		rtID,
		userID,
		req,
		DefaultGPSFixMaxAge,
		DefaultGPSFutureTolerance,
		idemKey,
		s.NowUTC(),
	)
}

// RecordGPSAttendanceWithPolicy allows tests or future runtime config to override
// GPS fix max age and future timestamp tolerance deterministically.
func (s *Service) RecordGPSAttendanceWithPolicy(
	ctx context.Context,
	rtID, userID string,
	req GPSAttendanceRequest,
	maxAge, futureTolerance time.Duration,
	idemKey string,
) (*GPSAttendanceResult, error) {
	return s.repo.RecordGPSAttendance(ctx, rtID, userID, req, maxAge, futureTolerance, idemKey, s.NowUTC())
}
