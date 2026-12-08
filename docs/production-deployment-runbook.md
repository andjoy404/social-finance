# Social Finance Urena — Production Deployment & Operations Runbook

> **Scope**: Backend API (`sf-api`), Backup Worker (`sf-backup`), Frontend (Nginx/Vite), Migration Runner, PostgreSQL 16, RustFS (S3-compatible object storage).  
> **Manifest**: [`docker-compose.yml`](../docker-compose.yml) (single unified manifest for Social Finance Urena)  
> **Safety Principle**: Operational PostgreSQL tables and Active Bucket (`social-finance-payment-proofs`) are strictly protected. Historical Restore, Archive, Retention, Backup Explorer, and Universal Search NEVER mutate operational data.

---

## 1. Pre-Deployment Inventory

Before starting any deployment window:
1. Confirm target commit hash and release tag on branch `urena`.
2. Verify all required production artifacts exist:
   - `docker-compose.yml`
   - `backend/Dockerfile`, `backend/Dockerfile.worker`, `backend/Dockerfile.migrate`
   - `frontend/Dockerfile`
   - `backend/migrations/107_historical_backup_explorer.up.sql`
   - `backend/migrations/108_reconcile_backup_and_explorer_schema.up.sql`
3. Confirm sufficient disk headroom on PostgreSQL host volume (`postgres_data`), RustFS volume (`rustfs_data`), and off-host backup destination (>= 2x current DB + storage footprint).
4. Record currently running container image tags for immediate rollback if needed:
   ```bash
   docker compose -f docker-compose.yml images
   ```

---

## 2. Off-Host PostgreSQL Backup

Take a verified full custom-format dump BEFORE running any migration:
```bash
TIMESTAMP=$(date +%Y%m%d-%H%M%S)
docker compose -f docker-compose.yml exec -T postgres \
  pg_dump -Fc -U "$DB_USER" "$DB_NAME" > "/backups/offhost/sf-prod-${TIMESTAMP}.dump"
sha256sum "/backups/offhost/sf-prod-${TIMESTAMP}.dump" > "/backups/offhost/sf-prod-${TIMESTAMP}.dump.sha256"
```

---

## 3. RustFS Storage / Volume Backup

Mirror/snapshot the RustFS volume (`rustfs_data`) or sync buckets to an independent off-host location before deployment (strictly read-only from production):
```bash
docker run --rm -v rustfs_data:/source:ro -v /backups/offhost:/backup alpine \
  tar czf "/backup/sf-rustfs-${TIMESTAMP}.tar.gz" -C /source .
sha256sum "/backups/offhost/sf-rustfs-${TIMESTAMP}.tar.gz" > "/backups/offhost/sf-rustfs-${TIMESTAMP}.tar.gz.sha256"
```

---

## 4. Validate Backup & Restoreability

Verify checksums and dump archive integrity before proceeding:
```bash
sha256sum -c "/backups/offhost/sf-prod-${TIMESTAMP}.dump.sha256"
pg_restore --list "/backups/offhost/sf-prod-${TIMESTAMP}.dump" | head -n 30
tar tzf "/backups/offhost/sf-rustfs-${TIMESTAMP}.tar.gz" >/dev/null && echo "RUSTFS_TAR_OK"
```

---

## 5. Production Environment Variables

Populate `.env` on the production server (never commit `.env` to Git; use `chmod 600 .env`). Mandatory variables validated fail-closed on startup (`APP_ENV=production`):
- `APP_ENV=production`, `APP_VERSION=<release-tag>`
- `DB_NAME`, `DB_USER` (non-default, NOT `social_finance`), `DB_PASSWORD` (strong secret), `DB_SSLMODE=prefer`
- `JWT_SECRET` (min 32 random chars, non-default)
- `BACKUP_SIGNING_KEY` (min 32 random chars, independent from `JWT_SECRET`; generate via `openssl rand -hex 32`)
- `RUSTFS_ROOT_ACCESS_KEY`, `RUSTFS_ROOT_SECRET_KEY` (used ONLY by `rustfs` and one-shot `rustfs-init`)
- `RUSTFS_API_ACCESS_KEY=sf-api`, `RUSTFS_API_SECRET_KEY` (independent strong secret)
- `RUSTFS_BACKUP_ACCESS_KEY=sf-backup`, `RUSTFS_BACKUP_SECRET_KEY` (independent strong secret)
- `RUSTFS_BUCKET=social-finance-payment-proofs`, `RUSTFS_ARCHIVE_BUCKET=social-finance-archive`, `RUSTFS_BACKUP_BUCKET=social-finance-backups`
- `RECOVERY_DB_*`, `RECOVERY_RUSTFS_*`, `RECOVERY_TARGET_*` (dedicated, isolated recovery targets & credentials)
- `FCM_CREDENTIALS_FILE`, `FCM_PROJECT_ID`, `PUBLIC_BASE_URL` (HTTPS), `SCOPED_RT_IDS`
- `BACKEND_BIND_IP=127.0.0.1` & `FRONTEND_BIND_IP=127.0.0.1` (keep loopback default behind Nginx/Caddy in production; set `0.0.0.0` only for local LAN access)

