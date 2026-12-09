package security

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"social-finance/internal/testutil"
)

func TestCheckInWindow_ShiftPagiAndOvernightRegression(t *testing.T) {
	ctx := context.Background()
	pool := testutil.GetTestPool(t)

	setupShiftCase := func(
		t *testing.T,
		name, startHHMM, endHHMM string,
		crossesMidnight bool,
		shiftDate time.Time,
		schedStart, schedEnd time.Time,
		tolMin, winBefore, winAfter, absentMin, missOutMin int,
	) (*qrGpsFixture, string) {
		t.Helper()
		fx := setupQRGPSFixture(t)
		suffix := uuid.NewString()[:8]

		// Deactivate the default 08:00-16:00 schedule from setupQRGPSFixture so only our target shift is active.
		if _, err := pool.Raw().ExecContext(ctx, `UPDATE security_schedules SET is_active = false WHERE id = $1`, fx.scheduleID); err != nil {
			t.Fatalf("deactivate default schedule: %v", err)
		}

		// Create active GPS location & switch RT to GPS (shared recordAttendanceCoreTx is used by both QR & GPS).
		if _, err := fx.svc.CreateGPSLocation(ctx, fx.rtID, fx.ketuaID, CreateGPSLocationRequest{
			Name: "Pos Utama", Latitude: -6.200000, Longitude: 106.816666, RadiusMeters: 50,
		}, "127.0.0.1"); err != nil {
			t.Fatalf("create gps loc: %v", err)
		}
		if _, err := fx.svc.SwitchAttendanceMethod(ctx, fx.rtID, fx.ketuaID, UpdateAttendanceMethodRequest{ActiveMethod: AttendanceMethodGPS}, "127.0.0.1"); err != nil {
			t.Fatalf("switch to gps: %v", err)
		}

		var shiftCfgID string
		if err := pool.Raw().QueryRowContext(ctx, `
			INSERT INTO security_shift_configs (
				rt_id, name, start_time, end_time, crosses_midnight,
				lateness_tolerance_minutes, check_in_window_before_minutes, check_in_window_after_minutes,
				absent_cutoff_minutes, missing_checkout_cutoff_minutes, is_active, created_by
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, true, $11)
			RETURNING id
		`, fx.rtID, name+" "+suffix, startHHMM, endHHMM, crossesMidnight,
			tolMin, winBefore, winAfter, absentMin, missOutMin, fx.ketuaID).Scan(&shiftCfgID); err != nil {
			t.Fatalf("insert shift config: %v", err)
		}

		var officerMemID string
		if err := pool.Raw().QueryRowContext(ctx, `
			SELECT id FROM user_rt_memberships WHERE user_id = $1 AND rt_id = $2 LIMIT 1
		`, fx.officerID, fx.rtID).Scan(&officerMemID); err != nil {
			t.Fatalf("get officer membership: %v", err)
		}

		var scheduleID string
		if err := pool.Raw().QueryRowContext(ctx, `
			INSERT INTO security_schedules (
				rt_id, user_id, membership_id, assignment_id, shift_config_id, shift_version, shift_date,
				shift_name_snapshot, start_time_snapshot, end_time_snapshot, crosses_midnight_snapshot,
				lateness_tolerance_minutes, check_in_window_before_minutes, check_in_window_after_minutes,
				absent_cutoff_minutes, missing_checkout_cutoff_minutes,
				scheduled_start_at, scheduled_end_at, status, is_active, created_by
			) VALUES (
				$1, $2, $3, gen_random_uuid(), $4, 1, $5,
				$6, $7, $8, $9,
				$10, $11, $12, $13, $14,
				$15, $16, 'scheduled', true, $17
			) RETURNING id
		`, fx.rtID, fx.officerID, officerMemID, shiftCfgID, shiftDate.Format("2006-01-02"),
			name, startHHMM, endHHMM, crossesMidnight,
			tolMin, winBefore, winAfter, absentMin, missOutMin,
			schedStart.UTC(), schedEnd.UTC(), fx.ketuaID).Scan(&scheduleID); err != nil {
			t.Fatalf("insert target schedule: %v", err)
		}

		return fx, shiftCfgID
	}

	// Shift Pagi: 06:00 - 18:00 WIB, before=30m (05:30), after=240m from shift_start (10:00)
	baseDate := time.Date(2026, 12, 5, 0, 0, 0, 0, JakartaLoc)
	pagiStart := time.Date(2026, 12, 5, 6, 0, 0, 0, JakartaLoc)
	pagiEnd := time.Date(2026, 12, 5, 18, 0, 0, 0, JakartaLoc)

	pagiCases := []struct {
		label      string
		atWIB      time.Time
		shouldPass bool
	}{
		{"05:29_before_open_rejected", time.Date(2026, 12, 5, 5, 29, 0, 0, JakartaLoc), false},
		{"05:30_exact_open_accepted", time.Date(2026, 12, 5, 5, 30, 0, 0, JakartaLoc), true},
		{"09:00_mid_window_accepted", time.Date(2026, 12, 5, 9, 0, 0, 0, JakartaLoc), true},
		{"09:59_before_close_accepted", time.Date(2026, 12, 5, 9, 59, 0, 0, JakartaLoc), true},
		{"10:00_exact_close_inclusive_accepted", time.Date(2026, 12, 5, 10, 0, 0, 0, JakartaLoc), true},
		{"10:01_after_close_rejected", time.Date(2026, 12, 5, 10, 1, 0, 0, JakartaLoc), false},
	}

	for _, tc := range pagiCases {
		t.Run("ShiftPagi_"+tc.label, func(t *testing.T) {
			fx, shiftCfgID := setupShiftCase(
				t, "Shift Pagi", "06:00", "18:00", false,
				baseDate, pagiStart, pagiEnd,
				180, 30, 240, 240, 240,
			)
			fx.svc.WithClock(func() time.Time { return tc.atWIB })

			res, err := fx.svc.RecordGPSAttendance(ctx, fx.rtID, fx.officerID, GPSAttendanceRequest{
				Action:         "check_in",
				Latitude:       -6.200000,
				Longitude:      106.816666,
				AccuracyMeters: 5.0,
				CapturedAt:     tc.atWIB.UTC().Format(time.RFC3339),
				ShiftConfigID:  shiftCfgID,
			}, fmt.Sprintf("pagi-%s", tc.label))

			if tc.shouldPass {
				if err != nil || !res.Success {
					t.Fatalf("expected check-in at %s WIB to PASS, got res=%+v err=%v", tc.atWIB.Format("15:04"), res, err)
				}
			} else {
				var appErr *AppError
				if !asAppError(err, &appErr) || appErr.Code != "check_in_window_closed" {
					t.Fatalf("expected check_in_window_closed at %s WIB, got res=%+v err=%v", tc.atWIB.Format("15:04"), res, err)
				}
			}
		})
	}

	// Shift Malam (overnight): 18:00 (Dec 5) - 06:00 (Dec 6) WIB, before=30m (17:30), after=240m from shift_start (22:00 Dec 5)
	malamStart := time.Date(2026, 12, 5, 18, 0, 0, 0, JakartaLoc)
	malamEnd := time.Date(2026, 12, 6, 6, 0, 0, 0, JakartaLoc)

	overnightCases := []struct {
		label      string
		atWIB      time.Time
		shouldPass bool
	}{
		{"17:29_before_open_rejected", time.Date(2026, 12, 5, 17, 29, 0, 0, JakartaLoc), false},
		{"17:30_exact_open_accepted", time.Date(2026, 12, 5, 17, 30, 0, 0, JakartaLoc), true},
		{"18:00_exact_start_accepted", time.Date(2026, 12, 5, 18, 0, 0, 0, JakartaLoc), true},
		{"18:45_reported_bug_case_accepted", time.Date(2026, 12, 5, 18, 45, 0, 0, JakartaLoc), true},
		{"21:59_before_close_accepted", time.Date(2026, 12, 5, 21, 59, 0, 0, JakartaLoc), true},
		{"22:00_exact_close_inclusive_accepted", time.Date(2026, 12, 5, 22, 0, 0, 0, JakartaLoc), true},
		{"22:01_after_close_rejected", time.Date(2026, 12, 5, 22, 1, 0, 0, JakartaLoc), false},
	}

	for _, tc := range overnightCases {
		t.Run("Overnight_"+tc.label, func(t *testing.T) {
			fx, shiftCfgID := setupShiftCase(
				t, "Shift Malam", "18:00", "06:00", true,
				baseDate, malamStart, malamEnd,
				180, 30, 240, 240, 240,
			)
			fx.svc.WithClock(func() time.Time { return tc.atWIB })

			res, err := fx.svc.RecordGPSAttendance(ctx, fx.rtID, fx.officerID, GPSAttendanceRequest{
				Action:         "check_in",
				Latitude:       -6.200000,
				Longitude:      106.816666,
				AccuracyMeters: 5.0,
				CapturedAt:     tc.atWIB.UTC().Format(time.RFC3339),
				ShiftConfigID:  shiftCfgID,
			}, fmt.Sprintf("malam-%s", tc.label))

			if tc.shouldPass {
				if err != nil || !res.Success {
					t.Fatalf("expected overnight check-in at %s WIB to PASS, got res=%+v err=%v", tc.atWIB.Format("2006-01-02 15:04"), res, err)
				}
			} else {
				var appErr *AppError
				if !asAppError(err, &appErr) || appErr.Code != "check_in_window_closed" {
					t.Fatalf("expected check_in_window_closed for overnight at %s WIB, got res=%+v err=%v", tc.atWIB.Format("2006-01-02 15:04"), res, err)
				}
			}
		})
	}
}
