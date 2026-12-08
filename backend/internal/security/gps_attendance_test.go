package security

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"social-finance/internal/auth"
	"social-finance/internal/testutil"
)

// ── 1. Unit Tests: GPS Validation & Haversine ────────────────────────────────

func TestGPSValidation_UnitMatrix(t *testing.T) {
	now := time.Date(2026, 12, 5, 8, 0, 0, 0, time.UTC)
	posUtama := SecurityGPSLocation{
		ID:           "loc-1",
		Name:         "Pos Utama",
		Latitude:     -6.200000,
		Longitude:    106.816666,
		RadiusMeters: 50,
		IsActive:     true,
	}
	posGerbang := SecurityGPSLocation{
		ID:           "loc-2",
		Name:         "Pos Gerbang",
		Latitude:     -6.202000,
		Longitude:    106.816666,
		RadiusMeters: 60,
		IsActive:     true,
	}
	posInactive := SecurityGPSLocation{
		ID:           "loc-3",
		Name:         "Pos Nonaktif",
		Latitude:     -6.205000,
		Longitude:    106.816666,
		RadiusMeters: 100,
		IsActive:     false,
	}

	t.Run("haversine zero distance and known offset", func(t *testing.T) {
		if d := HaversineMeters(-6.2, 106.816666, -6.2, 106.816666); d != 0 {
			t.Fatalf("expected 0m, got %f", d)
		}
		// ~111.195m per 0.001 degree latitude
		d := HaversineMeters(-6.200000, 106.816666, -6.201000, 106.816666)
		if d < 110.0 || d > 112.5 {
			t.Fatalf("unexpected haversine distance for 0.001 deg lat: %f", d)
		}
	})

	t.Run("rejects invalid coordinates, NaN, and Infinity", func(t *testing.T) {
		badCoords := [][2]float64{
			{-91, 106},
			{91, 106},
			{-6.2, -181},
			{-6.2, 181},
			{math.NaN(), 106.8},
			{-6.2, math.NaN()},
			{math.Inf(1), 106.8},
			{-6.2, math.Inf(-1)},
		}
		for _, c := range badCoords {
			_, err := ValidateGPSFix(GPSAttendanceRequest{
				Action:         "check_in",
				Latitude:       c[0],
				Longitude:      c[1],
				AccuracyMeters: 5,
				CapturedAt:     now.Format(time.RFC3339),
			}, 10, 30*time.Second, 5*time.Second, now, []SecurityGPSLocation{posUtama})
			if err == nil {
				t.Fatalf("expected error for coords (%v, %v)", c[0], c[1])
			}
		}
	})

	t.Run("accuracy threshold checks", func(t *testing.T) {
		pos10m := SecurityGPSLocation{
			ID:           "loc-10m",
			Name:         "Pos 10m",
			Latitude:     posUtama.Latitude,
			Longitude:    posUtama.Longitude,
			RadiusMeters: 10,
			IsActive:     true,
		}
		// Exact RT threshold (10m) on 10m post passes
		res, err := ValidateGPSFix(GPSAttendanceRequest{
			Action:         "check_in",
			Latitude:       pos10m.Latitude,
			Longitude:      pos10m.Longitude,
			AccuracyMeters: 10.0,
			CapturedAt:     now.Format(time.RFC3339),
		}, 10, 30*time.Second, 5*time.Second, now, []SecurityGPSLocation{pos10m})
		if err != nil || res.Location.ID != pos10m.ID {
			t.Fatalf("expected pass at exact accuracy threshold on 10m post, got res=%+v err=%v", res, err)
		}

		// Exceeding effective limit MAX(10, 10)=10m rejected
		for _, badAcc := range []float64{0, -3, 10.1, math.NaN(), math.Inf(1)} {
			_, err := ValidateGPSFix(GPSAttendanceRequest{
				Action:         "check_in",
				Latitude:       pos10m.Latitude,
				Longitude:      pos10m.Longitude,
				AccuracyMeters: badAcc,
				CapturedAt:     now.Format(time.RFC3339),
			}, 10, 30*time.Second, 5*time.Second, now, []SecurityGPSLocation{pos10m})
			if err == nil {
				t.Fatalf("expected accuracy rejection for %v on 10m post", badAcc)
			}
		}

		// Larger post (50m) allows up to MAX(10, 50)=50m and rejects 50.1m
		res, err = ValidateGPSFix(GPSAttendanceRequest{
			Action:         "check_in",
			Latitude:       posUtama.Latitude,
			Longitude:      posUtama.Longitude,
			AccuracyMeters: 25.0,
			CapturedAt:     now.Format(time.RFC3339),
		}, 10, 30*time.Second, 5*time.Second, now, []SecurityGPSLocation{posUtama})
		if err != nil || res.Location.ID != posUtama.ID {
			t.Fatalf("expected pass for 25m accuracy inside 50m post, got res=%+v err=%v", res, err)
		}
		if _, err := ValidateGPSFix(GPSAttendanceRequest{
			Action:         "check_in",
			Latitude:       posUtama.Latitude,
			Longitude:      posUtama.Longitude,
			AccuracyMeters: 50.1,
			CapturedAt:     now.Format(time.RFC3339),
		}, 10, 30*time.Second, 5*time.Second, now, []SecurityGPSLocation{posUtama}); err == nil {
			t.Fatalf("expected rejection for 50.1m accuracy on 50m post")
		}
	})

	t.Run("stale fix and future timestamp checks", func(t *testing.T) {
		// 31s old -> stale
		_, err := ValidateGPSFix(GPSAttendanceRequest{
			Action:         "check_in",
			Latitude:       posUtama.Latitude,
			Longitude:      posUtama.Longitude,
			AccuracyMeters: 5,
			CapturedAt:     now.Add(-31 * time.Second).Format(time.RFC3339),
		}, 10, 30*time.Second, 5*time.Second, now, []SecurityGPSLocation{posUtama})
		var appErr *AppError
		if !errors.As(err, &appErr) || appErr.Code != "gps_fix_stale" {
			t.Fatalf("expected gps_fix_stale, got %v", err)
		}

		// 6s in future -> rejected
		_, err = ValidateGPSFix(GPSAttendanceRequest{
			Action:         "check_in",
			Latitude:       posUtama.Latitude,
			Longitude:      posUtama.Longitude,
			AccuracyMeters: 5,
			CapturedAt:     now.Add(6 * time.Second).Format(time.RFC3339),
		}, 10, 30*time.Second, 5*time.Second, now, []SecurityGPSLocation{posUtama})
		if !errors.As(err, &appErr) || appErr.Code != "gps_future_timestamp" {
			t.Fatalf("expected gps_future_timestamp, got %v", err)
		}

		// 3s in future -> within 5s tolerance -> passes
		if _, err := ValidateGPSFix(GPSAttendanceRequest{
			Action:         "check_in",
			Latitude:       posUtama.Latitude,
			Longitude:      posUtama.Longitude,
			AccuracyMeters: 5,
			CapturedAt:     now.Add(3 * time.Second).Format(time.RFC3339),
		}, 10, 30*time.Second, 5*time.Second, now, []SecurityGPSLocation{posUtama}); err != nil {
			t.Fatalf("expected pass within future tolerance, got %v", err)
		}
	})

	t.Run("mock location mitigation rejects mock flag", func(t *testing.T) {
		_, err := ValidateGPSFix(GPSAttendanceRequest{
			Action:         "check_in",
			Latitude:       posUtama.Latitude,
			Longitude:      posUtama.Longitude,
			AccuracyMeters: 5,
			CapturedAt:     now.Format(time.RFC3339),
			IsMockLocation: true,
		}, 10, 30*time.Second, 5*time.Second, now, []SecurityGPSLocation{posUtama})
		var appErr *AppError
		if !errors.As(err, &appErr) || appErr.Code != "gps_mock_location_detected" {
			t.Fatalf("expected gps_mock_location_detected, got %v", err)
		}
	})

	t.Run("multiple active locations OR logic, inactive ignored, outside radius, no active locations", func(t *testing.T) {
		// Matches 2nd active location (Pos Gerbang) while ~222m away from Pos Utama
		res, err := ValidateGPSFix(GPSAttendanceRequest{
			Action:         "check_in",
			Latitude:       posGerbang.Latitude + 0.0002, // ~22m from Pos Gerbang
			Longitude:      posGerbang.Longitude,
			AccuracyMeters: 8,
			CapturedAt:     now.Format(time.RFC3339),
		}, 10, 30*time.Second, 5*time.Second, now, []SecurityGPSLocation{posUtama, posGerbang, posInactive})
		if err != nil || res.Location.ID != posGerbang.ID {
			t.Fatalf("expected match on Pos Gerbang via OR logic, got res=%+v err=%v", res, err)
		}

		// Inside inactive location only -> rejected as outside active radius
		_, err = ValidateGPSFix(GPSAttendanceRequest{
			Action:         "check_in",
			Latitude:       posInactive.Latitude,
			Longitude:      posInactive.Longitude,
			AccuracyMeters: 5,
			CapturedAt:     now.Format(time.RFC3339),
		}, 10, 30*time.Second, 5*time.Second, now, []SecurityGPSLocation{posUtama, posGerbang, posInactive})
		var appErr *AppError
		if !errors.As(err, &appErr) || appErr.Code != "gps_outside_radius" {
			t.Fatalf("expected gps_outside_radius for inactive location, got %v", err)
		}

		// Zero active locations -> gps_no_active_locations
		_, err = ValidateGPSFix(GPSAttendanceRequest{
			Action:         "check_in",
			Latitude:       posInactive.Latitude,
			Longitude:      posInactive.Longitude,
			AccuracyMeters: 5,
			CapturedAt:     now.Format(time.RFC3339),
		}, 10, 30*time.Second, 5*time.Second, now, []SecurityGPSLocation{posInactive})
		if !errors.As(err, &appErr) || appErr.Code != "gps_no_active_locations" {
			t.Fatalf("expected gps_no_active_locations, got %v", err)
		}
	})
}

