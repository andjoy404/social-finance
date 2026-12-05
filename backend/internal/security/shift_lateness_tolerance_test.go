package security

import (
	"context"
	"fmt"
	"testing"
)

func TestShiftLatenessToleranceLimit_UpTo240Minutes(t *testing.T) {
	ctx := context.Background()
	fx := setupQRGPSFixture(t)

	// 1. Validate CreateShift across boundary values: -1, 0, 180, 181, 240, 241
	cases := []struct {
		name       string
		tolerance  int
		overnight  bool
		startTime  string
		endTime    string
		shouldPass bool
	}{
		{"negative_rejected", -1, false, "06:00", "18:00", false},
		{"zero_accepted", 0, false, "06:00", "18:00", true},
		{"180_accepted", 180, false, "06:00", "18:00", true},
		{"181_accepted", 181, false, "06:00", "18:00", true},
		{"240_accepted", 240, false, "06:00", "18:00", true},
		{"240_overnight_accepted", 240, true, "18:00", "06:00", true},
		{"241_rejected", 241, false, "06:00", "18:00", false},
	}

	var createdForUpdate *ShiftConfig
	for _, tc := range cases {
		t.Run("Create_"+tc.name, func(t *testing.T) {
			shift, err := fx.svc.CreateShift(ctx, fx.rtID, fx.ketuaID, UpsertShiftRequest{
				Name:                         fmt.Sprintf("Shift Tol %s", tc.name),
				StartTime:                    tc.startTime,
				EndTime:                      tc.endTime,
				CrossesMidnight:              tc.overnight,
				LatenessToleranceMinutes:     tc.tolerance,
				CheckInWindowBeforeMinutes:   30,
				CheckInWindowAfterMinutes:    240,
				AbsentCutoffMinutes:          240,
				MissingCheckoutCutoffMinutes: 240,
			})
			if tc.shouldPass {
				if err != nil {
					t.Fatalf("expected tolerance=%d to PASS, got err=%v", tc.tolerance, err)
				}
				if shift.LatenessToleranceMinutes != tc.tolerance {
					t.Fatalf("expected persisted tolerance=%d, got %d", tc.tolerance, shift.LatenessToleranceMinutes)
				}
				if tc.tolerance == 180 {
					createdForUpdate = shift
				}
			} else {
				var appErr *AppError
				if !asAppError(err, &appErr) || appErr.Code != "validation_error" {
					t.Fatalf("expected validation_error for tolerance=%d, got shift=%+v err=%v", tc.tolerance, shift, err)
				}
			}
		})
	}

	// 2. UpdateShift from 180 -> 240 -> 181, and verify 241 / -1 rejected, plus ReadShift persistence
	if createdForUpdate == nil {
		t.Fatalf("expected 180-min shift created for update tests")
	}
	for _, tc := range []struct {
		tol        int
		shouldPass bool
	}{
		{240, true},
		{181, true},
		{241, false},
		{-1, false},
	} {
		updated, err := fx.svc.UpdateShift(ctx, fx.rtID, createdForUpdate.ID, fx.ketuaID, UpsertShiftRequest{
			Name:                         createdForUpdate.Name,
			StartTime:                    "06:00",
			EndTime:                      "18:00",
			CrossesMidnight:              false,
			LatenessToleranceMinutes:     tc.tol,
			CheckInWindowBeforeMinutes:   30,
			CheckInWindowAfterMinutes:    240,
			AbsentCutoffMinutes:          240,
			MissingCheckoutCutoffMinutes: 240,
		})
		if tc.shouldPass {
			if err != nil || updated.LatenessToleranceMinutes != tc.tol {
				t.Fatalf("UpdateShift to %d failed: updated=%+v err=%v", tc.tol, updated, err)
			}
		} else {
			var appErr *AppError
			if !asAppError(err, &appErr) || appErr.Code != "validation_error" {
				t.Fatalf("UpdateShift to %d expected validation_error, got %v", tc.tol, err)
			}
		}
	}

	// 3. Read back via ListShifts and verify persisted tolerance (181) and untouched other parameters
	list, err := fx.svc.ListShifts(ctx, fx.rtID, true)
	if err != nil {
		t.Fatalf("ListShifts failed: %v", err)
	}
	found := false
	for _, s := range list {
		if s.ID == createdForUpdate.ID {
			found = true
			if s.LatenessToleranceMinutes != 181 ||
				s.CheckInWindowBeforeMinutes != 30 ||
				s.CheckInWindowAfterMinutes != 240 ||
				s.AbsentCutoffMinutes != 240 ||
				s.MissingCheckoutCutoffMinutes != 240 {
				t.Fatalf("unexpected persisted shift config: %+v", s)
			}
		}
	}
	if !found {
		t.Fatalf("expected updated shift %s in ListShifts", createdForUpdate.ID)
	}
}
