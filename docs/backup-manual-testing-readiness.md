# Backup & Storage — Manual Testing Readiness

## Status and build identity

**Status: NOT READY FOR MANUAL TESTING.** This checklist is prepared for a later isolated test run; no manual functional testing was performed for this phase.

- Repository branch: `urena`
- Source HEAD: `6925a1968c76438ee78444cac990b12c8454ae27`
- Source tree: contains uncommitted changes; this is not a release artifact or deployment approval.
- Backend: `go build ./...` passed.
- Web: TypeScript/Vite production build passed.
- Backup worker: `docker compose build backup-worker` passed using dedicated placeholder test variables; built image tag is `social-finance-backup-worker`.
- No mobile files were changed in Phase 4. Prior Flutter results are retained in the integrated audit report and are not represented as a Phase 4 rerun.

## Test environment and accounts

Run only against a disposable environment provisioned specifically for testing. Do not use the running development stack, any production database/bucket, or production credentials. Create distinct tenants and accounts for:

- SuperAdmin with full `ScopingConfig` scope.
- SuperAdmin with a limited RT/RW scope.
- Ketua RT for RT-A and a separate Ketua RT for RT-B.
- Wakil Ketua / Ketua RW and Warga accounts without Backup permissions.

Use synthetic files and financial fixtures only. Prepare RT-A and RT-B, an eligible old archive file, an active/non-eligible file, an image, a backup bundle with verified checksums, and a deliberately invalid bundle. For recovery CLI tests, provision an empty disposable target database and two empty disposable target buckets with separate least-privilege recovery credentials. If those identities/resources are not provisioned and independently verified, skip actual restore and record it as an operator prerequisite.

## Manual scenarios

| Area | Preconditions and steps | Expected result |
|---|---|---|
| Backup navigation and authorization | Sign in as each role; open Backup URLs directly as well as through navigation. | Only permitted roles see/use their authorized pages. Direct API access is denied server-side; UI visibility is not the authorization boundary. |
| RT tenant isolation | As Ketua RT-A, browse archive tree, list, details, restore sessions and activity logs. Substitute RT-B IDs in requests. Repeat for scoped SuperAdmin. | RT-A cannot read or restore RT-B data. A scoped SuperAdmin sees only configured RT/RW scope; an empty/partial scope cannot access global operations. |
| Archive eligibility | In the disposable tenant, prepare old eligible and active/exempt files. Preview eligibility, run the archive job, inspect status and archive metadata. | Only eligible objects are archived. Active objects are removed only after archive verification and metadata persistence; ledger rows remain unchanged. |
| Archived file access and restore | Request an archived object through its ordinary active URL; create a read-only restore session and preview/download as the owner. Try another tenant and an unauthorized role. | Active endpoint reports `410 file_archived`; authorized owner can preview/download restored content; cross-tenant and unauthorized requests reveal no object data. |
| System backup | Queue a backup using the worker, inspect status/components, then run integrity verification and download from the UI/API. | Completion is reported only for a finalized backup. Manifest checksum, component checksums, root digest and HMAC verify; failed/incomplete jobs are not represented as verified. |
| Import/export | Upload a valid synthetic bundle in chunks, then exercise duplicate, malformed manifest, tampered checksum, duplicate TAR entry, unsafe path, oversized chunk and interrupted upload cases. | Valid import becomes browsable without executing SQL. Invalid data is rejected, quota is enforced, partial sessions can be aborted, and import conflicts follow the chosen resolution without replacing an existing backup. |
| Capacity and file limits | In disposable config, test set/storage limits, disk warning threshold, unavailable disk-stat path, and upload size boundaries. | Capacity is enforced fail-closed; the UI/API reports the limit/error and no backup/import is falsely accepted. |
| Recovery preflight | Use a verified backup and exact configured disposable target names. Try a live/duplicate target, non-empty DB/bucket, changed target, expired/replayed token and wrong actor. | Invalid targets fail before writes. The token is single-use, bound to actor/backup/targets, absent from persisted plaintext and command arguments, and supplied to CLI via stdin only. |
| Actual isolated restore | Only after the operator independently confirms target grants, maintenance procedure and disposable resources: run the generated CLI command against the dedicated targets. Compare database fixture rows and source/target object SHA-256 values. | Restore affects only the exact disposable targets; restored checksums match. Do not perform this scenario against production or shared development resources. |
| Error handling and audit history | Trigger an upload failure, worker error, rejected restore and successful test operation. Inspect API response and audit log as an authorized administrator. | Errors are explicit and do not expose credentials, tokens, full NIKs or unnecessary PII. Audit entries identify actor/action/outcome without secret values. |
| Ledger and data consistency | Before and after archive/backup/import, compare synthetic payment/transaction rows and calculated ledger totals. | Archive operations do not alter financial records or derived balances; backup/restore preserves source fixture data and ledger calculations. |

## Automated and disposable evidence