// ── Test Fixture Helper ──────────────────────────────────────────────────────

type qrGpsFixture struct {
	rtID         string
	otherRTID    string
	ketuaID      string
	ketuaMemID   string
	officerID    string
	wargaID      string
	scheduleID   string
	shiftCfgID   string
	deviceID     string
	rawQRToken   string
	shiftStart   time.Time
	repo         *Repository
	svc          *Service
	handler      *Handler
}

func setupQRGPSFixture(t *testing.T) *qrGpsFixture {
	t.Helper()
	pool := testutil.GetTestPool(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]

	var rtID, otherRTID string
	u1, u2 := uuid.New(), uuid.New()
	rw1 := 100000 + int(u1[0])*1000 + int(u1[1])*10 + int(u1[2]%10)
	rw2 := 500000 + int(u2[0])*1000 + int(u2[1])*10 + int(u2[2]%10)
	if err := pool.Raw().QueryRowContext(ctx, `
		INSERT INTO rts (name, rt, rw, is_active) VALUES ($1, $2, $3, true) RETURNING id
	`, "RT GPS "+suffix, u1.String()[:6], rw1).Scan(&rtID); err != nil {
		t.Fatalf("insert rt: %v", err)
	}
	if err := pool.Raw().QueryRowContext(ctx, `
		INSERT INTO rts (name, rt, rw, is_active) VALUES ($1, $2, $3, true) RETURNING id
	`, "RT Other "+suffix, u2.String()[:6], rw2).Scan(&otherRTID); err != nil {
		t.Fatalf("insert other rt: %v", err)
	}

	insertUser := func(prefix, role, jabatan string) (string, string) {
		var uid string
		if err := pool.Raw().QueryRowContext(ctx, `
			INSERT INTO users (email, password_hash, full_name, is_active)
			VALUES ($1, 'hash', $2, true) RETURNING id
		`, fmt.Sprintf("%s-%s@test.local", prefix, suffix), prefix+" "+suffix).Scan(&uid); err != nil {
			t.Fatalf("insert user %s: %v", prefix, err)
		}
		var jabArg any
		if jabatan != "" {
			jabArg = jabatan
		}
		var mid string
		if err := pool.Raw().QueryRowContext(ctx, `
			INSERT INTO user_rt_memberships (user_id, rt_id, role, jabatan, is_active)
			VALUES ($1, $2, $3, $4, true) RETURNING id
		`, uid, rtID, role, jabArg).Scan(&mid); err != nil {
			t.Fatalf("insert membership %s: %v", prefix, err)
		}
		return uid, mid
	}

	ketuaID, ketuaMemID := insertUser("ketua", "pengurus", "ketua")
	officerID, officerMemID := insertUser("satpam", "pengurus", "keamanan")
	wargaID, _ := insertUser("warga", "warga", "")

	repo := NewRepository(pool)
	svc := NewService(repo)
	shiftNow := time.Date(2026, 12, 5, 8, 5, 0, 0, JakartaLoc)
	svc.WithClock(func() time.Time { return shiftNow })

	// Create shift & schedule covering 08:00 - 16:00 WIB on 2026-12-05
	var shiftCfgID string
	if err := pool.Raw().QueryRowContext(ctx, `
		INSERT INTO security_shift_configs (
			rt_id, name, start_time, end_time, crosses_midnight,
			lateness_tolerance_minutes, check_in_window_before_minutes, check_in_window_after_minutes,
			absent_cutoff_minutes, missing_checkout_cutoff_minutes, is_active, created_by
		) VALUES ($1, $2, '08:00', '16:00', false, 15, 30, 120, 120, 180, true, $3)
		RETURNING id
	`, rtID, "Shift Pagi "+suffix, ketuaID).Scan(&shiftCfgID); err != nil {
		t.Fatalf("insert shift config: %v", err)
	}

	schedStart := time.Date(2026, 12, 5, 8, 0, 0, 0, JakartaLoc).UTC()
	schedEnd := time.Date(2026, 12, 5, 16, 0, 0, 0, JakartaLoc).UTC()
	var scheduleID string
	if err := pool.Raw().QueryRowContext(ctx, `
		INSERT INTO security_schedules (
			rt_id, user_id, membership_id, assignment_id, shift_config_id, shift_version, shift_date,
			shift_name_snapshot, start_time_snapshot, end_time_snapshot, crosses_midnight_snapshot,
			lateness_tolerance_minutes, check_in_window_before_minutes, check_in_window_after_minutes,
			absent_cutoff_minutes, missing_checkout_cutoff_minutes,
			scheduled_start_at, scheduled_end_at, status, is_active, created_by
		) VALUES (
			$1, $2, $3, gen_random_uuid(), $4, 1, '2026-12-05',
			'Shift Pagi', '08:00', '16:00', false,
			15, 30, 120, 120, 180,
			$5, $6, 'scheduled', true, $7
		) RETURNING id
	`, rtID, officerID, officerMemID, shiftCfgID, schedStart, schedEnd, ketuaID).Scan(&scheduleID); err != nil {
		t.Fatalf("insert schedule: %v", err)
	}

	// Provision an active POS device & unused QR token
	var deviceID string
	if err := pool.Raw().QueryRowContext(ctx, `
		INSERT INTO security_devices (rt_id, device_name, location_label, is_active, created_by)
		VALUES ($1, 'Pos Utama Kiosk', 'Pos Utama', true, $2) RETURNING id
	`, rtID, ketuaID).Scan(&deviceID); err != nil {
		t.Fatalf("insert device: %v", err)
	}
	rawQR := "qr-token-" + suffix
	if _, err := pool.Raw().ExecContext(ctx, `
		INSERT INTO security_qr_tokens (rt_id, device_id, token_hash, expires_at)
		VALUES ($1, $2, $3, $4)
	`, rtID, deviceID, HashToken(rawQR), shiftNow.UTC().Add(45*time.Second)); err != nil {
		t.Fatalf("insert qr token: %v", err)
	}

	return &qrGpsFixture{
		rtID:       rtID,
		otherRTID:  otherRTID,
		ketuaID:    ketuaID,
		ketuaMemID: ketuaMemID,
		officerID:  officerID,
		wargaID:    wargaID,
		scheduleID: scheduleID,
		shiftCfgID: shiftCfgID,
		deviceID:   deviceID,
		rawQRToken: rawQR,
		shiftStart: shiftNow,
		repo:       repo,
		svc:        svc,
		handler:    NewHandler(svc, pool, nil, nil),
	}
}

