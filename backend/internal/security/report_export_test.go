package security

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/xuri/excelize/v2"

	"social-finance/internal/auth"
	"social-finance/internal/testutil"
)

func buildExportTestRouter(h *Handler) http.Handler {
	r := chi.NewRouter()
	r.Get("/api/v1/security/guest-books/export/xlsx", h.ExportGuestBooksXLSX)
	r.Get("/api/v1/security/guest-books/export/pdf", h.ExportGuestBooksPDF)
	r.Get("/api/v1/security/paket/reports/export/xlsx", h.ExportPaketReportsXLSX)
	r.Get("/api/v1/security/paket/reports/export/pdf", h.ExportPaketReportsPDF)
	return r
}

func TestSecurityReportExport_GeneratorsEmptyAndLargeDatasets(t *testing.T) {
	id := RTReportIdentity{
		OrgName: "Wisma Rukun Tunggal",
		RTLabel: "RT 002",
		RWLabel: "RW 016",
		Address: "Jl. Urena Raya No. 1",
	}
	now := time.Date(2026, 12, 6, 9, 30, 0, 0, JakartaLoc)

	// 1. Empty Guest Book XLSX & PDF
	gbEmptyXlsx, err := GenerateGuestBookXLSX(id, GuestBookFilter{}, nil, now)
	if err != nil {
		t.Fatalf("GenerateGuestBookXLSX empty: %v", err)
	}
	xf, err := excelize.OpenReader(bytes.NewReader(gbEmptyXlsx))
	if err != nil {
		t.Fatalf("open empty guest book xlsx: %v", err)
	}
	rows, err := xf.GetRows("Laporan Buku Tamu")
	if err != nil || len(rows) < 6 {
		t.Fatalf("expected styled empty guest book rows, got len=%d err=%v", len(rows), err)
	}
	_ = xf.Close()

	gbEmptyPdf, err := GenerateGuestBookPDF(id, GuestBookFilter{}, nil, now)
	if err != nil || !bytes.HasPrefix(gbEmptyPdf, []byte("%PDF-")) || !bytes.Contains(gbEmptyPdf, []byte("%%EOF")) {
		t.Fatalf("invalid empty guest book pdf: len=%d err=%v", len(gbEmptyPdf), err)
	}

	// 2. Large Dataset (120 rows) Guest Book & Paket XLSX + PDF (multi-page)
	masked := "0812****7890"
	largeGuests := make([]GuestBookEntry, 0, 120)
	largePakets := make([]PaketReport, 0, 120)
	for i := 0; i < 120; i++ {
		ts := now.Add(-time.Duration(i) * time.Minute)
		var out *time.Time
		if i%2 == 0 {
			co := ts.Add(30 * time.Minute)
			out = &co
		}
		largeGuests = append(largeGuests, GuestBookEntry{
			ID:               uuid.NewString(),
			GuestName:        fmt.Sprintf("Tamu Uji %03d", i+1),
			PhoneMasked:      &masked,
			DestinationLabel: fmt.Sprintf("Blok A-%02d", (i%20)+1),
			Purpose:          "Mengantar paket & bertamu",
			DeviceName:       "Petugas Keamanan (GPS)",
			CheckedInAt:      ts,
			CheckedOutAt:     out,
		})
		largePakets = append(largePakets, PaketReport{
			ID:                   uuid.NewString(),
			ReceiverName:         fmt.Sprintf("Warga Uji %03d", i+1),
			ReceiverHouseNumber:  fmt.Sprintf("B-%02d", (i%20)+1),
			TotalItems:           2,
			HandedOverItemsCount: i % 3,
			PendingItemsCount:    2 - (i % 3),
			OverallStatus:        "dititipkan",
			CreatedByName:        "Satpam Pagi",
			CreatedAt:            ts,
			HandedOverAt:         out,
			HandedOverByName:     "Satpam Sore",
		})
	}

	gbLargeXlsx, err := GenerateGuestBookXLSX(id, GuestBookFilter{DateFrom: "2026-12-01", DateTo: "2026-12-06"}, largeGuests, now)
	if err != nil {
		t.Fatalf("GenerateGuestBookXLSX large: %v", err)
	}
	xfLarge, err := excelize.OpenReader(bytes.NewReader(gbLargeXlsx))
	if err != nil {
		t.Fatalf("open large guest book xlsx: %v", err)
	}
	largeRows, _ := xfLarge.GetRows("Laporan Buku Tamu")
	// 4 title lines + 1 blank + 1 meta + 1 header + 120 data + 1 summary = 128 rows
	if len(largeRows) < 126 {
		t.Fatalf("expected >=126 rows for 120 guests, got %d", len(largeRows))
	}
	_ = xfLarge.Close()

	gbLargePdf, err := GenerateGuestBookPDF(id, GuestBookFilter{DateFrom: "2026-12-01", DateTo: "2026-12-06"}, largeGuests, now)
	if err != nil || !bytes.HasPrefix(gbLargePdf, []byte("%PDF-")) || !bytes.Contains(gbLargePdf, []byte("%%EOF")) {
		t.Fatalf("invalid large guest book pdf: len=%d err=%v", len(gbLargePdf), err)
	}

	pkLargeXlsx, err := GeneratePaketXLSX(id, PaketExportFilter{DateFrom: "2026-12-01", DateTo: "2026-12-06"}, largePakets, now)
	if err != nil {
		t.Fatalf("GeneratePaketXLSX large: %v", err)
	}
	xfPk, err := excelize.OpenReader(bytes.NewReader(pkLargeXlsx))
	if err != nil {
		t.Fatalf("open large paket xlsx: %v", err)
	}
	pkRows, _ := xfPk.GetRows("Laporan Paket")
	if len(pkRows) < 126 {
		t.Fatalf("expected >=126 rows for 120 pakets, got %d", len(pkRows))
	}
	_ = xfPk.Close()

	pkLargePdf, err := GeneratePaketPDF(id, PaketExportFilter{DateFrom: "2026-12-01", DateTo: "2026-12-06"}, largePakets, now)
	if err != nil || !bytes.HasPrefix(pkLargePdf, []byte("%PDF-")) || !bytes.Contains(pkLargePdf, []byte("%%EOF")) {
		t.Fatalf("invalid large paket pdf: len=%d err=%v", len(pkLargePdf), err)
	}

	// Write sample files to temp dir to confirm real disk serialization & readability.
	outDir := t.TempDir()
	samples := map[string][]byte{
		"Laporan-Buku-Tamu-sample.xlsx": gbLargeXlsx,
		"Laporan-Buku-Tamu-sample.pdf":  gbLargePdf,
		"Laporan-Paket-sample.xlsx":     pkLargeXlsx,
		"Laporan-Paket-sample.pdf":      pkLargePdf,
	}
	for name, content := range samples {
		p := filepath.Join(outDir, name)
		if err := os.WriteFile(p, content, 0o600); err != nil {
			t.Fatalf("write sample %s: %v", name, err)
		}
		info, err := os.Stat(p)
		if err != nil || info.Size() == 0 {
			t.Fatalf("stat sample %s failed", name)
		}
	}
}