**Phase 4 automated checks that passed:** targeted Go tests for `internal/config`, `internal/storage`, `internal/backup` and `cmd/api`; `go test -race -count=1 -p 1 ./internal/backup`; `go vet ./...`; `go build ./...`; focused Backup/Sidebar web tests (48 passed) and notification-image tests (15 passed); changed-file ESLint; web production build; Docker Compose validation with isolated placeholder test credentials; and worker image build.

**Prior disposable evidence:** Phase 3B report records an actual disposable PostgreSQL/RustFS backup and CLI recovery drill with matching checksums, token replay/concurrency coverage and cleanup. It was not repeated in Phase 4. Unit-level failure injection is not equivalent to killing a process or container abruptly.

**Not proven / residual risks:** abrupt process loss during PostgreSQL/RustFS work, cross-component reconciliation after process loss, production DB/RustFS grants and policies, and production credential isolation. No deployed credentials or resources were inspected. Full `go test -p 1 ./...` failed in `internal/devseed`, `internal/household`, `internal/notification`, `internal/rt`, `internal/security`, and environment-gated `tests` because the test DB contents/expected baselines differ and the local test API at `localhost:8082` is unavailable. These failures remain unresolved; they are not claimed as pre-existing or waived.

The full frontend lint command also reports seven errors outside the changed Backup, Sidebar and notification-image files; changed files pass ESLint and the focused web tests/build pass. Manual testing has not occurred.

## Safe cleanup

After testing, delete only synthetic records and objects created by that test run, using the module's explicit test cleanup/expiry paths and the exact disposable tenant/buckets. Confirm target names and empty/non-empty status before deletion. Never use `make clean`, volume removal, broad database truncation, or bucket-wide deletion against a shared or production resource. Preserve audit evidence until the test owner approves its removal.

## Phase 4B status and additional coverage

**Status remains NOT READY FOR MANUAL TESTING.** Automated checks are not a substitute for the following operator-provisioned and human-observed scenarios. No manual functional testing was performed.

| Area | Manual scenario to record | Required evidence |
|---|---|---|
| RT/RW and SuperAdmin scope | Exercise RT-A and RT-B, RW-linked records, full-scope and restricted-scope SuperAdmin, and empty scope. Try direct URLs and API IDs outside scope. | Role/scope matrix, expected denial codes, and proof that no foreign tenant metadata or bytes are returned. |
| Permission denial | Try Backup endpoints as Warga, Wakil Ketua, Ketua RW, and users without Backup read/write permission; repeat with direct API requests. | Per-role request/response evidence showing authorization is server-side. |
| Object lifecycle | Upload, replace, delete, archive, restore, and expire synthetic active/archive objects. Inspect object metadata, references, checksums, and deferred-delete state. | Before/after object inventory and checksums; confirm valid archives remain and unreferenced/partial objects are identified. |
| Import/export and limits | Test exact file-size, chunk-size, total-size/quota boundaries, interrupted multipart upload, duplicate entries, malformed manifests, and valid/invalid export bundles. | Configured limits, boundary inputs/results, cleanup evidence, and proof invalid imports cannot exceed quota or overwrite an existing backup. |
| Recovery token lifecycle | Exercise preflight, valid one-time use, wrong actor/backup/target, expiry, revocation, replay, and concurrent use only with isolated targets. | Token is absent from stored plaintext/argv/logs; target binding and single-use outcome are recorded. |
| Crash and reconciliation | After a dedicated disposable environment is independently provisioned, terminate the worker/CLI at documented PostgreSQL and RustFS boundaries, then inspect job/plan status, metadata, transactions, multipart uploads, and object manifests before any retry. | Per-boundary kill point, resource identity, before/after state, orphan/incomplete-object inventory, retry result, and cleanup record. Do not infer cross-system atomicity. |
| Credential isolation | Have the operator compare actual effective PostgreSQL grants and RustFS user/group/bucket policies against `docs/backup-credential-audit.md`. | Read-only inventory and signed expected/forbidden comparison; never provide production secrets. |

### Current automated evidence (not manual validation)

- Backend backup/storage focused tests and race tests pass; backend vet/build pass.
- The full sequential Go suite fails in `internal/devseed`, `internal/household`, `internal/notification`, `internal/rt`, `internal/security`, and the three E2E cases blocked by unavailable `localhost:8082`. Exact failing test names and assertions are in the integrated audit report; these are not classified as baseline without proof.
- Full web lint exits successfully with 0 errors and 395 warnings; focused Backup/Sidebar/notification-image tests pass (63 tests), and the web build passes.
- Focused mobile permission/image tests pass (10 tests), and scoped Flutter analysis reports no issues.
- Compose validation with disposable placeholders and API/worker image builds pass. Temporary validation image tags were removed; the running stack was not changed.
- `make test-rustfs-credentials` passes with synthetic values and rejects root credential reuse, a shared API/worker identity, or an unpinned RustFS image reference. This verifies Compose wiring only, not the IAM policies attached to actual credentials.
- Abrupt process loss, production credential isolation, actual RustFS policy effectiveness, and production grants remain NOT VERIFIED. Phase 3B's prior disposable restore drill is historical evidence and does not satisfy these Phase 4B crash-test requirements.
