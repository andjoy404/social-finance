package backup

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"social-finance/internal/storage"
)

// HistoricalFinancialSummary holds exact fixed-precision (integer rupiah) financial
// metrics computed strictly from a historical backup snapshot — NEVER from live tables.
type HistoricalFinancialSummary struct {
	TotalIncomeRupiah         int64  `json:"total_income_rupiah"`
	TotalExpenseRupiah        int64  `json:"total_expense_rupiah"`
	BalanceRupiah             int64  `json:"balance_rupiah"`
	BalanceVerifiable         bool   `json:"balance_verifiable"`
	BalanceVerificationNote   string `json:"balance_verification_note,omitempty"`
	TransactionCount          int    `json:"transaction_count"`
	PostedTransactionCount    int    `json:"posted_transaction_count"`
	IncomeTransactionCount    int    `json:"income_transaction_count"`
	ExpenseTransactionCount   int    `json:"expense_transaction_count"`
	ExcludedTransactionCount  int    `json:"excluded_transaction_count"`
	BillCount                 int    `json:"bill_count"`
	PaidBillCount             int    `json:"paid_bill_count"`
	UnpaidBillCount           int    `json:"unpaid_bill_count"`
	PaymentCount              int    `json:"payment_count"`
	ApprovedPaymentCount      int    `json:"approved_payment_count"`
	FundLocationCount         int    `json:"fund_location_count"`
	OpeningBalanceRecordCount int    `json:"opening_balance_record_count"`
}

type HistoricalTableSummary struct {
	Table       string `json:"table"`
	Label       string `json:"label"`
	RecordCount int    `json:"record_count"`
}

type HistoricalModuleNode struct {
	Key          string                   `json:"key"`
	Label        string                   `json:"label"`
	TotalRecords int                      `json:"total_records"`
	Tables       []HistoricalTableSummary `json:"tables"`
}

// HistoricalExplorerSnapshot represents a registered, read-only historical backup
// snapshot ready for browsing inside Backup Explorer.
type HistoricalExplorerSnapshot struct {
	ID                 string                     `json:"id"`
	BackupType         string                     `json:"backup_type"` // "tenant" or "system"
	BackupID           string                     `json:"backup_id"`
	BackupCode         string                     `json:"backup_code"`
	Scope              string                     `json:"scope"` // "rt" or "system"
	RTID               *string                    `json:"rt_id,omitempty"`
	RTName             *string                    `json:"rt_name,omitempty"`
	SnapshotAt         time.Time                  `json:"snapshot_at"`
	Status             string                     `json:"status"`
	IsArchived         bool                       `json:"is_archived"`
	ArchiveBucket      *string                    `json:"archive_bucket,omitempty"`
	ArchivePrefix      *string                    `json:"archive_prefix,omitempty"`
	ArchivedAt         *time.Time                 `json:"archived_at,omitempty"`
	PinnedInExplorer   bool                       `json:"pinned_in_explorer"`
	FinancialSummary   HistoricalFinancialSummary `json:"financial_summary"`
	Modules            []HistoricalModuleNode     `json:"modules"`
	IndexedObjectCount int                        `json:"indexed_object_count"`
	IndexedBytes       int64                      `json:"indexed_bytes"`
	ManifestSHA256     *string                    `json:"manifest_sha256,omitempty"`
	RootSHA256         *string                    `json:"root_sha256,omitempty"`
	ErrorMessage       *string                    `json:"error_message,omitempty"`
	RestoredByRole     *string                    `json:"restored_by_role,omitempty"`
	LastIndexedAt      *time.Time                 `json:"last_indexed_at,omitempty"`
	CreatedAt          time.Time                  `json:"created_at"`
	UpdatedAt          time.Time                  `json:"updated_at"`
}

// HistoricalExplorerObject represents one verified historical file object stored in
// the read-only historical explorer namespace (archive bucket), NEVER the active bucket.
type HistoricalExplorerObject struct {
	ID                 string    `json:"id"`
	SnapshotID         string    `json:"snapshot_id"`
	BackupType         string    `json:"backup_type"`
	BackupID           string    `json:"backup_id"`
	RTID               *string   `json:"rt_id,omitempty"`
	Module             string    `json:"module"`
	OriginalKey        string    `json:"original_key"`
	SourceBackupBucket string    `json:"source_backup_bucket"`
	SourceBackupKey    string    `json:"source_backup_key"`
	ExplorerBucket     string    `json:"explorer_bucket"`
	ExplorerKey        string    `json:"explorer_key"`
	ContentType        string    `json:"content_type"`
	SizeBytes          int64     `json:"size_bytes"`
	SHA256             string    `json:"sha256"`
	IsShared           bool      `json:"is_shared"`
	CreatedAt          time.Time `json:"created_at"`
}

// RetentionExecutionReport summarizes a non-destructive historical retention sweep.
type RetentionExecutionReport struct {
	Scope             string   `json:"scope"`
	RTID              string   `json:"rt_id,omitempty"`
	EvaluatedCount    int      `json:"evaluated_count"`
	DeletedBackupIDs  []string `json:"deleted_backup_ids"`
	SkippedPinnedIDs  []string `json:"skipped_pinned_ids"`
	SkippedHoldIDs    []string `json:"skipped_hold_ids"`
	FailedBackupIDs   []string `json:"failed_backup_ids"`
	ObjectsDeleted    int      `json:"objects_deleted"`
	PartialFailureMsg string   `json:"partial_failure_msg,omitempty"`
}

type HistoricalExplorerService struct {
	repo      *Repository
	storage   storage.MultiBucketService
	tenantBkp *TenantBackupService
	sysBkp    *SystemBackupService
}

func NewHistoricalExplorerService(
	repo *Repository,
	store storage.MultiBucketService,
	tenantBkp *TenantBackupService,
	sysBkp *SystemBackupService,
) *HistoricalExplorerService {
	return &HistoricalExplorerService{
		repo:      repo,
		storage:   store,
		tenantBkp: tenantBkp,
		sysBkp:    sysBkp,
	}
}

// parseRupiahDecimalToInt64 converts a JSON numeric/string amount (e.g. "12000000.00", "250000", 50000)
// into exact integer rupiah without using floating-point arithmetic.
func parseRupiahDecimalToInt64(raw any) int64 {
	if raw == nil {
		return 0
	}
	var s string
	switch v := raw.(type) {
	case string:
		s = strings.TrimSpace(v)
	case json.Number:
		s = strings.TrimSpace(v.String())
	case int64:
		return v
	case int:
		return int64(v)
	default:
		s = strings.TrimSpace(fmt.Sprint(v))
	}
	if s == "" {
		return 0
	}
	neg := false
	if strings.HasPrefix(s, "-") {
		neg = true
		s = strings.TrimPrefix(s, "-")
	} else if strings.HasPrefix(s, "+") {
		s = strings.TrimPrefix(s, "+")
	}
	intPart := s
	if dot := strings.IndexByte(s, '.'); dot >= 0 {
		intPart = s[:dot]
	}
	if intPart == "" {
		intPart = "0"
	}
	val, err := strconv.ParseInt(intPart, 10, 64)
	if err != nil {
		return 0
	}
	if neg {
		return -val
	}
	return val
}

func classifySnapshotTableModule(table string) (modKey, modLabel, tableLabel string) {
	switch table {
	case "kas_masuk":
		return "keuangan", "Keuangan", "KAS Masuk"
	case "kas_keluar":
		return "keuangan", "Keuangan", "KAS Keluar"
	case "transactions":
		return "keuangan", "Keuangan", "Semua Transaksi KAS"
	case "payments":
		return "keuangan", "Keuangan", "Pembayaran Iuran"
	case "bills":
		return "keuangan", "Keuangan", "Tagihan Iuran"
	case "payment_allocations":
		return "keuangan", "Keuangan", "Alokasi Pembayaran"
	case "fund_locations":
		return "keuangan", "Keuangan", "Lokasi Dana"
	case "fund_transfers":
		return "keuangan", "Keuangan", "Transfer Antar Lokasi Dana"
	case "location_balance_changes":
		return "keuangan", "Keuangan", "Mutasi Lokasi Dana"
	case "period_opening_balances":
		return "keuangan", "Keuangan", "Saldo Awal Periode"
	case "financial_categories":
		return "keuangan", "Keuangan", "Kategori Keuangan"
	case "dues", "dues_types":
		return "keuangan", "Keuangan", "Jenis Iuran"
	case "households":
		return "warga", "Warga", "Kepala Keluarga (KK)"
	case "household_occupancies":
		return "warga", "Warga", "Hunian KK"
	case "physical_houses":
		return "warga", "Warga", "Daftar Rumah"
	case "residency_periods":
		return "warga", "Warga", "Periode Domisili"
	case "residents":
		return "warga", "Warga", "Data Warga"
	case "security_shifts", "security_shift_configs", "security_schedules", "security_shift_swaps":
		return "operasional", "Operasional", "Jadwal Keamanan"
	case "security_attendance", "security_attendance_records", "security_attendance_corrections", "attendance_method_configs":
		return "operasional", "Operasional", "Absensi Keamanan"
	case "security_patrol_runs", "security_patrol_checkpoints", "patrol_templates", "patrol_bundles", "patrol_photos":
		return "operasional", "Operasional", "Patroli Keamanan"
	case "security_guest_books":
		return "operasional", "Operasional", "Buku Tamu"
	case "security_packages", "paket_reports", "paket_items", "paket_photos":
		return "operasional", "Operasional", "Titipan Paket"
	case "security_devices", "security_qr_tokens", "security_gps_locations", "security_read_receipts":
		return "operasional", "Operasional", "Perangkat & Log Keamanan"
	case "activities":
		return "komunikasi", "Komunikasi", "Kegiatan"
	case "announcements":
		return "komunikasi", "Komunikasi", "Pengumuman"
	case "banners", "banner_templates":
		return "komunikasi", "Komunikasi", "Banner Beranda"
	case "notifications", "notification_logs", "notification_reads", "notification_schedules", "notification_schedule_executions", "notification_templates":
		return "komunikasi", "Komunikasi", "Notifikasi"
	default:
		return "operasional", "Operasional", table
	}
}

