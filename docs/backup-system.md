# Social Finance — Backup, File Archive, Retention & System Recovery Guide

## 1. Architecture Overview

The Backup & Storage Management module follows Social Finance's **modular monolith** architecture (`backend/internal/storage/` and `backend/internal/backup/`):

- **HTTP API (`backend`):** Serves `/api/v1/backup/*`, runs centralized image optimization on all 12 media upload paths, enforces `410 Gone (file_archived)` on active serving endpoints for archived files, and proxies authenticated Read-Only archive previews/downloads and chunked backup imports.
- **Dedicated Worker (`backup-worker`):** Runs the exact same Go binary in `--backup-worker` mode inside `backend/Dockerfile.worker` (`alpine:3.20` + `postgresql16-client`), isolated with `0.75 CPU / 768M RAM` limits and Docker log rotation (`10m × 3`).
- **RustFS Multi-Bucket Layout & IAM Separation (Private):**
  - Active bucket: `RUSTFS_BUCKET` (default `social-finance-payment-proofs` — backward-compatible with existing data).
  - Permanent archive bucket: `RUSTFS_ARCHIVE_BUCKET` (default `social-finance-archive`, no auto-delete).
  - System backup bucket: `RUSTFS_BACKUP_BUCKET` (default `social-finance-backups`).
  - **Automated Least-Privilege IAM (`rustfs-init`):** `rustfs-init` runs once after `rustfs` is healthy (using `RUSTFS_ROOT_*` exclusively) and idempotently provisions two non-root IAM users and policies before `backend` or `backup-worker` start:
    - `sf-api` (`sf-api-policy`): Active bucket (`ListBucket`, `GetBucketLocation`, `GetObject`, `PutObject`, `DeleteObject`, `AbortMultipartUpload`, `ListMultipartUploadParts`); Archive bucket read-only (`ListBucket`, `GetBucketLocation`, `GetObject`); **NO** backup bucket access; **NO** Admin/IAM access.
    - `sf-backup` (`sf-backup-policy`): Active bucket (`ListBucket`, `GetBucketLocation`, `GetObject`, `DeleteObject` for verified post-archive cleanup, **NO** `PutObject`); Archive bucket (`ListBucket`, `GetBucketLocation`, `GetObject`, `PutObject`, `AbortMultipartUpload`, `ListMultipartUploadParts`, **NO** `DeleteObject`); Backup bucket (`ListBucket`, `GetBucketLocation`, `ListBucketMultipartUploads`, `GetObject`, `PutObject`, `DeleteObject`, `AbortMultipartUpload`, `ListMultipartUploadParts`); **NO** Admin/IAM access.
  - **Credential Rotation:** Update `RUSTFS_API_SECRET_KEY` and/or `RUSTFS_BACKUP_SECRET_KEY` in `.env`, re-run `rustfs-init` (which idempotently syncs secrets and verifies isolation), and recreate `backend` / `backup-worker`.
- **Fail-Fast Storage Initialization:** In non-test environments (`APP_ENV != "test"`), startup fails fast if RustFS client initialization fails (and pings RustFS in `production`). `/health` verifies both PostgreSQL and RustFS connectivity.

## 2. Database Schema (Additive Migrations `097`–`101`)

All 15 tables are strictly additive; existing financial ledgers (`payments`, `transactions`, `rw_transactions`) are never deleted or mutated during archiving.

- **Migration `097` (`storage_objects_and_references`):** `storage_objects`, `storage_object_references`, `storage_deferred_deletes`.
- **Migration `098` (`file_archive_and_retention`):** `storage_retention_configs` (default 365 days, 24h, 02:00 WIB, batch 100), `file_archives`, `archive_jobs`, `archive_job_items`, `archive_restore_sessions`, `archive_restore_items`.
- **Migration `099` (`system_backup_and_imports`):** `system_backup_configs` (default 10 backup sets, 20 GB cap, 80% warning, 8 GB min free disk, `auto_prune_enabled = false`), `system_backups`, `system_backup_components`, `backup_import_sessions`, `system_recovery_plans`, `backup_activity_logs`.
- **Migration `100` (`backup_permissions`):** Seeds `backup.*` permission codes in `permission_types` and grants ONLY RT-scoped `backup.overview.read`, `backup.archive.read`, `backup.archive.restore`, `backup.activity.read` to `ketua`.
- **Migration `101` (`backup_code_partial_uniqueness`):** Enforces unique backup codes and idempotency keys among non-deleted catalog rows, so a deleted backup code can be imported again safely.

## 3. Image Optimization Coverage

Centralized in `backend/internal/storage/optimizer.go` and applied across all 12 media upload routes:

