package security

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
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

func buildGuestBookTestRouter(h *Handler) http.Handler {
	r := chi.NewRouter()
	r.Get("/api/v1/security/guest-books/access", h.GetGuestBookAccess)
	r.Get("/api/v1/security/guest-books", h.ListGuestBooksAdmin)
	r.Post("/api/v1/security/guest-books", h.CreateGuestBookOfficer)
	r.Post("/api/v1/security/guest-books/photos", h.UploadGuestBookPhoto)
	r.Get("/api/v1/security/guest-books/photos/{key}", h.GetGuestBookPhoto)
	r.Get("/api/v1/security/guest-books/{id}", h.GetGuestBookDetail)
	r.Post("/api/v1/security/guest-books/{id}/checkout", h.CheckoutGuestBookOfficer)
	return r
}

func withTestAuth(req *http.Request, ac *auth.AuthContext) *http.Request {
	return req.WithContext(context.WithValue(req.Context(), auth.AuthContextKey, ac))
}

func doAuthedJSONRequest(
	t *testing.T,
	router http.Handler,
	method, path string,
	ac *auth.AuthContext,
	body any,
) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode request body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	req = withTestAuth(req, ac)
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)
	return rr
}

func doAuthedPhotoUploadRequest(
	t *testing.T,
	router http.Handler,
	ac *auth.AuthContext,
) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("photo", "guest.jpg")
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	_, _ = fw.Write([]byte("fake-jpeg-bytes"))
	_ = mw.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/security/guest-books/photos", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req = withTestAuth(req, ac)
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)
	return rr
}

func authCtxFor(userID, rtID string, jabatan auth.Jabatan) *auth.AuthContext {
	return &auth.AuthContext{
		UserID:  userID,
		RTID:    rtID,
		Jabatan: jabatan,
	}
}

func TestGuestBookGPSAccess_QRModePreservedAndKeamananBlocked(t *testing.T) {
	f := setupQRGPSFixture(t)
	ctx := context.Background()
	router := buildGuestBookTestRouter(f.handler)

	// Confirm default mode is qr_code.
	cfg, err := f.svc.GetAttendanceSettings(ctx, f.rtID)
	if err != nil || cfg.ActiveMethod != AttendanceMethodQR {
		t.Fatalf("expected qr_code default, got cfg=%+v err=%v", cfg, err)
	}

	// 1. POS device flow in QR mode still works 100% (Create -> List -> Checkout).
	posCreated, err := f.svc.CreateGuestBook(ctx, f.rtID, f.deviceID, CreateGuestBookRequest{
		GuestName:        "Tamu POS QR",
		Purpose:          "Antar Paket",
		DestinationLabel: "Blok A1",
	})
	if err != nil {
		t.Fatalf("POS CreateGuestBook in QR mode failed: %v", err)
	}
	posList, total, err := f.svc.ListGuestBooks(ctx, f.rtID, GuestBookFilter{Page: 1, PerPage: 20})
	if err != nil || total != 1 || len(posList) != 1 {
		t.Fatalf("POS ListGuestBooks expected 1 entry, got total=%d len=%d err=%v", total, len(posList), err)
	}
	if _, err := f.svc.CheckoutGuestBook(ctx, f.rtID, f.deviceID, posCreated.ID); err != nil {
		t.Fatalf("POS CheckoutGuestBook in QR mode failed: %v", err)
	}

	// 2. Even if Keamanan officer checks in via QR, QR mode MUST NOT grant user-account Buku Tamu access.
	if _, err := f.repo.ConsumeQRAndRecordAttendance(ctx, f.rtID, f.officerID, f.rawQRToken, "check_in", "", "", f.shiftStart.UTC()); err != nil {
		t.Fatalf("QR check-in failed: %v", err)
	}

	officerAC := authCtxFor(f.officerID, f.rtID, auth.JabatanKeamanan)

	// /access returns denied with qr_mode_pos_only
	rr := doAuthedJSONRequest(t, router, http.MethodGet, "/api/v1/security/guest-books/access", officerAC, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 on /access, got %d: %s", rr.Code, rr.Body.String())
	}
	var access GuestBookAccessStatus
	if err := json.Unmarshal(rr.Body.Bytes(), &access); err != nil {
		t.Fatalf("decode access: %v", err)
	}
	if access.CanAccess || access.CanWrite || access.Reason != "qr_mode_pos_only" {
		t.Fatalf("expected denied qr_mode_pos_only in QR mode, got %+v", access)
	}

	// All Buku Tamu endpoints return 403 for Keamanan in QR mode.
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/v1/security/guest-books", nil},
		{http.MethodGet, "/api/v1/security/guest-books/" + posCreated.ID, nil},
		{http.MethodPost, "/api/v1/security/guest-books", CreateGuestBookRequest{GuestName: "X", Purpose: "Y", DestinationLabel: "Z"}},
		{http.MethodPost, "/api/v1/security/guest-books/" + posCreated.ID + "/checkout", nil},
		{http.MethodGet, "/api/v1/security/guest-books/photos/nonexistent", nil},
	} {
		resp := doAuthedJSONRequest(t, router, tc.method, tc.path, officerAC, tc.body)
		if resp.Code != http.StatusForbidden {
			t.Fatalf("QR mode Keamanan %s %s: expected 403, got %d (%s)", tc.method, tc.path, resp.Code, resp.Body.String())
		}
	}
	if resp := doAuthedPhotoUploadRequest(t, router, officerAC); resp.Code != http.StatusForbidden {
		t.Fatalf("QR mode Keamanan photo upload: expected 403, got %d (%s)", resp.Code, resp.Body.String())
	}

	// 3. Manager (Super Admin / Ketua RT with security.guest_book) keeps read access in QR mode.
	ketuaAC := &auth.AuthContext{
		UserID:     f.ketuaID,
		RTID:       f.rtID,
		SystemRole: auth.SystemRoleSuperAdmin,
		Jabatan:    auth.JabatanKetua,
	}
	if resp := doAuthedJSONRequest(t, router, http.MethodGet, "/api/v1/security/guest-books", ketuaAC, nil); resp.Code != http.StatusOK {
		t.Fatalf("Ketua RT list in QR mode expected 200, got %d: %s", resp.Code, resp.Body.String())
	}
}