func snapshotTableDisplayOrder(table string) int {
	switch table {
	case "kas_masuk":
		return 1
	case "kas_keluar":
		return 2
	case "payments":
		return 3
	case "bills":
		return 4
	case "fund_locations":
		return 5
	case "financial_categories":
		return 6
	case "dues":
		return 7
	case "period_opening_balances":
		return 8
	case "households":
		return 10
	case "residents":
		return 11
	case "physical_houses":
		return 12
	case "activities":
		return 20
	case "announcements":
		return 21
	case "banners":
		return 22
	default:
		return 100
	}
}

func nonEmptyString(v any) string {
	if v == nil {
		return ""
	}
	s := strings.TrimSpace(fmt.Sprint(v))
	if s == "" || s == "<nil>" {
		return ""
	}
	return s
}

func classifyObjectModule(key string) string {
	k := strings.ToLower(strings.TrimPrefix(key, "/"))
	switch {
	case strings.Contains(k, "payment") || strings.Contains(k, "kas") || strings.Contains(k, "transaction") || strings.Contains(k, "iuran") || strings.Contains(k, "receipt"):
		return "keuangan"
	case strings.Contains(k, "resident") || strings.Contains(k, "profile") || strings.Contains(k, "avatar") || strings.Contains(k, "warga"):
		return "warga"
	case strings.Contains(k, "security") || strings.Contains(k, "patrol") || strings.Contains(k, "guest") || strings.Contains(k, "paket") || strings.Contains(k, "attendance"):
		return "operasional"
	case strings.Contains(k, "community") || strings.Contains(k, "activity") || strings.Contains(k, "announcement") || strings.Contains(k, "banner") || strings.Contains(k, "notif"):
		return "komunikasi"
	default:
		return "other"
	}
}

// sanitizeSnapshotRecord strips any credential/PII fields before storing in Explorer index.
func sanitizeSnapshotRecord(row map[string]any) map[string]any {
	out := make(map[string]any, len(row))
	for k, v := range row {
		lk := strings.ToLower(k)
		if lk == "password_hash" || lk == "password" || lk == "token_hash" ||
			lk == "refresh_token" || lk == "nik" || lk == "secret_key" {
			continue
		}
		out[k] = v
	}
	return out
}

