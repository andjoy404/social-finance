package household

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/xuri/excelize/v2"
	"social-finance/internal/auth"
	"social-finance/internal/database"
	httpx "social-finance/internal/http"
)

// excelHeaders matches the exact column order and names used in CSV export/import.
var excelHeaders = []string{
	"house_number", "head_name", "occupancy_status",
	"address", "resident_name", "nik", "phone",
	"email", "move_in_date", "jabatan", "password",
}

// RequiredColumns are the Excel columns that must be present for import.
var requiredColumns = []string{
	"house_number", "head_name", "occupancy_status", "resident_name",
}

// parseExcelRows reads a .xlsx file into []WargaCSVRow, reusing the same
// validation rules (WargaCSVRow struct, ValidateNik, NormalizePhone, ValidateEmail,
// NormalizeEmail) and cross-row consistency checks as ParseWargaCSV.
func parseExcelRows(f *excelize.File) ([]WargaCSVRow, []RowError, error) {
	sheetNames := f.GetSheetList()
	if len(sheetNames) == 0 {
		return nil, []RowError{{
			Row:     1,
			Field:   "file",
			Code:    "no_sheet",
			Message: "workbook contains no worksheets",
		}}, nil
	}
	// Use worksheet containing rows, or fall back to first worksheet.
	sheetName := sheetNames[0]
	for _, name := range sheetNames {
		r, err := f.GetRows(name)
		if err == nil && len(r) > 0 {
			sheetName = name
			break
		}
	}

	rawRows, err := f.GetRows(sheetName)
	if err != nil {
		return nil, nil, fmt.Errorf("read worksheet %q: %w", sheetName, err)
	}
	if len(rawRows) == 0 {
		return nil, []RowError{{
			Row:     1,
			Field:   "file",
			Code:    "empty_file",
			Message: "workbook is empty",
		}}, nil
	}

	// Map header names (lowercased, trimmed) → column index.
	colIdx := make(map[string]int)
	for i, h := range rawRows[0] {
		clean := strings.ToLower(strings.TrimSpace(h))
		colIdx[clean] = i
	}

	// Validate required headers.
	var headerErrors []RowError
	for _, req := range requiredColumns {
		if _, ok := colIdx[req]; !ok {
			headerErrors = append(headerErrors, RowError{
				Row:     1,
				Field:   req,
				Code:    "missing_header",
				Message: fmt.Sprintf("required header column %q is missing", req),
			})
		}
	}
	if len(headerErrors) > 0 {
		return nil, headerErrors, nil
	}

	// getVal returns the first non-empty value from the given alias order.
	getVal := func(record []string, cols ...string) string {
		for _, col := range cols {
			if idx, ok := colIdx[col]; ok && idx < len(record) {
				val := strings.TrimSpace(record[idx])
				if val != "" {
					return val
				}
			}
		}
		return ""
	}

	var rows []WargaCSVRow
	var rowErrors []RowError

	// Data rows start at row 2 (rawRows index 1).
	for i, record := range rawRows[1:] {
		rowNum := i + 2

		// Skip fully empty rows (all cells blank).
		allEmpty := true
		for _, cell := range record {
			if strings.TrimSpace(cell) != "" {
				allEmpty = false
				break
			}
		}
		if allEmpty {
			continue
		}

		rawStatus := getVal(record, "occupancy_status")
		normStatus := strings.ToUpper(rawStatus)
		if normStatus == "PEMILIK" {
			normStatus = "OWNER"
		} else if normStatus == "KONTRAK" || normStatus == "SEWA" {
			normStatus = "TENANT"
		}

		// Read NIK as raw string to prevent Excel from coercing it to a number.
		nikRaw := strings.TrimSpace(getVal(record, "nik", "resident_nik", "ktp"))
		// Excel may store numbers in scientific notation when reading; strip
		// non-digit characters to defensively recover a clean NIK string.
		nikRaw = stripNonDigits(nikRaw)

		row := WargaCSVRow{
			RowNumber:       rowNum,
			HouseNumber:     getVal(record, "house_number", "nomor_rumah"),
			HeadName:        getVal(record, "head_name", "nama_warga", "nama_penanggung_jawab"),
			OccupancyStatus: normStatus,
			Address:         getVal(record, "address", "alamat"),
			ResidentName:    getVal(record, "resident_name", "nama_anggota"),
			Nik:             nikRaw,
			Phone:           getVal(record, "phone", "resident_phone", "household_phone", "telepon"),
			Email:           getVal(record, "email", "resident_email"),
			MoveInDate:      getVal(record, "move_in_date", "tanggal_mulai", "move_in"),
			Jabatan:         getVal(record, "jabatan", "position", "jabatan_warga"),
			Password:        getVal(record, "password", "kata_sandi"),
		}

		if strings.EqualFold(row.Jabatan, "kosong") {
			row.Jabatan = ""
		}
		if strings.EqualFold(row.Password, "kosong") {
			row.Password = ""
		}
		if strings.EqualFold(row.MoveInDate, "kosong") {
			row.MoveInDate = ""
		}

		// Field-level validation (identical to ParseWargaCSV).
		if row.HouseNumber == "" {
			rowErrors = append(rowErrors, RowError{
				Row:     rowNum,
				Field:   "house_number",
				Code:    "required_field",
				Message: "house_number is required",
			})
		}
		if row.HeadName == "" {
			rowErrors = append(rowErrors, RowError{
				Row:     rowNum,
				Field:   "head_name",
				Code:    "required_field",
				Message: "head_name is required",
			})
		}
		if row.OccupancyStatus != "OWNER" && row.OccupancyStatus != "TENANT" {
			rowErrors = append(rowErrors, RowError{
				Row:     rowNum,
				Field:   "occupancy_status",
				Code:    "invalid_occupancy_status",
				Message: "occupancy_status must be OWNER or TENANT",
			})
		}
		if row.ResidentName == "" {
			rowErrors = append(rowErrors, RowError{
				Row:     rowNum,
				Field:   "resident_name",
				Code:    "required_field",
				Message: "resident_name is required",
			})
		}
		if row.Nik != "" {
			if err := ValidateNik(row.Nik); err != nil {
				rowErrors = append(rowErrors, RowError{
					Row:     rowNum,
					Field:   "nik",
					Code:    "invalid_nik",
					Message: err.Error(),
				})
			}
		}
		if row.Phone != "" {
			canonPhone, err := NormalizePhone(row.Phone)
			if err != nil {
				rowErrors = append(rowErrors, RowError{
					Row:     rowNum,
					Field:   "phone",
					Code:    "invalid_phone",
					Message: err.Error(),
				})
			} else {
				row.Phone = canonPhone
			}
		}
		if row.Email != "" {
			if err := ValidateEmail(row.Email); err != nil {
				rowErrors = append(rowErrors, RowError{
					Row:     rowNum,
					Field:   "email",
					Code:    "invalid_email",
					Message: err.Error(),
				})
			} else {
				row.Email = NormalizeEmail(row.Email)
			}
		}

		// Validate move_in_date (optional, YYYY-MM-DD format)
		if row.MoveInDate != "" {
			if _, err := parseMoveInDate(row.MoveInDate); err != nil {
				rowErrors = append(rowErrors, RowError{
					Row:     rowNum,
					Field:   "move_in_date",
					Code:    "invalid_date_format",
					Message: "move_in_date must be in YYYY-MM-DD format",
				})
			} else {
				row.MoveInDate = normalizeDate(row.MoveInDate)
			}
		}

		// Validate jabatan (optional, must be a recognized position)
		if row.Jabatan != "" {
			if err := validateJabatan(row.Jabatan); err != nil {
				rowErrors = append(rowErrors, RowError{
					Row:     rowNum,
					Field:   "jabatan",
					Code:    "invalid_jabatan",
					Message: err.Error(),
				})
			} else {
				row.Jabatan = normalizeJabatan(row.Jabatan)
			}
		}

		// Validate password (optional, non-empty passwords must be at least 8 chars)
		if row.Password != "" {
			if len(strings.TrimSpace(row.Password)) < 8 {
				rowErrors = append(rowErrors, RowError{
					Row:     rowNum,
					Field:   "password",
					Code:    "password_too_short",
					Message: "password must be at least 8 characters",
				})
			}
		}

		rows = append(rows, row)
	}

	// Cross-row consistency validation (identical logic to ParseWargaCSV).
	houseToHead := make(map[string]string)
	houseToStatus := make(map[string]string)
	nikToRow := make(map[string]int)

	for _, r := range rows {
		if r.HouseNumber == "" {
			continue
		}
		hnKey := strings.ToLower(r.HouseNumber)

		if existingHead, exists := houseToHead[hnKey]; exists {
			if !strings.EqualFold(existingHead, r.HeadName) {
				rowErrors = append(rowErrors, RowError{
					Row:     r.RowNumber,
					Field:   "head_name",
					Code:    "conflicting_head_name",
					Message: fmt.Sprintf("house number %q has conflicting head names (%q and %q)", r.HouseNumber, existingHead, r.HeadName),
				})
			}
		} else {
			houseToHead[hnKey] = r.HeadName
		}

		if existingStatus, exists := houseToStatus[hnKey]; exists {
			if existingStatus != r.OccupancyStatus {
				rowErrors = append(rowErrors, RowError{
					Row:     r.RowNumber,
					Field:   "occupancy_status",
					Code:    "conflicting_occupancy_status",
					Message: fmt.Sprintf("house number %q has conflicting occupancy statuses (%q and %q)", r.HouseNumber, existingStatus, r.OccupancyStatus),
				})
			}
		} else {
			houseToStatus[hnKey] = r.OccupancyStatus
		}

		if r.Nik != "" {
			if prevRow, exists := nikToRow[r.Nik]; exists {
				rowErrors = append(rowErrors, RowError{
					Row:     r.RowNumber,
					Field:   "nik",
					Code:    "duplicate_nik",
					Message: fmt.Sprintf("NIK %q is duplicated with row %d", r.Nik, prevRow),
				})
			} else {
				nikToRow[r.Nik] = r.RowNumber
			}
		}
	}

	return rows, rowErrors, nil
}