// ── 2. Integration Tests: Method Switching, Mutual Exclusion, Historical Safety ─

func TestAttendanceQRAndGPS_Integration(t *testing.T) {
	fx := setupQRGPSFixture(t)
	ctx := context.Background()

	// 1. Default config is qr_code with max_gps_accuracy_meters = 10
	cfg, err := fx.svc.GetAttendanceSettings(ctx, fx.rtID)
	if err != nil {
		t.Fatalf("GetAttendanceSettings: %v", err)
	}
	if cfg.ActiveMethod != AttendanceMethodQR || cfg.MaxGPSAccuracyMeters != DefaultMaxGPSAccuracyMeters {
		t.Fatalf("unexpected default config: %+v", cfg)
	}

	// 2. GPS attendance rejected while method is qr_code
	_, err = fx.svc.RecordGPSAttendance(ctx, fx.rtID, fx.officerID, GPSAttendanceRequest{
		Action:         "check_in",
		Latitude:       -6.2,
		Longitude:      106.816666,
		AccuracyMeters: 5,
		CapturedAt:     fx.shiftStart.UTC().Format(time.RFC3339),
	}, "")
	var appErr *AppError
	if !errors.As(err, &appErr) || appErr.Status != 409 || appErr.Code != "wrong_attendance_method" {
		t.Fatalf("expected 409 wrong_attendance_method for GPS when QR active, got %v", err)
	}

	// 3. Switching to GPS without active location fails (409 no_active_gps_location)
	_, err = fx.svc.SwitchAttendanceMethod(ctx, fx.rtID, fx.ketuaID, UpdateAttendanceMethodRequest{ActiveMethod: "gps"}, "127.0.0.1")
	if !errors.As(err, &appErr) || appErr.Status != 409 || appErr.Code != "no_active_gps_location" {
		t.Fatalf("expected 409 no_active_gps_location, got %v", err)
	}

	// 4. Create active GPS location & switch QR -> GPS (atomically invalidates unused QR token)
	loc1, err := fx.svc.CreateGPSLocation(ctx, fx.rtID, fx.ketuaID, CreateGPSLocationRequest{
		Name:         "Pos Utama",
		Latitude:     -6.200000,
		Longitude:    106.816666,
		RadiusMeters: 50,
	}, "127.0.0.1")
	if err != nil {
		t.Fatalf("CreateGPSLocation: %v", err)
	}

	cfg, err = fx.svc.SwitchAttendanceMethod(ctx, fx.rtID, fx.ketuaID, UpdateAttendanceMethodRequest{ActiveMethod: "gps"}, "127.0.0.1")
	if err != nil || cfg.ActiveMethod != AttendanceMethodGPS {
		t.Fatalf("SwitchAttendanceMethod to gps failed: cfg=%+v err=%v", cfg, err)
	}

	// Verify unused QR token was atomically invalidated
	var invAt *time.Time
	if err := fx.repo.pool.Raw().QueryRowContext(ctx, `
		SELECT invalidated_at FROM security_qr_tokens WHERE token_hash = $1
	`, HashToken(fx.rawQRToken)).Scan(&invAt); err != nil || invAt == nil {
		t.Fatalf("expected unused QR token invalidated on switch to GPS, got invAt=%v err=%v", invAt, err)
	}

	// 5. QR attendance rejected while GPS is active
	_, err = fx.repo.ConsumeQRAndRecordAttendance(ctx, fx.rtID, fx.officerID, fx.rawQRToken, "check_in", "", "", fx.shiftStart.UTC())
	if !errors.As(err, &appErr) || appErr.Status != 409 || appErr.Code != "wrong_attendance_method" {
		t.Fatalf("expected 409 wrong_attendance_method for QR when GPS active, got %v", err)
	}

	// 6. Cannot deactivate last active GPS location while GPS is active
	_, err = fx.svc.DeleteGPSLocation(ctx, fx.rtID, loc1.ID, fx.ketuaID, "127.0.0.1")
	if !errors.As(err, &appErr) || appErr.Status != 409 || appErr.Code != "last_active_gps_location_locked" {
		t.Fatalf("expected 409 last_active_gps_location_locked, got %v", err)
	}

	// 7. GPS check-in succeeds & records attendance_method = 'gps'
	cinRes, err := fx.svc.RecordGPSAttendance(ctx, fx.rtID, fx.officerID, GPSAttendanceRequest{
		Action:         "check_in",
		Latitude:       -6.200050,
		Longitude:      106.816666,
		AccuracyMeters: 7.5,
		CapturedAt:     fx.shiftStart.UTC().Format(time.RFC3339),
	}, "idem-gps-in-1")
	if err != nil {
		t.Fatalf("GPS check-in failed: %v", err)
	}
	if !cinRes.Success || cinRes.AttendanceMethod != AttendanceMethodGPS || cinRes.LocationName != "Pos Utama" {
		t.Fatalf("unexpected GPS check-in result: %+v", cinRes)
	}
	if cinRes.Record.AttendanceMethod == nil || *cinRes.Record.AttendanceMethod != AttendanceMethodGPS {
		t.Fatalf("expected record.attendance_method='gps', got %v", cinRes.Record.AttendanceMethod)
	}

	// 8. Open session blocks GPS -> QR switching
	_, err = fx.svc.SwitchAttendanceMethod(ctx, fx.rtID, fx.ketuaID, UpdateAttendanceMethodRequest{ActiveMethod: "qr_code"}, "127.0.0.1")
	if !errors.As(err, &appErr) || appErr.Status != 409 || appErr.Code != "open_attendance_session_exists" {
		t.Fatalf("expected 409 open_attendance_session_exists, got %v", err)
	}

	// 9. GPS check-out succeeds
	coutTime := fx.shiftStart.Add(8 * time.Hour)
	fx.svc.WithClock(func() time.Time { return coutTime })
	coutRes, err := fx.svc.RecordGPSAttendance(ctx, fx.rtID, fx.officerID, GPSAttendanceRequest{
		Action:         "check_out",
		Latitude:       -6.200000,
		Longitude:      106.816666,
		AccuracyMeters: 6.0,
		CapturedAt:     coutTime.UTC().Format(time.RFC3339),
	}, "idem-gps-out-1")
	if err != nil {
		t.Fatalf("GPS check-out failed: %v", err)
	}
	if coutRes.Action != "check_out" || coutRes.Record.Status != StatusSudahAbsenPulang {
		t.Fatalf("unexpected GPS check-out result: %+v", coutRes)
	}

	// 10. Now that session is closed, GPS -> QR switching succeeds & last location can be deactivated
	cfg, err = fx.svc.SwitchAttendanceMethod(ctx, fx.rtID, fx.ketuaID, UpdateAttendanceMethodRequest{ActiveMethod: "qr_code"}, "127.0.0.1")
	if err != nil || cfg.ActiveMethod != AttendanceMethodQR {
		t.Fatalf("SwitchAttendanceMethod back to qr_code failed: %v", err)
	}
	deactLoc, err := fx.svc.DeleteGPSLocation(ctx, fx.rtID, loc1.ID, fx.ketuaID, "127.0.0.1")
	if err != nil || deactLoc.IsActive {
		t.Fatalf("expected deactivation after switching to QR, got loc=%+v err=%v", deactLoc, err)
	}

	// 11. Historical record with NULL attendance_method remains NULL in ListAttendance
	var histID string
	if err := fx.repo.pool.Raw().QueryRowContext(ctx, `
		INSERT INTO security_attendance_records (
			rt_id, schedule_id, user_id, shift_config_id, shift_version, shift_date, status, attendance_method
		) VALUES ($1, $2, $3, $4, 1, '2026-11-01', 'sudah_absen_pulang', NULL)
		RETURNING id
	`, fx.rtID, fx.scheduleID, fx.officerID, fx.shiftCfgID).Scan(&histID); err != nil {
		t.Fatalf("insert historical record: %v", err)
	}
	list, _, err := fx.repo.ListAttendance(ctx, fx.rtID, AttendanceFilter{PerPage: 20})
	if err != nil {
		t.Fatalf("ListAttendance: %v", err)
	}
	foundHist, foundGps := false, false
	for _, r := range list {
		if r.ID == histID {
			foundHist = true
			if r.AttendanceMethod != nil {
				t.Fatalf("historical record attendance_method must remain nil, got %v", *r.AttendanceMethod)
			}
		}
		if r.ID == cinRes.Record.ID {
			foundGps = true
			if r.AttendanceMethod == nil || *r.AttendanceMethod != AttendanceMethodGPS {
				t.Fatalf("new GPS record must have attendance_method='gps', got %v", r.AttendanceMethod)
			}
		}
	}
	if !foundHist || !foundGps {
		t.Fatalf("expected both historical and GPS records in ListAttendance (foundHist=%v, foundGps=%v)", foundHist, foundGps)
	}
}

