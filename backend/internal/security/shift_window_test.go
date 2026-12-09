package security

import (
	"testing"
	"time"
)

func TestShiftMalamCheckInWindow_AllBoundaryTimes(t *testing.T) {
	// Shift Malam: 18:00 - 06:00 WIB, crosses_midnight=true,
	// open_before=30m (17:30), close_after=240m (22:00).
	// Lateness tolerance (240m) and absent cutoff (240m) are separate from close_after.
	cases := []struct {
		label        string
		nowWIB       time.Time
		wantDate     string
		wantVerdict  CheckInWindowVerdict
	}{
		{"17:29_too_early", time.Date(2026, 12, 9, 17, 29, 0, 0, JakartaLoc), "2026-12-09", CheckInWindowTooEarly},
		{"17:30_exact_open_inclusive", time.Date(2026, 12, 9, 17, 30, 0, 0, JakartaLoc), "2026-12-09", CheckInWindowOpen},
		{"18:00_exact_start", time.Date(2026, 12, 9, 18, 0, 0, 0, JakartaLoc), "2026-12-09", CheckInWindowOpen},
		{"18:45_reported_production_case", time.Date(2026, 12, 9, 18, 45, 0, 0, JakartaLoc), "2026-12-09", CheckInWindowOpen},
		{"21:59_before_close", time.Date(2026, 12, 9, 21, 59, 0, 0, JakartaLoc), "2026-12-09", CheckInWindowOpen},
		{"22:00_exact_close_inclusive", time.Date(2026, 12, 9, 22, 0, 0, 0, JakartaLoc), "2026-12-09", CheckInWindowOpen},
		{"22:01_after_close", time.Date(2026, 12, 9, 22, 1, 0, 0, JakartaLoc), "2026-12-09", CheckInWindowClosed},
	}

	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			occ, err := ResolveOperationalShiftOccurrence(
				tc.nowWIB, "18:00", "06:00", true, 30, 240, 240, nil, nil,
			)
			if err != nil {
				t.Fatalf("ResolveOperationalShiftOccurrence: %v", err)
			}
			if occ.ShiftDate != tc.wantDate {
				t.Fatalf("operational shiftDate=%s, want %s", occ.ShiftDate, tc.wantDate)
			}
			if !occ.IsOvernight {
				t.Fatalf("expected IsOvernight=true")
			}
			got := EvaluateCheckInTime(tc.nowWIB, occ.OpenAt, occ.CloseAt)
			if got != tc.wantVerdict {
				t.Fatalf("at %s WIB: got verdict %d, want %d (open=%s close=%s)",
					tc.nowWIB.Format("15:04"), got, tc.wantVerdict,
					occ.OpenAt.In(JakartaLoc).Format("15:04"), occ.CloseAt.In(JakartaLoc).Format("15:04"))
			}
		})
	}
}

func TestOvernightShift_PostMidnightOperationalDateAndUTCConversion(t *testing.T) {
	// 2026-12-10 01:00 WIB == 2026-12-09 18:00 UTC.
	// Must belong to operational shift date 2026-12-09 (18:00 Dec 9 -> 06:00 Dec 10).
	nowUTC := time.Date(2026, 12, 9, 18, 0, 0, 0, time.UTC) // 01:00 WIB Dec 10
	occ, err := ResolveOperationalShiftOccurrence(
		nowUTC, "18:00", "06:00", false, 30, 480, 240, nil, nil,
	)
	if err != nil {
		t.Fatalf("ResolveOperationalShiftOccurrence: %v", err)
	}
	if occ.ShiftDate != "2026-12-09" {
		t.Fatalf("expected operational date 2026-12-09 at 01:00 WIB Dec 10, got %s", occ.ShiftDate)
	}
	if !occ.IsOvernight {
		t.Fatalf("expected IsOvernight=true even when crossesMidnight flag false because 06:00 <= 18:00")
	}
	// With close_after=480m (8h after 18:00 = 02:00 Dec 10), 01:00 Dec 10 is still open.
	if got := EvaluateCheckInTime(nowUTC, occ.OpenAt, occ.CloseAt); got != CheckInWindowOpen {
		t.Fatalf("expected CheckInWindowOpen at 01:00 WIB with close_after=480m, got %d", got)
	}
}

func TestNormalShiftAndZeroDefaults_NoRegression(t *testing.T) {
	// Normal shift 08:00 - 16:00 WIB, open_before=0, close_after=60 -> window 08:00..09:00 WIB.
	at0759 := time.Date(2026, 12, 9, 7, 59, 0, 0, JakartaLoc)
	at0800 := time.Date(2026, 12, 9, 8, 0, 0, 0, JakartaLoc)
	at0900 := time.Date(2026, 12, 9, 9, 0, 0, 0, JakartaLoc)
	at0901 := time.Date(2026, 12, 9, 9, 1, 0, 0, JakartaLoc)

	occ, err := ResolveOperationalShiftOccurrence(at0800, "08:00", "16:00", false, 0, 60, 120, nil, nil)
	if err != nil {
		t.Fatalf("ResolveOperationalShiftOccurrence: %v", err)
	}
	if occ.IsOvernight {
		t.Fatalf("normal 08:00-16:00 shift should not be overnight")
	}
	if EvaluateCheckInTime(at0759, occ.OpenAt, occ.CloseAt) != CheckInWindowTooEarly {
		t.Fatalf("07:59 must be too early when open_before=0")
	}
	if EvaluateCheckInTime(at0800, occ.OpenAt, occ.CloseAt) != CheckInWindowOpen {
		t.Fatalf("08:00 must be open")
	}
	if EvaluateCheckInTime(at0900, occ.OpenAt, occ.CloseAt) != CheckInWindowOpen {
		t.Fatalf("09:00 must be open (inclusive)")
	}
	if EvaluateCheckInTime(at0901, occ.OpenAt, occ.CloseAt) != CheckInWindowClosed {
		t.Fatalf("09:01 must be closed")
	}
}