// stripNonDigits removes all characters that are not 0-9 from the input string.
func stripNonDigits(s string) string {
	var b strings.Builder
	for _, c := range s {
		if c >= '0' && c <= '9' {
			b.WriteByte(byte(c))
		}
	}
	return b.String()
}

// readXLSXBody opens the uploaded .xlsx file from a multipart form or raw body.
// The Excelize v2 OpenReader API requires io.Reader and reads the whole file into memory.
const maxExcelFileSize = 20 << 20 // 20 MB

func readXLSXBody(r *http.Request) (*excelize.File, error) {
	contentType := r.Header.Get("Content-Type")
	var buf *bytes.Buffer

	if strings.HasPrefix(contentType, "multipart/form-data") {
		if err := r.ParseMultipartForm(maxExcelFileSize); err != nil {
			return nil, fmt.Errorf("parse multipart form: %w", err)
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			return nil, errors.New("multipart field 'file' is required")
		}
		defer file.Close()
		buf = &bytes.Buffer{}
		if _, err := io.Copy(buf, file); err != nil {
			return nil, fmt.Errorf("read uploaded file: %w", err)
		}
		f, err := excelize.OpenReader(buf)
		if err != nil {
			return nil, fmt.Errorf("read xlsx file: %w", err)
		}
		return f, nil
	}

	limited := io.LimitReader(r.Body, maxExcelFileSize)
	dat, err := io.ReadAll(limited)
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}
	if len(dat) == 0 {
		return nil, errors.New("request body is empty")
	}
	f, err := excelize.OpenReader(bytes.NewReader(dat))
	if err != nil {
		return nil, fmt.Errorf("read xlsx file: %w", err)
	}
	return f, nil
}

