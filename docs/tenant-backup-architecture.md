# Social Finance — Dual-Mode Backup & Restore Architecture (Tenant RT + System DR)

## 1. Architecture Overview

Social Finance operates **two complementary backup modes** over a single centralized PostgreSQL database and centralized RustFS object storage:

```
┌────────────────────────────────────────────────────────────────────────────┐
│                   Social Finance Web / Mobile Backup Explorer              │
│   Ketua RT: Backup RT (own RT only)   │   SuperAdmin: Tenant RT + System   │
└───────────────────┬───────────────────┴───────────────────┬────────────────┘
                    │ JWT + live DB membership check        │ JWT (super_admin)
                    ▼                                       ▼
┌────────────────────────────────────────────────────────────────────────────┐
│               Go REST API (`backend`, RustFS identity: `sf-api`)           │
│  • Tenant API: /api/v1/backup/tenants/* (queues jobs, delegates verify)    │
│  • System API: /api/v1/backup/system/* (SuperAdmin only)                   │
│  • NEVER mutates healthy backup to `corrupted` on backup-bucket 403        │
└───────────────────┬───────────────────────────────────────┬────────────────┘
                    │ PostgreSQL Job & Journal Queues       │
                    ▼                                       ▼
┌────────────────────────────────────────────────────────────────────────────┐
│          Background Worker (`backup-worker`, RustFS: `sf-backup`)          │
│  • Tenant Backup Engine  (REPEATABLE READ snapshot -> tenants/{rt}/{id}/)  │
│  • Tenant Restore Engine (16-stage journal, staging, per-RT lock, upsert)  │
│  • System Backup Engine  (pg_dump + active/archive tar.gz + readback check)│
│  • Delegated Integrity Verification (`verify_requested_at` polling)        │
└────────────────────────────────────────────────────────────────────────────┘
```

### Key Guarantees
- **Zero new buckets per RT:** All backups live inside `social-finance-backups`:
  - System Backup: `backups/YYYY/MM/{backup_code}/...`
  - Tenant Backup: `tenants/{rt_id}/{backup_id}/database/<table>.json.gz`, `objects/<key>`, `manifest.json`, `checksums.json`
- **Strict IAM least privilege:** `sf-api` has ZERO access to `social-finance-backups`; `sf-backup` executes all backup writes, restores, and byte-for-byte integrity verifications.
- **Explicit status separation:** `pending`, `running`, `completed`, `failed` (execution/transport error), `corrupted` (genuine artifact missing or checksum/HMAC mismatch), `restoring`, `restored`.

---

## 2. Tenant Data Ownership Registry (82 Tables Audited)

Implemented authoritatively in `backend/internal/backup/tenant_ownership_registry.go`:

| Class | Count | Backup / Restore Policy |
|---|---|---|
| `RT_OWNED` (direct `rt_id` + 7 nested parent-FK tables) | 43 | Backed up from a single `REPEATABLE READ` MVCC snapshot. 42 tables restored in topological parent-first upsert + reverse child-first prune; `audit_logs` backed up for forensics and preserved append-only on restore. |
| `IDENTITY_ACCESS` (`users`, `user_rt_memberships`, `refresh_tokens`, `user_devices`, `resident_password_reset_codes`) | 5 | Global `users` password hashes are **NEVER** exported or mutated. Manifest records referenced `user_ids` and verifies existence pre-restore. Ephemeral auth tokens/reset codes are excluded. |
| `SHARED_GLOBAL` (`communities`, `rts`, `permission_types`, `position_permissions`) | 4 | Read-only global configuration; target RT anchor verified pre-restore; never modified by RT restore. |
| `RW_OWNED` (`rws`, `rw_fund_locations`, `rw_fund_transfers`, `rw_location_balance_changes`, `rw_opening_balances`, `rw_transactions`, `user_rw_memberships`, `user_rw_membership_history`) | 8 | Excluded from RT isolated restore (covered by System Backup). Pre-restore explicitly validates no `rw_transactions` row references RT `payments`, `financial_categories`, or `fund_locations` that would be pruned. |
| `SYSTEM_OPERATIONAL` (migrations, backup catalogs, archive jobs, restore journals, retention configs, storage registry) | 22 | Excluded from RT restore; `storage_objects` and `storage_object_references` are read to discover tenant objects and flag cross-RT **shared objects** (`is_shared: true`). |

---

## 3. Independent Tenant Restore Strategy (16 Stages)

