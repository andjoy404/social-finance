package security

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jung-kurt/gofpdf"
	"github.com/xuri/excelize/v2"

	httpx "social-finance/internal/http"
)

const maxSecurityExportRows = 10000

// RTReportIdentity holds RT/RW branding metadata mirroring Export Report KAS.
type RTReportIdentity struct {
	OrgName string
	RTLabel string
	RWLabel string
	Address string
}

// PaketExportFilter captures optional filters for Paket report export.
type PaketExportFilter struct {
	Status   string // "", "dititipkan", "sebagian_diambil", "sudah_diambil"
	DateFrom string // YYYY-MM-DD
	DateTo   string // YYYY-MM-DD
	Search   string
}

func (r *Repository) GetRTReportIdentity(ctx context.Context, rtID string) (RTReportIdentity, error) {
	var name, rtCode, address string
	var rwNum int
	err := r.pool.Raw().QueryRowContext(ctx, `
		SELECT COALESCE(name, ''), COALESCE(rt, ''), COALESCE(rw, 0), COALESCE(address, '')
		FROM rts
		WHERE id = $1
	`, rtID).Scan(&name, &rtCode, &rwNum, &address)
	if err != nil {
		return RTReportIdentity{OrgName: "URENA"}, err
	}
	rtLabel := ""
	if strings.TrimSpace(rtCode) != "" {
		if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(rtCode)), "RT") {
			rtLabel = strings.TrimSpace(rtCode)
		} else {
			rtLabel = "RT " + strings.TrimSpace(rtCode)
		}
	}
	rwLabel := ""
	if rwNum > 0 {
		rwLabel = fmt.Sprintf("RW %03d", rwNum)
	}
	orgName := strings.TrimSpace(name)
	if orgName == "" {
		orgName = "URENA"
	}
	return RTReportIdentity{
		OrgName: orgName,
		RTLabel: rtLabel,
		RWLabel: rwLabel,
		Address: strings.TrimSpace(address),
	}, nil
}

// ListPaketReportsForExport returns all RT-scoped Paket reports matching filter
// (without pagination truncation, bounded by maxSecurityExportRows).
func (r *Repository) ListPaketReportsForExport(
	ctx context.Context,
	rtID string,
	f PaketExportFilter,
) ([]PaketReport, error) {
	where := []string{"pr.rt_id = $1"}
	args := []any{rtID}
	idx := 2

	if f.DateFrom != "" {
		where = append(where, fmt.Sprintf("(pr.created_at AT TIME ZONE 'Asia/Jakarta')::date >= $%d::date", idx))
		args = append(args, f.DateFrom)
		idx++
	}
	if f.DateTo != "" {
		where = append(where, fmt.Sprintf("(pr.created_at AT TIME ZONE 'Asia/Jakarta')::date <= $%d::date", idx))
		args = append(args, f.DateTo)
		idx++
	}
	if strings.TrimSpace(f.Search) != "" {
		where = append(where, fmt.Sprintf(
			"(COALESCE(res.full_name, '') ILIKE $%d OR COALESCE(h.house_number, '') ILIKE $%d OR COALESCE(u.full_name, '') ILIKE $%d)",
			idx, idx, idx,
		))
		args = append(args, "%"+strings.TrimSpace(f.Search)+"%")
		idx++
	}

	args = append(args, maxSecurityExportRows)
	q := fmt.Sprintf(`
		SELECT pr.id, pr.rt_id, pr.receiver_warga_id, COALESCE(res.full_name, ''), COALESCE(h.house_number, ''),
		       pr.created_by, COALESCE(u.full_name, ''), pr.created_at, pr.updated_at
		FROM paket_reports pr
		LEFT JOIN residents res ON res.id = pr.receiver_warga_id
		LEFT JOIN LATERAL (
			SELECT ph.house_number
			FROM residency_periods rp
			JOIN household_occupancies ho ON ho.id = rp.household_occupancy_id
			JOIN physical_houses ph ON ph.id = ho.physical_house_id
			WHERE rp.resident_id = res.id AND rp.end_date IS NULL
			LIMIT 1
		) h ON true
		LEFT JOIN users u ON u.id = pr.created_by
		WHERE %s
		ORDER BY pr.created_at DESC
		LIMIT $%d
	`, strings.Join(where, " AND "), idx)

	rows, err := r.pool.Raw().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []PaketReport
	statusFilter := strings.TrimSpace(strings.ToLower(f.Status))
	for rows.Next() {
		var rep PaketReport
		if err := rows.Scan(
			&rep.ID, &rep.RTID, &rep.ReceiverWargaID, &rep.ReceiverName, &rep.ReceiverHouseNumber,
			&rep.CreatedBy, &rep.CreatedByName, &rep.CreatedAt, &rep.UpdatedAt,
		); err != nil {
			return nil, err
		}
		items, err := r.getPaketItemsForReport(ctx, rep.ID)
		if err == nil {
			rep.Items = items
		}
		enrichPaketReportAudit(&rep)
		if statusFilter != "" && rep.OverallStatus != statusFilter {
			continue
		}
		result = append(result, rep)
	}
	if result == nil {
		result = []PaketReport{}
	}
	return result, rows.Err()
}