// ── 3. RBAC & RT Scope Isolation Tests ───────────────────────────────────────

func TestAttendanceQRAndGPS_RBACAndRTIsolation(t *testing.T) {
	fx := setupQRGPSFixture(t)

	withAuth := func(req *http.Request, ac *auth.AuthContext) *http.Request {
		return req.WithContext(context.WithValue(req.Context(), auth.AuthContextKey, ac))
	}

	router := chi.NewRouter()
	router.Get("/api/v1/security/settings", fx.handler.GetAttendanceSettings)
	router.Patch("/api/v1/security/settings/method", fx.handler.SwitchAttendanceMethod)
	router.Post("/api/v1/security/gps-locations", fx.handler.CreateGPSLocation)
	router.Patch("/api/v1/security/gps-locations/{id}", fx.handler.UpdateGPSLocation)
	router.Post("/api/v1/security/attendance/gps", fx.handler.RecordGPSAttendance)

	// 1. Warga without security.device.manage cannot switch method (403)
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/security/settings/method", bytes.NewBufferString(`{"active_method":"gps"}`))
	req = withAuth(req, &auth.AuthContext{UserID: fx.wargaID, RTID: fx.rtID, Jabatan: "warga"})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for warga without security.device.manage, got %d (%s)", rec.Code, rec.Body.String())
	}

	// 2. SuperAdmin without explicit X-RT-ID / rt_id is rejected (400 missing_tenant_context)
	req = httptest.NewRequest(http.MethodGet, "/api/v1/security/settings", nil)
	req = withAuth(req, &auth.AuthContext{UserID: fx.ketuaID, SystemRole: auth.SystemRoleSuperAdmin})
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for SuperAdmin without explicit RT target, got %d (%s)", rec.Code, rec.Body.String())
	}

	// 3. SuperAdmin with explicit X-RT-ID succeeds (200)
	req = httptest.NewRequest(http.MethodGet, "/api/v1/security/settings", nil)
	req.Header.Set("X-RT-ID", fx.rtID)
	req = withAuth(req, &auth.AuthContext{UserID: fx.ketuaID, SystemRole: auth.SystemRoleSuperAdmin})
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for SuperAdmin with explicit X-RT-ID, got %d (%s)", rec.Code, rec.Body.String())
	}

	// 4. Cross-RT location ID manipulation is rejected (404)
	loc, err := fx.svc.CreateGPSLocation(context.Background(), fx.rtID, fx.ketuaID, CreateGPSLocationRequest{
		Name: "Pos RT A", Latitude: -6.2, Longitude: 106.8, RadiusMeters: 50,
	}, "127.0.0.1")
	if err != nil {
		t.Fatalf("CreateGPSLocation: %v", err)
	}
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/security/gps-locations/"+loc.ID, bytes.NewBufferString(`{"name":"Hacked"}`))
	req.Header.Set("X-RT-ID", fx.otherRTID)
	req = withAuth(req, &auth.AuthContext{UserID: fx.ketuaID, SystemRole: auth.SystemRoleSuperAdmin})
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-RT location update, got %d (%s)", rec.Code, rec.Body.String())
	}

	// 5. Client attempting to inject officer_id/rt_id/attendance_method is rejected (400 DisallowUnknownFields)
	badPayload, _ := json.Marshal(map[string]any{
		"action":            "check_in",
		"latitude":          -6.2,
		"longitude":         106.8,
		"accuracy_meters":   5.0,
		"captured_at":       fx.shiftStart.UTC().Format(time.RFC3339),
		"officer_id":        fx.ketuaID,
		"attendance_method": "gps",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/security/attendance/gps", bytes.NewReader(badPayload))
	req = withAuth(req, &auth.AuthContext{UserID: fx.officerID, RTID: fx.rtID, Jabatan: "keamanan"})
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when client sends unknown officer_id/attendance_method, got %d", rec.Code)
	}
}