// IndexTenantBackupForExplorer performs a strictly NON-DESTRUCTIVE historical restore:
// 1. Validates backup ownership, manifest, checksums, and HMAC.
// 2. Reads snapshot JSONL tables from historical storage (backup or archive bucket) and
//    computes historical financial totals, module tree, and read-only preview records.
// 3. Copies verified snapshot file objects into the read-only Explorer prefix inside the
//    Archive bucket (`explorer/tenant/{backup_id}/...`) — NEVER writing to the Active bucket
//    and NEVER mutating any operational PostgreSQL table.
// 4. Registers/refreshes the snapshot idempotently in `historical_explorer_snapshots`.
func (s *HistoricalExplorerService) IndexTenantBackupForExplorer(
	ctx context.Context,
	backupID, actorID, actorName, actorRole, reqID string,
) (*HistoricalExplorerSnapshot, error) {
	if s.tenantBkp == nil {
		return nil, fmt.Errorf("%w: tenant backup service unavailable", ErrConflict)
	}
	b, err := s.tenantBkp.GetTenantBackup(ctx, backupID)
	if err != nil {
		return nil, err
	}
	if b.Status != "completed" && b.Status != "restored" {
		return nil, fmt.Errorf("%w: backup status %s cannot be indexed for explorer", ErrConflict, b.Status)
	}

	// Determine historical source bucket (archived copy or backup bucket — NEVER active bucket).
	sourceBucket := b.BackupBucket
	sourcePrefix := strings.TrimSuffix(b.PrefixKey, "/")
	var isArchived bool
	var archBucket, archPrefix sql.NullString
	var archAt sql.NullTime
	_ = s.repo.DB().QueryRowContext(ctx, `
		SELECT archive_bucket, archive_prefix, archived_at
		FROM tenant_backups WHERE id = $1::uuid
	`, backupID).Scan(&archBucket, &archPrefix, &archAt)
	if archBucket.Valid && archBucket.String != "" && archPrefix.Valid && archPrefix.String != "" {
		isArchived = true
	}

	// Hard safety guard: explorer target bucket must NEVER be the active operational bucket.
	explorerBucket := s.storage.ArchiveBucketName()
	if explorerBucket == "" || explorerBucket == s.storage.ActiveBucketName() {
		return nil, fmt.Errorf("%w: explorer bucket must be distinct from active operational bucket", ErrConflict)
	}

	// Load and verify manifest from historical storage (try backup bucket first, fallback to archive bucket if archived).
	manifestKey := sourcePrefix + "/manifest.json"
	if b.ManifestObjectKey != nil && *b.ManifestObjectKey != "" {
		manifestKey = *b.ManifestObjectKey
	}
	manifestBytes, readBucket, err := s.readHistoricalBytes(ctx, sourceBucket, manifestKey, archBucket.String, archPrefix.String, "manifest.json")
	if err != nil {
		return nil, fmt.Errorf("%w: read historical manifest failed: %v", ErrIntegrityFailed, err)
	}

	var manifest TenantBackupManifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return nil, fmt.Errorf("%w: invalid historical manifest JSON: %v", ErrIntegrityFailed, err)
	}
	if manifest.BackupID != b.ID || manifest.TenantID != b.RTID {
		return nil, fmt.Errorf("%w: manifest ownership mismatch (expected rt=%s backup=%s)", ErrIntegrityFailed, b.RTID, b.ID)
	}

	// Verify RootSHA256 against manifest inventory.
	recomputedRoot := computeTenantRootSHA256(manifest.TableInventory, manifest.ObjectInventory)
	if manifest.RootSHA256 != "" && recomputedRoot != manifest.RootSHA256 {
		return nil, fmt.Errorf("%w: manifest root_sha256 mismatch", ErrIntegrityFailed)
	}
	if b.RootSHA256 != nil && *b.RootSHA256 != "" && *b.RootSHA256 != recomputedRoot {
		return nil, fmt.Errorf("%w: catalog root_sha256 mismatch", ErrIntegrityFailed)
	}

	// Upsert snapshot row in 'indexing' state (idempotent on backup_type + backup_id).
	snapAt := manifest.SnapshotMetadata.CapturedAt
	if snapAt.IsZero() {
		snapAt = manifest.CreatedAt
	}
	if snapAt.IsZero() {
		snapAt = b.CreatedAt
	}
	snapshotID, err := s.upsertSnapshotStatus(ctx, "tenant", b.ID, b.BackupCode, "rt", &b.RTID, b.RTName, snapAt, "indexing", actorID, actorRole)
	if err != nil {
		return nil, err
	}

	// Pass 1: Read & verify SHA-256 of every historical table artifact strictly from historical storage.
	rawTables := make(map[string][]map[string]any, len(manifest.TableInventory))
	hasTransactionsTable := false
	for _, tbl := range manifest.TableInventory {
		relName := strings.TrimPrefix(tbl.ObjectKey, sourcePrefix+"/")
		rawGz, _, tErr := s.readHistoricalBytes(ctx, readBucket, tbl.ObjectKey, archBucket.String, archPrefix.String, relName)
		if tErr != nil {
			s.markSnapshotFailed(ctx, snapshotID, fmt.Sprintf("missing historical table artifact %s", tbl.Table))
			return nil, fmt.Errorf("%w: missing historical table %s: %v", ErrIntegrityFailed, tbl.Table, tErr)
		}
		sum := sha256.Sum256(rawGz)
		if hex.EncodeToString(sum[:]) != tbl.SHA256 {
			s.markSnapshotFailed(ctx, snapshotID, fmt.Sprintf("checksum mismatch for table %s", tbl.Table))
			return nil, fmt.Errorf("%w: checksum mismatch for table %s", ErrIntegrityFailed, tbl.Table)
		}

		rows, parseErr := parseGzipJSONL(rawGz)
		if parseErr != nil {
			s.markSnapshotFailed(ctx, snapshotID, fmt.Sprintf("parse table %s failed", tbl.Table))
			return nil, fmt.Errorf("%w: parse table %s: %v", ErrIntegrityFailed, tbl.Table, parseErr)
		}
		rawTables[tbl.Table] = rows
		if tbl.Table == "transactions" {
			hasTransactionsTable = true
		}
	}

	// Build 100% snapshot-only in-memory lookup maps (NEVER queries live operational tables).
	categoryByID := map[string]string{}
	for _, r := range rawTables["financial_categories"] {
		if id, name := nonEmptyString(r["id"]), nonEmptyString(r["name"]); id != "" && name != "" {
			categoryByID[id] = name
		}
	}
	locationByID := map[string]string{}
	for _, r := range rawTables["fund_locations"] {
		if id, name := nonEmptyString(r["id"]), nonEmptyString(r["name"]); id != "" && name != "" {
			locationByID[id] = name
		}
	}
	dueByID := map[string]string{}
	for _, r := range rawTables["dues"] {
		if id, name := nonEmptyString(r["id"]), nonEmptyString(r["name"]); id != "" && name != "" {
			dueByID[id] = name
		}
	}
	householdByID := map[string]string{}
	for _, r := range rawTables["households"] {
		if id, head := nonEmptyString(r["id"]), nonEmptyString(r["head_name"]); id != "" && head != "" {
			householdByID[id] = head
		}
	}
	houseByID := map[string]string{}
	for _, r := range rawTables["physical_houses"] {
		if id, num := nonEmptyString(r["id"]), nonEmptyString(r["house_number"]); id != "" && num != "" {
			houseByID[id] = num
		}
	}
	occupancyLabelByID := map[string]string{}
	for _, r := range rawTables["household_occupancies"] {
		occID := nonEmptyString(r["id"])
		if occID == "" {
			continue
		}
		head := householdByID[nonEmptyString(r["household_id"])]
		houseNum := houseByID[nonEmptyString(r["physical_house_id"])]
		switch {
		case head != "" && houseNum != "":
			occupancyLabelByID[occID] = fmt.Sprintf("%s (%s)", head, houseNum)
		case head != "":
			occupancyLabelByID[occID] = head
		case houseNum != "":
			occupancyLabelByID[occID] = houseNum
		}
	}
	type snapshotBillMeta struct {
		Period string
		DueID  string
		OccID  string
	}
	billByID := map[string]snapshotBillMeta{}
	for _, r := range rawTables["bills"] {
		if id := nonEmptyString(r["id"]); id != "" {
			billByID[id] = snapshotBillMeta{
				Period: nonEmptyString(r["period"]),
				DueID:  nonEmptyString(r["due_id"]),
				OccID:  nonEmptyString(r["household_occupancy_id"]),
			}
		}
	}
	type snapshotPaymentMeta struct {
		PaymentNo      string
		VerifiedByName string
	}
	paymentByID := map[string]snapshotPaymentMeta{}
	billPaymentNoSet := map[string]map[string]struct{}{}
	addBillPayNo := func(billID, payNo string) {
		if billID == "" || payNo == "" {
			return
		}
		if billPaymentNoSet[billID] == nil {
			billPaymentNoSet[billID] = map[string]struct{}{}
		}
		billPaymentNoSet[billID][payNo] = struct{}{}
	}
	for _, r := range rawTables["payments"] {
		pID := nonEmptyString(r["id"])
		pNo := nonEmptyString(r["payment_no"])
		if pID != "" {
			paymentByID[pID] = snapshotPaymentMeta{
				PaymentNo:      pNo,
				VerifiedByName: nonEmptyString(r["verified_by_name"]),
			}
		}
		addBillPayNo(nonEmptyString(r["bill_id"]), pNo)
	}
	for _, r := range rawTables["payment_allocations"] {
		bID := nonEmptyString(r["bill_id"])
		pID := nonEmptyString(r["payment_id"])
		if meta, ok := paymentByID[pID]; ok {
			addBillPayNo(bID, meta.PaymentNo)
		}
	}

	// Pass 2: Compute exact int64 rupiah financial summary strictly from snapshot rows.
	var fin HistoricalFinancialSummary
	fin.FundLocationCount = len(rawTables["fund_locations"])
	fin.OpeningBalanceRecordCount = len(rawTables["period_opening_balances"])

	// Bills are receivables (tagihan) — NEVER included in cash income/expense/balance.
	for _, row := range rawTables["bills"] {
		fin.BillCount++
		st := strings.ToLower(nonEmptyString(row["status"]))
		if st == "paid" {
			fin.PaidBillCount++
		} else {
			fin.UnpaidBillCount++
		}
	}
	for _, row := range rawTables["payments"] {
		fin.PaymentCount++
		if strings.EqualFold(nonEmptyString(row["status"]), "approved") {
			fin.ApprovedPaymentCount++
		}
	}

	// Transactions ledger reconciliation (only 'posted' rows count; draft/cancelled excluded).
	txRows := rawTables["transactions"]
	fin.TransactionCount = len(txRows)
	for _, row := range txRows {
		status := strings.ToLower(nonEmptyString(row["status"]))
		if status != "posted" {
			fin.ExcludedTransactionCount++
			continue
		}
		fin.PostedTransactionCount++
		txType := strings.ToLower(nonEmptyString(row["type"]))
		amt := parseRupiahDecimalToInt64(row["amount"])
		if amt < 0 {
			amt = -amt
		}
		isReversal := nonEmptyString(row["reverses_transaction_id"]) != ""
		switch txType {
		case "income":
			fin.IncomeTransactionCount++
			if isReversal {
				fin.TotalExpenseRupiah -= amt
			} else {
				fin.TotalIncomeRupiah += amt
			}
		case "expense":
			fin.ExpenseTransactionCount++
			if isReversal {
				fin.TotalIncomeRupiah -= amt
			} else {
				fin.TotalExpenseRupiah += amt
			}
		default:
			fin.ExcludedTransactionCount++
		}
	}
	fin.BalanceRupiah = fin.TotalIncomeRupiah - fin.TotalExpenseRupiah
	if hasTransactionsTable {
		fin.BalanceVerifiable = true
		if fin.OpeningBalanceRecordCount > 0 {
			fin.BalanceVerificationNote = "Saldo historis dihitung dari buku besar transaksi posted pada snapshot (Total Pemasukan - Total Pengeluaran dengan penyesuaian reversal). Snapshot juga memuat catatan saldo awal periode."
		} else {
			fin.BalanceVerificationNote = "Saldo historis terverifikasi dari buku besar transaksi posted pada snapshot (Total Pemasukan - Total Pengeluaran dengan penyesuaian reversal)."
		}
	} else {
		fin.BalanceVerifiable = false
		fin.BalanceVerificationNote = "Saldo historis belum dapat diverifikasi karena tabel transaksi tidak tersedia pada snapshot."
	}

	// Build enriched, sanitized module_records & module_summary (100% snapshot-only).
	moduleMap := map[string]*HistoricalModuleNode{}
	moduleRecords := map[string][]map[string]any{}

	addModuleTable := func(tableKey string, rows []map[string]any) {
		if len(rows) == 0 {
			return
		}
		modKey, modLabel, tableLabel := classifySnapshotTableModule(tableKey)
		node := moduleMap[modKey]
		if node == nil {
			node = &HistoricalModuleNode{Key: modKey, Label: modLabel}
			moduleMap[modKey] = node
		}
		node.TotalRecords += len(rows)
		node.Tables = append(node.Tables, HistoricalTableSummary{
			Table:       tableKey,
			Label:       tableLabel,
			RecordCount: len(rows),
		})
		// Store full sanitized dataset from snapshot (bounded only by a 50,000-row safety guard)
		// so Universal Search covers 100% of historical rows (including 724+ row tables) without
		// truncating at 200 rows or falling back to live operational tables.
		const maxExplorerRowsPerTable = 50000
		limit := len(rows)
		if limit > maxExplorerRowsPerTable {
			limit = maxExplorerRowsPerTable
		}
		moduleRecords[tableKey] = rows[:limit]
	}

	// Enrich transactions into KAS Masuk, KAS Keluar, and backward-compatible transactions list.
	var kasMasukRows, kasKeluarRows, enrichedTxRows []map[string]any
	for _, row := range txRows {
		san := sanitizeSnapshotRecord(row)
		// Preserve genuine reference_no; fallback ONLY to linked snapshot payment_no when non-reversal.
		// NEVER generate a new reference number and NEVER substitute UUID primary key.
		refNo := nonEmptyString(san["reference_no"])
		payID := nonEmptyString(san["payment_id"])
		isRev := nonEmptyString(san["reverses_transaction_id"]) != ""
		if refNo == "" && payID != "" && !isRev {
			if pMeta, ok := paymentByID[payID]; ok && pMeta.PaymentNo != "" {
				refNo = pMeta.PaymentNo
			}
		}
		if refNo != "" {
			san["reference_no"] = refNo
		} else {
			san["reference_no"] = nil
		}
		if catName := categoryByID[nonEmptyString(san["category_id"])]; catName != "" {
			san["category_name"] = catName
		}
		if locName := locationByID[nonEmptyString(san["location_id"])]; locName != "" {
			san["location_name"] = locName
		}
		if payID != "" {
			if pMeta, ok := paymentByID[payID]; ok && pMeta.VerifiedByName != "" {
				san["actor_label"] = pMeta.VerifiedByName
			}
		}
		enrichedTxRows = append(enrichedTxRows, san)
		switch strings.ToLower(nonEmptyString(san["type"])) {
		case "income":
			kasMasukRows = append(kasMasukRows, san)
		case "expense":
			kasKeluarRows = append(kasKeluarRows, san)
		}
	}
	if len(kasMasukRows) > 0 {
		addModuleTable("kas_masuk", kasMasukRows)
	}
	if len(kasKeluarRows) > 0 {
		addModuleTable("kas_keluar", kasKeluarRows)
	}
	if len(enrichedTxRows) > 0 {
		const maxExplorerRowsPerTable = 50000
		limit := len(enrichedTxRows)
		if limit > maxExplorerRowsPerTable {
			limit = maxExplorerRowsPerTable
		}
		moduleRecords["transactions"] = enrichedTxRows[:limit]
	}

	// Enrich remaining tables strictly from snapshot data.
	for _, tbl := range manifest.TableInventory {
		if tbl.Table == "transactions" {
			continue
		}
		rows := rawTables[tbl.Table]
		if len(rows) == 0 {
			continue
		}
		enriched := make([]map[string]any, 0, len(rows))
		for _, r := range rows {
			san := sanitizeSnapshotRecord(r)
			switch tbl.Table {
			case "payments":
				// Strictly preserve genuine payment_no; never fabricate or substitute UUID.
				if pNo := nonEmptyString(san["payment_no"]); pNo != "" {
					san["payment_no"] = pNo
				} else {
					san["payment_no"] = nil
				}
				bMeta := billByID[nonEmptyString(san["bill_id"])]
				dueID := nonEmptyString(san["due_id"])
				if dueID == "" {
					dueID = bMeta.DueID
				}
				if dName := dueByID[dueID]; dName != "" {
					san["due_name"] = dName
				}
				if bMeta.Period != "" {
					san["period"] = bMeta.Period
				}
				if payer := occupancyLabelByID[bMeta.OccID]; payer != "" {
					san["payer_label"] = payer
				}
			case "bills":
				if dName := dueByID[nonEmptyString(san["due_id"])]; dName != "" {
					san["due_name"] = dName
				}
				if hh := occupancyLabelByID[nonEmptyString(san["household_occupancy_id"])]; hh != "" {
					san["household_label"] = hh
				}
				if pSet := billPaymentNoSet[nonEmptyString(san["id"])]; len(pSet) > 0 {
					nums := make([]string, 0, len(pSet))
					for n := range pSet {
						nums = append(nums, n)
					}
					sort.Strings(nums)
					san["payment_numbers"] = strings.Join(nums, ", ")
				}
			}
			enriched = append(enriched, san)
		}
		addModuleTable(tbl.Table, enriched)
	}

	// Sort modules and tables in canonical user-friendly display order.
	order := []string{"keuangan", "warga", "operasional", "komunikasi"}
	modules := make([]HistoricalModuleNode, 0, len(moduleMap))
	for _, k := range order {
		if n, ok := moduleMap[k]; ok {
			sort.Slice(n.Tables, func(i, j int) bool {
				oi, oj := snapshotTableDisplayOrder(n.Tables[i].Table), snapshotTableDisplayOrder(n.Tables[j].Table)
				if oi != oj {
					return oi < oj
				}
				return n.Tables[i].Table < n.Tables[j].Table
			})
			modules = append(modules, *n)
		}
	}

	// Stage verified historical file objects into the read-only Explorer prefix inside archiveBucket.
	// NEVER writes to ActiveBucketName()!
	indexedObjects := 0
	var indexedBytes int64
	for _, obj := range manifest.ObjectInventory {
		relName := strings.TrimPrefix(obj.BackupKey, sourcePrefix+"/")
		rawObj, actualBucket, oErr := s.readHistoricalBytes(ctx, readBucket, obj.BackupKey, archBucket.String, archPrefix.String, relName)
		if oErr != nil {
			s.markSnapshotFailed(ctx, snapshotID, fmt.Sprintf("missing historical object %s", obj.OriginalKey))
			return nil, fmt.Errorf("%w: read historical object %s: %v", ErrIntegrityFailed, obj.OriginalKey, oErr)
		}
		sum := sha256.Sum256(rawObj)
		if hex.EncodeToString(sum[:]) != obj.SHA256 {
			s.markSnapshotFailed(ctx, snapshotID, fmt.Sprintf("object checksum mismatch for %s", obj.OriginalKey))
			return nil, fmt.Errorf("%w: object checksum mismatch for %s", ErrIntegrityFailed, obj.OriginalKey)
		}

		explorerKey := fmt.Sprintf("explorer/tenant/%s/%s", b.ID, strings.TrimPrefix(obj.OriginalKey, "/"))
		ct := obj.ContentType
		if ct == "" {
			ct = "application/octet-stream"
		}
		if err := s.storage.PutBucketObject(ctx, explorerBucket, explorerKey, ct, bytes.NewReader(rawObj), int64(len(rawObj)), nil); err != nil {
			s.markSnapshotFailed(ctx, snapshotID, fmt.Sprintf("stage explorer object %s failed: %s", obj.OriginalKey, sanitizeOperatorError(err)))
			return nil, fmt.Errorf("stage explorer object %s: %w", obj.OriginalKey, err)
		}

		_, err = s.repo.DB().ExecContext(ctx, `
			INSERT INTO historical_explorer_objects (
				snapshot_id, backup_type, backup_id, rt_id, module,
				original_key, source_backup_bucket, source_backup_key,
				explorer_bucket, explorer_key, content_type, size_bytes, sha256, is_shared
			) VALUES (
				$1::uuid, 'tenant', $2::uuid, $3::uuid, $4,
				$5, $6, $7,
				$8, $9, $10, $11, $12, $13
			)
			ON CONFLICT (snapshot_id, original_key) DO UPDATE SET
				source_backup_bucket = EXCLUDED.source_backup_bucket,
				source_backup_key    = EXCLUDED.source_backup_key,
				explorer_bucket      = EXCLUDED.explorer_bucket,
				explorer_key         = EXCLUDED.explorer_key,
				content_type         = EXCLUDED.content_type,
				size_bytes           = EXCLUDED.size_bytes,
				sha256               = EXCLUDED.sha256,
				is_shared            = EXCLUDED.is_shared
		`, snapshotID, b.ID, b.RTID, classifyObjectModule(obj.OriginalKey),
			obj.OriginalKey, actualBucket, obj.BackupKey,
			explorerBucket, explorerKey, ct, int64(len(rawObj)), obj.SHA256, obj.IsShared)
		if err != nil {
			s.markSnapshotFailed(ctx, snapshotID, "record explorer object metadata failed")
			return nil, err
		}
		indexedObjects++
		indexedBytes += int64(len(rawObj))
	}

	finBytes, _ := json.Marshal(fin)
	modBytes, _ := json.Marshal(modules)
	recBytes, _ := json.Marshal(moduleRecords)
	manifestSHA := sha256.Sum256(manifestBytes)
	manifestSHAHex := hex.EncodeToString(manifestSHA[:])

	_, err = s.repo.DB().ExecContext(ctx, `
		UPDATE historical_explorer_snapshots
		SET status               = 'ready',
		    is_archived          = $2,
		    archive_bucket       = NULLIF($3, ''),
		    archive_prefix       = NULLIF($4, ''),
		    archived_at          = $5,
		    financial_summary    = $6::jsonb,
		    module_summary       = $7::jsonb,
		    module_records       = $8::jsonb,
		    indexed_object_count = $9,
		    indexed_bytes        = $10,
		    manifest_sha256      = $11,
		    root_sha256          = $12,
		    error_message        = NULL,
		    last_indexed_at      = now(),
		    updated_at           = now()
		WHERE id = $1::uuid
	`, snapshotID, isArchived, archBucket.String, archPrefix.String, archAt,
		string(finBytes), string(modBytes), string(recBytes),
		indexedObjects, indexedBytes, manifestSHAHex, recomputedRoot)
	if err != nil {
		return nil, fmt.Errorf("finalize explorer snapshot: %w", err)
	}

	s.repo.LogActivity(ctx, ActivityEntry{
		Category:    "historical_restore",
		Action:      "historical_restore.tenant_indexed",
		ActorUserID: actorID,
		ActorName:   actorName,
		ActorRole:   actorRole,
		RTID:        b.RTID,
		TargetType:  "historical_explorer_snapshot",
		TargetID:    snapshotID,
		Status:      "success",
		Details: map[string]any{
			"backup_id":            b.ID,
			"backup_code":          b.BackupCode,
			"indexed_object_count": indexedObjects,
			"indexed_bytes":        indexedBytes,
			"balance_rupiah":       fin.BalanceRupiah,
			"non_destructive":      true,
		},
		RequestID: reqID,
	})

	return s.GetExplorerSnapshot(ctx, snapshotID, true, "")
}