// ── Validation & Formatting Helpers (KAS Standard) ───────────────────────────

func validateExportDateRange(dateFrom, dateTo string) error {
	var fromT, toT time.Time
	var err error
	if dateFrom != "" {
		fromT, err = time.Parse("2006-01-02", dateFrom)
		if err != nil {
			return newAppError(http.StatusBadRequest, "validation_error", "date_from must use YYYY-MM-DD format", ErrValidation)
		}
	}
	if dateTo != "" {
		toT, err = time.Parse("2006-01-02", dateTo)
		if err != nil {
			return newAppError(http.StatusBadRequest, "validation_error", "date_to must use YYYY-MM-DD format", ErrValidation)
		}
	}
	if !fromT.IsZero() && !toT.IsZero() && fromT.After(toT) {
		return newAppError(http.StatusBadRequest, "validation_error", "date_from must not be after date_to", ErrValidation)
	}
	return nil
}

func formatExportPeriodSlug(dateFrom, dateTo string) string {
	switch {
	case dateFrom != "" && dateTo != "":
		if dateFrom == dateTo {
			return dateFrom
		}
		return dateFrom + "_sd_" + dateTo
	case dateFrom != "":
		return "mulai-" + dateFrom
	case dateTo != "":
		return "sampai-" + dateTo
	default:
		return "semua-periode"
	}
}

func formatExportPeriodLabel(dateFrom, dateTo string) string {
	switch {
	case dateFrom != "" && dateTo != "":
		return fmt.Sprintf("Periode %s s/d %s", dateFrom, dateTo)
	case dateFrom != "":
		return fmt.Sprintf("Periode mulai %s", dateFrom)
	case dateTo != "":
		return fmt.Sprintf("Periode sampai %s", dateTo)
	default:
		return "Semua Periode"
	}
}

func formatWIBDateTime(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.In(JakartaLoc).Format("02/01/2006 15:04")
}

func buildReportTitleLines(reportTitle string, id RTReportIdentity, periodLabel string) []string {
	parts := []string{reportTitle}
	if id.RTLabel != "" {
		parts = append(parts, id.RTLabel)
	}
	if id.RWLabel != "" {
		parts = append(parts, id.RWLabel)
	}
	lines := []string{strings.Join(parts, " ")}
	if id.OrgName != "" {
		lines = append(lines, id.OrgName)
	}
	if id.Address != "" {
		lines = append(lines, id.Address)
	}
	lines = append(lines, periodLabel)
	return lines
}

func paketStatusLabel(status string) string {
	switch status {
	case "sudah_diambil":
		return "Sudah Diambil"
	case "sebagian_diambil":
		return "Sebagian Diambil"
	default:
		return "Dititipkan"
	}
}

func guestStatusLabel(g GuestBookEntry) string {
	if g.CheckedOutAt == nil {
		return "Masih di RT"
	}
	return "Sudah Keluar"
}

func sanitizePDFText(s string) string {
	// gofpdf built-in Helvetica uses CP1252; replace non-ASCII arrows/symbols cleanly.
	r := strings.NewReplacer(
		"\r\n", " ",
		"\n", " ",
		"\r", " ",
		"→", "->",
		"•", "-",
		"·", "-",
		"–", "-",
		"—", "-",
	)
	out := strings.TrimSpace(r.Replace(s))
	var b strings.Builder
	for _, ch := range out {
		if ch >= 32 && ch <= 126 {
			b.WriteRune(ch)
		} else if ch >= 160 && ch <= 255 {
			b.WriteRune(ch)
		} else {
			b.WriteByte(' ')
		}
	}
	return strings.TrimSpace(b.String())
}

func truncateText(s string, maxChars int) string {
	runes := []rune(s)
	if len(runes) <= maxChars {
		return s
	}
	if maxChars <= 3 {
		return string(runes[:maxChars])
	}
	return string(runes[:maxChars-3]) + "..."
}

// ── Shared XLSX Builder (KAS Styling Standard) ───────────────────────────────

type xlsxColumnSpec struct {
	Header string
	Width  float64
	Align  string // "left" | "center" | "right"
}

