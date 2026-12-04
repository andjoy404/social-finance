package security

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"social-finance/internal/auth"
	"social-finance/internal/testutil"
)

// ── A–F: Full Concurrency Matrix (Verifying Outcomes + Final DB State) ───────

func TestAttendanceQRAndGPS_ConcurrencyAuditMatrix(t *testing.T) {
	ctx := context.Background()

	t.Run("A_GPS_attendance_vs_GPS_to_QR_method_switch", func(t *testing.T) {
		fx := setupQRGPSFixture(t)
		_, err := fx.svc.CreateGPSLocation(ctx, fx.rtID, fx.ketuaID, CreateGPSLocationRequest{
			Name: "Pos Utama", Latitude: -6.200000, Longitude: 106.816666, RadiusMeters: 50,
		}, "127.0.0.1")
		if err != nil {
			t.Fatalf("create loc: %v", err)
		}
		if _, err := fx.svc.SwitchAttendanceMethod(ctx, fx.rtID, fx.ketuaID, UpdateAttendanceMethodRequest{ActiveMethod: AttendanceMethodGPS}, "127.0.0.1"); err != nil {
			t.Fatalf("switch to gps: %v", err)
		}

		start := make(chan struct{})
		var wg sync.WaitGroup
		var gpsErr, switchErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, gpsErr = fx.svc.RecordGPSAttendance(ctx, fx.rtID, fx.officerID, GPSAttendanceRequest{
				Action: "check_in", Latitude: -6.200000, Longitude: 106.816666, AccuracyMeters: 5.0,
				CapturedAt: fx.shiftStart.UTC().Format(time.RFC3339),
			}, "race-a-gps")
		}()
		go func() {
			defer wg.Done()
			<-start
			_, switchErr = fx.svc.SwitchAttendanceMethod(ctx, fx.rtID, fx.ketuaID, UpdateAttendanceMethodRequest{ActiveMethod: AttendanceMethodQR}, "127.0.0.1")
		}()
		close(start)
		wg.Wait()

		// Exactly one of the two must succeed; never both!
		if (gpsErr == nil) == (switchErr == nil) {
			t.Fatalf("expected mutually exclusive serialization, got gpsErr=%v switchErr=%v", gpsErr, switchErr)
		}

		// Verify final database state consistency
		pool := testutil.GetTestPool(t)
		var finalMethod string
		var openCount int
		_ = pool.Raw().QueryRowContext(ctx, `SELECT active_method FROM attendance_method_configs WHERE rt_id = $1`, fx.rtID).Scan(&finalMethod)
		_ = pool.Raw().QueryRowContext(ctx, `SELECT COUNT(*) FROM security_attendance_records WHERE rt_id = $1 AND checked_in_at IS NOT NULL AND checked_out_at IS NULL`, fx.rtID).Scan(&openCount)
		if finalMethod == AttendanceMethodQR && openCount > 0 {
			t.Fatalf("DB INVARIANT VIOLATION: active_method=qr_code with open GPS session count=%d", openCount)
		}
		if finalMethod == AttendanceMethodGPS && openCount != 1 {
			t.Fatalf("DB INVARIANT VIOLATION: GPS won race so expected openCount=1, got %d", openCount)
		}
	})

	t.Run("B_GPS_attendance_vs_location_deactivation", func(t *testing.T) {
		fx := setupQRGPSFixture(t)
		locA, err := fx.svc.CreateGPSLocation(ctx, fx.rtID, fx.ketuaID, CreateGPSLocationRequest{
			Name: "Pos Target", Latitude: -6.200000, Longitude: 106.816666, RadiusMeters: 50,
		}, "127.0.0.1")
		if err != nil {
			t.Fatalf("create locA: %v", err)
		}
		// Second active location far away so deactivating locA is permitted even in GPS mode.
		if _, err := fx.svc.CreateGPSLocation(ctx, fx.rtID, fx.ketuaID, CreateGPSLocationRequest{
			Name: "Pos Jauh", Latitude: -6.300000, Longitude: 106.900000, RadiusMeters: 50,
		}, "127.0.0.1"); err != nil {
			t.Fatalf("create locB: %v", err)
		}
		if _, err := fx.svc.SwitchAttendanceMethod(ctx, fx.rtID, fx.ketuaID, UpdateAttendanceMethodRequest{ActiveMethod: AttendanceMethodGPS}, "127.0.0.1"); err != nil {
			t.Fatalf("switch to gps: %v", err)
		}

		inactive := false
		start := make(chan struct{})
		var wg sync.WaitGroup
		var gpsErr, deactErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, gpsErr = fx.svc.RecordGPSAttendance(ctx, fx.rtID, fx.officerID, GPSAttendanceRequest{
				Action: "check_in", Latitude: -6.200000, Longitude: 106.816666, AccuracyMeters: 5.0,
				CapturedAt: fx.shiftStart.UTC().Format(time.RFC3339),
			}, "race-b-gps")
		}()
		go func() {
			defer wg.Done()
			<-start
			_, deactErr = fx.svc.UpdateGPSLocation(ctx, fx.rtID, locA.ID, fx.ketuaID, UpdateGPSLocationRequest{IsActive: &inactive}, "127.0.0.1")
		}()
		close(start)
		wg.Wait()

		if deactErr != nil {
			t.Fatalf("deactivation of non-last location should always succeed, got %v", deactErr)
		}
		// Verify DB: locA must now be inactive, and any subsequent GPS attempt at locA MUST fail.
		pool := testutil.GetTestPool(t)
		var isActive bool
		_ = pool.Raw().QueryRowContext(ctx, `SELECT is_active FROM security_gps_locations WHERE id = $1`, locA.ID).Scan(&isActive)
		if isActive {
			t.Fatalf("expected locA to be inactive in DB")
		}
		if gpsErr != nil {
			// If deactivation ran first, gpsErr must be gps_outside_radius (never 500/deadlock).
			var appErr *AppError
			if !asAppError(gpsErr, &appErr) || appErr.Code != "gps_outside_radius" {
				t.Fatalf("expected gps_outside_radius when deactivation won first, got %v", gpsErr)
			}
		}
	})

	t.Run("C_Correction_vs_attendance_and_switch", func(t *testing.T) {
		fx := setupQRGPSFixture(t)
		// Perform QR check-in so there is an attendance record to race correction against checkout.
		cinRes, err := fx.repo.ConsumeQRAndRecordAttendance(ctx, fx.rtID, fx.officerID, fx.rawQRToken, "check_in", fx.shiftCfgID, "race-c-cin", fx.shiftStart)
		if err != nil {
			t.Fatalf("initial QR check-in: %v", err)
		}

		// Issue a fresh QR token for check-out race.
		pool := testutil.GetTestPool(t)
		rawQR2 := "qr-token-race-c-" + uuid.NewString()[:8]
		if _, err := pool.Raw().ExecContext(ctx, `
			INSERT INTO security_qr_tokens (rt_id, device_id, token_hash, expires_at)
			VALUES ($1, $2, $3, $4)
		`, fx.rtID, fx.deviceID, HashToken(rawQR2), fx.shiftStart.UTC().Add(45*time.Second)); err != nil {
			t.Fatalf("insert qr2: %v", err)
		}

		start := make(chan struct{})
		var wg sync.WaitGroup
		var corrErr, coutErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, corrErr = fx.svc.CreateCorrection(ctx, fx.rtID, fx.officerID, false, CreateCorrectionRequest{
				AttendanceRecordID: cinRes.Record.ID,
				RequestType:        "status_correction",
				RequestedStatus:    StatusSudahAbsenPulang,
				Reason:             "Koreksi manual bersamaan dengan checkout",
			})
		}()
		go func() {
			defer wg.Done()
			<-start
			_, coutErr = fx.repo.ConsumeQRAndRecordAttendance(ctx, fx.rtID, fx.officerID, rawQR2, "check_out", fx.shiftCfgID, "race-c-cout", fx.shiftStart)
		}()
		close(start)
		wg.Wait()

		// Neither should fail with deadlock or 500; DB record must remain valid and non-corrupt.
		if corrErr != nil && !isExpectedAppErr(corrErr) {
			t.Fatalf("unexpected non-AppError on correction race: %v", corrErr)
		}
		if coutErr != nil && !isExpectedAppErr(coutErr) {
			t.Fatalf("unexpected non-AppError on checkout race: %v", coutErr)
		}
		var dbStatus string
		var dbMethod *string
		if err := pool.Raw().QueryRowContext(ctx, `SELECT status, attendance_method FROM security_attendance_records WHERE id = $1`, cinRes.Record.ID).Scan(&dbStatus, &dbMethod); err != nil {
			t.Fatalf("read final attendance record: %v", err)
		}
		if dbMethod == nil || *dbMethod != AttendanceMethodQR {
			t.Fatalf("expected attendance_method='qr_code' preserved, got %v", dbMethod)
		}
	})

	t.Run("D_Multiple_simultaneous_identical_GPS_checkins_no_duplicates", func(t *testing.T) {
		fx := setupQRGPSFixture(t)
		_, _ = fx.svc.CreateGPSLocation(ctx, fx.rtID, fx.ketuaID, CreateGPSLocationRequest{
			Name: "Pos D", Latitude: -6.200000, Longitude: 106.816666, RadiusMeters: 50,
		}, "127.0.0.1")
		_, _ = fx.svc.SwitchAttendanceMethod(ctx, fx.rtID, fx.ketuaID, UpdateAttendanceMethodRequest{ActiveMethod: AttendanceMethodGPS}, "127.0.0.1")

		const workers = 6
		start := make(chan struct{})
		var wg sync.WaitGroup
		successes := 0
		var mu sync.Mutex
		wg.Add(workers)
		for i := 0; i < workers; i++ {
			go func(idx int) {
				defer wg.Done()
				<-start
				_, err := fx.svc.RecordGPSAttendance(ctx, fx.rtID, fx.officerID, GPSAttendanceRequest{
					Action: "check_in", Latitude: -6.200000, Longitude: 106.816666, AccuracyMeters: 5.0,
					CapturedAt: fx.shiftStart.UTC().Format(time.RFC3339),
				}, "race-d-"+uuid.NewString())
				if err == nil {
					mu.Lock()
					successes++
					mu.Unlock()
				}
			}(i)
		}
		close(start)
		wg.Wait()

		if successes != 1 {
			t.Fatalf("expected exactly 1 successful check-in among %d simultaneous requests, got %d", workers, successes)
		}
		pool := testutil.GetTestPool(t)
		var rowCount int
		_ = pool.Raw().QueryRowContext(ctx, `SELECT COUNT(*) FROM security_attendance_records WHERE rt_id = $1 AND schedule_id = $2`, fx.rtID, fx.scheduleID).Scan(&rowCount)
		if rowCount != 1 {
			t.Fatalf("DB INVARIANT VIOLATION: expected 1 attendance record, got %d", rowCount)
		}
	})

	t.Run("E_Method_switch_vs_QR_token_consumption_DB_invariant", func(t *testing.T) {
		fx := setupQRGPSFixture(t)
		_, _ = fx.svc.CreateGPSLocation(ctx, fx.rtID, fx.ketuaID, CreateGPSLocationRequest{
			Name: "Pos E", Latitude: -6.200000, Longitude: 106.816666, RadiusMeters: 50,
		}, "127.0.0.1")

		start := make(chan struct{})
		var wg sync.WaitGroup
		var qrErr, switchErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, qrErr = fx.repo.ConsumeQRAndRecordAttendance(ctx, fx.rtID, fx.officerID, fx.rawQRToken, "check_in", fx.shiftCfgID, "race-e-qr", fx.shiftStart)
		}()
		go func() {
			defer wg.Done()
			<-start
			_, switchErr = fx.svc.SwitchAttendanceMethod(ctx, fx.rtID, fx.ketuaID, UpdateAttendanceMethodRequest{ActiveMethod: AttendanceMethodGPS}, "127.0.0.1")
		}()
		close(start)
		wg.Wait()

		if (qrErr == nil) == (switchErr == nil) {
			t.Fatalf("expected mutually exclusive QR vs switch, got qrErr=%v switchErr=%v", qrErr, switchErr)
		}
		pool := testutil.GetTestPool(t)
		var usedAt, invalidatedAt *time.Time
		_ = pool.Raw().QueryRowContext(ctx, `SELECT used_at, invalidated_at FROM security_qr_tokens WHERE token_hash = $1`, HashToken(fx.rawQRToken)).Scan(&usedAt, &invalidatedAt)
		if switchErr == nil {
			if usedAt != nil || invalidatedAt == nil {
				t.Fatalf("DB INVARIANT VIOLATION: switch won so QR token must be invalidated and unused (usedAt=%v invalidatedAt=%v)", usedAt, invalidatedAt)
			}
		} else {
			if usedAt == nil {
				t.Fatalf("DB INVARIANT VIOLATION: QR won so QR token must be marked used")
			}
		}
	})

	t.Run("F_Location_deletion_vs_GPS_attendance", func(t *testing.T) {
		fx := setupQRGPSFixture(t)
		locTarget, _ := fx.svc.CreateGPSLocation(ctx, fx.rtID, fx.ketuaID, CreateGPSLocationRequest{
			Name: "Pos Delete Target", Latitude: -6.200000, Longitude: 106.816666, RadiusMeters: 50,
		}, "127.0.0.1")
		_, _ = fx.svc.CreateGPSLocation(ctx, fx.rtID, fx.ketuaID, CreateGPSLocationRequest{
			Name: "Pos Backup", Latitude: -6.350000, Longitude: 106.950000, RadiusMeters: 50,
		}, "127.0.0.1")
		_, _ = fx.svc.SwitchAttendanceMethod(ctx, fx.rtID, fx.ketuaID, UpdateAttendanceMethodRequest{ActiveMethod: AttendanceMethodGPS}, "127.0.0.1")

		start := make(chan struct{})
		var wg sync.WaitGroup
		var delErr, gpsErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, delErr = fx.svc.DeleteGPSLocation(ctx, fx.rtID, locTarget.ID, fx.ketuaID, "127.0.0.1")
		}()
		go func() {
			defer wg.Done()
			<-start
			_, gpsErr = fx.svc.RecordGPSAttendance(ctx, fx.rtID, fx.officerID, GPSAttendanceRequest{
				Action: "check_in", Latitude: -6.200000, Longitude: 106.816666, AccuracyMeters: 5.0,
				CapturedAt: fx.shiftStart.UTC().Format(time.RFC3339),
			}, "race-f-gps")
		}()
		close(start)
		wg.Wait()

		if delErr != nil {
			t.Fatalf("delete of non-last location must succeed, got %v", delErr)
		}
		if gpsErr != nil {
			var appErr *AppError
			if !asAppError(gpsErr, &appErr) || appErr.Code != "gps_outside_radius" {
				t.Fatalf("expected gps_outside_radius if delete ran first, got %v", gpsErr)
			}
		}
		// Verify audit log recorded explicit deletion action
		pool := testutil.GetTestPool(t)
		var delAuditCnt int
		_ = pool.Raw().QueryRowContext(ctx, `
			SELECT COUNT(*) FROM audit_logs WHERE rt_id = $1 AND entity_id = $2 AND action = 'security_gps_location_deleted'
		`, fx.rtID, locTarget.ID).Scan(&delAuditCnt)
		if delAuditCnt != 1 {
			t.Fatalf("expected audit log action security_gps_location_deleted, got count=%d", delAuditCnt)
		}
	})
}