func TestGuestBookGPSAccess_FullDutyLifecycleAndRevocation(t *testing.T) {
	f := setupQRGPSFixture(t)
	ctx := context.Background()
	router := buildGuestBookTestRouter(f.handler)
	pool := testutil.GetTestPool(t)

	// Add GPS location and switch RT to GPS mode.
	if _, err := f.svc.CreateGPSLocation(ctx, f.rtID, f.ketuaID, CreateGPSLocationRequest{
		Name:         "Pos Utama",
		Latitude:     -6.200000,
		Longitude:    106.816666,
		RadiusMeters: 50,
	}, "127.0.0.1"); err != nil {
		t.Fatalf("CreateGPSLocation: %v", err)
	}
	if _, err := f.svc.SwitchAttendanceMethod(ctx, f.rtID, f.ketuaID, UpdateAttendanceMethodRequest{
		ActiveMethod: AttendanceMethodGPS,
	}, "127.0.0.1"); err != nil {
		t.Fatalf("SwitchAttendanceMethod to gps: %v", err)
	}

	officerAC := authCtxFor(f.officerID, f.rtID, auth.JabatanKeamanan)

	// 1. BEFORE CHECK-IN: denied everywhere (403 guest_book_duty_required).
	rr := doAuthedJSONRequest(t, router, http.MethodGet, "/api/v1/security/guest-books/access", officerAC, nil)
	var access GuestBookAccessStatus
	_ = json.Unmarshal(rr.Body.Bytes(), &access)
	if access.CanAccess || access.IsOnDuty || access.Reason != "not_on_duty" {
		t.Fatalf("before check-in expected not_on_duty, got %+v", access)
	}
	if resp := doAuthedJSONRequest(t, router, http.MethodGet, "/api/v1/security/guest-books", officerAC, nil); resp.Code != http.StatusForbidden {
		t.Fatalf("before check-in list expected 403, got %d", resp.Code)
	}
	if resp := doAuthedJSONRequest(t, router, http.MethodPost, "/api/v1/security/guest-books", officerAC, CreateGuestBookRequest{
		GuestName: "Tamu Awal", Purpose: "Bertamu", DestinationLabel: "Blok B2",
	}); resp.Code != http.StatusForbidden {
		t.Fatalf("before check-in create expected 403, got %d", resp.Code)
	}
	if resp := doAuthedPhotoUploadRequest(t, router, officerAC); resp.Code != http.StatusForbidden {
		t.Fatalf("before check-in photo upload expected 403, got %d", resp.Code)
	}

	// 2. GPS CHECK-IN -> officer becomes AKTIF JAGA.
	_, err := f.svc.RecordGPSAttendance(ctx, f.rtID, f.officerID, GPSAttendanceRequest{
		Action:         "check_in",
		Latitude:       -6.200000,
		Longitude:      106.816666,
		AccuracyMeters: 5.0,
		CapturedAt:     f.shiftStart.UTC().Format(time.RFC3339),
	}, "idem-gb-checkin-1")
	if err != nil {
		t.Fatalf("GPS check-in failed: %v", err)
	}

	// /access now returns can_access=true, can_write=true, is_on_duty=true.
	rr = doAuthedJSONRequest(t, router, http.MethodGet, "/api/v1/security/guest-books/access", officerAC, nil)
	_ = json.Unmarshal(rr.Body.Bytes(), &access)
	if !access.CanAccess || !access.CanWrite || !access.IsOnDuty || access.ActiveSessionID == nil {
		t.Fatalf("after check-in expected active duty access, got %+v", access)
	}

	// Create guest book entry (201) -> device_id is empty, device_name is "Petugas Keamanan (GPS)".
	createResp := doAuthedJSONRequest(t, router, http.MethodPost, "/api/v1/security/guest-books", officerAC, CreateGuestBookRequest{
		GuestName:        "Budi Tamu",
		Purpose:          "Mengantar Dokumen",
		DestinationLabel: "Rumah No. 7",
	})
	if createResp.Code != http.StatusCreated {
		t.Fatalf("after check-in create expected 201, got %d: %s", createResp.Code, createResp.Body.String())
	}
	var created GuestBookEntry
	if err := json.Unmarshal(createResp.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created guest: %v", err)
	}
	if created.ID == "" || created.DeviceName != "Petugas Keamanan (GPS)" {
		t.Fatalf("unexpected created guest entry: %+v", created)
	}

	// List (200) & Detail (200) from a fresh session / second device while still on duty.
	secondDeviceAC := authCtxFor(f.officerID, f.rtID, auth.JabatanKeamanan)
	listResp := doAuthedJSONRequest(t, router, http.MethodGet, "/api/v1/security/guest-books", secondDeviceAC, nil)
	if listResp.Code != http.StatusOK {
		t.Fatalf("list while on duty expected 200, got %d: %s", listResp.Code, listResp.Body.String())
	}
	detailResp := doAuthedJSONRequest(t, router, http.MethodGet, "/api/v1/security/guest-books/"+created.ID, secondDeviceAC, nil)
	if detailResp.Code != http.StatusOK {
		t.Fatalf("detail while on duty expected 200, got %d: %s", detailResp.Code, detailResp.Body.String())
	}

	// Checkout guest book entry (200).
	checkoutResp := doAuthedJSONRequest(t, router, http.MethodPost, "/api/v1/security/guest-books/"+created.ID+"/checkout", secondDeviceAC, nil)
	if checkoutResp.Code != http.StatusOK {
		t.Fatalf("checkout while on duty expected 200, got %d: %s", checkoutResp.Code, checkoutResp.Body.String())
	}

	// Create a second active guest so we can test checkout rejection after officer Check-Out.
	createResp2 := doAuthedJSONRequest(t, router, http.MethodPost, "/api/v1/security/guest-books", officerAC, CreateGuestBookRequest{
		GuestName:        "Tamu Kedua",
		Purpose:          "Kunjungan",
		DestinationLabel: "Rumah No. 9",
	})
	if createResp2.Code != http.StatusCreated {
		t.Fatalf("second create expected 201, got %d", createResp2.Code)
	}
	var created2 GuestBookEntry
	_ = json.Unmarshal(createResp2.Body.Bytes(), &created2)

	// 3. GPS CHECK-OUT -> immediate revocation across ALL devices/sessions!
	checkoutTime := f.shiftStart.Add(8 * time.Hour)
	f.svc.WithClock(func() time.Time { return checkoutTime })
	_, err = f.svc.RecordGPSAttendance(ctx, f.rtID, f.officerID, GPSAttendanceRequest{
		Action:         "check_out",
		Latitude:       -6.200000,
		Longitude:      106.816666,
		AccuracyMeters: 5.0,
		CapturedAt:     checkoutTime.UTC().Format(time.RFC3339),
	}, "idem-gb-checkout-1")
	if err != nil {
		t.Fatalf("GPS check-out failed: %v", err)
	}

	// Every endpoint on secondDeviceAC MUST now return 403!
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/v1/security/guest-books", nil},
		{http.MethodGet, "/api/v1/security/guest-books/" + created2.ID, nil},
		{http.MethodPost, "/api/v1/security/guest-books", CreateGuestBookRequest{GuestName: "Late", Purpose: "Test", DestinationLabel: "A1"}},
		{http.MethodPost, "/api/v1/security/guest-books/" + created2.ID + "/checkout", nil},
	} {
		resp := doAuthedJSONRequest(t, router, tc.method, tc.path, secondDeviceAC, tc.body)
		if resp.Code != http.StatusForbidden {
			t.Fatalf("after check-out %s %s: expected 403, got %d (%s)", tc.method, tc.path, resp.Code, resp.Body.String())
		}
	}
	if resp := doAuthedPhotoUploadRequest(t, router, secondDeviceAC); resp.Code != http.StatusForbidden {
		t.Fatalf("after check-out photo upload expected 403, got %d", resp.Code)
	}

	// 4. Marked missing checkout (session administratively closed) MUST ALSO deny access.
	if _, err := pool.Raw().ExecContext(ctx, `
		UPDATE security_attendance_records
		SET checked_out_at = NULL, marked_missing_checkout_at = NOW()
		WHERE rt_id = $1 AND user_id = $2
	`, f.rtID, f.officerID); err != nil {
		t.Fatalf("simulate missing checkout: %v", err)
	}
	if resp := doAuthedJSONRequest(t, router, http.MethodGet, "/api/v1/security/guest-books", officerAC, nil); resp.Code != http.StatusForbidden {
		t.Fatalf("missing-checkout session expected 403, got %d", resp.Code)
	}
}