// resolveImportRTID determines the target RT ID for warga import/export operations.
// For super_admin, rt_id is accepted from the query string (required for import, optional for export).
// For tenant users (pengurus), rt_id is derived strictly from the JWT context; supplying
// an rt_id query parameter is rejected with 400 to prevent tampering.
func resolveImportRTID(ctx context.Context, pool *database.Pool, r *http.Request, ac *auth.AuthContext, required bool) (string, error) {
	if ac == nil {
		return "", errors.New("missing authentication context")
	}

	if ac.SystemRole == auth.SystemRoleSuperAdmin {
		targetRT := strings.TrimSpace(r.URL.Query().Get("rt_id"))
		if targetRT == "" {
			if required {
				return "", errors.New("rt_id query parameter is required for super_admin import")
			}
			return "", nil
		}

		var isActive bool
		err := pool.Raw().QueryRowContext(ctx, `SELECT is_active FROM rts WHERE id = $1`, targetRT).Scan(&isActive)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return "", ErrNotFound
			}
			return "", fmt.Errorf("verify target RT: %w", err)
		}
		if !isActive {
			return "", errors.New("target RT is inactive")
		}
		return targetRT, nil
	}

	// For ordinary tenant users, forbid client-supplied rt_id query parameter.
	if strings.TrimSpace(r.URL.Query().Get("rt_id")) != "" {
		return "", errors.New("rt_id query parameter is not permitted for tenant users")
	}

	if ac.RTID == "" {
		return "", errors.New("invalid or missing tenant context")
	}

	return ac.RTID, nil
}

