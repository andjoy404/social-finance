package backup

import (
	"testing"
	"time"
)

func TestShouldRunScheduleAcrossMinuteAndHourBoundaries(t *testing.T) {
	location := time.FixedZone("WIB", 7*60*60)
	tests := []struct {
		name     string
		now      time.Time
		schedule string
		interval int
		lastRun  *time.Time
		want     bool
	}{
		{
			name: "first run at configured minute near hour boundary",
			now:  time.Date(2026, 8, 2, 3, 58, 0, 0, location), schedule: "03:58", interval: 24, want: true,
		},
		{
			name: "first run waits until configured minute",
			now:  time.Date(2026, 8, 2, 3, 57, 0, 0, location), schedule: "03:58", interval: 24, want: false,
		},
		{
			name: "elapsed one hour interval crosses hour boundary",
			now:  time.Date(2026, 8, 2, 5, 1, 0, 0, location), schedule: "04:00", interval: 1,
			lastRun: timePtr(time.Date(2026, 8, 2, 4, 0, 0, 0, location)), want: true,
		},
		{
			name: "interval has not elapsed",
			now:  time.Date(2026, 8, 2, 4, 59, 0, 0, location), schedule: "04:00", interval: 1,
			lastRun: timePtr(time.Date(2026, 8, 2, 4, 1, 0, 0, location)), want: false,
		},
		{
			name: "invalid time is rejected",
			now:  time.Date(2026, 8, 2, 8, 0, 0, 0, location), schedule: "25:00", interval: 24, want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldRunSchedule(tc.now, tc.schedule, tc.interval, tc.lastRun); got != tc.want {
				t.Fatalf("shouldRunSchedule() = %t, want %t", got, tc.want)
			}
		})
	}
}

func timePtr(t time.Time) *time.Time {
	return &t
}
