package security

import (
	"fmt"
	"time"
)

// ShiftCheckInWindow represents the authoritative check-in window for a single
// operational shift occurrence in Asia/Jakarta (WIB).
//
// Contract:
//   - OpenAt  = ShiftStart - OpenBeforeMinutes (inclusive)
//   - CloseAt = ShiftStart + CloseAfterMinutes (inclusive)
//
// LatenessToleranceMinutes and AbsentCutoffMinutes are intentionally separate
// from CloseAt and MUST NOT override or shorten/extend the check-in window.
type ShiftCheckInWindow struct {
	ShiftDate  string
	ShiftStart time.Time
	ShiftEnd   time.Time
	OpenAt     time.Time
	CloseAt    time.Time
	IsOvernight bool
}

// ComputeCheckInWindow calculates the authoritative inclusive check-in window
// anchored on schedStart:
//
//	openAt  = schedStart - openBeforeMinutes
//	closeAt = schedStart + closeAfterMinutes
func ComputeCheckInWindow(schedStart time.Time, openBeforeMinutes, closeAfterMinutes int) (openAt, closeAt time.Time) {
	if openBeforeMinutes < 0 {
		openBeforeMinutes = 0
	}
	if closeAfterMinutes < 0 {
		closeAfterMinutes = 0
	}
	startJkt := schedStart.In(JakartaLoc)
	return startJkt.Add(-time.Duration(openBeforeMinutes) * time.Minute),
		startJkt.Add(time.Duration(closeAfterMinutes) * time.Minute)
}

// CheckInWindowVerdict describes whether a timestamp falls before, inside, or after
// the inclusive [OpenAt, CloseAt] check-in window.
type CheckInWindowVerdict int

const (
	CheckInWindowOpen CheckInWindowVerdict = iota
	CheckInWindowTooEarly
	CheckInWindowClosed
)

// EvaluateCheckInTime evaluates now against the inclusive [openAt, closeAt] window.
func EvaluateCheckInTime(now, openAt, closeAt time.Time) CheckInWindowVerdict {
	nowUTC := now.UTC()
	if nowUTC.Before(openAt.UTC()) {
		return CheckInWindowTooEarly
	}
	if nowUTC.After(closeAt.UTC()) {
		return CheckInWindowClosed
	}
	return CheckInWindowOpen
}

// ResolveOperationalShiftOccurrence resolves the active operational shift date,
// start/end timestamps (in UTC), and check-in window for a continuous (date-independent)
// shift definition evaluated at `now` in Asia/Jakarta (WIB).
//
// Overnight shifts (crossesMidnight == true OR endTime <= startTime) span two
// calendar dates: e.g. 18:00 Dec 9 -> 06:00 Dec 10 belongs to operational shift
// date 2026-12-09.
func ResolveOperationalShiftOccurrence(
	now time.Time,
	startHHMM, endHHMM string,
	crossesMidnight bool,
	winBefore, winAfter, missOutMin int,
	checkedIn, checkedOut *time.Time,
) (*ShiftCheckInWindow, error) {
	sh, sm, _, err := ParseHHMM(startHHMM)
	if err != nil {
		return nil, fmt.Errorf("invalid shift start time %q: %w", startHHMM, err)
	}
	eh, em, _, err := ParseHHMM(endHHMM)
	if err != nil {
		return nil, fmt.Errorf("invalid shift end time %q: %w", endHHMM, err)
	}
	if winBefore < 0 {
		winBefore = 0
	}
	if winAfter < 0 {
		winAfter = 0
	}
	if missOutMin < 0 {
		missOutMin = 0
	}

	nowJkt := now.In(JakartaLoc)
	tTodayStart := time.Date(nowJkt.Year(), nowJkt.Month(), nowJkt.Day(), sh, sm, 0, 0, JakartaLoc)
	tTodayEnd := time.Date(nowJkt.Year(), nowJkt.Month(), nowJkt.Day(), eh, em, 0, 0, JakartaLoc)
	isOvernight := crossesMidnight || !tTodayEnd.After(tTodayStart)
	if isOvernight {
		tTodayEnd = tTodayEnd.AddDate(0, 0, 1)
	}

	tYestStart := tTodayStart.AddDate(0, 0, -1)
	tYestEnd := tTodayEnd.AddDate(0, 0, -1)

	todayOpenAt, todayCloseAt := ComputeCheckInWindow(tTodayStart, winBefore, winAfter)
	yestOpenAt, yestCloseAt := ComputeCheckInWindow(tYestStart, winBefore, winAfter)
	yestMaxOut := tYestEnd.Add(time.Duration(missOutMin) * time.Minute)
	yestCycleEnd := yestMaxOut
	if yestCloseAt.After(yestCycleEnd) {
		yestCycleEnd = yestCloseAt
	}

	useYesterday := false
	if isOvernight {
		// Case 1: Officer checked in during yesterday's overnight shift and hasn't checked out yet.
		if checkedIn != nil && checkedOut == nil {
			cinJkt := checkedIn.In(JakartaLoc)
			if !cinJkt.Before(yestOpenAt) && cinJkt.Before(todayOpenAt) {
				useYesterday = true
			}
		}
		// Case 2: Current WIB time is before today's check-in opens, and still within
		// yesterday's overnight shift cycle (shift end + checkout cutoff or check-in close).
		if !useYesterday && nowJkt.Before(todayOpenAt) && !nowJkt.After(yestCycleEnd) {
			useYesterday = true
		}
	}

	if useYesterday {
		return &ShiftCheckInWindow{
			ShiftDate:   tYestStart.Format("2006-01-02"),
			ShiftStart:  tYestStart.UTC(),
			ShiftEnd:    tYestEnd.UTC(),
			OpenAt:      yestOpenAt.UTC(),
			CloseAt:     yestCloseAt.UTC(),
			IsOvernight: isOvernight,
		}, nil
	}

	return &ShiftCheckInWindow{
		ShiftDate:   tTodayStart.Format("2006-01-02"),
		ShiftStart:  tTodayStart.UTC(),
		ShiftEnd:    tTodayEnd.UTC(),
		OpenAt:      todayOpenAt.UTC(),
		CloseAt:     todayCloseAt.UTC(),
		IsOvernight: isOvernight,
	}, nil
}
