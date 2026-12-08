package security

import (
	"context"
	"testing"
	"time"
)

func TestAttendanceGPS_MultipleActiveLocationsAndAccuracyMatrix(t *testing.T) {
	ctx := context.Background()

	// Coordinates spaced ~500m apart so each location's radius is completely disjoint.
	// 0.0001 deg latitude ≈ 11.12 meters.
	const (
		loc1Lat, loc1Lon = -6.200000, 106.816666 // Lokasi 1: radius 10m
		loc2Lat, loc2Lon = -6.205000, 106.816666 // Lokasi 2: radius 20m (~556m south of Lokasi 1)
		loc3Lat, loc3Lon = -6.210000, 106.816666 // Lokasi 3: radius 30m (~1112m south of Lokasi 1)
		inactLat, inactLon = -6.215000, 106.816666 // Inactive location: radius 50m
		otherRTLat, otherRTLon = -6.220000, 106.816666 // Other RT active location: radius 50m
	)

	t.Run("A_Single_location_inside_pass_and_outside_reject", func(t *testing.T) {
		fx := setupQRGPSFixture(t)
		_, err := fx.svc.CreateGPSLocation(ctx, fx.rtID, fx.ketuaID, CreateGPSLocationRequest{
			Name: "Pos Tunggal", Latitude: loc1Lat, Longitude: loc1Lon, RadiusMeters: 10,
		}, "127.0.0.1")
		if err != nil {
			t.Fatalf("create single loc: %v", err)
		}
		if _, err := fx.svc.SwitchAttendanceMethod(ctx, fx.rtID, fx.ketuaID, UpdateAttendanceMethodRequest{ActiveMethod: AttendanceMethodGPS}, "127.0.0.1"); err != nil {
			t.Fatalf("switch to gps: %v", err)
		}

		// Outside 10m (~22m north) -> gps_outside_radius (NOT accuracy error)
		_, err = fx.svc.RecordGPSAttendance(ctx, fx.rtID, fx.officerID, GPSAttendanceRequest{
			Action: "check_in", Latitude: loc1Lat + 0.00020, Longitude: loc1Lon, AccuracyMeters: 5.0,
			CapturedAt: fx.shiftStart.UTC().Format(time.RFC3339),
		}, "single-out")
		var appErr *AppError
		if !asAppError(err, &appErr) || appErr.Code != "gps_outside_radius" {
			t.Fatalf("expected gps_outside_radius, got %v", err)
		}

		// Inside 10m (~5.5m north) -> PASS
		res, err := fx.svc.RecordGPSAttendance(ctx, fx.rtID, fx.officerID, GPSAttendanceRequest{
			Action: "check_in", Latitude: loc1Lat + 0.00005, Longitude: loc1Lon, AccuracyMeters: 5.0,
			CapturedAt: fx.shiftStart.UTC().Format(time.RFC3339),
		}, "single-in")
		if err != nil || !res.Success || res.LocationName != "Pos Tunggal" {
			t.Fatalf("expected single location check-in PASS, got res=%+v err=%v", res, err)
		}
	})

	t.Run("B_Multiple_active_locations_10m_20m_30m_with_RT_accuracy_10m_DB_integration", func(t *testing.T) {
		fx := setupQRGPSFixture(t)

		// Register Lokasi 1 (10m), Lokasi 2 (20m), Lokasi 3 (30m), plus Inactive (50m) and Other RT (50m)
		if _, err := fx.svc.CreateGPSLocation(ctx, fx.rtID, fx.ketuaID, CreateGPSLocationRequest{
			Name: "Lokasi 1", Latitude: loc1Lat, Longitude: loc1Lon, RadiusMeters: 10,
		}, "127.0.0.1"); err != nil {
			t.Fatalf("create Lokasi 1: %v", err)
		}
		if _, err := fx.svc.CreateGPSLocation(ctx, fx.rtID, fx.ketuaID, CreateGPSLocationRequest{
			Name: "Lokasi 2", Latitude: loc2Lat, Longitude: loc2Lon, RadiusMeters: 20,
		}, "127.0.0.1"); err != nil {
			t.Fatalf("create Lokasi 2: %v", err)
		}
		if _, err := fx.svc.CreateGPSLocation(ctx, fx.rtID, fx.ketuaID, CreateGPSLocationRequest{
			Name: "Lokasi 3", Latitude: loc3Lat, Longitude: loc3Lon, RadiusMeters: 30,
		}, "127.0.0.1"); err != nil {
			t.Fatalf("create Lokasi 3: %v", err)
		}
		inactiveFlag := false
		if _, err := fx.svc.CreateGPSLocation(ctx, fx.rtID, fx.ketuaID, CreateGPSLocationRequest{
			Name: "Lokasi Nonaktif", Latitude: inactLat, Longitude: inactLon, RadiusMeters: 50, IsActive: &inactiveFlag,
		}, "127.0.0.1"); err != nil {
			t.Fatalf("create Lokasi Nonaktif: %v", err)
		}
		if _, err := fx.svc.CreateGPSLocation(ctx, fx.otherRTID, fx.ketuaID, CreateGPSLocationRequest{
			Name: "Lokasi RT Lain", Latitude: otherRTLat, Longitude: otherRTLon, RadiusMeters: 50,
		}, "127.0.0.1"); err != nil {
			t.Fatalf("create Lokasi RT Lain: %v", err)
		}

		// Switch RT to GPS; RT max_gps_accuracy_meters remains strictly 10m!
		cfg, err := fx.svc.SwitchAttendanceMethod(ctx, fx.rtID, fx.ketuaID, UpdateAttendanceMethodRequest{ActiveMethod: AttendanceMethodGPS}, "127.0.0.1")
		if err != nil {
			t.Fatalf("switch to gps: %v", err)
		}
		if cfg.MaxGPSAccuracyMeters != 10 {
			t.Fatalf("expected RT max_gps_accuracy_meters=10, got %d", cfg.MaxGPSAccuracyMeters)
		}

		// 1. Pos A (radius 10m), dist ~1.1m, accuracy 15m -> REJECT gps_accuracy_too_low (15 > MAX(10, 10))
		_, err = fx.svc.RecordGPSAttendance(ctx, fx.rtID, fx.officerID, GPSAttendanceRequest{
			Action: "check_in", Latitude: loc1Lat + 0.00001, Longitude: loc1Lon, AccuracyMeters: 15.0,
			CapturedAt: fx.shiftStart.UTC().Format(time.RFC3339),
		}, "multi-loc1-acc15-reject")
		var appErr *AppError
		if !asAppError(err, &appErr) || appErr.Code != "gps_accuracy_too_low" {
			t.Fatalf("expected gps_accuracy_too_low at Lokasi 1 (radius 10m, acc 15m), got %v", err)
		}

		// 2. Pos B (radius 20m), dist ~35m, accuracy 5m -> REJECT gps_outside_radius
		_, err = fx.svc.RecordGPSAttendance(ctx, fx.rtID, fx.officerID, GPSAttendanceRequest{
			Action: "check_in", Latitude: loc2Lat + 0.000315, Longitude: loc2Lon, AccuracyMeters: 5.0,
			CapturedAt: fx.shiftStart.UTC().Format(time.RFC3339),
		}, "multi-loc2-dist35-reject")
		if !asAppError(err, &appErr) || appErr.Code != "gps_outside_radius" {
			t.Fatalf("expected gps_outside_radius at Lokasi 2 (dist 35m > 20m, acc 5m), got %v", err)
		}

		// 3. Pos B (radius 20m), dist ~1.1m, accuracy 15m <= MAX(10, 20)=20 -> PASS check-in!
		cinRes, err := fx.svc.RecordGPSAttendance(ctx, fx.rtID, fx.officerID, GPSAttendanceRequest{
			Action: "check_in", Latitude: loc2Lat + 0.00001, Longitude: loc2Lon, AccuracyMeters: 15.0,
			CapturedAt: fx.shiftStart.UTC().Format(time.RFC3339),
		}, "multi-loc2-acc15-cin")
		if err != nil {
			t.Fatalf("check-in at Lokasi 2 (dist 1.1m/20m, acc 15m <= MAX(10,20)) must PASS, got err=%v", err)
		}
		if cinRes.LocationName != "Lokasi 2" || cinRes.AttendanceMethod != AttendanceMethodGPS {
			t.Fatalf("expected match Lokasi 2, got %+v", cinRes)
		}

		// 4. Pos C (radius 30m), dist ~1.1m, accuracy 25m <= MAX(10, 30)=30 -> PASS check-out!
		coutRes, err := fx.svc.RecordGPSAttendance(ctx, fx.rtID, fx.officerID, GPSAttendanceRequest{
			Action: "check_out", Latitude: loc3Lat + 0.00001, Longitude: loc3Lon, AccuracyMeters: 25.0,
			CapturedAt: fx.shiftStart.UTC().Format(time.RFC3339),
		}, "multi-loc3-acc25-cout")
		if err != nil {
			t.Fatalf("check-out at Lokasi 3 (dist 1.1m/30m, acc 25m <= MAX(10,30)) must PASS, got err=%v", err)
		}
		if coutRes.LocationName != "Lokasi 3" || coutRes.Action != "check_out" {
			t.Fatalf("expected checkout match Lokasi 3, got %+v", coutRes)
		}

		// 5. Outside ALL active locations (far away, any accuracy e.g. 5m or 50m) -> REJECT gps_outside_radius
		for _, acc := range []float64{5.0, 50.0} {
			_, err = fx.svc.RecordGPSAttendance(ctx, fx.rtID, fx.officerID, GPSAttendanceRequest{
				Action: "check_in", Latitude: loc1Lat + 0.01, Longitude: loc1Lon, AccuracyMeters: acc,
				CapturedAt: fx.shiftStart.UTC().Format(time.RFC3339),
			}, "multi-outside-any-acc")
			if !asAppError(err, &appErr) || appErr.Code != "gps_outside_radius" {
				t.Fatalf("expected gps_outside_radius outside all active locations (acc=%.1f), got %v", acc, err)
			}
		}

		// 6. Inside inactive location only (acc 5m) -> REJECT gps_outside_radius (NOT accuracy error)
		_, err = fx.svc.RecordGPSAttendance(ctx, fx.rtID, fx.officerID, GPSAttendanceRequest{
			Action: "check_in", Latitude: inactLat, Longitude: inactLon, AccuracyMeters: 5.0,
			CapturedAt: fx.shiftStart.UTC().Format(time.RFC3339),
		}, "multi-inactive-reject")
		if !asAppError(err, &appErr) || appErr.Code != "gps_outside_radius" {
			t.Fatalf("expected gps_outside_radius for inactive location, got %v", err)
		}

		// 7. Inside other RT's active location only (acc 5m) -> REJECT gps_outside_radius
		_, err = fx.svc.RecordGPSAttendance(ctx, fx.rtID, fx.officerID, GPSAttendanceRequest{
			Action: "check_in", Latitude: otherRTLat, Longitude: otherRTLon, AccuracyMeters: 5.0,
			CapturedAt: fx.shiftStart.UTC().Format(time.RFC3339),
		}, "multi-other-rt-reject")
		if !asAppError(err, &appErr) || appErr.Code != "gps_outside_radius" {
			t.Fatalf("expected gps_outside_radius for other RT location, got %v", err)
		}
	})

	t.Run("C_Query_order_independence_for_multiple_locations", func(t *testing.T) {
		now := time.Date(2026, 12, 5, 8, 5, 0, 0, time.UTC)
		l1 := SecurityGPSLocation{ID: "1", Name: "Lokasi 1", Latitude: loc1Lat, Longitude: loc1Lon, RadiusMeters: 10, IsActive: true}
		l2 := SecurityGPSLocation{ID: "2", Name: "Lokasi 2", Latitude: loc2Lat, Longitude: loc2Lon, RadiusMeters: 20, IsActive: true}
		l3 := SecurityGPSLocation{ID: "3", Name: "Lokasi 3", Latitude: loc3Lat, Longitude: loc3Lon, RadiusMeters: 30, IsActive: true}

		reqAtLoc2 := GPSAttendanceRequest{
			Action: "check_in", Latitude: loc2Lat + 0.00010, Longitude: loc2Lon, AccuracyMeters: 5.0,
			CapturedAt: now.Format(time.RFC3339),
		}
		for _, perm := range [][]SecurityGPSLocation{
			{l1, l2, l3},
			{l3, l2, l1},
			{l2, l3, l1},
			{l3, l1, l2},
		} {
			m, err := ValidateGPSFix(reqAtLoc2, 10, 30*time.Second, 5*time.Second, now, perm)
			if err != nil || m.Location.Name != "Lokasi 2" {
				t.Fatalf("order-independent validation failed for perm %v: match=%+v err=%v", perm, m, err)
			}
		}
	})
}