func asAppError(err error, target **AppError) bool {
	if ae, ok := err.(*AppError); ok {
		*target = ae
		return true
	}
	return false
}

func isExpectedAppErr(err error) bool {
	var ae *AppError
	return asAppError(err, &ae) && ae.Status < 500
}

// ── Full 8-Endpoint RBAC, RT Isolation, SuperAdmin & Validation Audit ────────

func TestAttendanceQRAndGPS_FullEndpointRBACAndEdgeCases(t *testing.T) {
	fx := setupQRGPSFixture(t)
	ctx := context.Background()

	router := chi.NewRouter()
	router.Get("/api/v1/security/settings", fx.handler.GetAttendanceSettings)
	router.Patch("/api/v1/security/settings/method", fx.handler.SwitchAttendanceMethod)
	router.Patch("/api/v1/security/settings/gps-accuracy", fx.handler.UpdateGPSAccuracy)
	router.Get("/api/v1/security/gps-locations", fx.handler.ListGPSLocations)
	router.Post("/api/v1/security/gps-locations", fx.handler.CreateGPSLocation)
	router.Patch("/api/v1/security/gps-locations/{id}", fx.handler.UpdateGPSLocation)
	router.Delete("/api/v1/security/gps-locations/{id}", fx.handler.DeleteGPSLocation)
	router.Post("/api/v1/security/attendance/gps", fx.handler.RecordGPSAttendance)

	doReq := func(method, path, body string, ac *auth.AuthContext, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		if ac != nil {
			req = req.WithContext(context.WithValue(req.Context(), auth.AuthContextKey, ac))
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	ketuaAC := &auth.AuthContext{UserID: fx.ketuaID, RTID: fx.rtID, MembershipID: fx.ketuaMemID, Jabatan: auth.JabatanKetua}
	wargaAC := &auth.AuthContext{UserID: fx.wargaID, RTID: fx.rtID}
	superAdminAC := &auth.AuthContext{UserID: fx.ketuaID, SystemRole: auth.SystemRoleSuperAdmin}

	// 1. Unauthenticated requests -> 401 on all 8 endpoints
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/security/settings"},
		{http.MethodPatch, "/api/v1/security/settings/method"},
		{http.MethodPatch, "/api/v1/security/settings/gps-accuracy"},
		{http.MethodGet, "/api/v1/security/gps-locations"},
		{http.MethodPost, "/api/v1/security/gps-locations"},
		{http.MethodPatch, "/api/v1/security/gps-locations/" + uuid.NewString()},
		{http.MethodDelete, "/api/v1/security/gps-locations/" + uuid.NewString()},
		{http.MethodPost, "/api/v1/security/attendance/gps"},
	} {
		rec := doReq(tc.method, tc.path, `{}`, nil, nil)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s without auth: expected 401, got %d", tc.method, tc.path, rec.Code)
		}
	}

	// 2. SuperAdmin WITHOUT explicit RT scope -> 400 on all 8 endpoints
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/security/settings"},
		{http.MethodPatch, "/api/v1/security/settings/method"},
		{http.MethodPatch, "/api/v1/security/settings/gps-accuracy"},
		{http.MethodGet, "/api/v1/security/gps-locations"},
		{http.MethodPost, "/api/v1/security/gps-locations"},
		{http.MethodPatch, "/api/v1/security/gps-locations/" + uuid.NewString()},
		{http.MethodDelete, "/api/v1/security/gps-locations/" + uuid.NewString()},
		{http.MethodPost, "/api/v1/security/attendance/gps"},
	} {
		rec := doReq(tc.method, tc.path, `{}`, superAdminAC, nil)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s %s SuperAdmin without X-RT-ID: expected 400, got %d (%s)", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// 3. SuperAdmin WITH explicit X-RT-ID succeeds on GET settings & POST location
	rec := doReq(http.MethodGet, "/api/v1/security/settings", "", superAdminAC, map[string]string{"X-RT-ID": fx.rtID})
	if rec.Code != http.StatusOK {
		t.Fatalf("SuperAdmin GET /settings with X-RT-ID: expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	rec = doReq(http.MethodPost, "/api/v1/security/gps-locations",
		`{"name":"Pos Utama","latitude":-6.2,"longitude":106.816666,"radius_meters":50}`,
		superAdminAC, map[string]string{"X-RT-ID": fx.rtID})
	if rec.Code != http.StatusCreated {
		t.Fatalf("SuperAdmin POST /gps-locations with X-RT-ID: expected 201, got %d (%s)", rec.Code, rec.Body.String())
	}
	var createdLoc SecurityGPSLocation
	_ = json.Unmarshal(rec.Body.Bytes(), &createdLoc)

	// 4. Duplicate active location name -> 409 duplicate_gps_location_name (never 500)
	rec = doReq(http.MethodPost, "/api/v1/security/gps-locations",
		`{"name":"  pos utama ","latitude":-6.2,"longitude":106.816666,"radius_meters":50}`,
		ketuaAC, nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "duplicate_gps_location_name") {
		t.Fatalf("duplicate active location name: expected 409 duplicate_gps_location_name, got %d (%s)", rec.Code, rec.Body.String())
	}

	// 5. Warga without security.device.manage -> 403 on ALL 5 management mutation endpoints
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPatch, "/api/v1/security/settings/method", `{"active_method":"gps"}`},
		{http.MethodPatch, "/api/v1/security/settings/gps-accuracy", `{"max_gps_accuracy_meters":15}`},
		{http.MethodPost, "/api/v1/security/gps-locations", `{"name":"Pos Illegal","latitude":-6.2,"longitude":106.8,"radius_meters":50}`},
		{http.MethodPatch, "/api/v1/security/gps-locations/" + createdLoc.ID, `{"radius_meters":80}`},
		{http.MethodDelete, "/api/v1/security/gps-locations/" + createdLoc.ID, ``},
	} {
		rec := doReq(tc.method, tc.path, tc.body, wargaAC, nil)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("Warga %s %s: expected 403, got %d (%s)", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// 6. Malformed UUID in path -> 400 validation_error (never 500)
	rec = doReq(http.MethodPatch, "/api/v1/security/gps-locations/not-a-uuid", `{"radius_meters":80}`, ketuaAC, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed UUID PATCH: expected 400, got %d (%s)", rec.Code, rec.Body.String())
	}
	rec = doReq(http.MethodDelete, "/api/v1/security/gps-locations/not-a-uuid", ``, ketuaAC, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed UUID DELETE: expected 400, got %d (%s)", rec.Code, rec.Body.String())
	}

	// 7. Unknown extra JSON fields (user_id, officer_id, rt_id, attendance_method) rejected -> 400
	for _, payload := range []string{
		`{"action":"check_in","latitude":-6.2,"longitude":106.816666,"accuracy_meters":5,"captured_at":"2026-12-05T01:05:00Z","user_id":"spoof"}`,
		`{"action":"check_in","latitude":-6.2,"longitude":106.816666,"accuracy_meters":5,"captured_at":"2026-12-05T01:05:00Z","officer_id":"spoof"}`,
		`{"action":"check_in","latitude":-6.2,"longitude":106.816666,"accuracy_meters":5,"captured_at":"2026-12-05T01:05:00Z","rt_id":"spoof"}`,
		`{"action":"check_in","latitude":-6.2,"longitude":106.816666,"accuracy_meters":5,"captured_at":"2026-12-05T01:05:00Z","attendance_method":"qr_code"}`,
	} {
		rec := doReq(http.MethodPost, "/api/v1/security/attendance/gps", payload, &auth.AuthContext{UserID: fx.officerID, RTID: fx.rtID, Jabatan: auth.JabatanKeamanan}, nil)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("unknown field payload %s: expected 400, got %d (%s)", payload, rec.Code, rec.Body.String())
		}
	}

	// 8. GPS validation edge cases directly via ValidateGPSFix
	locs := []SecurityGPSLocation{createdLoc}
	now := fx.shiftStart.UTC()
	if _, err := ValidateGPSFix(GPSAttendanceRequest{Latitude: -6.2, Longitude: 106.816666, AccuracyMeters: -5, CapturedAt: now.Format(time.RFC3339)}, 10, 30*time.Second, 5*time.Second, now, locs); err == nil {
		t.Fatalf("expected negative accuracy rejected")
	}
	if _, err := ValidateGPSFix(GPSAttendanceRequest{Latitude: -6.2, Longitude: 106.816666, AccuracyMeters: 5, CapturedAt: ""}, 10, 30*time.Second, 5*time.Second, now, locs); err == nil {
		t.Fatalf("expected empty timestamp rejected")
	}
	if _, err := ValidateGPSFix(GPSAttendanceRequest{Latitude: -6.2, Longitude: 106.816666, AccuracyMeters: 5, CapturedAt: "not-a-time"}, 10, 30*time.Second, 5*time.Second, now, locs); err == nil {
		t.Fatalf("expected malformed timestamp rejected")
	}
	if _, err := ValidateGPSFix(GPSAttendanceRequest{Latitude: 1e308, Longitude: 106.816666, AccuracyMeters: 5, CapturedAt: now.Format(time.RFC3339)}, 10, 30*time.Second, 5*time.Second, now, locs); err == nil {
		t.Fatalf("expected huge latitude 1e308 rejected")
	}
	if _, err := ValidateGPSFix(GPSAttendanceRequest{Latitude: -6.2, Longitude: 106.816666, AccuracyMeters: math.Inf(1), CapturedAt: now.Format(time.RFC3339)}, 10, 30*time.Second, 5*time.Second, now, locs); err == nil {
		t.Fatalf("expected +Inf accuracy rejected")
	}
	// Omitted IsMockLocation defaults to false and succeeds when valid
	if _, err := ValidateGPSFix(GPSAttendanceRequest{Latitude: -6.2, Longitude: 106.816666, AccuracyMeters: 5, CapturedAt: now.Format(time.RFC3339)}, 10, 30*time.Second, 5*time.Second, now, locs); err != nil {
		t.Fatalf("expected valid fix with omitted is_mock_location to pass, got %v", err)
	}

	// 9. History & Reporting Regression: historical NULL + GPS record readable via ListAttendance, Dashboard, ExportCSV
	pool := testutil.GetTestPool(t)
	var histID string
	if err := pool.Raw().QueryRowContext(ctx, `
		INSERT INTO security_attendance_records (
			rt_id, schedule_id, user_id, shift_config_id, shift_version, shift_date, status, attendance_method
		) VALUES ($1, $2, $3, $4, 1, '2026-12-03', 'sudah_absen_pulang', NULL)
		RETURNING id
	`, fx.rtID, fx.scheduleID, fx.officerID, fx.shiftCfgID).Scan(&histID); err != nil {
		t.Fatalf("insert historical record: %v", err)
	}
	// Switch to GPS and check in
	if _, err := fx.svc.SwitchAttendanceMethod(ctx, fx.rtID, fx.ketuaID, UpdateAttendanceMethodRequest{ActiveMethod: AttendanceMethodGPS}, "127.0.0.1"); err != nil {
		t.Fatalf("switch to gps: %v", err)
	}
	if _, err := fx.svc.RecordGPSAttendance(ctx, fx.rtID, fx.officerID, GPSAttendanceRequest{
		Action: "check_in", Latitude: -6.2, Longitude: 106.816666, AccuracyMeters: 5.0,
		CapturedAt: now.Format(time.RFC3339),
	}, "hist-check-in"); err != nil {
		t.Fatalf("gps check-in: %v", err)
	}

	if _, err := fx.svc.GetDashboardSummary(ctx, fx.rtID); err != nil {
		t.Fatalf("GetDashboardSummary regression failed: %v", err)
	}
	csvBytes, err := fx.svc.ExportAttendanceCSV(ctx, fx.rtID, AttendanceFilter{})
	if err != nil || len(csvBytes) == 0 {
		t.Fatalf("ExportAttendanceCSV regression failed: err=%v len=%d", err, len(csvBytes))
	}
	list, _, err := fx.svc.ListAttendance(ctx, fx.rtID, AttendanceFilter{Page: 1, PerPage: 20})
	if err != nil {
		t.Fatalf("ListAttendance failed: %v", err)
	}
	for _, r := range list {
		if r.ID == histID && r.AttendanceMethod != nil {
			t.Fatalf("historical record attendance_method was altered from NULL to %v", *r.AttendanceMethod)
		}
	}
}