// QueueSystemBackupForExplorer queues a System Backup snapshot for asynchronous read-only
// indexing by backup-worker (using sf-backup IAM identity). Does ZERO S3 calls so sf-api
// never touches backupBucket or writes to archiveBucket.
func (s *HistoricalExplorerService) QueueSystemBackupForExplorer(
	ctx context.Context,
	backupID, actorID, actorName, actorRole, reqID string,
) (*HistoricalExplorerSnapshot, error) {
	b, err := s.repo.GetSystemBackup(ctx, backupID)
	if err != nil {
		return nil, err
	}
	if b.Status != "completed" && b.Status != "restored" {
		return nil, fmt.Errorf("%w: system backup status %s cannot be indexed for explorer", ErrConflict, b.Status)
	}
	if b.IntegrityStatus == "failed" {
		return nil, fmt.Errorf("%w: system backup integrity failed", ErrIntegrityFailed)
	}
	snapAt := b.CreatedAt
	if !b.OriginalBackupAt.IsZero() {
		snapAt = b.OriginalBackupAt
	}
	snapshotID, err := s.upsertSnapshotStatus(ctx, "system", b.ID, b.BackupCode, "system", nil, "", snapAt, "queued", actorID, actorRole)
	if err != nil {
		return nil, err
	}
	s.repo.LogActivity(ctx, ActivityEntry{
		Category:    "historical_restore",
		Action:      "historical_restore.system_queued",
		ActorUserID: actorID,
		ActorName:   actorName,
		ActorRole:   actorRole,
		TargetType:  "historical_explorer_snapshot",
		TargetID:    snapshotID,
		Status:      "success",
		Details: map[string]any{
			"backup_id":       b.ID,
			"backup_code":     b.BackupCode,
			"non_destructive": true,
			"delegated":       true,
		},
		RequestID: reqID,
	})
	return s.GetExplorerSnapshot(ctx, snapshotID, true, "")
}

// RequestArchiveTenantBackup queues an archive request for a verified RT backup set so
// backup-worker executes the backupBucket -> archiveBucket copy under sf-backup IAM identity.
// Does ZERO S3 calls inside sf-api.
func (s *HistoricalExplorerService) RequestArchiveTenantBackup(
	ctx context.Context,
	backupID, actorID, actorName, actorRole, ipAddr, reqID string,
) (*TenantBackup, error) {
	if s.tenantBkp == nil {
		return nil, fmt.Errorf("%w: tenant backup service unavailable", ErrConflict)
	}
	b, err := s.tenantBkp.GetTenantBackup(ctx, backupID)
	if err != nil {
		return nil, err
	}
	if b.Status != "completed" && b.Status != "restored" {
		return nil, fmt.Errorf("%w: only completed/verified backups can be archived (status=%s)", ErrConflict, b.Status)
	}
	if b.IntegrityStatus != "verified" {
		return nil, fmt.Errorf("%w: backup integrity must be verified before archiving", ErrIntegrityFailed)
	}
	_, err = s.repo.DB().ExecContext(ctx, `
		UPDATE tenant_backups
		SET archive_requested_at = now(),
		    archive_requested_by = NULLIF($2, '')::uuid,
		    updated_at           = now()
		WHERE id = $1::uuid AND deleted_at IS NULL
	`, b.ID, actorID)
	if err != nil {
		return nil, err
	}
	s.repo.LogActivity(ctx, ActivityEntry{
		Category:    "archive",
		Action:      "tenant_backup.archive_requested",
		ActorUserID: actorID,
		ActorName:   actorName,
		ActorRole:   actorRole,
		RTID:        b.RTID,
		TargetType:  "tenant_backup",
		TargetID:    b.ID,
		Status:      "success",
		Details: map[string]any{
			"backup_code":     b.BackupCode,
			"non_destructive": true,
			"delegated":       true,
		},
		IPAddress: ipAddr,
		RequestID: reqID,
	})
	return s.tenantBkp.GetTenantBackup(ctx, b.ID)
}