| Category | Max Dimensions | Thumbnail | Output Format |
|---|---|---|---|
| Profile / Avatar (`profile`) | 800×800 | 400×400 (alpha-preserving) | JPEG q82 (opaque) / PNG (alpha) |
| Announcement / Activity / Banner | 1600×1600 | — | JPEG q82 / PNG (alpha) |
| Payment Proof & RW KAS Proof | 1600×1600 | — | JPEG q85 / PNG (alpha) |
| Patrol / Paket / Guest Book / Notification / Waste Truck | 1280×1280 | — | JPEG q80 / PNG (alpha) |

Guarantees: preserves aspect ratio, never upscales, accepts WebP input, strips EXIF/GPS metadata, validates magic bytes + 4096px / 12MP bomb caps, bounds concurrency via semaphore (`2`), computes SHA-256 checksum, does NOT store raw original bytes, and explicitly rejects non-images (PDF, XLSX, CSV).

## 4. Archive State Machine & Scheduler

Implemented in `backend/internal/backup/archive_worker.go` and `worker.go`:
- **State Machine:** `pending → copied → verified → metadata_recorded → active_deleted`.
- **Safety Invariant:** Active objects are deleted ONLY after archive copy succeeds, size + SHA-256 match on readback, and `file_archives` + `storage_objects.storage_tier='archived'` commit atomically.
- **Exemption & Multi-Reference Protection:** Objects with active `storage_object_references`, active resident profiles, active templates/banners, permanent/active announcements, ongoing/draft activities, pending payments, draft RW transactions, or held packages (`dititipkan`) are excluded.
- **Concurrency & Crash Recovery:** Protected by PostgreSQL advisory lock (`91420261`) + partial unique index `uniq_archive_jobs_single_running`. Startup reconciles stuck `running` jobs and reverts unrecorded `archiving` items to `active`.

## 5. System Backup Consistency & Capacity Management

Implemented in `backend/internal/backup/system_backup_service.go` and `capacity_service.go`:
- **Coordinated Snapshot Protocol:** Acquires advisory lock (`91420262`) and marks backup `running`, pausing Archive Worker and redirecting active S3 `RemoveObject` calls to `storage_deferred_deletes` while `pg_dump --format=custom --compress=6` captures MVCC snapshot `T0`, followed by streaming `rustfs-active.tar.gz`, `rustfs-archive.tar.gz`, `objects-index.json.gz`, `db-summary.json`, signed `manifest.json` (HMAC-SHA256), and `manifest.sha256`. Deferred deletes flush automatically on completion.
- **Documented Consistency Boundary:** Concurrent uploads arriving after `T0` during the storage snapshot window may be included as harmless extra objects in the RustFS tar; no DB-referenced object at `T0` can be missing.
- **Capacity Guard:** Enforces `max_backup_sets` (counting `generated` backups; `imported` backups count ONLY toward `max_backup_storage_gb`), `warning_threshold_percent` (80%), and `min_free_disk_gb` (8 GB). `auto_prune_enabled` is locked to `false`. Reaching limits blocks new backups (`409 backup_capacity_full`) and alerts SuperAdmins via `notification_logs` + UI popup modal.
- **Signing Key:** `BACKUP_SIGNING_KEY` must be an independent random secret of at least 32 bytes. System backup creation and recovery fail closed when it is missing or too short; `JWT_SECRET` is never used as a fallback.

## 6. Import for Browsing (Tier 1)

Implemented in `backend/internal/backup/import_service.go`:
- Resumable `5 MB` chunked upload via `/api/v1/backup/system/imports/sessions/*` piped directly into RustFS S3 Multipart staging (`imports-staging/{id}/bundle.sfbkp.tar`) — safe behind Nginx `client_max_body_size 10M` and VPS 4 GB RAM.
- Strict untrusted TAR validator rejects path traversal (`..`, leading `/`), symlinks/hardlinks, unknown entries, decompression bombs, invalid `PGDMP` headers, and SHA-256 mismatches.
- Imports with `hmac_status` of `unsigned` or `key_rotated` remain available for Tier 1 browsing, but are not eligible for System Recovery; preflight and the recovery CLI require `hmac_status = verified`.
- **Never executes SQL** or alters production DB/storage. Preserves `original_backup_at` separately from `imported_at` with `source='imported'`. Detects duplicate Backup IDs without overwriting (`skip` or `import_as_new_copy`).
- **Tier 2 Isolated Read-Only DB Inspector** remains deferred until Tier 1 is verified in production.

## 7. RBAC Matrix