func TestGuestBookGPSAccess_UserRoleAndCrossRTIsolation(t *testing.T) {
	f := setupQRGPSFixture(t)
	ctx := context.Background()
	router := buildGuestBookTestRouter(f.handler)
	pool := testutil.GetTestPool(t)
	suffix := uuid.NewString()[:8]

	// Switch RT A to GPS and check in Officer A.
	if _, err := f.svc.CreateGPSLocation(ctx, f.rtID, f.ketuaID, CreateGPSLocationRequest{
		Name:         "Pos RT A",
		Latitude:     -6.200000,
		Longitude:    106.816666,
		RadiusMeters: 50,
	}, "127.0.0.1"); err != nil {
		t.Fatalf("CreateGPSLocation RT A: %v", err)
	}
	if _, err := f.svc.SwitchAttendanceMethod(ctx, f.rtID, f.ketuaID, UpdateAttendanceMethodRequest{
		ActiveMethod: AttendanceMethodGPS,
	}, "127.0.0.1"); err != nil {
		t.Fatalf("SwitchAttendanceMethod RT A: %v", err)
	}
	if _, err := f.svc.RecordGPSAttendance(ctx, f.rtID, f.officerID, GPSAttendanceRequest{
		Action:         "check_in",
		Latitude:       -6.200000,
		Longitude:      106.816666,
		AccuracyMeters: 5.0,
		CapturedAt:     f.shiftStart.UTC().Format(time.RFC3339),
	}, "idem-iso-1"); err != nil {
		t.Fatalf("Officer A check-in: %v", err)
	}

	officerAAC := authCtxFor(f.officerID, f.rtID, auth.JabatanKeamanan)
	createdResp := doAuthedJSONRequest(t, router, http.MethodPost, "/api/v1/security/guest-books", officerAAC, CreateGuestBookRequest{
		GuestName: "Tamu RT A", Purpose: "Bertamu", DestinationLabel: "A-01",
	})
	if createdResp.Code != http.StatusCreated {
		t.Fatalf("Officer A create expected 201, got %d", createdResp.Code)
	}
	var entryRTA GuestBookEntry
	_ = json.Unmarshal(createdResp.Body.Bytes(), &entryRTA)

	// 1. Another Keamanan officer in SAME RT (off-duty) MUST be denied (Officer A's session cannot leak).
	var officerBID string
	if err := pool.Raw().QueryRowContext(ctx, `
		INSERT INTO users (email, password_hash, full_name, is_active)
		VALUES ($1, 'hash', 'Satpam B', true) RETURNING id
	`, fmt.Sprintf("satpam-b-%s@test.local", suffix)).Scan(&officerBID); err != nil {
		t.Fatalf("insert officer B: %v", err)
	}
	if _, err := pool.Raw().ExecContext(ctx, `
		INSERT INTO user_rt_memberships (user_id, rt_id, role, jabatan, is_active)
		VALUES ($1, $2, 'pengurus', 'keamanan', true)
	`, officerBID, f.rtID); err != nil {
		t.Fatalf("insert officer B membership: %v", err)
	}
	officerBAC := authCtxFor(officerBID, f.rtID, auth.JabatanKeamanan)
	if resp := doAuthedJSONRequest(t, router, http.MethodGet, "/api/v1/security/guest-books", officerBAC, nil); resp.Code != http.StatusForbidden {
		t.Fatalf("off-duty officer B expected 403, got %d", resp.Code)
	}

	// 2. Non-Keamanan (Warga) MUST be denied.
	wargaAC := authCtxFor(f.wargaID, f.rtID, "")
	if resp := doAuthedJSONRequest(t, router, http.MethodGet, "/api/v1/security/guest-books", wargaAC, nil); resp.Code != http.StatusForbidden {
		t.Fatalf("warga list expected 403, got %d", resp.Code)
	}
	if resp := doAuthedJSONRequest(t, router, http.MethodPost, "/api/v1/security/guest-books", wargaAC, CreateGuestBookRequest{
		GuestName: "X", Purpose: "Y", DestinationLabel: "Z",
	}); resp.Code != http.StatusForbidden {
		t.Fatalf("warga create expected 403, got %d", resp.Code)
	}

	// 3. Cross-RT Isolation: Officer C active in RT B cannot read or checkout RT A's guest book entry.
	var officerCID, ketuaBID string
	if err := pool.Raw().QueryRowContext(ctx, `
		INSERT INTO users (email, password_hash, full_name, is_active)
		VALUES ($1, 'hash', 'Ketua B', true) RETURNING id
	`, fmt.Sprintf("ketua-b-%s@test.local", suffix)).Scan(&ketuaBID); err != nil {
		t.Fatalf("insert ketua B: %v", err)
	}
	if _, err := pool.Raw().ExecContext(ctx, `
		INSERT INTO user_rt_memberships (user_id, rt_id, role, jabatan, is_active)
		VALUES ($1, $2, 'pengurus', 'ketua', true)
	`, ketuaBID, f.otherRTID); err != nil {
		t.Fatalf("insert ketua B membership: %v", err)
	}
	if err := pool.Raw().QueryRowContext(ctx, `
		INSERT INTO users (email, password_hash, full_name, is_active)
		VALUES ($1, 'hash', 'Satpam C', true) RETURNING id
	`, fmt.Sprintf("satpam-c-%s@test.local", suffix)).Scan(&officerCID); err != nil {
		t.Fatalf("insert officer C: %v", err)
	}
	var officerCMemID string
	if err := pool.Raw().QueryRowContext(ctx, `
		INSERT INTO user_rt_memberships (user_id, rt_id, role, jabatan, is_active)
		VALUES ($1, $2, 'pengurus', 'keamanan', true) RETURNING id
	`, officerCID, f.otherRTID).Scan(&officerCMemID); err != nil {
		t.Fatalf("insert officer C membership: %v", err)
	}
	if _, err := f.svc.CreateGPSLocation(ctx, f.otherRTID, ketuaBID, CreateGPSLocationRequest{
		Name: "Pos RT B", Latitude: -6.210000, Longitude: 106.820000, RadiusMeters: 50,
	}, "127.0.0.1"); err != nil {
		t.Fatalf("CreateGPSLocation RT B: %v", err)
	}
	if _, err := f.svc.SwitchAttendanceMethod(ctx, f.otherRTID, ketuaBID, UpdateAttendanceMethodRequest{
		ActiveMethod: AttendanceMethodGPS,
	}, "127.0.0.1"); err != nil {
		t.Fatalf("SwitchAttendanceMethod RT B: %v", err)
	}
	// Create shift & schedule for Officer C in RT B and check in.
	var shiftB string
	if err := pool.Raw().QueryRowContext(ctx, `
		INSERT INTO security_shift_configs (
			rt_id, name, start_time, end_time, crosses_midnight,
			lateness_tolerance_minutes, check_in_window_before_minutes, check_in_window_after_minutes,
			absent_cutoff_minutes, missing_checkout_cutoff_minutes, is_active, created_by
		) VALUES ($1, $2, '08:00', '16:00', false, 15, 30, 120, 120, 180, true, $3)
		RETURNING id
	`, f.otherRTID, "Shift B "+suffix, ketuaBID).Scan(&shiftB); err != nil {
		t.Fatalf("insert shift B: %v", err)
	}
	if _, err := pool.Raw().ExecContext(ctx, `
		INSERT INTO security_schedules (
			rt_id, user_id, membership_id, assignment_id, shift_config_id, shift_version, shift_date,
			shift_name_snapshot, start_time_snapshot, end_time_snapshot, crosses_midnight_snapshot,
			lateness_tolerance_minutes, check_in_window_before_minutes, check_in_window_after_minutes,
			absent_cutoff_minutes, missing_checkout_cutoff_minutes,
			scheduled_start_at, scheduled_end_at, status, is_active, created_by
		) VALUES (
			$1, $2, $3, gen_random_uuid(), $4, 1, '2026-12-05',
			'Shift B', '08:00', '16:00', false,
			15, 30, 120, 120, 180,
			$5, $6, 'scheduled', true, $7
		)
	`, f.otherRTID, officerCID, officerCMemID, shiftB,
		time.Date(2026, 12, 5, 8, 0, 0, 0, JakartaLoc).UTC(),
		time.Date(2026, 12, 5, 16, 0, 0, 0, JakartaLoc).UTC(),
		ketuaBID); err != nil {
		t.Fatalf("insert schedule B: %v", err)
	}
	if _, err := f.svc.RecordGPSAttendance(ctx, f.otherRTID, officerCID, GPSAttendanceRequest{
		Action:         "check_in",
		Latitude:       -6.210000,
		Longitude:      106.820000,
		AccuracyMeters: 5.0,
		CapturedAt:     f.shiftStart.UTC().Format(time.RFC3339),
	}, "idem-iso-c"); err != nil {
		t.Fatalf("Officer C check-in: %v", err)
	}

	officerCAC := authCtxFor(officerCID, f.otherRTID, auth.JabatanKeamanan)
	if resp := doAuthedJSONRequest(t, router, http.MethodGet, "/api/v1/security/guest-books/"+entryRTA.ID, officerCAC, nil); resp.Code != http.StatusNotFound {
		t.Fatalf("cross-RT detail expected 404, got %d", resp.Code)
	}
	if resp := doAuthedJSONRequest(t, router, http.MethodPost, "/api/v1/security/guest-books/"+entryRTA.ID+"/checkout", officerCAC, nil); resp.Code != http.StatusNotFound {
		t.Fatalf("cross-RT checkout expected 404, got %d", resp.Code)
	}
	// Cross-RT photo isolation: assign a photo_key to RT A's entry, verify RT B officer gets 404 & no-store header.
	photoKeyRTA := "guest-photo-" + suffix + ".jpg"
	if _, err := pool.Raw().ExecContext(ctx, `UPDATE security_guest_books SET photo_key = $1 WHERE id = $2`, photoKeyRTA, entryRTA.ID); err != nil {
		t.Fatalf("set photo_key on RT A entry: %v", err)
	}
	photoRespB := doAuthedJSONRequest(t, router, http.MethodGet, "/api/v1/security/guest-books/photos/"+photoKeyRTA, officerCAC, nil)
	if photoRespB.Code != http.StatusNotFound {
		t.Fatalf("cross-RT photo get expected 404, got %d", photoRespB.Code)
	}
	if cc := photoRespB.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("expected Cache-Control=no-store on guest book photo endpoint, got %q", cc)
	}
	// Off-duty officer B in RT A must still get 403 (not 404) on RT A's photo key.
	photoRespOffDuty := doAuthedJSONRequest(t, router, http.MethodGet, "/api/v1/security/guest-books/photos/"+photoKeyRTA, officerBAC, nil)
	if photoRespOffDuty.Code != http.StatusForbidden {
		t.Fatalf("off-duty officer photo get expected 403, got %d", photoRespOffDuty.Code)
	}
}