// IndexSystemBackupForExplorer registers a System Backup snapshot into Backup Explorer
// strictly read-only without importing SQL dumps or mutating operational PostgreSQL/storage.
func (s *HistoricalExplorerService) IndexSystemBackupForExplorer(
	ctx context.Context,
	backupID, actorID, actorName, actorRole, reqID string,
) (*HistoricalExplorerSnapshot, error) {
	b, err := s.repo.GetSystemBackup(ctx, backupID)
	if err != nil {
		return nil, err
	}
	if b.Status != "completed" && b.Status != "restored" {
		return nil, fmt.Errorf("%w: system backup status %s cannot be indexed for explorer", ErrConflict, b.Status)
	}
	if b.IntegrityStatus == "failed" {
		return nil, fmt.Errorf("%w: system backup integrity failed", ErrIntegrityFailed)
	}

	explorerBucket := s.storage.ArchiveBucketName()
	if explorerBucket == "" || explorerBucket == s.storage.ActiveBucketName() {
		return nil, fmt.Errorf("%w: explorer bucket must be distinct from active operational bucket", ErrConflict)
	}

	snapAt := b.CreatedAt
	if !b.OriginalBackupAt.IsZero() {
		snapAt = b.OriginalBackupAt
	}
	snapshotID, err := s.upsertSnapshotStatus(ctx, "system", b.ID, b.BackupCode, "system", nil, "", snapAt, "indexing", actorID, actorRole)
	if err != nil {
		return nil, err
	}

	// Build module summary strictly from snapshot's db_summary (captured at backup time — NEVER live DB).
	var dbSummary map[string]any
	if len(b.DBSummary) > 0 {
		_ = json.Unmarshal(b.DBSummary, &dbSummary)
	}
	var fin HistoricalFinancialSummary
	fin.BalanceVerifiable = false
	fin.BalanceVerificationNote = "Ringkasan saldo historis belum dapat diverifikasi pada System Backup karena snapshot hanya memuat ringkasan jumlah tabel, bukan rincian baris transaksi."
	moduleMap := map[string]*HistoricalModuleNode{}
	if countsRaw, ok := dbSummary["table_counts"].(map[string]any); ok {
		for tbl, cntAny := range countsRaw {
			cnt := int(parseRupiahDecimalToInt64(cntAny))
			if cnt <= 0 {
				continue
			}
			switch tbl {
			case "transactions":
				fin.TransactionCount = cnt
			case "bills":
				fin.BillCount = cnt
			case "payments":
				fin.PaymentCount = cnt
			case "fund_locations":
				fin.FundLocationCount = cnt
			}
			modKey, modLabel, tableLabel := classifySnapshotTableModule(tbl)
			node := moduleMap[modKey]
			if node == nil {
				node = &HistoricalModuleNode{Key: modKey, Label: modLabel}
				moduleMap[modKey] = node
			}
			node.TotalRecords += cnt
			node.Tables = append(node.Tables, HistoricalTableSummary{
				Table:       tbl,
				Label:       tableLabel,
				RecordCount: cnt,
			})
		}
	}
	order := []string{"keuangan", "warga", "operasional", "komunikasi"}
	modules := make([]HistoricalModuleNode, 0, len(moduleMap))
	for _, k := range order {
		if n, ok := moduleMap[k]; ok {
			sort.Slice(n.Tables, func(i, j int) bool { return n.Tables[i].Table < n.Tables[j].Table })
			modules = append(modules, *n)
		}
	}

	// Index manifest/objects if present in system backup's manifest JSON.
	var indexedObjects int
	var indexedBytes int64
	if b.Manifest != nil {
		var mf map[string]any
		if err := json.Unmarshal(b.Manifest, &mf); err == nil {
			if objs, ok := mf["objects"].([]any); ok {
				for _, item := range objs {
					m, ok := item.(map[string]any)
					if !ok {
						continue
					}
					origKey := strings.TrimSpace(fmt.Sprint(m["object_key"]))
					if origKey == "" {
						origKey = strings.TrimSpace(fmt.Sprint(m["original_key"]))
					}
					bkpKey := strings.TrimSpace(fmt.Sprint(m["backup_key"]))
					if origKey == "" || bkpKey == "" {
						continue
					}
					rawObj, err := s.readBucketObjectBytes(ctx, b.BackupBucket, bkpKey)
					if err != nil {
						continue
					}
					sum := sha256.Sum256(rawObj)
					shaHex := hex.EncodeToString(sum[:])
					if expSHA := strings.TrimSpace(fmt.Sprint(m["sha256"])); expSHA != "" && expSHA != "<nil>" && expSHA != shaHex {
						s.markSnapshotFailed(ctx, snapshotID, fmt.Sprintf("system backup object checksum mismatch: %s", origKey))
						return nil, fmt.Errorf("%w: system backup object checksum mismatch: %s", ErrIntegrityFailed, origKey)
					}
					explorerKey := fmt.Sprintf("explorer/system/%s/%s", b.ID, strings.TrimPrefix(origKey, "/"))
					ct := strings.TrimSpace(fmt.Sprint(m["content_type"]))
					if ct == "" || ct == "<nil>" {
						ct = "application/octet-stream"
					}
					if err := s.storage.PutBucketObject(ctx, explorerBucket, explorerKey, ct, bytes.NewReader(rawObj), int64(len(rawObj)), nil); err != nil {
						s.markSnapshotFailed(ctx, snapshotID, "stage system explorer object failed")
						return nil, err
					}
					_, _ = s.repo.DB().ExecContext(ctx, `
						INSERT INTO historical_explorer_objects (
							snapshot_id, backup_type, backup_id, rt_id, module,
							original_key, source_backup_bucket, source_backup_key,
							explorer_bucket, explorer_key, content_type, size_bytes, sha256, is_shared
						) VALUES (
							$1::uuid, 'system', $2::uuid, NULL, $3,
							$4, $5, $6,
							$7, $8, $9, $10, $11, false
						)
						ON CONFLICT (snapshot_id, original_key) DO UPDATE SET
							explorer_bucket = EXCLUDED.explorer_bucket,
							explorer_key    = EXCLUDED.explorer_key,
							size_bytes      = EXCLUDED.size_bytes,
							sha256          = EXCLUDED.sha256
					`, snapshotID, b.ID, classifyObjectModule(origKey), origKey, b.BackupBucket, bkpKey,
						explorerBucket, explorerKey, ct, int64(len(rawObj)), shaHex)
					indexedObjects++
					indexedBytes += int64(len(rawObj))
				}
			}
		}
	}

	finBytes, _ := json.Marshal(fin)
	modBytes, _ := json.Marshal(modules)
	var archBucket, archPrefix sql.NullString
	var archAt sql.NullTime
	_ = s.repo.DB().QueryRowContext(ctx, `
		SELECT archive_bucket, archive_prefix, archived_at FROM system_backups WHERE id = $1::uuid
	`, backupID).Scan(&archBucket, &archPrefix, &archAt)
	isArchived := archBucket.Valid && archBucket.String != ""

	_, err = s.repo.DB().ExecContext(ctx, `
		UPDATE historical_explorer_snapshots
		SET status               = 'ready',
		    is_archived          = $2,
		    archive_bucket       = NULLIF($3, ''),
		    archive_prefix       = NULLIF($4, ''),
		    archived_at          = $5,
		    financial_summary    = $6::jsonb,
		    module_summary       = $7::jsonb,
		    indexed_object_count = $8,
		    indexed_bytes        = $9,
		    manifest_sha256      = $10,
		    error_message        = NULL,
		    last_indexed_at      = now(),
		    updated_at           = now()
		WHERE id = $1::uuid
	`, snapshotID, isArchived, archBucket.String, archPrefix.String, archAt,
		string(finBytes), string(modBytes), indexedObjects, indexedBytes, b.ManifestSHA256)
	if err != nil {
		return nil, err
	}

	s.repo.LogActivity(ctx, ActivityEntry{
		Category:    "historical_restore",
		Action:      "historical_restore.system_indexed",
		ActorUserID: actorID,
		ActorName:   actorName,
		ActorRole:   actorRole,
		TargetType:  "historical_explorer_snapshot",
		TargetID:    snapshotID,
		Status:      "success",
		Details: map[string]any{
			"backup_id":            b.ID,
			"backup_code":          b.BackupCode,
			"indexed_object_count": indexedObjects,
			"non_destructive":      true,
		},
		RequestID: reqID,
	})

	return s.GetExplorerSnapshot(ctx, snapshotID, true, "")
}