Validate rendered configuration and security policy before building:
```bash
docker compose -f docker-compose.yml config --quiet
python3 backend/scripts/check-rustfs-compose.py
```

---

## 6. IAM Policy Provisioning

Build production images and run `rustfs-init` (one-shot, idempotent) to enforce least-privilege policies (`sf-api-policy` and `sf-backup-policy`, removing `s3:DeleteObject` from `sf-backup` on Active Bucket):
```bash
docker compose -f docker-compose.yml --profile migrate build backend backup-worker migrate frontend
docker compose -f docker-compose.yml run --rm rustfs-init
```
Expected log line: `rustfs IAM provisioning and bucket initialization verified`.

---

## 7. IAM Negative Permission Probe

Verify both identities enforce strict boundaries (must fail with `403 AccessDenied` on prohibited operations):
- `sf-api`: `PutObject` on `social-finance-backups` -> **DENIED**; `PutObject` on `social-finance-archive` -> **DENIED**; `GetObject` on `social-finance-archive` -> **ALLOWED**.
- `sf-backup`: `PutObject` on `social-finance-payment-proofs` -> **DENIED**; `DeleteObject` on `social-finance-payment-proofs` -> **DENIED**; `DeleteObject` on `social-finance-archive` -> **DENIED**; `GetObject` on `social-finance-payment-proofs` -> **ALLOWED**; `PutObject` on `social-finance-archive/explorer/...` -> **ALLOWED**.

---

## 8. Migration 107–108 & Migration Order

Migrations execute sequentially (`001` through `108`). Key backup/storage migrations:
- `097`–`103`: Storage registry (`storage_objects`), archive jobs (`archive_jobs`), system backup (`system_backups`), permissions, tenant backup (`tenant_backups`) & restore journals (`tenant_restore_journals`).
- `107_historical_backup_explorer.up.sql`: 100% additive (`CREATE TABLE IF NOT EXISTS historical_explorer_snapshots`, `historical_explorer_objects`, guarded additive `ALTER TABLE` blocks).
- `108_reconcile_backup_and_explorer_schema.up.sql`: 100% additive & idempotent reconciliation of `097`–`103` and `107`. Guarantees that production databases previously upgraded to `version = 106` (before `097`–`103` were added) receive every backup/archive/explorer table, column, index, constraint, and RBAC permission without touching any operational data.

---

## 9. Controlled Migration Execution (Mandatory Gate Before App Startup)

Migrations NEVER run automatically on container restart. Execute the fail-fast sequential rollout so `backend` and `backup-worker` ONLY start after `migrate up` exits `0`:
```bash
set -euo pipefail
docker compose -f docker-compose.yml --profile migrate build migrate backend backup-worker frontend
docker compose -f docker-compose.yml up -d postgres rustfs
# Wait until postgres and rustfs are healthy, then apply migrations (fail-closed):
docker compose -f docker-compose.yml --profile migrate run --rm migrate up
```
> **Note if production previously hit `dirty = true` at version `107`**:
> First run the read-only verification SQL below. If `schema_migrations` shows `version = 107, dirty = true` (caused by `107` running before `108` existed on a `v106` DB), clear only the failed `107` mark and re-run `up`:
> ```bash
> docker compose -f docker-compose.yml --profile migrate run --rm migrate force 106
> docker compose -f docker-compose.yml --profile migrate run --rm migrate up
> ```

Verify applied version (`version = 108, dirty = false`) and required tables (strictly read-only):
```bash
docker compose -f docker-compose.yml exec -T postgres \
  psql -U "$DB_USER" -d "$DB_NAME" -c "
SELECT current_database() AS db, current_schema() AS schema, current_setting('search_path') AS search_path;
SELECT version, dirty FROM schema_migrations;
SELECT tbl, to_regclass(tbl) IS NOT NULL AS exists
FROM unnest(ARRAY[
  'storage_objects', 'archive_jobs', 'system_backups',
  'tenant_backups', 'tenant_restore_journals', 'historical_explorer_snapshots',
  'historical_explorer_objects'
]) AS tbl;
"
```

---

## 10. Backend Deployment

```bash
docker compose -f docker-compose.yml up -d backend
```

---

## 11. Backup Worker Deployment

```bash
docker compose -f docker-compose.yml up -d backup-worker
```

---

## 12. Frontend Deployment

```bash
docker compose -f docker-compose.yml up -d frontend
```

---

## 13. Healthcheck Verification