// --- HTTP Handlers ---

// HandleWargaExportXLSX exports tenant-scoped warga data as Excel (.xlsx).
func HandleWargaExportXLSX(pool *database.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ac := auth.GetAuthContext(r)
		if ac == nil {
			httpx.ErrorJSON(w, http.StatusUnauthorized, "unauthorized", "missing authentication")
			return
		}

		targetRT, err := resolveImportRTID(r.Context(), pool, r, ac, false)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				httpx.ErrorJSON(w, http.StatusNotFound, "not_found", "target RT not found")
				return
			}
			httpx.ErrorJSON(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}

		f, err := exportWargaToXLSX(r.Context(), pool, targetRT, ac)
		if err != nil {
			httpx.ErrorJSON(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}
		defer f.Close()

		w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
		w.Header().Set("Content-Disposition", `attachment; filename="warga_export.xlsx"`)
		w.WriteHeader(http.StatusOK)

		if err := f.Write(w); err != nil {
			// Headers already sent; caller may receive a partial file.
			return
		}
	}
}

// HandleWargaTemplateXLSX downloads a pre-formatted Excel template for warga import.
func HandleWargaTemplateXLSX(pool *database.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ac := auth.GetAuthContext(r)
		if ac == nil {
			httpx.ErrorJSON(w, http.StatusUnauthorized, "unauthorized", "missing authentication")
			return
		}

		f, err := buildTemplateXLSX()
		if err != nil {
			httpx.ErrorJSON(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}
		defer f.Close()

		w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
		w.Header().Set("Content-Disposition", `attachment; filename="warga_template.xlsx"`)
		w.WriteHeader(http.StatusOK)

		if err := f.Write(w); err != nil {
			return
		}
	}
}

