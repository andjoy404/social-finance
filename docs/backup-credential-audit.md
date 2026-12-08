# Backup credential isolation audit

**Status: NOT VERIFIED.** This is an operator procedure; no production database,
RustFS account, policy, bucket, grant, or credential was accessed or changed.
Exact target-name validation does not limit the privileges held by a credential.

## PostgreSQL read-only inventory

Run the catalog-only script against the approved production database using a
read-only audit identity. Supply the actual role names as psql variables; do not
put passwords in command arguments or report output:

```sh
psql "$AUDIT_DSN" \
  -v api_role="$API_ROLE" \
  -v worker_role="$BACKUP_WORKER_ROLE" \
  -v recovery_role="$RECOVERY_ROLE" \
  -X -v ON_ERROR_STOP=1 \
  -f backend/scripts/audit-backup-privileges.sql
```

The script reads `pg_roles`, `pg_database`, `pg_namespace`, `pg_class`, and
effective privilege functions. It does not read password hashes or alter
database state. Store the output in the operator's approved evidence location;
redact hostnames and role names before sharing externally.

## Expected and forbidden privileges

| Identity | Expected | Forbidden |
|---|---|---|
| API application | `CONNECT` to the application DB; only the schema/table DML and sequence access required by API handlers; no ownership of shared tables | `SUPERUSER`, `CREATEDB`, `CREATEROLE`, `REPLICATION`, `BYPASSRLS`, DDL, `TRUNCATE`, backup-target access, or recovery-target access |
| Backup worker/source | Read access required to dump the source DB and read active/archive objects; narrowly scoped writes for backup job metadata and the backup destination | Superuser/role/database administration, source-table writes unrelated to job metadata, recovery-target writes, or broad bucket delete |
| Recovery target | `CONNECT`/`CREATE` only on the dedicated restore database; object writes only to the two dedicated restore buckets | Access to the live application DB, backup source objects, unrelated buckets, database/role administration, or permissions to drop/alter other databases |
| Audit operator | Catalog visibility sufficient to run the inventory | Any write grant, credential rotation, policy attachment, or production mutation |

Treat table ownership, inherited role memberships, `PUBLIC` grants, default
privileges, and grants on future objects as effective access. Review every row
from the SQL output; any privilege beyond the expected identity boundary is a
failure requiring operator remediation and a fresh audit.

## Read-only RustFS inspection

Use an already configured, approved administrative `mc` alias. Do not run
`alias set` against production during this review and do not provide access or
secret keys on the command line. The following are inspection-only operations:

```sh
mc admin user info ALIAS USER
mc admin policy entities ALIAS --user USER
mc admin policy info ALIAS POLICY
mc anonymous get ALIAS/BUCKET
mc ls --recursive ALIAS/BUCKET
```

If the deployed RustFS version exposes bucket-policy inspection through a
different read-only command/API, use its documented GET operation and capture
the unmodified policy JSON. Do not use policy/user attach, detach, add, remove,
or set operations during this audit.

Inspect effective policy and group inheritance for each API, worker/source,
and recovery identity. Confirm public/anonymous access is disabled. Compare
object actions and resource ARNs against the matrix below; bucket naming alone
is not evidence of access isolation.

| Identity | Expected object access |
|---|---|
| API | Live active bucket operations used by the API; no backup-destination or recovery-target access unless an endpoint demonstrably requires it |
| Backup worker/source | Read/list active and archive source buckets; write/list/read only the system-backup destination; delete only exact incomplete backup prefixes if reconciliation requires it |
| Recovery target | Read/list verified backup objects only if needed by the recovery workflow; write/list to the exact dedicated active/archive recovery buckets; no live-bucket write |

Forbidden: wildcard resource access, anonymous access, access to unrelated
tenant/application buckets, recovery write access from the API identity, live
bucket write access from the recovery-only identity, and unrestricted object
delete. Record the effective user policy, attached group policies, bucket
policies, anonymous policy result, and a redacted `mc admin user info` output.

## Evidence required to close this blocker

The operator must provide:

1. Timestamp, environment identifier, audit identity, and confirmation the
   commands were read-only.
2. PostgreSQL role flags, database/schema/table/sequence privilege output,
   effective membership, ownership, `PUBLIC`, and default-privilege review.
3. RustFS effective user/group policies, bucket policies, anonymous-access
   results, and bucket-to-identity mapping.
4. A completed expected/forbidden comparison for API, worker/source, and
   recovery identities, including proof that credentials are distinct.
5. Evidence that no production grants, policies, buckets, or credentials were
   changed as part of collection.

Until that evidence is independently reviewed, credential isolation remains
**NOT VERIFIED** and Integrated Regression Audit is not ready.

## Repository Compose findings and remediation status

The prior Compose configuration gave the API and backup worker the same RustFS
identity configured as the root credentials and used the mutable
`rustfs/rustfs:latest` image tag. The repository has since been changed to:

1. Require separate root (`RUSTFS_ROOT_*`), API (`RUSTFS_API_*`), and worker
   (`RUSTFS_BACKUP_*`) environment credentials and pin RustFS to the immutable
   digest (`rustfs/rustfs@sha256:ed9210d6411d77ffceb70d94b964a3cb7d225983368bc25bebe01e995293dcc2`).
2. Restrict root credentials in Compose to `rustfs` and the one-shot
   `rustfs-init` service, which now idempotently provisions the non-root
   `sf-api` (`sf-api-policy`) and `sf-backup` (`sf-backup-policy`) IAM users,
   syncs credentials from `.env`, initializes the three buckets, and verifies
   bucket/admin access isolation before `backend` or `backup-worker` can start.
3. Move `backend-test` into `docker-compose.test.yml` so normal `docker compose`
   operations on `docker-compose.yml` do not require `TEST_*` variables while
   keeping `backend-test` isolated with dedicated `TEST_*` identities.

`make test-rustfs-credentials` verifies Compose wiring across both
`docker-compose.yml` and `docker-compose.test.yml` with synthetic credentials
and rejects root-key reuse and shared API/worker identities. Disposable RustFS
integration tests (`backend/internal/storage/rustfs_iam_test.go`) verify
idempotent provisioning, policy updates, credential rotation, allowed bucket
operations, and cross-bucket/admin denial against an ephemeral RustFS container.

This remediation applies to the repository Compose configuration and disposable
test verification, **not proof** of production deployment policy or image
provenance. No production resources were inspected or changed. Before readiness,
the operator must provide evidence that production uses distinct non-root API,
backup, and recovery identities with least-privilege effective policies; confirm
no public or anonymous bucket access; and identify the deployed RustFS image by
an approved immutable version/digest. Do not resolve this by attaching policies,
rotating keys, or changing production configuration as part of this audit.