1. Server-side RBAC check (active `jabatan='ketua'` membership in `user_rt_memberships` for Ketua RT; explicit `rt_id` for SuperAdmin).
2. Backup ID & tenant ownership validation (`backup.RTID == targetRTID`).
3. Manifest download, FormatVersion `2.0` check, and HMAC-SHA256 verification.
4. Byte-for-byte SHA-256 verification of all table and object artifacts against `checksums.json`.
5. Schema compatibility check (`manifest.DBSchemaVersion <= currentDBSchemaVersion`).
6. Dependency validation: target RT exists, all referenced `user_ids` exist in `users`, and zero `rw_transactions` cross-reference conflicts.
7. Shared object protection: objects flagged `is_shared: true` are never overwritten or deleted.
8. Object availability verification in `social-finance-backups`.
9. Restore Journal created (`tenant_restore_journals`, per-RT unique active index + per-RT PostgreSQL advisory lock so other RTs are never blocked).
10. Staging dataset parsed from gzipped JSONL.
11. Staging validation: row counts match manifest AND hard anti-cross-tenant guard rejects any row whose `rt_id != targetRTID`.
12. Single `SERIALIZABLE` PostgreSQL transaction: forward topological `UPSERT` (`json_populate_record`) followed by reverse topological `DELETE` scoped strictly to `targetRTID` rows absent from snapshot.
13. Non-shared RustFS object restoration with SHA-256 verification.
14. Post-restore object checksum verification.
15. Restore Journal marked `completed`; `tenant_backups.status` updated to `restored`.
16. Audit event logged in `backup_activity_logs` with actor, role, `rt_id`, `backup_id`, and `correlation_id`.

---

## 4. Operational Runbooks

### A. Backup One RT
- **Ketua RT:** Open **Backup Explorer -> Backup RT**, click **Buat Backup Sekarang**. `backup-worker` executes the consistent snapshot, uploads artifacts under `tenants/{rt_id}/{backup_id}/`, and runs post-upload readback verification.
- **SuperAdmin:** Open **Backup Explorer -> Tenant Backup (RT)**, select target RT from dropdown, click **Buat Backup RT**.

### B. Restore One RT
1. Select a `completed` / `verified` backup for the target RT.
2. Click **Restore**, review Target RT, Backup ID, snapshot timestamp, size, and integrity warning, then confirm explicitly (`confirm: true`).
3. Monitor the **Riwayat Restore RT** journal table (`validating -> staging -> db_committing -> objects_restoring -> verifying -> completed`).
4. Verify RT002 and other RTs remain completely unaffected.

### C. Backup & Restore Full System (Disaster Recovery)
- **System Backup (SuperAdmin only):** Open **Backup Explorer -> System Backup**, click **Buat Backup Sekarang**. `backup-worker` executes `pg_dump` + `rustfs-active.tar.gz` + `rustfs-archive.tar.gz` + `manifest.json` + post-upload readback verification.
- **System Restore (SuperAdmin only):** Run Recovery Preflight in **System Backup**, enter Maintenance Mode, take a Pre-Recovery Safety Snapshot, and execute the generated `backup-worker --restore-backup=...` CLI against dedicated empty recovery targets (see `docs/backup-system.md` Section 8).

### D. Crash Recovery for Interrupted Tenant Restore
On `backup-worker` startup, `ReconcileTenantRestoresOnStartup` inspects interrupted journals:
- Stuck in `pending`, `validating`, or `staging` (before DB commit): automatically marked `rolled_back` — zero tenant data was modified.
- Stuck in `db_committing`, `objects_restoring`, or `verifying` (at/after DB commit): marked `needs_recovery`. Operators can invoke `POST /api/v1/backup/tenants/restores/{journalId}/retry` (or click **Retry / Recover** in Web/Mobile Backup Explorer) to execute `ResumeOrRetryTenantRestore`, which resumes private object restoration and post-restore checksum verification idempotently **without re-pruning the already-committed database**.

### G. Web & Mobile UI Coverage
- **Web (`frontend/src/features/backup/TenantBackupTab.tsx`):** Full Tenant Backup & Restore tab alongside System Backup, with loading/empty/error states, RT target dropdown (SuperAdmin only), explicit restore confirmation modal, and recovery retry action.
- **Flutter Mobile (`mobile/lib/features/backup/presentation/screens/backup_screen.dart`):** Dedicated `Backup RT` (Ketua RT) / `Tenant Backup` (SuperAdmin) tab wired to `BackupApiClient`, enforcing the same RBAC boundaries and confirmation dialogs.

### E. Verify Backup Integrity
- Click **Verifikasi** in Backup Explorer (or `POST /api/v1/backup/system/{id}/verify` / `POST /api/v1/backup/tenants/{id}/verify`).
- When called through `backend` (`sf-api`, which has zero access to `social-finance-backups`), the API records `verify_requested_at = now()` without mutating backup status, and `backup-worker` (`sf-backup`) performs byte-for-byte SHA-256 + HMAC verification on the next poll cycle.

### F. Shared Data & Global Identity Boundaries
- Global `users` accounts, `rws` / `rw_*` financial ledgers, `permission_types`, `position_permissions`, and cross-RT shared RustFS objects are **never mutated or deleted** by an isolated RT restore.
- If an RT restore requires deleting a `payment`, `financial_category`, or `fund_location` still referenced by `rw_transactions`, restore aborts fail-closed with an explicit conflict message; use full System Recovery for coordinated RW+RT rollback.