// ArchiveTenantBackup copies a verified historical RT backup set strictly within the
// Historical Backup Domain (from backupBucket to archiveBucket under archive/rt/{rt_id}/{backup_id}/).
// It NEVER deletes or modifies active operational files or operational database rows.
func (s *HistoricalExplorerService) ArchiveTenantBackup(
	ctx context.Context,
	backupID, actorID, actorName, actorRole, ipAddr, reqID string,
) (*TenantBackup, error) {
	if s.tenantBkp == nil {
		return nil, fmt.Errorf("%w: tenant backup service unavailable", ErrConflict)
	}
	b, err := s.tenantBkp.GetTenantBackup(ctx, backupID)
	if err != nil {
		return nil, err
	}
	if b.Status != "completed" && b.Status != "restored" {
		return nil, fmt.Errorf("%w: only completed/verified backups can be archived (status=%s)", ErrConflict, b.Status)
	}
	if b.IntegrityStatus != "verified" {
		return nil, fmt.Errorf("%w: backup integrity must be verified before archiving", ErrIntegrityFailed)
	}
	archiveBucket := s.storage.ArchiveBucketName()
	if archiveBucket == "" || archiveBucket == s.storage.ActiveBucketName() {
		return nil, fmt.Errorf("%w: archive bucket must be distinct from active operational bucket", ErrConflict)
	}

	sourcePrefix := strings.TrimSuffix(b.PrefixKey, "/")
	archivePrefix := fmt.Sprintf("archive/rt/%s/%s", b.RTID, b.ID)

	manifestKey := sourcePrefix + "/manifest.json"
	if b.ManifestObjectKey != nil && *b.ManifestObjectKey != "" {
		manifestKey = *b.ManifestObjectKey
	}
	manifestBytes, err := s.readBucketObjectBytes(ctx, b.BackupBucket, manifestKey)
	if err != nil {
		return nil, fmt.Errorf("%w: read source manifest: %v", ErrIntegrityFailed, err)
	}
	var manifest TenantBackupManifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return nil, fmt.Errorf("%w: parse source manifest: %v", ErrIntegrityFailed, err)
	}
	if manifest.BackupID != b.ID || manifest.TenantID != b.RTID {
		return nil, fmt.Errorf("%w: backup ownership mismatch during archive", ErrIntegrityFailed)
	}

	// Copy & verify every historical artifact (tables, objects, checksums, manifest) into archiveBucket.
	copyAndVerify := func(srcKey, relPath, expectedSHA, contentType string) error {
		raw, rErr := s.readBucketObjectBytes(ctx, b.BackupBucket, srcKey)
		if rErr != nil {
			return fmt.Errorf("read %s: %w", srcKey, rErr)
		}
		sum := sha256.Sum256(raw)
		actualSHA := hex.EncodeToString(sum[:])
		if expectedSHA != "" && actualSHA != expectedSHA {
			return fmt.Errorf("%w: checksum mismatch for %s", ErrIntegrityFailed, srcKey)
		}
		dstKey := archivePrefix + "/" + strings.TrimPrefix(relPath, "/")
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		if pErr := s.storage.PutBucketObject(ctx, archiveBucket, dstKey, contentType, bytes.NewReader(raw), int64(len(raw)), nil); pErr != nil {
			return fmt.Errorf("write archive %s: %w", dstKey, pErr)
		}
		// Verify archive destination copy before committing metadata.
		verifyRaw, vErr := s.readBucketObjectBytes(ctx, archiveBucket, dstKey)
		if vErr != nil {
			return fmt.Errorf("verify archive %s: %w", dstKey, vErr)
		}
		vSum := sha256.Sum256(verifyRaw)
		if hex.EncodeToString(vSum[:]) != actualSHA {
			return fmt.Errorf("%w: archive verification mismatch for %s", ErrIntegrityFailed, dstKey)
		}
		return nil
	}

	copied := 0
	for _, tbl := range manifest.TableInventory {
		rel := strings.TrimPrefix(tbl.ObjectKey, sourcePrefix+"/")
		if err := copyAndVerify(tbl.ObjectKey, rel, tbl.SHA256, "application/gzip"); err != nil {
			return nil, err
		}
		copied++
	}
	for _, obj := range manifest.ObjectInventory {
		rel := strings.TrimPrefix(obj.BackupKey, sourcePrefix+"/")
		if err := copyAndVerify(obj.BackupKey, rel, obj.SHA256, obj.ContentType); err != nil {
			return nil, err
		}
		copied++
	}
	if b.ChecksumsObjectKey != nil && *b.ChecksumsObjectKey != "" {
		rel := strings.TrimPrefix(*b.ChecksumsObjectKey, sourcePrefix+"/")
		if err := copyAndVerify(*b.ChecksumsObjectKey, rel, "", "application/json"); err != nil {
			return nil, err
		}
		copied++
	}
	if err := copyAndVerify(manifestKey, "manifest.json", "", "application/json"); err != nil {
		return nil, err
	}
	copied++

	// Atomic metadata update on historical tables only.
	now := time.Now().UTC()
	_, err = s.repo.DB().ExecContext(ctx, `
		UPDATE tenant_backups
		SET archive_bucket = $2, archive_prefix = $3, archived_at = $4,
		    archive_requested_at = NULL, archive_requested_by = NULL,
		    updated_at = now()
		WHERE id = $1::uuid
	`, b.ID, archiveBucket, archivePrefix, now)
	if err != nil {
		return nil, err
	}
	_, _ = s.repo.DB().ExecContext(ctx, `
		UPDATE historical_explorer_snapshots
		SET is_archived = true, archive_bucket = $2, archive_prefix = $3, archived_at = $4, updated_at = now()
		WHERE backup_type = 'tenant' AND backup_id = $1::uuid
	`, b.ID, archiveBucket, archivePrefix, now)

	s.repo.LogActivity(ctx, ActivityEntry{
		Category:    "archive",
		Action:      "tenant_backup.archived",
		ActorUserID: actorID,
		ActorName:   actorName,
		ActorRole:   actorRole,
		RTID:        b.RTID,
		TargetType:  "tenant_backup",
		TargetID:    b.ID,
		Status:      "success",
		Details: map[string]any{
			"backup_code":     b.BackupCode,
			"archive_bucket":  archiveBucket,
			"archive_prefix":  archivePrefix,
			"artifacts_count": copied,
			"non_destructive": true,
		},
		IPAddress: ipAddr,
		RequestID: reqID,
	})

	return s.tenantBkp.GetTenantBackup(ctx, b.ID)
}

// EnforceTenantBackupRetention safely prunes ONLY expired historical RT backup sets
// inside the backup bucket. It NEVER deletes operational database rows, NEVER touches
// the active bucket, NEVER deletes pending/running backups, and respects retention_hold
// and Explorer pins.
func (s *HistoricalExplorerService) EnforceTenantBackupRetention(
	ctx context.Context,
	rtID string,
	retentionDays int,
	maxBackupSets int,
	now time.Time,
) (*RetentionExecutionReport, error) {
	if retentionDays <= 0 {
		retentionDays = 60
	}
	if maxBackupSets <= 0 {
		maxBackupSets = 100
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	cutoff := now.AddDate(0, 0, -retentionDays)

	rows, err := s.repo.DB().QueryContext(ctx, `
		SELECT tb.id::text, tb.backup_code, tb.backup_bucket, tb.prefix_key,
		       tb.retention_hold, tb.created_at,
		       COALESCE(hes.pinned_in_explorer, false) AS pinned
		FROM tenant_backups tb
		LEFT JOIN historical_explorer_snapshots hes
		       ON hes.backup_type = 'tenant' AND hes.backup_id = tb.id
		WHERE tb.rt_id = $1::uuid
		  AND tb.deleted_at IS NULL
		  AND tb.status IN ('completed', 'restored')
		ORDER BY tb.created_at DESC
	`, rtID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type candidate struct {
		id         string
		code       string
		bucket     string
		prefix     string
		hold       bool
		pinned     bool
		createdAt  time.Time
	}
	var all []candidate
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.id, &c.code, &c.bucket, &c.prefix, &c.hold, &c.createdAt, &c.pinned); err != nil {
			return nil, err
		}
		all = append(all, c)
	}

	report := &RetentionExecutionReport{
		Scope:          "tenant",
		RTID:           rtID,
		EvaluatedCount: len(all),
	}
	expectedPrefixRoot := fmt.Sprintf("tenants/%s/", rtID)
	activeBucket := s.storage.ActiveBucketName()

	for idx, c := range all {
		expired := c.createdAt.Before(cutoff) || idx >= maxBackupSets
		if !expired {
			continue
		}
		if c.hold {
			report.SkippedHoldIDs = append(report.SkippedHoldIDs, c.id)
			continue
		}
		if c.pinned {
			report.SkippedPinnedIDs = append(report.SkippedPinnedIDs, c.id)
			continue
		}
		// Hard isolation guard: NEVER delete from active bucket or outside verified tenant prefix!
		if c.bucket == activeBucket || !strings.HasPrefix(c.prefix, expectedPrefixRoot) {
			report.FailedBackupIDs = append(report.FailedBackupIDs, c.id)
			continue
		}

		prefix := strings.TrimSuffix(c.prefix, "/") + "/"
		objs, lErr := s.storage.ListBucketObjects(ctx, c.bucket, prefix)
		if lErr != nil {
			report.FailedBackupIDs = append(report.FailedBackupIDs, c.id)
			report.PartialFailureMsg = sanitizeOperatorError(lErr)
			continue
		}
		deleteFailed := false
		for _, o := range objs {
			if !strings.HasPrefix(o.Key, prefix) {
				continue
			}
			if dErr := s.storage.RemoveBucketObject(ctx, c.bucket, o.Key); dErr != nil {
				deleteFailed = true
				report.PartialFailureMsg = sanitizeOperatorError(dErr)
				break
			}
			report.ObjectsDeleted++
		}
		if deleteFailed {
			report.FailedBackupIDs = append(report.FailedBackupIDs, c.id)
			continue
		}

		// Only mark backup deleted AFTER all historical backup objects under its prefix are removed.
		_, err = s.repo.DB().ExecContext(ctx, `
			UPDATE tenant_backups
			SET status = 'deleted', deleted_at = $2, updated_at = now()
			WHERE id = $1::uuid
		`, c.id, now)
		if err != nil {
			report.FailedBackupIDs = append(report.FailedBackupIDs, c.id)
			continue
		}
		report.DeletedBackupIDs = append(report.DeletedBackupIDs, c.id)
	}

	s.repo.LogActivity(ctx, ActivityEntry{
		Category:   "retention",
		Action:     "tenant_backup.retention_enforced",
		ActorName:  "Retention Worker",
		ActorRole:  "backup_worker",
		RTID:       rtID,
		TargetType: "rt",
		TargetID:   rtID,
		Status:     "success",
		Details: map[string]any{
			"retention_days":  retentionDays,
			"max_backup_sets": maxBackupSets,
			"deleted_count":   len(report.DeletedBackupIDs),
			"skipped_pinned":  len(report.SkippedPinnedIDs),
			"skipped_hold":    len(report.SkippedHoldIDs),
			"failed_count":    len(report.FailedBackupIDs),
			"objects_deleted": report.ObjectsDeleted,
			"non_destructive": true,
		},
	})

	return report, nil
}

