package backup

// OwnershipClass defines the authoritative tenant ownership classification
// for every PostgreSQL table in Social Finance.
type OwnershipClass string

const (
	ClassRTOwned           OwnershipClass = "RT_OWNED"
	ClassRWOwned           OwnershipClass = "RW_OWNED"
	ClassSharedGlobal      OwnershipClass = "SHARED_GLOBAL"
	ClassIdentityAccess    OwnershipClass = "IDENTITY_ACCESS"
	ClassSystemOperational OwnershipClass = "SYSTEM_OPERATIONAL"
)

// TableOwnershipSpec describes how a table is owned, queried for a single RT,
// ordered for foreign-key-safe restore, and whether it is safe for isolated RT backup/restore.
type TableOwnershipSpec struct {
	Table             string         `json:"table"`
	Class             OwnershipClass `json:"class"`
	OwnershipSource   string         `json:"ownership_source"`
	SafeTenantBackup  bool           `json:"safe_tenant_backup"`
	SafeTenantRestore bool           `json:"safe_tenant_restore"`
	ParentDeps        []string       `json:"parent_deps,omitempty"`
	// FilterSQL is a parameterized WHERE clause (with $1 = rt_id::uuid) selecting rows
	// belonging strictly to the target RT. Empty when SafeTenantBackup is false.
	FilterSQL string `json:"-"`
	// PKColumn is the primary key column used for conflict-safe upsert/diffing (defaults to "id").
	PKColumn string `json:"pk_column,omitempty"`
	// SelfRefColumn is set for tables with a self-referencing FK (e.g., reverses_transaction_id)
	// so restore inserts parent rows before reversal rows.
	SelfRefColumn string `json:"self_ref_column,omitempty"`
	// ObjectURLColumns lists columns that may contain RustFS object keys/paths for tenant object discovery.
	ObjectURLColumns []string `json:"object_url_columns,omitempty"`
	// UserRefColumns lists columns referencing users(id) so pre-restore verifies global user dependencies exist.
	UserRefColumns []string `json:"user_ref_columns,omitempty"`
	// SharedStrategy documents how shared/cross-tenant references are handled.
	SharedStrategy string `json:"shared_strategy,omitempty"`
}