```bash
docker compose -f docker-compose.yml ps
docker compose -f docker-compose.yml exec -T backend wget -qO- http://127.0.0.1:8080/health
```
Confirm `postgres`, `rustfs`, `backend`, and `backup-worker` all report `(healthy)` (`backup-worker` verifies both PostgreSQL reachability and a fresh `/tmp/backup-worker.heartbeat` written by its active polling loop).

---

## 14. Read-Only Smoke Test

1. Login as **Ketua RT** and **SuperAdmin** via HTTPS web UI.
2. Open **Backup → Backup RT**: verify backup list & restore history load without errors.
3. Verify operational balances/transactions on **KAS** and **IURAN** pages match pre-deployment totals.
4. **Legacy Forensic Check (if `needs_recovery` journals exist on production)**:
   Run strictly read-only SQL before any user clicks `Lanjutkan Indeks Historis`:
   ```sql
   BEGIN READ ONLY;
   SELECT id, backup_code, rt_id, status, integrity_status, total_size_bytes, object_count, created_at
   FROM tenant_backups WHERE backup_code = 'sf-rtbkp-20261208-052506-7aae33';

   SELECT id, tenant_backup_id, rt_id, phase, status, objects_restored, error_message, started_at, finished_at
   FROM tenant_restore_journals WHERE status = 'needs_recovery' ORDER BY created_at DESC;

   SELECT action, entity_type, entity_id, created_at
   FROM audit_logs WHERE rt_id = '43d1ed42-d982-4299-9b29-30080591fcf9'
     AND created_at >= '2026-12-08 12:20:00+07' ORDER BY created_at;
   COMMIT;
   ```

---

## 15. Backup Explorer Verification

1. Open **Backup → Backup Explorer**.
2. Select a verified snapshot and verify:
   - Ringkasan Snapshot displays Backup ID, Scope, Waktu Snapshot, Status, Jumlah Modul, Jumlah File, Ukuran, Terakhir Diindeks.
   - Ringkasan Keuangan displays Saldo Historis, Total Pemasukan, Total Pengeluaran with explicit disclaimer (`bukan saldo operasional saat ini`), or `Saldo Historis Belum Dapat Diverifikasi` for System Backups.
   - `KAS Masuk`, `KAS Keluar`, `Pembayaran Iuran`, and `Tagihan Iuran` are separated cleanly with genuine `PAY-...` / `KAS-...` reference numbers (and `Tidak tersedia pada data historis` when absent).
   - Preview/Download of historical files works from Archive Bucket (read-only).

---

## 16. Universal Search Verification

1. On any Backup Explorer module tab, type a `PAY-...` or `KAS-...` reference, payer name, amount, or status (`lunas`, `disetujui`) into the Universal Search bar.
2. Verify live filtering, result count, pagination, sorting, empty state + **Hapus Pencarian**, and confirm financial summary cards do NOT change during search.
3. Verify File Historis search matches filename, path, MIME type, and SHA-256 metadata.

---

## 17. 24-Hour Post-Deployment Monitoring

Monitor for 24 hours:
- `docker compose -f docker-compose.yml logs -f backend backup-worker` for unexpected `403 AccessDenied`, `409 Conflict`, or indexing failures.
- Scheduled daily `02:30 WIB` historical backup retention sweep logs (`tenant historical retention sweep completed` / `system historical retention sweep completed`).
- Disk usage on `postgres_data` and `rustfs_data`.

---

## 18. Application Rollback Procedure

> **CRITICAL ROLLBACK RULES:**
> - **DO NOT run `107.down.sql`** during an application rollback. Migration 107 is 100% additive and backward-compatible with the previous application version.
> - **DO NOT weaken IAM policies** (keep `sf-backup` strictly read-only on Active Bucket).
> - **DO NOT perform destructive database rollbacks.**

To roll back the application containers:
```bash
BACKEND_IMAGE=<previous-backend-tag> WORKER_IMAGE=<previous-worker-tag> FRONTEND_IMAGE=<previous-frontend-tag> \
  docker compose -f docker-compose.yml up -d --no-build backend backup-worker frontend
```

---

## 19. Recovery Procedure (Disaster Recovery)

Full-database disaster recovery is strictly isolated to dedicated `RECOVERY_TARGET_*` database and buckets (never live targets). Follow the `POST /api/v1/backup/system/recovery/preflight` workflow and execute the generated worker CLI command against the isolated recovery target only.

---

## 20. Procedure If Migration Fails

1. **STOP deployment immediately** — do NOT start the new `backend` or `backup-worker` containers.
2. Inspect `schema_migrations` (`SELECT version, dirty FROM schema_migrations;`) and the migration error log.
3. Because Migration 107 only creates new isolated tables (`IF NOT EXISTS`) and nullable columns (`ADD COLUMN IF NOT EXISTS`), operational tables remain unaffected.
4. Fix the root cause in a disposable environment, verify clean `up`, and only resume once verified. If the database entered an inconsistent state, restore from the pre-deployment off-host `pg_dump` created in Step 2 onto a clean target before cutover.