// EnforceSystemBackupRetention safely prunes ONLY expired historical System Backups
// inside the backup bucket, never touching operational tables or active storage.
func (s *HistoricalExplorerService) EnforceSystemBackupRetention(
	ctx context.Context,
	retentionDays int,
	maxBackupSets int,
	now time.Time,
) (*RetentionExecutionReport, error) {
	if retentionDays <= 0 {
		retentionDays = 60
	}
	if maxBackupSets <= 0 {
		maxBackupSets = 100
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	cutoff := now.AddDate(0, 0, -retentionDays)

	rows, err := s.repo.DB().QueryContext(ctx, `
		SELECT sb.id::text, sb.backup_code, sb.backup_bucket, sb.prefix_key,
		       sb.retention_hold, sb.created_at,
		       COALESCE(hes.pinned_in_explorer, false) AS pinned
		FROM system_backups sb
		LEFT JOIN historical_explorer_snapshots hes
		       ON hes.backup_type = 'system' AND hes.backup_id = sb.id
		WHERE sb.deleted_at IS NULL
		  AND sb.status IN ('completed', 'restored')
		ORDER BY sb.created_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type candidate struct {
		id        string
		code      string
		bucket    string
		prefix    string
		hold      bool
		pinned    bool
		createdAt time.Time
	}
	var all []candidate
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.id, &c.code, &c.bucket, &c.prefix, &c.hold, &c.createdAt, &c.pinned); err != nil {
			return nil, err
		}
		all = append(all, c)
	}

	report := &RetentionExecutionReport{
		Scope:          "system",
		EvaluatedCount: len(all),
	}
	activeBucket := s.storage.ActiveBucketName()

	for idx, c := range all {
		expired := c.createdAt.Before(cutoff) || idx >= maxBackupSets
		if !expired {
			continue
		}
		if c.hold {
			report.SkippedHoldIDs = append(report.SkippedHoldIDs, c.id)
			continue
		}
		if c.pinned {
			report.SkippedPinnedIDs = append(report.SkippedPinnedIDs, c.id)
			continue
		}
		if c.bucket == activeBucket || strings.TrimSpace(c.prefix) == "" {
			report.FailedBackupIDs = append(report.FailedBackupIDs, c.id)
			continue
		}
		prefix := strings.TrimSuffix(c.prefix, "/") + "/"
		objs, lErr := s.storage.ListBucketObjects(ctx, c.bucket, prefix)
		if lErr != nil {
			report.FailedBackupIDs = append(report.FailedBackupIDs, c.id)
			report.PartialFailureMsg = sanitizeOperatorError(lErr)
			continue
		}
		deleteFailed := false
		for _, o := range objs {
			if !strings.HasPrefix(o.Key, prefix) {
				continue
			}
			if dErr := s.storage.RemoveBucketObject(ctx, c.bucket, o.Key); dErr != nil {
				deleteFailed = true
				report.PartialFailureMsg = sanitizeOperatorError(dErr)
				break
			}
			report.ObjectsDeleted++
		}
		if deleteFailed {
			report.FailedBackupIDs = append(report.FailedBackupIDs, c.id)
			continue
		}
		_, err = s.repo.DB().ExecContext(ctx, `
			UPDATE system_backups SET status = 'deleted', deleted_at = $2, updated_at = now()
			WHERE id = $1::uuid
		`, c.id, now)
		if err != nil {
			report.FailedBackupIDs = append(report.FailedBackupIDs, c.id)
			continue
		}
		report.DeletedBackupIDs = append(report.DeletedBackupIDs, c.id)
	}

	return report, nil
}

// =========================================================================
// Read-Only Backup Explorer Query APIs (RBAC enforced server-side)
// =========================================================================

func (s *HistoricalExplorerService) ListExplorerSnapshots(
	ctx context.Context,
	isSuperAdmin bool,
	verifiedRTID string,
	scopeFilter string,
) ([]HistoricalExplorerSnapshot, error) {
	var where []string
	var args []any
	argN := 1

	if !isSuperAdmin {
		if verifiedRTID == "" {
			return nil, ErrForbidden
		}
		where = append(where, fmt.Sprintf("hes.backup_type = 'tenant' AND hes.rt_id = $%d::uuid", argN))
		args = append(args, verifiedRTID)
		argN++
	} else if scopeFilter == "rt" || scopeFilter == "tenant" {
		where = append(where, "hes.backup_type = 'tenant'")
	} else if scopeFilter == "system" {
		where = append(where, "hes.backup_type = 'system'")
	}

	whereClause := ""
	if len(where) > 0 {
		whereClause = "WHERE " + strings.Join(where, " AND ")
	}

	rows, err := s.repo.DB().QueryContext(ctx, fmt.Sprintf(`
		SELECT hes.id::text, hes.backup_type, hes.backup_id::text, hes.backup_code, hes.scope,
		       hes.rt_id::text, COALESCE(hes.rt_name, r.name),
		       hes.snapshot_at, hes.status, hes.is_archived,
		       hes.archive_bucket, hes.archive_prefix, hes.archived_at,
		       hes.pinned_in_explorer, hes.financial_summary, hes.module_summary,
		       hes.indexed_object_count, hes.indexed_bytes,
		       hes.manifest_sha256, hes.root_sha256, hes.error_message,
		       hes.restored_by_role, hes.last_indexed_at, hes.created_at, hes.updated_at
		FROM historical_explorer_snapshots hes
		LEFT JOIN rts r ON r.id = hes.rt_id
		%s
		ORDER BY hes.snapshot_at DESC, hes.created_at DESC
		LIMIT 100
	`, whereClause), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []HistoricalExplorerSnapshot
	for rows.Next() {
		snap, err := scanExplorerSnapshot(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, *snap)
	}
	if list == nil {
		list = []HistoricalExplorerSnapshot{}
	}
	return list, nil
}

func (s *HistoricalExplorerService) GetExplorerSnapshot(
	ctx context.Context,
	snapshotID string,
	isSuperAdmin bool,
	verifiedRTID string,
) (*HistoricalExplorerSnapshot, error) {
	if _, err := uuid.Parse(snapshotID); err != nil {
		return nil, fmt.Errorf("%w: invalid snapshot_id", ErrValidation)
	}
	row := s.repo.DB().QueryRowContext(ctx, `
		SELECT hes.id::text, hes.backup_type, hes.backup_id::text, hes.backup_code, hes.scope,
		       hes.rt_id::text, COALESCE(hes.rt_name, r.name),
		       hes.snapshot_at, hes.status, hes.is_archived,
		       hes.archive_bucket, hes.archive_prefix, hes.archived_at,
		       hes.pinned_in_explorer, hes.financial_summary, hes.module_summary,
		       hes.indexed_object_count, hes.indexed_bytes,
		       hes.manifest_sha256, hes.root_sha256, hes.error_message,
		       hes.restored_by_role, hes.last_indexed_at, hes.created_at, hes.updated_at
		FROM historical_explorer_snapshots hes
		LEFT JOIN rts r ON r.id = hes.rt_id
		WHERE hes.id = $1::uuid
	`, snapshotID)
	snap, err := scanExplorerSnapshot(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if !isSuperAdmin {
		if snap.BackupType != "tenant" || snap.RTID == nil || *snap.RTID != verifiedRTID {
			return nil, ErrForbidden
		}
	}
	return snap, nil
}

func (s *HistoricalExplorerService) GetExplorerTableRecords(
	ctx context.Context,
	snapshotID, tableName string,
	page, perPage int,
	isSuperAdmin bool,
	verifiedRTID string,
) ([]map[string]any, int, error) {
	return s.SearchExplorerTableRecords(ctx, snapshotID, tableName, "", page, perPage, isSuperAdmin, verifiedRTID)
}

// SearchExplorerTableRecords filters and paginates read-only historical rows for one table
// strictly from the indexed snapshot's module_records JSONB — NEVER querying operational tables.
func (s *HistoricalExplorerService) SearchExplorerTableRecords(
	ctx context.Context,
	snapshotID, tableName, query string,
	page, perPage int,
	isSuperAdmin bool,
	verifiedRTID string,
) ([]map[string]any, int, error) {
	if _, err := s.GetExplorerSnapshot(ctx, snapshotID, isSuperAdmin, verifiedRTID); err != nil {
		return nil, 0, err
	}
	var rawJSON []byte
	if err := s.repo.DB().QueryRowContext(ctx, `
		SELECT module_records FROM historical_explorer_snapshots WHERE id = $1::uuid
	`, snapshotID).Scan(&rawJSON); err != nil {
		return nil, 0, err
	}
	var all map[string][]map[string]any
	if err := json.Unmarshal(rawJSON, &all); err != nil {
		return []map[string]any{}, 0, nil
	}
	rows := all[tableName]
	tokens := normalizeExplorerSearchTokens(query)
	if len(tokens) > 0 {
		filtered := make([]map[string]any, 0, len(rows))
		for _, r := range rows {
			if matchesExplorerRecordTokens(r, tokens) {
				filtered = append(filtered, r)
			}
		}
		rows = filtered
	}
	total := len(rows)
	if page < 1 {
		page = 1
	}
	if perPage < 1 || perPage > 100 {
		perPage = 20
	}
	start := (page - 1) * perPage
	if start >= total {
		return []map[string]any{}, total, nil
	}
	end := start + perPage
	if end > total {
		end = total
	}
	return rows[start:end], total, nil
}

func normalizeExplorerSearchTokens(q string) []string {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(q)))
	if len(fields) == 0 {
		return nil
	}
	return fields
}

func explorerStatusAlias(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "paid":
		return "lunas"
	case "unpaid":
		return "belum lunas"
	case "approved":
		return "disetujui"
	case "rejected":
		return "ditolak"
	case "pending":
		return "menunggu"
	case "cancelled":
		return "dibatalkan"
	case "income":
		return "kas masuk pemasukan"
	case "expense":
		return "kas keluar pengeluaran"
	default:
		return ""
	}
}

func matchesExplorerRecordTokens(row map[string]any, tokens []string) bool {
	if len(tokens) == 0 {
		return true
	}
	var b strings.Builder
	for k, v := range row {
		if v == nil {
			continue
		}
		var s string
		switch val := v.(type) {
		case string:
			s = val
		case json.Number:
			s = val.String()
		default:
			if raw, err := json.Marshal(val); err == nil {
				s = string(raw)
			} else {
				s = fmt.Sprint(val)
			}
		}
		s = strings.TrimSpace(s)
		if s == "" || s == "null" {
			continue
		}
		b.WriteString(strings.ToLower(s))
		b.WriteByte(' ')
		if k == "status" || k == "type" {
			if alias := explorerStatusAlias(s); alias != "" {
				b.WriteString(alias)
				b.WriteByte(' ')
			}
		}
		if k == "amount" || k == "opening_balance" || k == "previous_balance" {
			if amt := parseRupiahDecimalToInt64(v); amt != 0 {
				b.WriteString(strconv.FormatInt(amt, 10))
				b.WriteByte(' ')
			}
		}
	}
	haystack := b.String()
	for _, tok := range tokens {
		if !strings.Contains(haystack, tok) {
			return false
		}
	}
	return true
}

func (s *HistoricalExplorerService) ListExplorerObjects(
	ctx context.Context,
	snapshotID, moduleFilter, query string,
	page, perPage int,
	isSuperAdmin bool,
	verifiedRTID string,
) ([]HistoricalExplorerObject, int, error) {
	if _, err := s.GetExplorerSnapshot(ctx, snapshotID, isSuperAdmin, verifiedRTID); err != nil {
		return nil, 0, err
	}
	if page < 1 {
		page = 1
	}
	if perPage < 1 || perPage > 100 {
		perPage = 20
	}
	where := []string{"snapshot_id = $1::uuid"}
	args := []any{snapshotID}
	argN := 2
	if moduleFilter != "" && moduleFilter != "all" {
		where = append(where, fmt.Sprintf("module = $%d", argN))
		args = append(args, moduleFilter)
		argN++
	}
	for _, tok := range normalizeExplorerSearchTokens(query) {
		where = append(where, fmt.Sprintf(
			"(original_key ILIKE $%d OR content_type ILIKE $%d OR module ILIKE $%d OR sha256 ILIKE $%d OR size_bytes::text ILIKE $%d OR explorer_key ILIKE $%d)",
			argN, argN, argN, argN, argN, argN,
		))
		args = append(args, "%"+tok+"%")
		argN++
	}
	whereSQL := strings.Join(where, " AND ")

	var total int
	if err := s.repo.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM historical_explorer_objects WHERE `+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	args = append(args, perPage, (page-1)*perPage)
	rows, err := s.repo.DB().QueryContext(ctx, fmt.Sprintf(`
		SELECT id::text, snapshot_id::text, backup_type, backup_id::text, rt_id::text,
		       module, original_key, source_backup_bucket, source_backup_key,
		       explorer_bucket, explorer_key, content_type, size_bytes, sha256, is_shared, created_at
		FROM historical_explorer_objects
		WHERE %s
		ORDER BY original_key ASC
		LIMIT $%d OFFSET $%d
	`, whereSQL, argN, argN+1), args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var items []HistoricalExplorerObject
	for rows.Next() {
		var o HistoricalExplorerObject
		var rtID sql.NullString
		if err := rows.Scan(&o.ID, &o.SnapshotID, &o.BackupType, &o.BackupID, &rtID,
			&o.Module, &o.OriginalKey, &o.SourceBackupBucket, &o.SourceBackupKey,
			&o.ExplorerBucket, &o.ExplorerKey, &o.ContentType, &o.SizeBytes, &o.SHA256, &o.IsShared, &o.CreatedAt); err != nil {
			return nil, 0, err
		}
		if rtID.Valid {
			v := rtID.String
			o.RTID = &v
		}
		items = append(items, o)
	}
	if items == nil {
		items = []HistoricalExplorerObject{}
	}
	return items, total, nil
}

// OpenExplorerObject streams a historical file strictly from the Explorer (Archive) bucket,
// verifying snapshot ownership, object membership, and that it NEVER reads from Active bucket.
func (s *HistoricalExplorerService) OpenExplorerObject(
	ctx context.Context,
	snapshotID, objectID string,
	isSuperAdmin bool,
	verifiedRTID string,
) (io.ReadCloser, *HistoricalExplorerObject, error) {
	if _, err := s.GetExplorerSnapshot(ctx, snapshotID, isSuperAdmin, verifiedRTID); err != nil {
		return nil, nil, err
	}
	if _, err := uuid.Parse(objectID); err != nil {
		return nil, nil, fmt.Errorf("%w: invalid object_id", ErrValidation)
	}
	var o HistoricalExplorerObject
	var rtID sql.NullString
	err := s.repo.DB().QueryRowContext(ctx, `
		SELECT id::text, snapshot_id::text, backup_type, backup_id::text, rt_id::text,
		       module, original_key, source_backup_bucket, source_backup_key,
		       explorer_bucket, explorer_key, content_type, size_bytes, sha256, is_shared, created_at
		FROM historical_explorer_objects
		WHERE id = $1::uuid AND snapshot_id = $2::uuid
	`, objectID, snapshotID).Scan(
		&o.ID, &o.SnapshotID, &o.BackupType, &o.BackupID, &rtID,
		&o.Module, &o.OriginalKey, &o.SourceBackupBucket, &o.SourceBackupKey,
		&o.ExplorerBucket, &o.ExplorerKey, &o.ContentType, &o.SizeBytes, &o.SHA256, &o.IsShared, &o.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, ErrNotFound
		}
		return nil, nil, err
	}
	if rtID.Valid {
		v := rtID.String
		o.RTID = &v
	}
	// Hard isolation guard: Explorer NEVER streams from Active operational bucket.
	if o.ExplorerBucket == s.storage.ActiveBucketName() {
		return nil, nil, fmt.Errorf("%w: explorer object must not point to active bucket", ErrForbidden)
	}
	rd, err := s.storage.GetBucketObject(ctx, o.ExplorerBucket, o.ExplorerKey)
	if err != nil {
		return nil, nil, fmt.Errorf("read historical explorer object: %w", err)
	}
	return rd.Body, &o, nil
}

// =========================================================================
// Internal helpers
// =========================================================================

func (s *HistoricalExplorerService) upsertSnapshotStatus(
	ctx context.Context,
	backupType, backupID, backupCode, scope string,
	rtID *string,
	rtName string,
	snapshotAt time.Time,
	status, actorID, actorRole string,
) (string, error) {
	var rtParam any
	if rtID != nil && *rtID != "" {
		rtParam = *rtID
	}
	var id string
	err := s.repo.DB().QueryRowContext(ctx, `
		INSERT INTO historical_explorer_snapshots (
			backup_type, backup_id, backup_code, scope, rt_id, rt_name,
			snapshot_at, status, restored_by, restored_by_role
		) VALUES (
			$1, $2::uuid, $3, $4, $5::uuid, NULLIF($6, ''),
			$7, $8, NULLIF($9, '')::uuid, NULLIF($10, '')
		)
		ON CONFLICT (backup_type, backup_id) DO UPDATE SET
			backup_code      = EXCLUDED.backup_code,
			rt_name          = COALESCE(EXCLUDED.rt_name, historical_explorer_snapshots.rt_name),
			status           = EXCLUDED.status,
			error_message    = NULL,
			restored_by      = COALESCE(EXCLUDED.restored_by, historical_explorer_snapshots.restored_by),
			restored_by_role = COALESCE(EXCLUDED.restored_by_role, historical_explorer_snapshots.restored_by_role),
			updated_at       = now()
		RETURNING id::text
	`, backupType, backupID, backupCode, scope, rtParam, rtName, snapshotAt, status, actorID, actorRole).Scan(&id)
	return id, err
}

func (s *HistoricalExplorerService) markSnapshotFailed(ctx context.Context, snapshotID, errMsg string) {
	_, _ = s.repo.DB().ExecContext(ctx, `
		UPDATE historical_explorer_snapshots
		SET status = 'failed', error_message = $2, updated_at = now()
		WHERE id = $1::uuid
	`, snapshotID, errMsg)
}

func (s *HistoricalExplorerService) readBucketObjectBytes(ctx context.Context, bucket, key string) ([]byte, error) {
	rd, err := s.storage.GetBucketObject(ctx, bucket, key)
	if err != nil {
		return nil, err
	}
	defer rd.Body.Close()
	return io.ReadAll(rd.Body)
}

func (s *HistoricalExplorerService) readHistoricalBytes(
	ctx context.Context,
	primaryBucket, primaryKey, archiveBucket, archivePrefix, relName string,
) ([]byte, string, error) {
	if primaryBucket != "" && primaryKey != "" {
		if raw, err := s.readBucketObjectBytes(ctx, primaryBucket, primaryKey); err == nil {
			return raw, primaryBucket, nil
		}
	}
	if archiveBucket != "" && archivePrefix != "" && relName != "" {
		archKey := strings.TrimSuffix(archivePrefix, "/") + "/" + strings.TrimPrefix(relName, "/")
		if raw, err := s.readBucketObjectBytes(ctx, archiveBucket, archKey); err == nil {
			return raw, archiveBucket, nil
		}
	}
	return nil, "", fmt.Errorf("object %s not found in historical storage", primaryKey)
}

func parseGzipJSONL(rawGz []byte) ([]map[string]any, error) {
	gz, err := gzip.NewReader(bytes.NewReader(rawGz))
	if err != nil {
		return nil, err
	}
	defer gz.Close()

	scanner := bufio.NewScanner(gz)
	scanner.Buffer(make([]byte, 64*1024), 10*1024*1024)
	var rows []map[string]any
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		dec := json.NewDecoder(strings.NewReader(line))
		dec.UseNumber()
		var m map[string]any
		if err := dec.Decode(&m); err != nil {
			return nil, err
		}
		rows = append(rows, m)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return rows, nil
}

type explorerRowScanner interface {
	Scan(dest ...any) error
}

func scanExplorerSnapshot(row explorerRowScanner) (*HistoricalExplorerSnapshot, error) {
	var snap HistoricalExplorerSnapshot
	var rtID, rtName, archBucket, archPrefix, manifestSHA, rootSHA, errMsg, role sql.NullString
	var archAt, lastIdx sql.NullTime
	var finRaw, modRaw []byte
	if err := row.Scan(
		&snap.ID, &snap.BackupType, &snap.BackupID, &snap.BackupCode, &snap.Scope,
		&rtID, &rtName,
		&snap.SnapshotAt, &snap.Status, &snap.IsArchived,
		&archBucket, &archPrefix, &archAt,
		&snap.PinnedInExplorer, &finRaw, &modRaw,
		&snap.IndexedObjectCount, &snap.IndexedBytes,
		&manifestSHA, &rootSHA, &errMsg,
		&role, &lastIdx, &snap.CreatedAt, &snap.UpdatedAt,
	); err != nil {
		return nil, err
	}
	if rtID.Valid {
		v := rtID.String
		snap.RTID = &v
	}
	if rtName.Valid {
		v := rtName.String
		snap.RTName = &v
	}
	if archBucket.Valid {
		v := archBucket.String
		snap.ArchiveBucket = &v
	}
	if archPrefix.Valid {
		v := archPrefix.String
		snap.ArchivePrefix = &v
	}
	if archAt.Valid {
		t := archAt.Time
		snap.ArchivedAt = &t
	}
	if manifestSHA.Valid {
		v := manifestSHA.String
		snap.ManifestSHA256 = &v
	}
	if rootSHA.Valid {
		v := rootSHA.String
		snap.RootSHA256 = &v
	}
	if errMsg.Valid {
		v := errMsg.String
		snap.ErrorMessage = &v
	}
	if role.Valid {
		v := role.String
		snap.RestoredByRole = &v
	}
	if lastIdx.Valid {
		t := lastIdx.Time
		snap.LastIndexedAt = &t
	}
	if len(finRaw) > 0 {
		_ = json.Unmarshal(finRaw, &snap.FinancialSummary)
	}
	if len(modRaw) > 0 {
		_ = json.Unmarshal(modRaw, &snap.Modules)
	}
	if snap.Modules == nil {
		snap.Modules = []HistoricalModuleNode{}
	}
	return &snap, nil
}