Enforced server-side via `auth.RequireStrictPermission` (rejects role-only users with empty `jabatan`) and `auth.RequireSystemRole(super_admin)`:
- **Ketua RT (`jabatan = 'ketua'`):** Overview (RT scope), Retention config (read-only), Archive Storage (RT scope), File Archive Explorer & Read-Only Restore (strictly `owner_scope='rt' AND rt_id=jwt.rt_id` + `session.requested_by == jwt.sub`), Activity Log (RT scope).
- **SuperAdmin:** Tenant archive access constrained by `ScopingConfig` (`SCOPED_RT_IDS`/`SCOPED_RW_IDS`); global Retention, System Backup, Import, and Recovery routes additionally require the configured scope to cover all tenants.
- **Wakil Ketua RT & Ketua RW:** NOT auto-granted access.

## 8. System Recovery Runbook (Maintenance Mode CLI)

1. SuperAdmin calls `POST /api/v1/backup/system/recovery/preflight` (or clicks **Jalankan Recovery Preflight** in System Backup Detail).
2. Backend re-verifies SHA-256 integrity of all components, requires a verified manifest HMAC, validates schema compatibility and disk headroom, and returns a single-use 10-minute confirm token separately from the CLI command. The token is hashed at rest and is never embedded in the command. Backups with unsigned or key-rotated HMAC status fail preflight.
3. Operator enables Maintenance Mode (stops API/worker writes) and takes a mandatory Pre-Recovery Safety Snapshot.
4. Operator runs the generated CLI command against the exact dedicated targets configured by `RECOVERY_TARGET_DB_NAME`, `RECOVERY_TARGET_ACTIVE_BUCKET`, and `RECOVERY_TARGET_ARCHIVE_BUCKET`. The target database and both target buckets must exist and be empty at preflight and immediately before restore; target names must differ from every configured live database/storage bucket. Recovery remains disabled when targets or the separate recovery credentials are missing. `RECOVERY_DB_*` must identify a dedicated database role and target endpoint; `RECOVERY_RUSTFS_*` must identify a separate object-store identity authorized only for the pre-provisioned recovery buckets. Live DB/RustFS credentials are used to read the plan and source backup, never for target writes. Production startup rejects missing or reused recovery credentials. The worker invocation explicitly selects the `server` entrypoint, and the operator enters the confirm token at the stdin prompt:
   ```bash
   docker compose run --rm --entrypoint server backup-worker \
     --restore-backup=<BACKUP_CODE> \
     --recovery-plan-id=<PLAN_ID> \
     --recovery-actor-id=<ACTOR_ID> \
     --confirm-token-stdin \
     --target-db=<TARGET_DB> \
     --target-active-bucket=<ACTIVE_BUCKET> \
     --target-archive-bucket=<ARCHIVE_BUCKET>
   ```
5. The configured database and buckets must be provisioned exclusively for recovery and kept free of application traffic. Provision and verify least-privilege grants out of band: the recovery DB identity must not have access to the live database, and the recovery RustFS identity must not write/delete in active, archive, or backup buckets. Automated configuration checks cannot prove deployed grants. The restore fails closed if the target database or buckets cannot be verified as empty, uses the dedicated recovery DB credentials for `pg_restore`, and does not issue a `--clean` operation. Verify database health, ledger consistency, and RustFS object integrity before lifting Maintenance Mode. If verification fails, roll back to the Pre-Recovery Safety Snapshot.

The optional `backend-test` Compose profile lives in `docker-compose.test.yml` (so normal `docker compose build` / `docker compose up` on `docker-compose.yml` never requires `TEST_*` variables). It deliberately does not inherit live or recovery secrets and requires `TEST_DB_*`, `TEST_JWT_SECRET`, and `TEST_RUSTFS_*` values when invoked via `docker compose -f docker-compose.yml -f docker-compose.test.yml --profile test ...`.

Down migrations 097–099 are guarded: they refuse to remove storage, archive, backup, import, recovery, or activity records once those records exist. Rollback is only available while the module has no persisted operational data; do not remove the guards or run a destructive alternative without an independently verified snapshot and explicit operator approval.

## 9. Operational Limitations & Pre-Deployment Blockers

- **Same-Host Risk:** `postgres_data` and `rustfs_data` currently share one VPS disk. Same-host backups are NOT off-site disaster recovery; SuperAdmins must download backups periodically until off-site encrypted S3/R2/B2 replication is approved.
- **Pre-Deployment VPS Checks Required:**
  1. Pin exact production `rustfs/rustfs` image tag and check Versioning/Object Lock support.
  2. Audit host reverse proxy for `rfapi.urena0216.id` so `social-finance-payment-proofs`, `social-finance-archive`, and `social-finance-backups` are never publicly exposed.
  3. Verify actual free disk space on the 60 GB VPS before running initial `--backfill-storage-metadata` and first System Backup.
  4. Run `docker compose run --rm migrate up` and `docker compose run --rm backend /tmp/build/api --init-storage` during deployment window.