func TestGuestBookGPSAccess_ConcurrentWriteVsCheckOutRace(t *testing.T) {
	f := setupQRGPSFixture(t)
	ctx := context.Background()

	if _, err := f.svc.CreateGPSLocation(ctx, f.rtID, f.ketuaID, CreateGPSLocationRequest{
		Name: "Pos Race", Latitude: -6.200000, Longitude: 106.816666, RadiusMeters: 50,
	}, "127.0.0.1"); err != nil {
		t.Fatalf("CreateGPSLocation: %v", err)
	}
	if _, err := f.svc.SwitchAttendanceMethod(ctx, f.rtID, f.ketuaID, UpdateAttendanceMethodRequest{
		ActiveMethod: AttendanceMethodGPS,
	}, "127.0.0.1"); err != nil {
		t.Fatalf("SwitchAttendanceMethod: %v", err)
	}
	if _, err := f.svc.RecordGPSAttendance(ctx, f.rtID, f.officerID, GPSAttendanceRequest{
		Action:         "check_in",
		Latitude:       -6.200000,
		Longitude:      106.816666,
		AccuracyMeters: 5.0,
		CapturedAt:     f.shiftStart.UTC().Format(time.RFC3339),
	}, "idem-race-in"); err != nil {
		t.Fatalf("GPS check-in: %v", err)
	}

	checkoutTime := f.shiftStart.Add(2 * time.Hour)
	f.svc.WithClock(func() time.Time { return checkoutTime })

	// Race 4 guest book writes against 1 GPS Check-Out.
	// Every goroutine acquires lockRTAttendanceConfigTx FOR UPDATE, so writes either
	// commit cleanly BEFORE check-out or fail with 403 guest_book_duty_required AFTER check-out.
	startCh := make(chan struct{})
	var wg sync.WaitGroup
	var checkoutErr error
	writeErrs := make([]error, 4)

	wg.Add(1)
	go func() {
		defer wg.Done()
		<-startCh
		_, checkoutErr = f.svc.RecordGPSAttendance(ctx, f.rtID, f.officerID, GPSAttendanceRequest{
			Action:         "check_out",
			Latitude:       -6.200000,
			Longitude:      106.816666,
			AccuracyMeters: 5.0,
			CapturedAt:     checkoutTime.UTC().Format(time.RFC3339),
		}, "idem-race-out")
	}()

	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-startCh
			_, writeErrs[idx] = f.svc.CreateGuestBookAsGPSOfficer(ctx, f.rtID, f.officerID, CreateGuestBookRequest{
				GuestName:        fmt.Sprintf("Race Guest %d", idx),
				Purpose:          "Test Race",
				DestinationLabel: "Blok R1",
			})
		}(i)
	}

	close(startCh)
	wg.Wait()

	if checkoutErr != nil {
		t.Fatalf("GPS check-out failed in race: %v", checkoutErr)
	}
	for i, wErr := range writeErrs {
		if wErr != nil {
			var appErr *AppError
			if !asAppError(wErr, &appErr) || appErr.Status != http.StatusForbidden {
				t.Fatalf("write %d unexpected error (expected nil or 403): %v", i, wErr)
			}
		}
	}

	// After race completes, any subsequent write MUST be rejected with 403.
	if _, err := f.svc.CreateGuestBookAsGPSOfficer(ctx, f.rtID, f.officerID, CreateGuestBookRequest{
		GuestName: "Post Race Guest", Purpose: "Test", DestinationLabel: "Blok R2",
	}); err == nil {
		t.Fatalf("expected 403 after check-out completed, got nil")
	}
}