// HandleWargaImportPreviewXLSX parses and validates an Excel file without committing to DB.
func HandleWargaImportPreviewXLSX(pool *database.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ac := auth.GetAuthContext(r)
		if ac == nil {
			httpx.ErrorJSON(w, http.StatusUnauthorized, "unauthorized", "missing authentication")
			return
		}

		targetRT, err := resolveImportRTID(r.Context(), pool, r, ac, true)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				httpx.ErrorJSON(w, http.StatusNotFound, "not_found", "target RT not found")
				return
			}
			httpx.ErrorJSON(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}

		f, err := readXLSXBody(r)
		if err != nil {
			httpx.ErrorJSON(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		defer f.Close()

		rows, parseErrors, err := parseExcelRows(f)
		if err != nil {
			httpx.ErrorJSON(w, http.StatusBadRequest, "xlsx_parse_error", err.Error())
			return
		}

		allErrors, err := ValidateAgainstDatabase(r.Context(), pool, targetRT, rows, parseErrors)
		if err != nil {
			httpx.ErrorJSON(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}

		invalidCount := 0
		rowWithErrors := make(map[int]bool)
		for _, e := range allErrors {
			rowWithErrors[e.Row] = true
		}
		invalidCount = len(rowWithErrors)
		validCount := len(rows) - invalidCount
		if validCount < 0 {
			validCount = 0
		}

		allowContact := canViewContactVerified(r.Context(), pool, ac, targetRT)
		resp := ImportPreviewResponse{
			TotalRows:   len(rows),
			ValidRows:   validCount,
			InvalidRows: invalidCount,
			Errors:      allErrors,
			PreviewData: rowsToPreview(rows, targetRT, ac, allowContact),
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		encodeResponse(w, resp)
	}
}

// HandleWargaImportCommitXLSX parses, validates, and commits Excel data to DB.
func HandleWargaImportCommitXLSX(pool *database.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ac := auth.GetAuthContext(r)
		if ac == nil {
			httpx.ErrorJSON(w, http.StatusUnauthorized, "unauthorized", "missing authentication")
			return
		}

		targetRT, err := resolveImportRTID(r.Context(), pool, r, ac, true)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				httpx.ErrorJSON(w, http.StatusNotFound, "not_found", "target RT not found")
				return
			}
			httpx.ErrorJSON(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}

		f, err := readXLSXBody(r)
		if err != nil {
			httpx.ErrorJSON(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		defer f.Close()

		rows, parseErrors, err := parseExcelRows(f)
		if err != nil {
			httpx.ErrorJSON(w, http.StatusBadRequest, "xlsx_parse_error", err.Error())
			return
		}

		allErrors, err := ValidateAgainstDatabase(r.Context(), pool, targetRT, rows, parseErrors)
		if err != nil {
			httpx.ErrorJSON(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}

		if len(allErrors) > 0 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			encodeErrorResponse(w, "validation_error", "Excel data contains validation errors", allErrors)
			return
		}

		result, err := CommitWargaImport(r.Context(), pool, targetRT, ac.UserID, rows)
		if err != nil {
			httpx.ErrorJSON(w, http.StatusInternalServerError, "import_failed", err.Error())
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		encodeResponse(w, result)
	}
}

// --- Export Helpers ---

// exportWargaToXLSX queries tenant residents and writes them to a new .xlsx file.
// If rtID is empty (super_admin export all), it queries all active residents across all RTs.
func exportWargaToXLSX(ctx context.Context, pool *database.Pool, rtID string, acOpt ...*auth.AuthContext) (*excelize.File, error) {
	var ac *auth.AuthContext
	if len(acOpt) > 0 {
		ac = acOpt[0]
	}
	db := pool.Raw()

	var rows *sql.Rows
	var err error
	if rtID != "" {
		rows, err = db.QueryContext(ctx,
			`SELECT
			   COALESCE(ph.house_number, '') as house_number,
			   h.head_name,
			   COALESCE(ho.occupancy_status, 'OWNER') as occupancy_status,
			   COALESCE(ph.address, '') as address,
			   r.full_name as resident_name,
			   COALESCE(r.nik, '') as nik,
			   COALESCE(r.phone, '') as phone,
			   COALESCE(r.email, '') as email,
			   COALESCE(rp.start_date::text, '') as move_in_date,
			   COALESCE(urm.jabatan, '') as jabatan,
			   '' as password
			 FROM residents r
			 JOIN residency_periods rp ON rp.resident_id = r.id AND rp.end_date IS NULL
			 LEFT JOIN user_rt_memberships urm ON urm.user_id = r.user_id
			   AND urm.rt_id = $1 AND urm.is_active = true AND urm.jabatan IS NOT NULL
			 JOIN household_occupancies ho ON rp.household_occupancy_id = ho.id AND ho.end_date IS NULL
			 JOIN households h ON ho.household_id = h.id AND h.is_active = true
			 JOIN physical_houses ph ON ho.physical_house_id = ph.id AND ph.is_active = true
			 WHERE r.rt_id = $1 AND r.is_active = true
			 ORDER BY ph.house_number, r.full_name`,
			rtID,
		)
	} else {
		rows, err = db.QueryContext(ctx,
			`SELECT
			   COALESCE(ph.house_number, '') as house_number,
			   h.head_name,
			   COALESCE(ho.occupancy_status, 'OWNER') as occupancy_status,
			   COALESCE(ph.address, '') as address,
			   r.full_name as resident_name,
			   COALESCE(r.nik, '') as nik,
			   COALESCE(r.phone, '') as phone,
			   COALESCE(r.email, '') as email,
			   COALESCE(rp.start_date::text, '') as move_in_date,
			   COALESCE(urm.jabatan, '') as jabatan,
			   '' as password
			 FROM residents r
			 JOIN residency_periods rp ON rp.resident_id = r.id AND rp.end_date IS NULL
			 LEFT JOIN user_rt_memberships urm ON urm.user_id = r.user_id
			   AND urm.rt_id = r.rt_id AND urm.is_active = true AND urm.jabatan IS NOT NULL
			 JOIN household_occupancies ho ON rp.household_occupancy_id = ho.id AND ho.end_date IS NULL
			 JOIN households h ON ho.household_id = h.id AND h.is_active = true
			 JOIN physical_houses ph ON ho.physical_house_id = ph.id AND ph.is_active = true
			 WHERE r.is_active = true
			 ORDER BY ph.house_number, r.full_name`,
		)
	}
	if err != nil {
		return nil, fmt.Errorf("query warga export: %w", err)
	}
	defer rows.Close()

	f := excelize.NewFile()
	sheetIdx, err := f.NewSheet("Warga")
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("new sheet: %w", err)
	}
	f.SetActiveSheet(sheetIdx)
	_ = f.DeleteSheet("Sheet1")

	// Write header row.
	for ci, col := range excelHeaders {
		cell, _ := excelize.CoordinatesToCellName(ci+1, 1)
		if err := f.SetCellValue("Warga", cell, col); err != nil {
			f.Close()
			return nil, fmt.Errorf("set header cell %s: %w", cell, err)
		}
	}

	// Text format style (NumFmt: 49 corresponds to standard text format "@")
	// to ensure Excel preserves leading zeroes and never converts NIK/phone to scientific notation.
	textStyle, _ := f.NewStyle(&excelize.Style{
		NumFmt: 49,
	})

	rowNum := 2
	for rows.Next() {
		var houseNum, headName, occStatus, addr, resName, nik, phone, email string
		var moveInDate, jabatan, password string
		if err := rows.Scan(
			&houseNum, &headName, &occStatus, &addr,
			&resName, &nik, &phone, &email,
			&moveInDate, &jabatan, &password,
		); err != nil {
			f.Close()
			return nil, fmt.Errorf("scan export row: %w", err)
		}

		nikVal := nik
		if !canViewNik(ac, rtID) {
			nikVal = ""
		}
		phoneVal := phone
		emailVal := email
		if !canViewContactVerified(ctx, pool, ac, rtID) {
			phoneVal = ""
			emailVal = ""
		} else if phoneVal != "" {
			if norm, err := NormalizePhone(phoneVal); err == nil {
				phoneVal = norm
			}
		}

		var cell string
		for ci, val := range []string{
			houseNum, headName, occStatus, addr,
			resName, nikVal, phoneVal, emailVal,
			moveInDate, jabatan, password,
		} {
			cell, _ = excelize.CoordinatesToCellName(ci+1, rowNum)
			if err := f.SetCellStr("Warga", cell, val); err != nil {
				f.Close()
				return nil, fmt.Errorf("set export cell %s: %w", cell, err)
			}
			if textStyle > 0 {
				_ = f.SetCellStyle("Warga", cell, cell, textStyle)
			}
		}

		rowNum++
	}
	if err := rows.Err(); err != nil {
		f.Close()
		return nil, fmt.Errorf("iterate export rows: %w", err)
	}

	// Set column widths for readability.
	columns := []string{"A", "B", "C", "D", "E", "F", "G", "H", "I", "J", "K"}
	widths := []float64{14, 24, 16, 30, 24, 20, 18, 28, 14, 18, 8}
	for i, col := range columns {
		if i < len(widths) {
			f.SetColWidth("Warga", col, col, widths[i])
		}
	}

	// Add jabatan dropdown to exported data (same range as template).
	if rowNum > 2 {
		if err := addJabatanValidation(f, "Warga", 2, rowNum-1); err != nil {
			f.Close()
			return nil, fmt.Errorf("add jabatan validation to export: %w", err)
		}
	}

	return f, nil
}

// jabatanDropdownOptions lists the display labels shown in the jabatan dropdown,
// in the same order as canonical jabatan values.
var jabatanDropdownOptions = []string{
	"Ketua",
	"Wakil Ketua",
	"Sekretaris",
	"Bendahara",
	"Keamanan",
	"Sosial",
	"Operasional",
	"Kebersihan",
	"Anggota",
	"Humas",
}

// addJabatanValidation adds an Excel data-validation dropdown to column J (jabatan)
// for rows startRow..endRow (inclusive) on the given sheet. Options come from a
// hidden worksheet called "_jabatan_options" referenced through a named range
// "JabatanList" to avoid Excel formula-length limits and ensure compatibility
// with Excel and LibreOffice.
func addJabatanValidation(f *excelize.File, sheetName string, startRow, endRow int) error {
	if endRow < startRow {
		return nil // no rows to apply
	}

	optsSheet := "_jabatan_options"

	// Create hidden sheet if it doesn't already exist.
	existingSheets := f.GetSheetList()
	found := false
	for _, s := range existingSheets {
		if s == optsSheet {
			found = true
			break
		}
	}
	if !found {
		if _, err := f.NewSheet(optsSheet); err != nil {
			return fmt.Errorf("create hidden jabatan sheet: %w", err)
		}
	}
	// Always ensure hidden.
	if err := f.SetSheetVisible(optsSheet, false); err != nil {
		return fmt.Errorf("hide jabatan sheet: %w", err)
	}

	// Write jabatan labels into the hidden sheet starting at A1.
	for i, label := range jabatanDropdownOptions {
		cell, _ := excelize.CoordinatesToCellName(1, i+1)
		if err := f.SetCellValue(optsSheet, cell, label); err != nil {
			return fmt.Errorf("set jabatan label: %w", err)
		}
	}

	// Apply data validation to column J cells using a direct cell reference
	// to the hidden options sheet. Using a direct reference (rather than a
	// named range) maximizes compatibility with Excel, LibreOffice and
	// ONLYOFFICE.
	jCol, _ := excelize.CoordinatesToCellName(10, startRow) // column J
	jColEnd, _ := excelize.CoordinatesToCellName(10, endRow)
	optsRangeEnd, _ := excelize.CoordinatesToCellName(1, len(jabatanDropdownOptions))

	dv := excelize.NewDataValidation(false)
	dv.Sqref = fmt.Sprintf("%s:%s", jCol, jColEnd)
	dv.ShowDropDown = false
	dv.Type = "list"
	dv.Formula1 = fmt.Sprintf("'%s'!$A$1:%s", optsSheet, optsRangeEnd)
	dv.AllowBlank = true
	if err := f.AddDataValidation(sheetName, dv); err != nil {
		return fmt.Errorf("add data validation: %w", err)
	}

	return nil
}

// buildTemplateXLSX creates a blank Excel file with the canonical warga headers.
func buildTemplateXLSX() (*excelize.File, error) {
	f := excelize.NewFile()
	sheetIdx, err := f.NewSheet("Template")
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("new sheet: %w", err)
	}
	f.SetActiveSheet(sheetIdx)
	_ = f.DeleteSheet("Sheet1")

	for ci, col := range excelHeaders {
		cell, _ := excelize.CoordinatesToCellName(ci+1, 1)
		if err := f.SetCellValue("Template", cell, col); err != nil {
			f.Close()
			return nil, fmt.Errorf("set template cell %s: %w", cell, err)
		}
	}

	// Set column widths matching export.
	columns := []string{"A", "B", "C", "D", "E", "F", "G", "H", "I", "J", "K"}
	widths := []float64{14, 24, 16, 30, 24, 20, 18, 28, 14, 18, 8}
	for i, col := range columns {
		if i < len(widths) {
			f.SetColWidth("Template", col, col, widths[i])
		}
	}

	// Add jabatan dropdown to column J for rows 2..1000 (reasonable default range).
	if err := addJabatanValidation(f, "Template", 2, 1000); err != nil {
		f.Close()
		return nil, fmt.Errorf("add jabatan validation to template: %w", err)
	}

	return f, nil
}

// --- JSON encoding helpers ---

func encodeResponse(w http.ResponseWriter, v any) {
	json.NewEncoder(w).Encode(v)
}

func encodeErrorResponse(w http.ResponseWriter, code, message string, details any) {
	json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{
			"code":    code,
			"message": message,
			"details": details,
		},
	})
}