func buildStyledReportXLSX(
	sheetName string,
	titleLines []string,
	filterSummary string,
	generatedAt time.Time,
	cols []xlsxColumnSpec,
	dataRows [][]any,
	summaryLabel string,
	summaryValue string,
) ([]byte, error) {
	f := excelize.NewFile()
	defer func() { _ = f.Close() }()

	defaultSheet := f.GetSheetName(0)
	if err := f.SetSheetName(defaultSheet, sheetName); err != nil {
		return nil, err
	}

	lastCol, err := excelize.ColumnNumberToName(len(cols))
	if err != nil {
		return nil, err
	}

	titleStyle, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 13, Color: "#1F2937"},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center"},
	})
	subTitleStyle, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: false, Size: 10, Color: "#374151"},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center"},
	})
	metaStyle, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Italic: true, Size: 9, Color: "#4B5563"},
		Alignment: &excelize.Alignment{Horizontal: "left", Vertical: "center"},
	})
	headerStyle, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 10, Color: "#111827"},
		Fill:      excelize.Fill{Type: "pattern", Color: []string{"#DDEBF7"}, Pattern: 1},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center", WrapText: true},
		Border: []excelize.Border{
			{Type: "left", Color: "#9CA3AF", Style: 1},
			{Type: "right", Color: "#9CA3AF", Style: 1},
			{Type: "top", Color: "#9CA3AF", Style: 1},
			{Type: "bottom", Color: "#6B7280", Style: 2},
		},
	})
	rowStyles := make(map[string]int, 3)
	for _, align := range []string{"left", "center", "right"} {
		st, _ := f.NewStyle(&excelize.Style{
			Font:      &excelize.Font{Size: 9.5, Color: "#111827"},
			Alignment: &excelize.Alignment{Horizontal: align, Vertical: "center", WrapText: true},
			Border: []excelize.Border{
				{Type: "left", Color: "#D1D5DB", Style: 1},
				{Type: "right", Color: "#D1D5DB", Style: 1},
				{Type: "top", Color: "#D1D5DB", Style: 1},
				{Type: "bottom", Color: "#D1D5DB", Style: 1},
			},
		})
		rowStyles[align] = st
	}
	summaryStyle, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 10, Color: "#111827"},
		Fill:      excelize.Fill{Type: "pattern", Color: []string{"#F3F4F6"}, Pattern: 1},
		Alignment: &excelize.Alignment{Horizontal: "left", Vertical: "center"},
		Border: []excelize.Border{
			{Type: "left", Color: "#9CA3AF", Style: 1},
			{Type: "right", Color: "#9CA3AF", Style: 1},
			{Type: "top", Color: "#6B7280", Style: 2},
			{Type: "bottom", Color: "#6B7280", Style: 2},
		},
	})

	rowIdx := 1
	for i, line := range titleLines {
		startCell := fmt.Sprintf("A%d", rowIdx)
		endCell := fmt.Sprintf("%s%d", lastCol, rowIdx)
		_ = f.MergeCell(sheetName, startCell, endCell)
		_ = f.SetCellValue(sheetName, startCell, line)
		if i == 0 {
			_ = f.SetCellStyle(sheetName, startCell, endCell, titleStyle)
			_ = f.SetRowHeight(sheetName, rowIdx, 22)
		} else {
			_ = f.SetCellStyle(sheetName, startCell, endCell, subTitleStyle)
			_ = f.SetRowHeight(sheetName, rowIdx, 17)
		}
		rowIdx++
	}

	// Metadata row (filter & print timestamp)
	rowIdx++
	metaText := fmt.Sprintf("Dicetak: %s WIB | %s", formatWIBDateTime(generatedAt), filterSummary)
	_ = f.MergeCell(sheetName, fmt.Sprintf("A%d", rowIdx), fmt.Sprintf("%s%d", lastCol, rowIdx))
	_ = f.SetCellValue(sheetName, fmt.Sprintf("A%d", rowIdx), metaText)
	_ = f.SetCellStyle(sheetName, fmt.Sprintf("A%d", rowIdx), fmt.Sprintf("%s%d", lastCol, rowIdx), metaStyle)
	_ = f.SetRowHeight(sheetName, rowIdx, 16)
	rowIdx++

	// Table Header
	headerRow := rowIdx
	_ = f.SetRowHeight(sheetName, headerRow, 24)
	for i, col := range cols {
		colName, _ := excelize.ColumnNumberToName(i + 1)
		cell := fmt.Sprintf("%s%d", colName, headerRow)
		_ = f.SetCellValue(sheetName, cell, col.Header)
		_ = f.SetCellStyle(sheetName, cell, cell, headerStyle)
		_ = f.SetColWidth(sheetName, colName, colName, col.Width)
	}
	rowIdx++

	if len(dataRows) == 0 {
		startCell := fmt.Sprintf("A%d", rowIdx)
		endCell := fmt.Sprintf("%s%d", lastCol, rowIdx)
		_ = f.MergeCell(sheetName, startCell, endCell)
		_ = f.SetCellValue(sheetName, startCell, "Tidak ada data sesuai filter yang dipilih.")
		_ = f.SetCellStyle(sheetName, startCell, endCell, rowStyles["center"])
		_ = f.SetRowHeight(sheetName, rowIdx, 22)
		rowIdx++
	} else {
		for _, rVals := range dataRows {
			_ = f.SetRowHeight(sheetName, rowIdx, 20)
			for cIdx, val := range rVals {
				if cIdx >= len(cols) {
					break
				}
				colName, _ := excelize.ColumnNumberToName(cIdx + 1)
				cell := fmt.Sprintf("%s%d", colName, rowIdx)
				_ = f.SetCellValue(sheetName, cell, val)
				align := cols[cIdx].Align
				if align == "" {
					align = "left"
				}
				_ = f.SetCellStyle(sheetName, cell, cell, rowStyles[align])
			}
			rowIdx++
		}
	}

	// Summary Footer Row
	startSum := fmt.Sprintf("A%d", rowIdx)
	endSum := fmt.Sprintf("%s%d", lastCol, rowIdx)
	_ = f.MergeCell(sheetName, startSum, endSum)
	_ = f.SetCellValue(sheetName, startSum, fmt.Sprintf("%s: %s", summaryLabel, summaryValue))
	_ = f.SetCellStyle(sheetName, startSum, endSum, summaryStyle)
	_ = f.SetRowHeight(sheetName, rowIdx, 22)

	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ── Shared PDF Builder (KAS Branding & Layout Standard) ──────────────────────