// TenantOwnershipRegistry returns the complete, topologically ordered ownership
// specification for all PostgreSQL tables in Social Finance.
// Order of SafeTenantRestore tables guarantees every parent FK is inserted BEFORE
// its children, and reverse order guarantees children are pruned BEFORE parents.
func TenantOwnershipRegistry() []TableOwnershipSpec {
	return []TableOwnershipSpec{
		// =========================================================================
		// 1. RT_OWNED — Topological Parent-First Order (Safe for Tenant Backup & Restore)
		// =========================================================================
		{
			Table:             "physical_houses",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
		},
		{
			Table:             "households",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
		},
		{
			Table:             "household_occupancies",
			Class:             ClassRTOwned,
			OwnershipSource:   "parent:households(household_id)->rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"households", "physical_houses"},
			FilterSQL:         "household_id IN (SELECT id FROM households WHERE rt_id = $1::uuid)",
			PKColumn:          "id",
		},
		{
			Table:             "residents",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts", "users"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
			ObjectURLColumns:  []string{"avatar_path", "avatar_thumb_path"},
			UserRefColumns:    []string{"user_id"},
			SharedStrategy:    "users(user_id) verified read-only; global account never mutated",
		},
		{
			Table:             "residency_periods",
			Class:             ClassRTOwned,
			OwnershipSource:   "parent:residents(resident_id)->rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"residents", "household_occupancies"},
			FilterSQL:         "resident_id IN (SELECT id FROM residents WHERE rt_id = $1::uuid)",
			PKColumn:          "id",
		},
		{
			Table:             "financial_categories",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
			SharedStrategy:    "Pre-restore verifies no rw_transactions reference rows being deleted",
		},
		{
			Table:             "fund_locations",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
			SharedStrategy:    "Pre-restore verifies no rw_transactions reference rows being deleted",
		},
		{
			Table:             "dues",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
		},
		{
			Table:             "period_opening_balances",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts", "users"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
			UserRefColumns:    []string{"updated_by"},
		},
		{
			Table:             "bills",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts", "dues", "household_occupancies"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
		},
		{
			Table:             "payments",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts", "bills", "dues", "users"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
			ObjectURLColumns:  []string{"proof_image_url", "proof_url"},
			UserRefColumns:    []string{"submitted_by", "verified_by", "proof_uploaded_by"},
			SharedStrategy:    "Pre-restore verifies no rw_transactions reference payments being deleted",
		},
		{
			Table:             "payment_allocations",
			Class:             ClassRTOwned,
			OwnershipSource:   "parent:payments(payment_id)->rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"payments", "bills"},
			FilterSQL:         "payment_id IN (SELECT id FROM payments WHERE rt_id = $1::uuid)",
			PKColumn:          "id",
		},
		{
			Table:             "transactions",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts", "financial_categories", "fund_locations", "payments", "users"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
			SelfRefColumn:     "reverses_transaction_id",
			ObjectURLColumns:  []string{"proof_image_url", "proof_url"},
			UserRefColumns:    []string{"created_by"},
		},
		{
			Table:             "fund_transfers",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts", "fund_locations", "users"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
			SelfRefColumn:     "reverses_transfer_id",
			UserRefColumns:    []string{"created_by"},
		},
		{
			Table:             "location_balance_changes",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts", "fund_locations", "fund_transfers", "transactions", "users"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
			UserRefColumns:    []string{"created_by"},
		},
		{
			Table:             "banner_templates",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
			ObjectURLColumns:  []string{"image_url", "background_image_url"},
		},
		{
			Table:             "banners",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts", "banner_templates", "users"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
			ObjectURLColumns:  []string{"image_url", "banner_image_url"},
			UserRefColumns:    []string{"created_by"},
		},
		{
			Table:             "announcements",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts", "banner_templates", "users"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
			ObjectURLColumns:  []string{"banner_image_url", "image_url"},
			UserRefColumns:    []string{"created_by", "updated_by"},
		},
		{
			Table:             "activities",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts", "users"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
			ObjectURLColumns:  []string{"banner_image_url", "image_url"},
			UserRefColumns:    []string{"created_by", "updated_by"},
		},
		{
			Table:             "notification_templates",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id (rw_id IS NULL)",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts"},
			FilterSQL:         "rt_id = $1::uuid AND rw_id IS NULL",
			PKColumn:          "id",
			SharedStrategy:    "RW-scoped templates (rw_id IS NOT NULL) are excluded",
		},
		{
			Table:             "notification_schedules",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts", "activities", "notification_templates", "users"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
			UserRefColumns:    []string{"created_by", "updated_by"},
		},
		{
			Table:             "notification_schedule_executions",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts", "notification_schedules"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
		},
		{
			Table:             "notification_logs",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id (rw_id IS NULL)",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts", "users"},
			FilterSQL:         "rt_id = $1::uuid AND rw_id IS NULL",
			PKColumn:          "id",
			ObjectURLColumns:  []string{"image_url"},
			UserRefColumns:    []string{"user_id", "sender_user_id"},
			SharedStrategy:    "RW-scoped notifications (rw_id IS NOT NULL) are excluded",
		},
		{
			Table:             "notification_reads",
			Class:             ClassRTOwned,
			OwnershipSource:   "parent:notification_logs(notification_id)->rt_id (rw_id IS NULL)",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"notification_logs", "users"},
			FilterSQL:         "notification_id IN (SELECT id FROM notification_logs WHERE rt_id = $1::uuid AND rw_id IS NULL)",
			PKColumn:          "notification_id,user_id",
			UserRefColumns:    []string{"user_id"},
		},
		{
			Table:             "rw_monitoring_notes",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts", "household_occupancies", "users"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
			UserRefColumns:    []string{"created_by", "updated_by"},
		},
		{
			Table:             "patrol_templates",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts", "users"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
			UserRefColumns:    []string{"created_by"},
		},
		{
			Table:             "patrol_bundles",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts", "users"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
			UserRefColumns:    []string{"created_by", "current_duty_officer_id"},
		},
		{
			Table:             "patrol_photos",
			Class:             ClassRTOwned,
			OwnershipSource:   "parent:patrol_bundles(patrol_bundle_id)->rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"patrol_bundles", "patrol_templates"},
			FilterSQL:         "patrol_bundle_id IN (SELECT id FROM patrol_bundles WHERE rt_id = $1::uuid)",
			PKColumn:          "id",
			ObjectURLColumns:  []string{"photo_url", "image_url"},
		},
		{
			Table:             "paket_reports",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts", "residents", "users"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
			UserRefColumns:    []string{"created_by"},
		},
		{
			Table:             "paket_items",
			Class:             ClassRTOwned,
			OwnershipSource:   "parent:paket_reports(paket_report_id)->rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"paket_reports", "users"},
			FilterSQL:         "paket_report_id IN (SELECT id FROM paket_reports WHERE rt_id = $1::uuid)",
			PKColumn:          "id",
			UserRefColumns:    []string{"status_changed_by", "handed_over_by_user_id"},
		},
		{
			Table:             "paket_photos",
			Class:             ClassRTOwned,
			OwnershipSource:   "parent:paket_reports(paket_report_id)->rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"paket_reports", "paket_items"},
			FilterSQL:         "paket_report_id IN (SELECT id FROM paket_reports WHERE rt_id = $1::uuid)",
			PKColumn:          "id",
			ObjectURLColumns:  []string{"photo_url", "image_url"},
		},
		{
			Table:             "attendance_method_configs",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id (PK)",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts", "users"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "rt_id",
			UserRefColumns:    []string{"created_by", "updated_by"},
		},
		{
			Table:             "security_devices",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts", "users"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
			UserRefColumns:    []string{"created_by", "revoked_by"},
		},
		{
			Table:             "security_gps_locations",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts", "users"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
			UserRefColumns:    []string{"created_by", "updated_by"},
		},
		{
			Table:             "security_shift_configs",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts", "users"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
			UserRefColumns:    []string{"created_by", "updated_by"},
		},
		{
			Table:             "security_qr_tokens",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts", "security_devices", "users"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
			UserRefColumns:    []string{"used_by_user_id"},
		},
		{
			Table:             "security_schedules",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts", "security_shift_configs", "user_rt_memberships", "users"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
			UserRefColumns:    []string{"user_id", "created_by", "updated_by"},
			SharedStrategy:    "References user_rt_memberships(membership_id); membership existence verified pre-restore",
		},
		{
			Table:             "security_attendance_records",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts", "security_devices", "security_qr_tokens", "security_schedules", "security_shift_configs", "users"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
			UserRefColumns:    []string{"user_id"},
		},
		{
			Table:             "security_attendance_corrections",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts", "security_attendance_records", "security_schedules", "users"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
			UserRefColumns:    []string{"officer_user_id", "requested_by", "decided_by"},
		},
		{
			Table:             "security_shift_swaps",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts", "security_schedules", "users"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
			UserRefColumns:    []string{"requester_user_id", "target_user_id", "ketua_decided_by"},
		},
		{
			Table:             "security_guest_books",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts", "household_occupancies", "security_devices"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
			ObjectURLColumns:  []string{"photo_url"},
		},
		{
			Table:             "security_read_receipts",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: true,
			ParentDeps:        []string{"rts", "users"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
			UserRefColumns:    []string{"user_id"},
		},
		{
			Table:             "audit_logs",
			Class:             ClassRTOwned,
			OwnershipSource:   "direct:rt_id",
			SafeTenantBackup:  true,
			SafeTenantRestore: false, // Append-only audit history: backed up for forensics, never overwritten on restore
			ParentDeps:        []string{"rts", "users"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
			SharedStrategy:    "Backed up for RT audit archive; preserved append-only during restore",
		},

		// =========================================================================
		// 2. IDENTITY_ACCESS — Protected Global & Scoped Identities
		// =========================================================================
		{
			Table:             "users",
			Class:             ClassIdentityAccess,
			OwnershipSource:   "global:shared_identity",
			SafeTenantBackup:  false,
			SafeTenantRestore: false,
			SharedStrategy:    "NEVER export password_hash or mutate global accounts. Manifest stores referenced user_ids; pre-restore verifies existence.",
		},
		{
			Table:             "user_rt_memberships",
			Class:             ClassIdentityAccess,
			OwnershipSource:   "direct:rt_id (identity_membership)",
			SafeTenantBackup:  true,
			SafeTenantRestore: false, // Preserved & verified; never deletes other RT memberships or breaks active refresh_tokens
			ParentDeps:        []string{"rts", "users"},
			FilterSQL:         "rt_id = $1::uuid",
			PKColumn:          "id",
			SharedStrategy:    "Backed up as RT membership reference; verified pre-restore; never deletes memberships of other RTs",
		},
		{
			Table:             "refresh_tokens",
			Class:             ClassIdentityAccess,
			OwnershipSource:   "ephemeral:session_token",
			SafeTenantBackup:  false,
			SafeTenantRestore: false,
			SharedStrategy:    "Excluded for credential hygiene; sessions are never exported or restored",
		},
		{
			Table:             "user_devices",
			Class:             ClassIdentityAccess,
			OwnershipSource:   "global:user_push_tokens",
			SafeTenantBackup:  false,
			SafeTenantRestore: false,
			SharedStrategy:    "Excluded; FCM device tokens belong to global user accounts",
		},
		{
			Table:             "resident_password_reset_codes",
			Class:             ClassIdentityAccess,
			OwnershipSource:   "ephemeral:password_reset_code",
			SafeTenantBackup:  false,
			SafeTenantRestore: false,
			SharedStrategy:    "Excluded for credential hygiene; reset codes are ephemeral secrets",
		},

		// =========================================================================
		// 3. SHARED_GLOBAL — Master & Reference Configuration
		// =========================================================================
		{
			Table:             "communities",
			Class:             ClassSharedGlobal,
			OwnershipSource:   "global:platform",
			SafeTenantBackup:  false,
			SafeTenantRestore: false,
			SharedStrategy:    "Read-only global reference; never mutated by RT restore",
		},
		{
			Table:             "rts",
			Class:             ClassSharedGlobal,
			OwnershipSource:   "global:tenant_anchor",
			SafeTenantBackup:  false,
			SafeTenantRestore: false,
			SharedStrategy:    "Target RT row verified to exist pre-restore; never deleted or altered",
		},
		{
			Table:             "permission_types",
			Class:             ClassSharedGlobal,
			OwnershipSource:   "global:rbac_catalog",
			SafeTenantBackup:  false,
			SafeTenantRestore: false,
			SharedStrategy:    "Global RBAC permissions; never mutated by RT restore",
		},
		{
			Table:             "position_permissions",
			Class:             ClassSharedGlobal,
			OwnershipSource:   "global:rbac_matrix",
			SafeTenantBackup:  false,
			SafeTenantRestore: false,
			SharedStrategy:    "Global RBAC matrix; never mutated by RT restore",
		},

		// =========================================================================
		// 4. RW_OWNED — Shared RW Domain (Excluded from RT Isolated Restore)
		// =========================================================================
		{
			Table:             "rws",
			Class:             ClassRWOwned,
			OwnershipSource:   "rw:parent_entity",
			SafeTenantBackup:  false,
			SafeTenantRestore: false,
			SharedStrategy:    "RW entity shared across multiple RTs; excluded from RT restore",
		},
		{
			Table:             "rw_fund_locations",
			Class:             ClassRWOwned,
			OwnershipSource:   "direct:rw_id",
			SafeTenantBackup:  false,
			SafeTenantRestore: false,
			SharedStrategy:    "RW ledger data; covered by System Backup",
		},
		{
			Table:             "rw_fund_transfers",
			Class:             ClassRWOwned,
			OwnershipSource:   "direct:rw_id",
			SafeTenantBackup:  false,
			SafeTenantRestore: false,
			SharedStrategy:    "RW ledger data; covered by System Backup",
		},
		{
			Table:             "rw_location_balance_changes",
			Class:             ClassRWOwned,
			OwnershipSource:   "direct:rw_id",
			SafeTenantBackup:  false,
			SafeTenantRestore: false,
			SharedStrategy:    "RW ledger data; covered by System Backup",
		},
		{
			Table:             "rw_opening_balances",
			Class:             ClassRWOwned,
			OwnershipSource:   "direct:rw_id",
			SafeTenantBackup:  false,
			SafeTenantRestore: false,
			SharedStrategy:    "RW ledger data; covered by System Backup",
		},
		{
			Table:             "rw_transactions",
			Class:             ClassRWOwned,
			OwnershipSource:   "direct:rw_id (cross-references RT payments/categories/locations)",
			SafeTenantBackup:  false,
			SafeTenantRestore: false,
			SharedStrategy:    "RW ledger never mutated by RT restore. Pre-restore validates no rw_transactions reference RT rows that would be deleted.",
		},
		{
			Table:             "user_rw_memberships",
			Class:             ClassRWOwned,
			OwnershipSource:   "direct:rw_id",
			SafeTenantBackup:  false,
			SafeTenantRestore: false,
			SharedStrategy:    "RW membership; never mutated by RT restore",
		},
		{
			Table:             "user_rw_membership_history",
			Class:             ClassRWOwned,
			OwnershipSource:   "direct:rw_id",
			SafeTenantBackup:  false,
			SafeTenantRestore: false,
			SharedStrategy:    "RW membership audit; never mutated by RT restore",
		},

		// =========================================================================
		// 5. SYSTEM_OPERATIONAL — Metadata, Jobs, Migrations & Backup Catalog
		// =========================================================================
		{Table: "schema_migrations", Class: ClassSystemOperational, OwnershipSource: "system:migrations"},
		{Table: "idempotency_keys", Class: ClassSystemOperational, OwnershipSource: "system:ephemeral_idempotency"},
		{Table: "migration_008_household_physical_house_map", Class: ClassSystemOperational, OwnershipSource: "system:legacy_migration_map"},
		{Table: "sf023_tx_ids", Class: ClassSystemOperational, OwnershipSource: "system:legacy_fix_helper"},
		{Table: "storage_objects", Class: ClassSystemOperational, OwnershipSource: "system:storage_registry (rt_id metadata read for object discovery)"},
		{Table: "storage_object_references", Class: ClassSystemOperational, OwnershipSource: "system:storage_references (checked for cross-RT shared objects)"},
		{Table: "storage_deferred_deletes", Class: ClassSystemOperational, OwnershipSource: "system:deferred_delete_queue"},
		{Table: "storage_retention_configs", Class: ClassSystemOperational, OwnershipSource: "system:retention_config"},
		{Table: "archive_jobs", Class: ClassSystemOperational, OwnershipSource: "system:archive_jobs"},
		{Table: "archive_job_items", Class: ClassSystemOperational, OwnershipSource: "system:archive_job_items"},
		{Table: "file_archives", Class: ClassSystemOperational, OwnershipSource: "system:archive_catalog (checked for RT archived objects)"},
		{Table: "archive_restore_sessions", Class: ClassSystemOperational, OwnershipSource: "system:archive_restore_sessions"},
		{Table: "archive_restore_items", Class: ClassSystemOperational, OwnershipSource: "system:archive_restore_items"},
		{Table: "system_backup_configs", Class: ClassSystemOperational, OwnershipSource: "system:backup_config"},
		{Table: "system_backups", Class: ClassSystemOperational, OwnershipSource: "system:backup_catalog"},
		{Table: "system_backup_components", Class: ClassSystemOperational, OwnershipSource: "system:backup_components"},
		{Table: "backup_import_sessions", Class: ClassSystemOperational, OwnershipSource: "system:import_sessions"},
		{Table: "system_recovery_plans", Class: ClassSystemOperational, OwnershipSource: "system:recovery_plans"},
		{Table: "backup_activity_logs", Class: ClassSystemOperational, OwnershipSource: "system:audit_log"},
		{Table: "tenant_backups", Class: ClassSystemOperational, OwnershipSource: "system:tenant_backup_catalog"},
		{Table: "tenant_restore_journals", Class: ClassSystemOperational, OwnershipSource: "system:tenant_restore_journals"},
		{Table: "tenant_retention_configs", Class: ClassSystemOperational, OwnershipSource: "system:tenant_retention_configs"},
		{Table: "historical_explorer_snapshots", Class: ClassSystemOperational, OwnershipSource: "system:historical_explorer_snapshots"},
		{Table: "historical_explorer_objects", Class: ClassSystemOperational, OwnershipSource: "system:historical_explorer_objects"},
	}
}

// TenantBackupTables returns the ordered list of tables included in a Tenant Backup snapshot.
func TenantBackupTables() []TableOwnershipSpec {
	all := TenantOwnershipRegistry()
	out := make([]TableOwnershipSpec, 0, len(all))
	for _, spec := range all {
		if spec.SafeTenantBackup {
			out = append(out, spec)
		}
	}
	return out
}

// TenantRestoreTables returns the parent-first topologically ordered tables
// that are restored inside an isolated RT restore transaction.
func TenantRestoreTables() []TableOwnershipSpec {
	all := TenantOwnershipRegistry()
	out := make([]TableOwnershipSpec, 0, len(all))
	for _, spec := range all {
		if spec.SafeTenantRestore {
			out = append(out, spec)
		}
	}
	return out
}