// ── 4. Concurrency Tests: Common RT Lock Serialization ───────────────────────

func TestAttendanceQRAndGPS_Concurrency(t *testing.T) {
	t.Run("QR check-in racing with QR -> GPS method switch is strictly serialized", func(t *testing.T) {
		fx := setupQRGPSFixture(t)
		ctx := context.Background()

		// Create active GPS location so switch to GPS is otherwise eligible
		if _, err := fx.svc.CreateGPSLocation(ctx, fx.rtID, fx.ketuaID, CreateGPSLocationRequest{
			Name: "Pos Utama", Latitude: -6.2, Longitude: 106.816666, RadiusMeters: 50,
		}, "127.0.0.1"); err != nil {
			t.Fatalf("CreateGPSLocation: %v", err)
		}

		var wg sync.WaitGroup
		start := make(chan struct{})
		var qrErr, switchErr error

		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, qrErr = fx.repo.ConsumeQRAndRecordAttendance(ctx, fx.rtID, fx.officerID, fx.rawQRToken, "check_in", "", "", fx.shiftStart.UTC())
		}()
		go func() {
			defer wg.Done()
			<-start
			_, switchErr = fx.svc.SwitchAttendanceMethod(ctx, fx.rtID, fx.ketuaID, UpdateAttendanceMethodRequest{ActiveMethod: "gps"}, "127.0.0.1")
		}()
		close(start)
		wg.Wait()

		// Exactly ONE must succeed; both succeeding would violate open-session / mutual-exclusion invariant!
		if qrErr == nil && switchErr == nil {
			t.Fatalf("INVARIANT VIOLATION: both QR check-in AND QR->GPS switch succeeded concurrently!")
		}
		if qrErr != nil && switchErr != nil {
			t.Fatalf("expected one of QR check-in or switch to succeed; got qrErr=%v switchErr=%v", qrErr, switchErr)
		}
	})

	t.Run("Duplicate concurrent GPS check-ins never create duplicate attendance", func(t *testing.T) {
		fx := setupQRGPSFixture(t)
		ctx := context.Background()

		if _, err := fx.svc.CreateGPSLocation(ctx, fx.rtID, fx.ketuaID, CreateGPSLocationRequest{
			Name: "Pos Utama", Latitude: -6.2, Longitude: 106.816666, RadiusMeters: 50,
		}, "127.0.0.1"); err != nil {
			t.Fatalf("CreateGPSLocation: %v", err)
		}
		if _, err := fx.svc.SwitchAttendanceMethod(ctx, fx.rtID, fx.ketuaID, UpdateAttendanceMethodRequest{ActiveMethod: "gps"}, "127.0.0.1"); err != nil {
			t.Fatalf("SwitchAttendanceMethod: %v", err)
		}

		var wg sync.WaitGroup
		start := make(chan struct{})
		errs := make([]error, 2)
		for i := 0; i < 2; i++ {
			idx := i
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, errs[idx] = fx.svc.RecordGPSAttendance(ctx, fx.rtID, fx.officerID, GPSAttendanceRequest{
					Action:         "check_in",
					Latitude:       -6.2,
					Longitude:      106.816666,
					AccuracyMeters: 5,
					CapturedAt:     fx.shiftStart.UTC().Format(time.RFC3339),
				}, "")
			}()
		}
		close(start)
		wg.Wait()

		successes := 0
		for _, e := range errs {
			if e == nil {
				successes++
			}
		}
		if successes != 1 {
			t.Fatalf("expected exactly 1 GPS check-in success, got %d (errs=%v)", successes, errs)
		}
	})
}