func TestSecurityReportExport_EndpointsRBACFiltersAndRTIsolation(t *testing.T) {
	f := setupQRGPSFixture(t)
	ctx := context.Background()
	router := buildExportTestRouter(f.handler)
	pool := testutil.GetTestPool(t)
	suffix := uuid.NewString()[:8]

	// Switch RT A to GPS and check in Officer A.
	if _, err := f.svc.CreateGPSLocation(ctx, f.rtID, f.ketuaID, CreateGPSLocationRequest{
		Name: "Pos Export", Latitude: -6.200000, Longitude: 106.816666, RadiusMeters: 50,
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
	}, "idem-exp-in"); err != nil {
		t.Fatalf("GPS check-in: %v", err)
	}

	rawPhone := "081234567899"
	// Insert Guest Book entries in RT A (1 active, 1 checked out) and 1 in RT B (must NEVER leak!).
	gActive, err := f.svc.CreateGuestBookAsGPSOfficer(ctx, f.rtID, f.officerID, CreateGuestBookRequest{
		GuestName: "Tamu Aktif RTA", Phone: &rawPhone, Purpose: "Antar Dokumen", DestinationLabel: "Blok A-1",
	})
	if err != nil {
		t.Fatalf("create guest 1: %v", err)
	}
	gOut, err := f.svc.CreateGuestBookAsGPSOfficer(ctx, f.rtID, f.officerID, CreateGuestBookRequest{
		GuestName: "Tamu Keluar RTA", Purpose: "Kunjungan", DestinationLabel: "Blok A-2",
	})
	if err != nil {
		t.Fatalf("create guest 2: %v", err)
	}
	if _, err := f.svc.CheckoutGuestBookAsGPSOfficer(ctx, f.rtID, f.officerID, gOut.ID); err != nil {
		t.Fatalf("checkout guest 2: %v", err)
	}
	if _, err := pool.Raw().ExecContext(ctx, `
		INSERT INTO security_guest_books (rt_id, device_id, guest_name, purpose, destination_label, checked_in_at)
		VALUES ($1, NULL, 'Tamu Rahasia RTB', 'Cross RT', 'Blok Z-99', NOW())
	`, f.otherRTID); err != nil {
		t.Fatalf("insert RT B guest: %v", err)
	}

	// Insert Paket reports in RT A and RT B (must NEVER leak!).
	var resA, resB string
	if err := pool.Raw().QueryRowContext(ctx, `
		INSERT INTO residents (rt_id, full_name, is_active) VALUES ($1, 'Penerima RTA', true) RETURNING id
	`, f.rtID).Scan(&resA); err != nil {
		t.Fatalf("insert resident A: %v", err)
	}
	if err := pool.Raw().QueryRowContext(ctx, `
		INSERT INTO residents (rt_id, full_name, is_active) VALUES ($1, 'Penerima RTB Secret', true) RETURNING id
	`, f.otherRTID).Scan(&resB); err != nil {
		t.Fatalf("insert resident B: %v", err)
	}
	var paketA, paketB string
	if err := pool.Raw().QueryRowContext(ctx, `
		INSERT INTO paket_reports (rt_id, receiver_warga_id, created_by) VALUES ($1, $2, $3) RETURNING id
	`, f.rtID, resA, f.officerID).Scan(&paketA); err != nil {
		t.Fatalf("insert paket A: %v", err)
	}
	if _, err := pool.Raw().ExecContext(ctx, `
		INSERT INTO paket_items (paket_report_id, status, description) VALUES ($1, 'dititipkan', 'Paket RTA')
	`, paketA); err != nil {
		t.Fatalf("insert paket item A: %v", err)
	}
	if err := pool.Raw().QueryRowContext(ctx, `
		INSERT INTO paket_reports (rt_id, receiver_warga_id, created_by) VALUES ($1, $2, $3) RETURNING id
	`, f.otherRTID, resB, f.officerID).Scan(&paketB); err != nil {
		t.Fatalf("insert paket B: %v", err)
	}
	if _, err := pool.Raw().ExecContext(ctx, `
		INSERT INTO paket_items (paket_report_id, status, description) VALUES ($1, 'dititipkan', 'Paket RTB')
	`, paketB); err != nil {
		t.Fatalf("insert paket item B: %v", err)
	}

	officerAC := authCtxFor(f.officerID, f.rtID, auth.JabatanKeamanan)
	wargaAC := authCtxFor(f.wargaID, f.rtID, "")
	ketuaAC := &auth.AuthContext{
		UserID:     f.ketuaID,
		RTID:       f.rtID,
		SystemRole: auth.SystemRoleSuperAdmin,
		Jabatan:    auth.JabatanKetua,
	}

	// 1. Warga forbidden on ALL 4 export endpoints.
	for _, p := range []string{
		"/api/v1/security/guest-books/export/xlsx",
		"/api/v1/security/guest-books/export/pdf",
		"/api/v1/security/paket/reports/export/xlsx",
		"/api/v1/security/paket/reports/export/pdf",
	} {
		rr := doAuthedJSONRequest(t, router, http.MethodGet, p, wargaAC, nil)
		if rr.Code != http.StatusForbidden {
			t.Fatalf("warga %s expected 403, got %d", p, rr.Code)
		}
	}

	// 2. Invalid date range returns 400.
	rrBad := doAuthedJSONRequest(t, router, http.MethodGet, "/api/v1/security/guest-books/export/xlsx?date_from=2026-12-10&date_to=2026-12-01", officerAC, nil)
	if rrBad.Code != http.StatusBadRequest {
		t.Fatalf("invalid date range expected 400, got %d", rrBad.Code)
	}

	// 3. Guest Book XLSX with filter status=active -> contains ONLY Tamu Aktif RTA, masks raw phone, NEVER contains RT B!
	rrGBXlsx := doAuthedJSONRequest(t, router, http.MethodGet, "/api/v1/security/guest-books/export/xlsx?status=active", officerAC, nil)
	if rrGBXlsx.Code != http.StatusOK {
		t.Fatalf("guest book xlsx expected 200, got %d: %s", rrGBXlsx.Code, rrGBXlsx.Body.String())
	}
	if !strings.Contains(rrGBXlsx.Header().Get("Content-Disposition"), "Laporan-Buku-Tamu-") {
		t.Fatalf("unexpected Content-Disposition: %s", rrGBXlsx.Header().Get("Content-Disposition"))
	}
	gbFile, err := excelize.OpenReader(bytes.NewReader(rrGBXlsx.Body.Bytes()))
	if err != nil {
		t.Fatalf("parse returned guest book xlsx: %v", err)
	}
	gbRows, _ := gbFile.GetRows("Laporan Buku Tamu")
	joinedGB := fmt.Sprint(gbRows)
	if !strings.Contains(joinedGB, gActive.GuestName) {
		t.Fatalf("expected %q in exported guest book xlsx", gActive.GuestName)
	}
	if strings.Contains(joinedGB, gOut.GuestName) {
		t.Fatalf("status=active filter leaked checked-out guest %q", gOut.GuestName)
	}
	if strings.Contains(joinedGB, "Tamu Rahasia RTB") {
		t.Fatalf("CROSS-RT LEAK: RT B guest appeared in RT A export!")
	}
	if strings.Contains(joinedGB, rawPhone) {
		t.Fatalf("PII LEAK: raw unmasked phone appeared in guest book export!")
	}
	_ = gbFile.Close()

	// 4. Guest Book PDF returns valid PDF.
	rrGBPdf := doAuthedJSONRequest(t, router, http.MethodGet, "/api/v1/security/guest-books/export/pdf", officerAC, nil)
	if rrGBPdf.Code != http.StatusOK || !bytes.HasPrefix(rrGBPdf.Body.Bytes(), []byte("%PDF-")) {
		t.Fatalf("guest book pdf expected 200 valid PDF, got %d len=%d", rrGBPdf.Code, rrGBPdf.Body.Len())
	}

	// 5. Paket XLSX & PDF for Ketua RT -> contains Penerima RTA, NEVER contains Penerima RTB Secret!
	rrPkXlsx := doAuthedJSONRequest(t, router, http.MethodGet, "/api/v1/security/paket/reports/export/xlsx?status=dititipkan", ketuaAC, nil)
	if rrPkXlsx.Code != http.StatusOK {
		t.Fatalf("paket xlsx expected 200, got %d: %s", rrPkXlsx.Code, rrPkXlsx.Body.String())
	}
	pkFile, err := excelize.OpenReader(bytes.NewReader(rrPkXlsx.Body.Bytes()))
	if err != nil {
		t.Fatalf("parse returned paket xlsx: %v", err)
	}
	pkRows, _ := pkFile.GetRows("Laporan Paket")
	joinedPk := fmt.Sprint(pkRows)
	if !strings.Contains(joinedPk, "Penerima RTA") {
		t.Fatalf("expected Penerima RTA in paket xlsx")
	}
	if strings.Contains(joinedPk, "Penerima RTB Secret") {
		t.Fatalf("CROSS-RT LEAK: RT B paket appeared in RT A export!")
	}
	_ = pkFile.Close()

	rrPkPdf := doAuthedJSONRequest(t, router, http.MethodGet, "/api/v1/security/paket/reports/export/pdf", ketuaAC, nil)
	if rrPkPdf.Code != http.StatusOK || !bytes.HasPrefix(rrPkPdf.Body.Bytes(), []byte("%PDF-")) {
		t.Fatalf("paket pdf expected 200 valid PDF, got %d len=%d", rrPkPdf.Code, rrPkPdf.Body.Len())
	}

	// 6. Suppress unused warning on suffix while confirming clean isolation.
	_ = suffix
}