type pdfColumnSpec struct {
	Header   string
	WidthMM  float64
	Align    string // "L" | "C" | "R"
	MaxChars int
}

func buildStyledReportPDF(
	titleLines []string,
	filterSummary string,
	generatedAt time.Time,
	cols []pdfColumnSpec,
	dataRows [][]string,
	summaryText string,
) ([]byte, error) {
	// A4 Landscape: 297 x 210 mm, 10 mm margins -> 277 mm usable width.
	pdf := gofpdf.New("L", "mm", "A4", "")
	pdf.AliasNbPages("{nb}")
	pdf.SetMargins(10, 12, 10)
	pdf.SetAutoPageBreak(true, 16)

	printTableHeader := func() {
		pdf.SetFillColor(221, 235, 247) // #DDEBF7 (matches KAS PDF recap header)
		pdf.SetTextColor(17, 24, 39)
		pdf.SetDrawColor(156, 163, 175)
		pdf.SetLineWidth(0.2)
		pdf.SetFont("Helvetica", "B", 8.5)
		for _, c := range cols {
			pdf.CellFormat(c.WidthMM, 7, sanitizePDFText(c.Header), "1", 0, "C", true, 0, "")
		}
		pdf.Ln(-1)
		pdf.SetFont("Helvetica", "", 8)
	}

	pdf.SetHeaderFuncMode(func() {
		pdf.SetTextColor(17, 24, 39)
		for i, line := range titleLines {
			if i == 0 {
				pdf.SetFont("Helvetica", "B", 13)
				pdf.CellFormat(0, 6.5, sanitizePDFText(line), "", 1, "C", false, 0, "")
			} else {
				pdf.SetFont("Helvetica", "", 9.5)
				pdf.CellFormat(0, 4.8, sanitizePDFText(line), "", 1, "C", false, 0, "")
			}
		}
		pdf.SetFont("Helvetica", "I", 8)
		pdf.SetTextColor(75, 85, 99)
		pdf.CellFormat(0, 4.5, sanitizePDFText("URENA Social Finance - "+filterSummary), "", 1, "L", false, 0, "")
		pdf.Ln(1.5)
		printTableHeader()
	}, true)

	pdf.SetFooterFunc(func() {
		pdf.SetY(-12)
		pdf.SetFont("Helvetica", "I", 8)
		pdf.SetTextColor(107, 114, 128)
		left := fmt.Sprintf("URENA · Dicetak %s WIB", formatWIBDateTime(generatedAt))
		pdf.CellFormat(180, 6, sanitizePDFText(left), "", 0, "L", false, 0, "")
		pdf.CellFormat(0, 6, fmt.Sprintf("Halaman %d / {nb}", pdf.PageNo()), "", 0, "R", false, 0, "")
	})

	pdf.AddPage()

	totalWidth := 0.0
	for _, c := range cols {
		totalWidth += c.WidthMM
	}

	if len(dataRows) == 0 {
		pdf.SetFont("Helvetica", "I", 9)
		pdf.SetTextColor(75, 85, 99)
		pdf.CellFormat(totalWidth, 9, "Tidak ada data sesuai filter yang dipilih.", "1", 1, "C", false, 0, "")
	} else {
		pdf.SetFont("Helvetica", "", 8)
		pdf.SetTextColor(17, 24, 39)
		for rowIdx, rowVals := range dataRows {
			if pdf.GetY() > 186 {
				pdf.AddPage()
			}
			fill := rowIdx%2 == 1
			if fill {
				pdf.SetFillColor(249, 250, 251)
			} else {
				pdf.SetFillColor(255, 255, 255)
			}
			for i, c := range cols {
				val := ""
				if i < len(rowVals) {
					val = sanitizePDFText(rowVals[i])
				}
				if c.MaxChars > 0 {
					val = truncateText(val, c.MaxChars)
				}
				align := c.Align
				if align == "" {
					align = "L"
				}
				pdf.CellFormat(c.WidthMM, 6.2, val, "1", 0, align, fill, 0, "")
			}
			pdf.Ln(-1)
		}
	}

	// Summary bar
	pdf.Ln(2)
	if pdf.GetY() > 188 {
		pdf.AddPage()
	}
	pdf.SetFillColor(243, 244, 246)
	pdf.SetFont("Helvetica", "B", 8.5)
	pdf.SetTextColor(17, 24, 39)
	pdf.CellFormat(totalWidth, 7, sanitizePDFText(summaryText), "1", 1, "L", true, 0, "")

	var buf bytes.Buffer
	if err := pdf.Output(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ── Guest Book Export Generators ─────────────────────────────────────────────

func buildGuestBookFilterSummary(f GuestBookFilter) string {
	var parts []string
	switch f.Status {
	case "active":
		parts = append(parts, "Status: Masih di RT")
	case "checked_out":
		parts = append(parts, "Status: Sudah Keluar")
	default:
		parts = append(parts, "Status: Semua")
	}
	if strings.TrimSpace(f.Search) != "" {
		parts = append(parts, "Pencarian: "+strings.TrimSpace(f.Search))
	}
	return strings.Join(parts, " | ")
}

func GenerateGuestBookXLSX(
	id RTReportIdentity,
	f GuestBookFilter,
	entries []GuestBookEntry,
	generatedAt time.Time,
) ([]byte, error) {
	titleLines := buildReportTitleLines("LAPORAN BUKU TAMU", id, formatExportPeriodLabel(f.DateFrom, f.DateTo))
	cols := []xlsxColumnSpec{
		{Header: "No", Width: 6, Align: "center"},
		{Header: "Nama Tamu", Width: 24, Align: "left"},
		{Header: "Telepon", Width: 16, Align: "center"},
		{Header: "Tujuan", Width: 24, Align: "left"},
		{Header: "Keperluan", Width: 26, Align: "left"},
		{Header: "Masuk (WIB)", Width: 18, Align: "center"},
		{Header: "Keluar (WIB)", Width: 18, Align: "center"},
		{Header: "Status", Width: 15, Align: "center"},
		{Header: "Perangkat / Pencatat", Width: 22, Align: "left"},
		{Header: "Catatan", Width: 26, Align: "left"},
	}

	activeCount := 0
	rows := make([][]any, 0, len(entries))
	for i, g := range entries {
		phone := "-"
		if g.PhoneMasked != nil && strings.TrimSpace(*g.PhoneMasked) != "" {
			phone = *g.PhoneMasked
		}
		outStr := "Belum keluar"
		if g.CheckedOutAt != nil {
			outStr = formatWIBDateTime(*g.CheckedOutAt)
		} else {
			activeCount++
		}
		notes := "-"
		if g.Notes != nil && strings.TrimSpace(*g.Notes) != "" {
			notes = strings.TrimSpace(*g.Notes)
		}
		rows = append(rows, []any{
			i + 1,
			g.GuestName,
			phone,
			g.DestinationLabel,
			g.Purpose,
			formatWIBDateTime(g.CheckedInAt),
			outStr,
			guestStatusLabel(g),
			g.DeviceName,
			notes,
		})
	}

	summaryVal := fmt.Sprintf(
		"%d kunjungan (%d masih di RT, %d sudah keluar)",
		len(entries), activeCount, len(entries)-activeCount,
	)
	return buildStyledReportXLSX(
		"Laporan Buku Tamu",
		titleLines,
		buildGuestBookFilterSummary(f),
		generatedAt,
		cols,
		rows,
		"Ringkasan",
		summaryVal,
	)
}

func GenerateGuestBookPDF(
	id RTReportIdentity,
	f GuestBookFilter,
	entries []GuestBookEntry,
	generatedAt time.Time,
) ([]byte, error) {
	titleLines := buildReportTitleLines("LAPORAN BUKU TAMU", id, formatExportPeriodLabel(f.DateFrom, f.DateTo))
	// Total width = 277 mm (fits A4 Landscape 297 - 20 mm margins cleanly).
	cols := []pdfColumnSpec{
		{Header: "No", WidthMM: 10, Align: "C", MaxChars: 5},
		{Header: "Nama Tamu", WidthMM: 34, Align: "L", MaxChars: 24},
		{Header: "Telepon", WidthMM: 23, Align: "C", MaxChars: 16},
		{Header: "Tujuan", WidthMM: 34, Align: "L", MaxChars: 24},
		{Header: "Keperluan", WidthMM: 40, Align: "L", MaxChars: 28},
		{Header: "Masuk (WIB)", WidthMM: 27, Align: "C", MaxChars: 16},
		{Header: "Keluar (WIB)", WidthMM: 27, Align: "C", MaxChars: 16},
		{Header: "Status", WidthMM: 22, Align: "C", MaxChars: 14},
		{Header: "Pencatat", WidthMM: 30, Align: "L", MaxChars: 20},
		{Header: "Catatan", WidthMM: 30, Align: "L", MaxChars: 20},
	}

	activeCount := 0
	rows := make([][]string, 0, len(entries))
	for i, g := range entries {
		phone := "-"
		if g.PhoneMasked != nil && strings.TrimSpace(*g.PhoneMasked) != "" {
			phone = *g.PhoneMasked
		}
		outStr := "Belum keluar"
		if g.CheckedOutAt != nil {
			outStr = formatWIBDateTime(*g.CheckedOutAt)
		} else {
			activeCount++
		}
		notes := "-"
		if g.Notes != nil && strings.TrimSpace(*g.Notes) != "" {
			notes = strings.TrimSpace(*g.Notes)
		}
		rows = append(rows, []string{
			fmt.Sprintf("%d", i+1),
			g.GuestName,
			phone,
			g.DestinationLabel,
			g.Purpose,
			formatWIBDateTime(g.CheckedInAt),
			outStr,
			guestStatusLabel(g),
			g.DeviceName,
			notes,
		})
	}

	summary := fmt.Sprintf(
		"Total Kunjungan: %d | Masih di RT: %d | Sudah Keluar: %d",
		len(entries), activeCount, len(entries)-activeCount,
	)
	return buildStyledReportPDF(
		titleLines,
		buildGuestBookFilterSummary(f),
		generatedAt,
		cols,
		rows,
		summary,
	)
}

// ── Paket Report Export Generators ───────────────────────────────────────────

func buildPaketFilterSummary(f PaketExportFilter) string {
	var parts []string
	switch strings.ToLower(strings.TrimSpace(f.Status)) {
	case "dititipkan":
		parts = append(parts, "Status: Dititipkan")
	case "sebagian_diambil":
		parts = append(parts, "Status: Sebagian Diambil")
	case "sudah_diambil":
		parts = append(parts, "Status: Sudah Diambil")
	default:
		parts = append(parts, "Status: Semua")
	}
	if strings.TrimSpace(f.Search) != "" {
		parts = append(parts, "Pencarian: "+strings.TrimSpace(f.Search))
	}
	return strings.Join(parts, " | ")
}

func GeneratePaketXLSX(
	id RTReportIdentity,
	f PaketExportFilter,
	reports []PaketReport,
	generatedAt time.Time,
) ([]byte, error) {
	titleLines := buildReportTitleLines("LAPORAN PAKET", id, formatExportPeriodLabel(f.DateFrom, f.DateTo))
	cols := []xlsxColumnSpec{
		{Header: "No", Width: 6, Align: "center"},
		{Header: "Waktu Diterima (WIB)", Width: 20, Align: "center"},
		{Header: "Penerima", Width: 24, Align: "left"},
		{Header: "No. Rumah", Width: 14, Align: "center"},
		{Header: "Jml Item", Width: 11, Align: "center"},
		{Header: "Diambil / Belum", Width: 16, Align: "center"},
		{Header: "Status", Width: 18, Align: "center"},
		{Header: "Petugas Penerima", Width: 22, Align: "left"},
		{Header: "Waktu Serah Terima (WIB)", Width: 22, Align: "center"},
		{Header: "Diserahkan Oleh", Width: 22, Align: "left"},
	}

	totalItems := 0
	totalHandedOver := 0
	rows := make([][]any, 0, len(reports))
	for i, rep := range reports {
		totalItems += rep.TotalItems
		totalHandedOver += rep.HandedOverItemsCount
		house := rep.ReceiverHouseNumber
		if strings.TrimSpace(house) == "" {
			house = "-"
		}
		handedAt := "-"
		if rep.HandedOverAt != nil {
			handedAt = formatWIBDateTime(*rep.HandedOverAt)
		}
		handedBy := "-"
		if strings.TrimSpace(rep.HandedOverByName) != "" {
			handedBy = strings.TrimSpace(rep.HandedOverByName)
		}
		rows = append(rows, []any{
			i + 1,
			formatWIBDateTime(rep.CreatedAt),
			rep.ReceiverName,
			house,
			rep.TotalItems,
			fmt.Sprintf("%d / %d", rep.HandedOverItemsCount, rep.PendingItemsCount),
			paketStatusLabel(rep.OverallStatus),
			rep.CreatedByName,
			handedAt,
			handedBy,
		})
	}

	summaryVal := fmt.Sprintf(
		"%d laporan paket | %d total item (%d sudah diambil, %d belum diambil)",
		len(reports), totalItems, totalHandedOver, totalItems-totalHandedOver,
	)
	return buildStyledReportXLSX(
		"Laporan Paket",
		titleLines,
		buildPaketFilterSummary(f),
		generatedAt,
		cols,
		rows,
		"Ringkasan",
		summaryVal,
	)
}

func GeneratePaketPDF(
	id RTReportIdentity,
	f PaketExportFilter,
	reports []PaketReport,
	generatedAt time.Time,
) ([]byte, error) {
	titleLines := buildReportTitleLines("LAPORAN PAKET", id, formatExportPeriodLabel(f.DateFrom, f.DateTo))
	// Total width = 277 mm (fits A4 Landscape 297 - 20 mm margins cleanly).
	cols := []pdfColumnSpec{
		{Header: "No", WidthMM: 10, Align: "C", MaxChars: 5},
		{Header: "Diterima (WIB)", WidthMM: 28, Align: "C", MaxChars: 16},
		{Header: "Penerima", WidthMM: 38, Align: "L", MaxChars: 26},
		{Header: "Rumah", WidthMM: 19, Align: "C", MaxChars: 12},
		{Header: "Item", WidthMM: 14, Align: "C", MaxChars: 6},
		{Header: "Ambil/Sisa", WidthMM: 22, Align: "C", MaxChars: 12},
		{Header: "Status", WidthMM: 28, Align: "C", MaxChars: 18},
		{Header: "Petugas Terima", WidthMM: 40, Align: "L", MaxChars: 26},
		{Header: "Serah Terima (WIB)", WidthMM: 32, Align: "C", MaxChars: 16},
		{Header: "Diserahkan Oleh", WidthMM: 46, Align: "L", MaxChars: 30},
	}

	totalItems := 0
	totalHandedOver := 0
	rows := make([][]string, 0, len(reports))
	for i, rep := range reports {
		totalItems += rep.TotalItems
		totalHandedOver += rep.HandedOverItemsCount
		house := rep.ReceiverHouseNumber
		if strings.TrimSpace(house) == "" {
			house = "-"
		}
		handedAt := "-"
		if rep.HandedOverAt != nil {
			handedAt = formatWIBDateTime(*rep.HandedOverAt)
		}
		handedBy := "-"
		if strings.TrimSpace(rep.HandedOverByName) != "" {
			handedBy = strings.TrimSpace(rep.HandedOverByName)
		}
		rows = append(rows, []string{
			fmt.Sprintf("%d", i+1),
			formatWIBDateTime(rep.CreatedAt),
			rep.ReceiverName,
			house,
			fmt.Sprintf("%d", rep.TotalItems),
			fmt.Sprintf("%d / %d", rep.HandedOverItemsCount, rep.PendingItemsCount),
			paketStatusLabel(rep.OverallStatus),
			rep.CreatedByName,
			handedAt,
			handedBy,
		})
	}

	summary := fmt.Sprintf(
		"Total Laporan Paket: %d | Total Item: %d | Sudah Diambil: %d | Belum Diambil: %d",
		len(reports), totalItems, totalHandedOver, totalItems-totalHandedOver,
	)
	return buildStyledReportPDF(
		titleLines,
		buildPaketFilterSummary(f),
		generatedAt,
		cols,
		rows,
		summary,
	)
}

// ── Service Methods ──────────────────────────────────────────────────────────

func (s *Service) GetRTReportIdentity(ctx context.Context, rtID string) (RTReportIdentity, error) {
	return s.repo.GetRTReportIdentity(ctx, rtID)
}

func (s *Service) ListPaketReportsForExport(ctx context.Context, rtID string, f PaketExportFilter) ([]PaketReport, error) {
	return s.repo.ListPaketReportsForExport(ctx, rtID, f)
}

// ── HTTP Export Handlers ─────────────────────────────────────────────────────

func parseGuestBookExportFilter(r *http.Request) (GuestBookFilter, error) {
	q := r.URL.Query()
	status := strings.TrimSpace(strings.ToLower(q.Get("status")))
	if status != "" && status != "active" && status != "checked_out" {
		return GuestBookFilter{}, newAppError(http.StatusBadRequest, "validation_error", "invalid status filter", ErrValidation)
	}
	dateFrom := strings.TrimSpace(q.Get("date_from"))
	dateTo := strings.TrimSpace(q.Get("date_to"))
	if err := validateExportDateRange(dateFrom, dateTo); err != nil {
		return GuestBookFilter{}, err
	}
	return GuestBookFilter{
		Status:   status,
		DateFrom: dateFrom,
		DateTo:   dateTo,
		Search:   strings.TrimSpace(q.Get("search")),
		Page:     1,
		PerPage:  maxSecurityExportRows,
	}, nil
}

func parsePaketExportFilter(r *http.Request) (PaketExportFilter, error) {
	q := r.URL.Query()
	status := strings.TrimSpace(strings.ToLower(q.Get("status")))
	if status != "" && status != "dititipkan" && status != "sebagian_diambil" && status != "sudah_diambil" {
		return PaketExportFilter{}, newAppError(http.StatusBadRequest, "validation_error", "invalid paket status filter", ErrValidation)
	}
	dateFrom := strings.TrimSpace(q.Get("date_from"))
	dateTo := strings.TrimSpace(q.Get("date_to"))
	if err := validateExportDateRange(dateFrom, dateTo); err != nil {
		return PaketExportFilter{}, err
	}
	return PaketExportFilter{
		Status:   status,
		DateFrom: dateFrom,
		DateTo:   dateTo,
		Search:   strings.TrimSpace(q.Get("search")),
	}, nil
}

// ExportGuestBooksXLSX handles GET /api/v1/security/guest-books/export/xlsx.
func (h *Handler) ExportGuestBooksXLSX(w http.ResponseWriter, r *http.Request) {
	ac, rtID, ok := h.authAndRT(w, r)
	if !ok {
		return
	}
	if _, err := h.authorizeGuestBookRead(r.Context(), ac, rtID); err != nil {
		writeServiceError(w, err)
		return
	}
	f, err := parseGuestBookExportFilter(r)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	id, _ := h.svc.GetRTReportIdentity(r.Context(), rtID)
	entries, _, err := h.svc.ListGuestBooks(r.Context(), rtID, f)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	data, err := GenerateGuestBookXLSX(id, f, entries, h.svc.Now())
	if err != nil {
		httpx.WriteInternalServerError(w, "failed to generate guest book xlsx")
		return
	}
	filename := fmt.Sprintf("Laporan-Buku-Tamu-%s.xlsx", formatExportPeriodSlug(f.DateFrom, f.DateTo))
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// ExportGuestBooksPDF handles GET /api/v1/security/guest-books/export/pdf.
func (h *Handler) ExportGuestBooksPDF(w http.ResponseWriter, r *http.Request) {
	ac, rtID, ok := h.authAndRT(w, r)
	if !ok {
		return
	}
	if _, err := h.authorizeGuestBookRead(r.Context(), ac, rtID); err != nil {
		writeServiceError(w, err)
		return
	}
	f, err := parseGuestBookExportFilter(r)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	id, _ := h.svc.GetRTReportIdentity(r.Context(), rtID)
	entries, _, err := h.svc.ListGuestBooks(r.Context(), rtID, f)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	data, err := GenerateGuestBookPDF(id, f, entries, h.svc.Now())
	if err != nil {
		httpx.WriteInternalServerError(w, "failed to generate guest book pdf")
		return
	}
	filename := fmt.Sprintf("Laporan-Buku-Tamu-%s.pdf", formatExportPeriodSlug(f.DateFrom, f.DateTo))
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// ExportPaketReportsXLSX handles GET /api/v1/security/paket/reports/export/xlsx.
func (h *Handler) ExportPaketReportsXLSX(w http.ResponseWriter, r *http.Request) {
	ac, rtID, ok := h.authAndRT(w, r)
	if !ok {
		return
	}
	allowed, err := h.hasAnyPermission(r.Context(), ac, "paket.read", "paket.create", "security.schedule.read", "security.attendance", "notification.manage")
	if err != nil {
		writeServiceError(w, err)
		return
	}
	if !allowed {
		httpx.WriteForbidden(w, "insufficient permission")
		return
	}
	f, err := parsePaketExportFilter(r)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	id, _ := h.svc.GetRTReportIdentity(r.Context(), rtID)
	reports, err := h.svc.ListPaketReportsForExport(r.Context(), rtID, f)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	data, err := GeneratePaketXLSX(id, f, reports, h.svc.Now())
	if err != nil {
		httpx.WriteInternalServerError(w, "failed to generate paket xlsx")
		return
	}
	filename := fmt.Sprintf("Laporan-Paket-%s.xlsx", formatExportPeriodSlug(f.DateFrom, f.DateTo))
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// ExportPaketReportsPDF handles GET /api/v1/security/paket/reports/export/pdf.
func (h *Handler) ExportPaketReportsPDF(w http.ResponseWriter, r *http.Request) {
	ac, rtID, ok := h.authAndRT(w, r)
	if !ok {
		return
	}
	allowed, err := h.hasAnyPermission(r.Context(), ac, "paket.read", "paket.create", "security.schedule.read", "security.attendance", "notification.manage")
	if err != nil {
		writeServiceError(w, err)
		return
	}
	if !allowed {
		httpx.WriteForbidden(w, "insufficient permission")
		return
	}
	f, err := parsePaketExportFilter(r)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	id, _ := h.svc.GetRTReportIdentity(r.Context(), rtID)
	reports, err := h.svc.ListPaketReportsForExport(r.Context(), rtID, f)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	data, err := GeneratePaketPDF(id, f, reports, h.svc.Now())
	if err != nil {
		httpx.WriteInternalServerError(w, "failed to generate paket pdf")
		return
	}
	filename := fmt.Sprintf("Laporan-Paket-%s.pdf", formatExportPeriodSlug(f.DateFrom, f.DateTo))
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
