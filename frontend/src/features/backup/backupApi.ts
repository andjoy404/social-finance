import { ApiError, authenticatedApiRequest, getSessionPair } from '@/app/api'

const BASE = '/api/v1/backup'

export interface PaginationMeta {
  page: number
  per_page: number
  total: number
  total_pages: number
}

export interface PaginatedResponse<T> {
  data: T[]
  pagination: PaginationMeta
}

export interface CapacityStatus {
  status: 'ok' | 'warning' | 'full'
  can_create_backup: boolean
  can_import_backup: boolean
  generated_sets_used: number
  imported_sets_count: number
  sets_counted_toward_cap: number
  max_backup_sets: number | null
  sets_percent: number
  backup_storage_used_bytes: number
  max_backup_storage_bytes: number | null
  storage_percent: number
  host_disk_total_bytes: number
  host_disk_free_bytes: number
  host_disk_used_percent: number
  min_free_disk_bytes: number
  warning_threshold_percent: number
  reasons: string[]
}

export interface BackupOverview {
  scope: 'rt' | 'global'
  rt_id?: string | null
  active_storage_bytes: number
  active_files_count: number
  archive_storage_bytes: number
  archive_files_count: number
  backup_storage_bytes?: number | null
  generated_backup_count?: number | null
  imported_backup_count?: number | null
  bytes_freed_by_archive: number
  bytes_saved_by_optimization: number
  eligible_for_archive_count: number
  eligible_for_archive_bytes: number
  latest_successful_backup?: SystemBackup | null
  latest_archive_job?: ArchiveJob | null
  capacity_status?: CapacityStatus | null
  is_same_host_warning: boolean
  same_host_warning_message: string
}

export interface RetentionConfig {
  id: string
  scope: string
  retention_days: number
  scheduler_enabled: boolean
  scheduler_interval_hours: number
  schedule_time_wib: string
  batch_size: number
  permanent_archive_enabled: boolean
  image_optimization_enabled: boolean
  exempt_active_profiles: boolean
  exempt_active_templates: boolean
  exempt_active_banners: boolean
  exempt_active_activities: boolean
  exempt_pending_transactions: boolean
  exempt_active_packages: boolean
  last_scheduled_run_at?: string | null
  updated_at: string
}

export interface ArchiveTreeNode {
  module_code: string
  module_label: string
  submenu_code?: string
  submenu_label?: string
  file_count: number
  total_bytes: number
}

export interface ArchiveStorageSettings {
  active_bucket: string
  archive_bucket: string
  backup_bucket?: string
  storage_healthy: boolean
  active_bucket_exists: boolean
  archive_bucket_exists: boolean
  backup_bucket_exists?: boolean | null
  permanent_archive_enabled: boolean
  auto_delete_archive: boolean
  archive_total_files: number
  archive_total_bytes: number
  image_optimization_enabled: boolean
  optimization_profiles: Array<{
    category: string
    max_dimension: string
    thumbnail: string
    format: string
  }>
  module_breakdown: ArchiveTreeNode[]
}

export interface EligibleFilePreview {
  storage_object_id: string
  owner_scope: string
  rt_id?: string | null
  module_code: string
  submenu_code: string
  category: string
  entity_type: string
  entity_label?: string | null
  object_key: string
  original_filename: string
  mime_type: string
  size_bytes: number
  sha256_checksum: string
  uploaded_at: string
  age_days: number
}

export interface ArchiveJobItem {
  id: string
  storage_object_id: string
  original_object_key: string
  archive_object_key?: string | null
  step_reached: string
  status: string
  size_bytes: number
  checksum_verified: boolean
  skip_reason?: string | null
  error_message?: string | null
  processed_at?: string | null
}

export interface ArchiveJob {
  id: string
  trigger_type: string
  dry_run: boolean
  retention_days_snapshot: number
  batch_size_snapshot: number
  status: string
  total_candidates: number
  succeeded_count: number
  failed_count: number
  skipped_count: number
  bytes_freed: number
  error_summary?: string | null
  started_at?: string | null
  finished_at?: string | null
  created_at: string
  items?: ArchiveJobItem[]
}

export interface ArchiveTransactionRef {
  found: boolean
  entity_type: string
  entity_id?: string
  reference_no?: string
  description?: string
  amount?: string
  status?: string
  occurred_at?: string | null
}

export interface FileArchive {
  id: string
  storage_object_id: string
  owner_scope: string
  rt_id?: string | null
  rt_name?: string | null
  rw_id?: string | null
  module_code: string
  submenu_code: string
  category: string
  entity_type: string
  entity_id?: string | null
  entity_label?: string | null
  original_bucket: string
  original_object_key: string
  archive_bucket: string
  archive_object_key: string
  original_filename: string
  mime_type: string
  size_bytes: number
  sha256_checksum: string
  uploaded_at: string
  archived_at: string
  active_deleted_at?: string | null
  verification_status: string
  storage_tier: string
  previewable?: boolean
  transaction_ref?: ArchiveTransactionRef | null
}

export interface RestoreItem {
  id: string
  session_id: string
  file_archive_id?: string | null
  requested_ref_id: string
  status: 'ready' | 'failed' | 'denied'
  checksum_verified: boolean
  error_code?: string | null
  error_message?: string | null
  view_count: number
  download_count: number
  last_accessed_at?: string | null
  archive?: FileArchive | null
}

export interface RestoreSession {
  id: string
  requested_by: string
  owner_scope: string
  rt_id?: string | null
  reason?: string | null
  access_mode: 'read_only'
  status: 'pending' | 'ready' | 'partial_ready' | 'failed' | 'expired' | 'revoked'
  total_requested: number
  restored_count: number
  failed_count: number
  expires_at: string
  revoked_at?: string | null
  created_at: string
  items?: RestoreItem[]
}

export interface SystemBackupConfig {
  id: string
  scope: string
  max_backup_sets: number | null
  max_backup_storage_gb: number | null
  warning_threshold_percent: number
  min_free_disk_gb: number
  count_imported_toward_set_limit: boolean
  auto_prune_enabled: boolean
  schedule_enabled: boolean
  schedule_interval_hours: number
  schedule_time_wib: string
  last_scheduled_run_at?: string | null
  updated_at: string
}

export interface SystemBackupComponent {
  id: string
  component_type: string
  object_key: string
  size_bytes: number
  object_count?: number | null
  sha256_checksum: string
  status: string
  error_message?: string | null
}

export interface SystemBackup {
  id: string
  backup_code: string
  source: 'generated' | 'imported'
  original_backup_id: string
  duplicate_of_backup_id?: string | null
  trigger_type: string
  app_version: string
  db_schema_version: number
  status: string
  integrity_status: string
  hmac_status: string
  backup_bucket: string
  prefix_key: string
  manifest_sha256?: string | null
  root_sha256?: string | null
  manifest?: Record<string, unknown> | null
  db_summary?: {
    generated_at: string
    db_schema_version: number
    rt_count: number
    rw_count: number
    table_counts: Record<string, number>
  } | null
  db_size_bytes: number
  active_storage_size_bytes: number
  archive_storage_size_bytes: number
  total_size_bytes: number
  is_same_host_warning: boolean
  download_count: number
  last_downloaded_at?: string | null
  error_message?: string | null
  original_backup_at: string
  imported_at?: string | null
  started_at?: string | null
  finished_at?: string | null
  verified_at?: string | null
  created_at: string
  components?: SystemBackupComponent[]
}

export interface ObjectIndexEntry {
  bucket: string
  tier: string
  object_key: string
  owner_scope?: string
  rt_id?: string
  module_code?: string
  submenu_code?: string
  category?: string
  entity_label?: string
  filename?: string
  mime_type?: string
  size_bytes: number
  sha256?: string
  last_modified: string
}

export interface ImportSession {
  id: string
  original_filename: string
  expected_size_bytes: number
  chunk_size_bytes: number
  total_chunks: number
  uploaded_chunks: Array<{ part_number: number; size_bytes: number }>
  detected_backup_id?: string | null
  detected_backup_code?: string | null
  detected_root_sha256?: string | null
  conflict_backup_id?: string | null
  conflict_same_hash: boolean
  conflict_resolution?: string | null
  result_backup_id?: string | null
  status: 'uploading' | 'validating' | 'conflict' | 'imported' | 'failed' | 'aborted' | 'expired'
  validation_errors: string[]
  error_message?: string | null
  expires_at: string
  created_at: string
}

export interface RecoveryPlan {
  id: string
  backup_id: string
  backup_code?: string
  status: string
  plan_token?: string
  preflight_report: {
    passed: boolean
    checks: Array<{ name: string; passed: boolean; detail: string }>
    procedure: string[]
    recovery_target?: {
      target_db: string
      target_active_bucket: string
      target_archive_bucket: string
    }
  }
  cli_command: string
  expires_at: string
}

export interface BackupActivityLog {
  id: string
  category: string
  action: string
  actor_user_id?: string | null
  actor_name?: string | null
  actor_role?: string | null
  rt_id?: string | null
  target_type: string
  target_id: string
  status: 'success' | 'partial' | 'failed' | 'denied'
  details?: Record<string, unknown> | null
  error_message?: string | null
  created_at: string
}

function buildQS(params: Record<string, string | number | undefined | null>): string {
  const sp = new URLSearchParams()
  Object.entries(params).forEach(([k, v]) => {
    if (v !== undefined && v !== null && String(v).trim() !== '') {
      sp.set(k, String(v))
    }
  })
  const s = sp.toString()
  return s ? `?${s}` : ''
}

async function reqJSON<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers: Record<string, string> = { ...(init.headers as Record<string, string> ?? {}) }
  const accessToken = getSessionPair()?.accessToken
  if (accessToken && !headers.Authorization) {
    headers.Authorization = `Bearer ${accessToken}`
  }
  const res = await authenticatedApiRequest(`${BASE}${path}`, { ...init, headers })
  if (res.status === 204) {
    return undefined as T
  }
  const text = await res.text()
  const parsed = text ? JSON.parse(text) : null
  if (!res.ok) {
    const errObj = parsed?.error
    throw new ApiError(
      errObj?.code ?? `http_${res.status}`,
      errObj?.message ?? `Permintaan gagal (${res.status})`,
      errObj?.details,
      res.status,
    )
  }
  return parsed as T
}

export const apiGetBackupOverview = (rtId?: string) =>
  reqJSON<BackupOverview>(`/overview${buildQS({ rt_id: rtId })}`)

export const apiGetRetentionConfig = () =>
  reqJSON<RetentionConfig>('/retention/config')

export const apiUpdateRetentionConfig = (payload: Partial<RetentionConfig>) =>
  reqJSON<RetentionConfig>('/retention/config', {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  })

export const apiPreviewEligibleFiles = (params: { page?: number; per_page?: number; module?: string; category?: string }) =>
  reqJSON<PaginatedResponse<EligibleFilePreview> & { estimated_bytes_freed: number; retention_days: number }>(
    `/retention/eligible-preview${buildQS(params)}`,
  )

export const apiTriggerArchiveJob = (payload: { dry_run?: boolean; rt_id?: string; run_sync?: boolean }, idempotencyKey?: string) =>
  reqJSON<ArchiveJob>('/retention/jobs', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      ...(idempotencyKey ? { 'Idempotency-Key': idempotencyKey } : {}),
    },
    body: JSON.stringify(payload),
  })

export const apiListArchiveJobs = (page = 1, perPage = 10) =>
  reqJSON<PaginatedResponse<ArchiveJob>>(`/retention/jobs${buildQS({ page, per_page: perPage })}`)

export const apiGetArchiveStorageSettings = (rtId?: string) =>
  reqJSON<ArchiveStorageSettings>(`/storage/archive-settings${buildQS({ rt_id: rtId })}`)

export const apiGetArchiveTree = (rtId?: string) =>
  reqJSON<{ data: ArchiveTreeNode[] }>(`/archives/tree${buildQS({ rt_id: rtId })}`)

export async function apiFetchArchiveContentBlob(
  archiveId: string,
  download = false,
): Promise<{ blob: Blob; contentType: string }> {
  const res = await authenticatedApiRequest(
    `${BASE}/archives/${archiveId}/content?download=${download ? 'true' : 'false'}`,
    { method: 'GET' },
  )
  if (!res.ok) {
    throw new ApiError(`http_${res.status}`, `Gagal memuat konten arsip (${res.status})`)
  }
  const contentType = res.headers.get('Content-Type') ?? 'application/octet-stream'
  return { blob: await res.blob(), contentType }
}

export const apiListArchives = (params: {
  module?: string
  submenu?: string
  category?: string
  q?: string
  rt_id?: string
  archived_from?: string
  archived_to?: string
  page?: number
  per_page?: number
}) => reqJSON<PaginatedResponse<FileArchive>>(`/archives${buildQS(params)}`)

export const apiGetArchiveDetail = (archiveId: string) =>
  reqJSON<FileArchive>(`/archives/${archiveId}`)

export const apiCreateRestoreSession = (archiveIds: string[], reason: string, idempotencyKey: string) =>
  reqJSON<RestoreSession>('/archives/restores', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'Idempotency-Key': idempotencyKey,
    },
    body: JSON.stringify({ archive_ids: archiveIds, reason }),
  })

export const apiListRestoreSessions = (page = 1, perPage = 10) =>
  reqJSON<PaginatedResponse<RestoreSession>>(`/archives/restores${buildQS({ page, per_page: perPage })}`)

export const apiGetRestoreSession = (sessionId: string) =>
  reqJSON<RestoreSession>(`/archives/restores/${sessionId}`)

export const apiRevokeRestoreSession = (sessionId: string) =>
  reqJSON<void>(`/archives/restores/${sessionId}`, { method: 'DELETE' })

export async function apiFetchRestoredItemBlob(sessionId: string, itemId: string, download = false): Promise<Blob> {
  const mode = download ? 'download' : 'preview'
  const res = await authenticatedApiRequest(`${BASE}/archives/restores/${sessionId}/items/${itemId}/${mode}`, { method: 'GET' })
  if (!res.ok) {
    throw new ApiError(`http_${res.status}`, `Gagal memuat file arsip (${res.status})`)
  }
  return res.blob()
}

export const apiGetSystemBackupConfig = () =>
  reqJSON<{ config: SystemBackupConfig; capacity_status: CapacityStatus }>('/system/config')

export const apiUpdateSystemBackupConfig = (payload: Partial<SystemBackupConfig>) =>
  reqJSON<{ config: SystemBackupConfig; capacity_status: CapacityStatus }>('/system/config', {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  })

export const apiListSystemBackups = (params: { source?: string; status?: string; page?: number; per_page?: number }) =>
  reqJSON<PaginatedResponse<SystemBackup>>(`/system/backups${buildQS(params)}`)

export const apiCreateSystemBackup = (idempotencyKey: string, runSync = false) =>
  reqJSON<SystemBackup>('/system/backups', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'Idempotency-Key': idempotencyKey,
    },
    body: JSON.stringify({ run_sync: runSync }),
  })

export const apiGetSystemBackupDetail = (backupId: string) =>
  reqJSON<SystemBackup>(`/system/backups/${backupId}`)

export const apiVerifySystemBackup = (backupId: string) =>
  reqJSON<SystemBackup>(`/system/backups/${backupId}/verify`, { method: 'POST' })

export async function apiDownloadSystemBackupBlob(
  backupId: string,
  target: 'full' | 'postgres' | 'rustfs_active' | 'rustfs_archive' | 'manifest' | 'checksum',
): Promise<{ blob: Blob; filename: string }> {
  const session = getSessionPair()
  const res = await fetch(`${BASE}/system/backups/${backupId}/download?target=${encodeURIComponent(target)}`, {
    headers: session ? { Authorization: `Bearer ${session.accessToken}` } : {},
  })
  if (!res.ok) {
    throw new ApiError(`http_${res.status}`, `Gagal mengunduh backup (${res.status})`)
  }
  const cd = res.headers.get('Content-Disposition') ?? ''
  const match = cd.match(/filename="?([^"]+)"?/)
  const filename = match ? match[1] : `backup-${backupId}-${target}`
  return { blob: await res.blob(), filename }
}

export const apiDeleteSystemBackup = (backupId: string, confirmBackupCode: string) =>
  reqJSON<void>(`/system/backups/${backupId}`, {
    method: 'DELETE',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ confirm_backup_code: confirmBackupCode }),
  })

export const apiBrowseBackupObjects = (backupId: string, params: { tier?: string; module?: string; q?: string; page?: number; per_page?: number }) =>
  reqJSON<PaginatedResponse<ObjectIndexEntry>>(`/system/backups/${backupId}/browse/objects${buildQS(params)}`)

export const apiListImportSessions = (page = 1, perPage = 10) =>
  reqJSON<PaginatedResponse<ImportSession>>(`/system/imports/sessions${buildQS({ page, per_page: perPage })}`)

export const apiInitImportSession = (filename: string, totalSizeBytes: number, chunkSizeBytes = 5 * 1024 * 1024) =>
  reqJSON<ImportSession>('/system/imports/sessions', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ filename, total_size_bytes: totalSizeBytes, chunk_size_bytes: chunkSizeBytes }),
  })

async function sha256HexBuffer(buf: ArrayBuffer): Promise<string> {
  if (typeof crypto !== 'undefined' && crypto.subtle) {
    const hash = await crypto.subtle.digest('SHA-256', buf)
    return Array.from(new Uint8Array(hash))
      .map((b) => b.toString(16).padStart(2, '0'))
      .join('')
  }
  return ''
}

export async function apiUploadImportChunk(sessionId: string, partNumber: number, chunk: Blob): Promise<ImportSession> {
  const buf = await chunk.arrayBuffer()
  const sha = await sha256HexBuffer(buf)
  const session = getSessionPair()
  const res = await fetch(`${BASE}/system/imports/sessions/${sessionId}/chunks/${partNumber}`, {
    method: 'PUT',
    headers: {
      ...(session ? { Authorization: `Bearer ${session.accessToken}` } : {}),
      ...(sha ? { 'X-Chunk-SHA256': sha } : {}),
      'Content-Type': 'application/octet-stream',
    },
    body: buf,
  })
  const parsed = await res.json().catch(() => null)
  if (!res.ok) {
    throw new ApiError(parsed?.error?.code ?? `http_${res.status}`, parsed?.error?.message ?? 'Upload chunk gagal')
  }
  return parsed as ImportSession
}

export async function apiCompleteImportSession(sessionId: string): Promise<ImportSession> {
  const session = getSessionPair()
  const res = await fetch(`${BASE}/system/imports/sessions/${sessionId}/complete`, {
    method: 'POST',
    headers: session ? { Authorization: `Bearer ${session.accessToken}` } : {},
  })
  const parsed = await res.json().catch(() => null)
  // 409 (conflict) and 422 (validation_errors) return valid ImportSession payloads for UI handling!
  if (res.status === 409 || res.status === 422) {
    return parsed as ImportSession
  }
  if (!res.ok) {
    throw new ApiError(parsed?.error?.code ?? `http_${res.status}`, parsed?.error?.message ?? 'Validasi import gagal')
  }
  return parsed as ImportSession
}

export const apiResolveImportConflict = (sessionId: string, action: 'skip' | 'import_as_new_copy') =>
  reqJSON<ImportSession>(`/system/imports/sessions/${sessionId}/resolve-conflict`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ action }),
  })

export const apiAbortImportSession = (sessionId: string) =>
  reqJSON<void>(`/system/imports/sessions/${sessionId}`, { method: 'DELETE' })

export const apiRunRecoveryPreflight = (
  backupId: string,
  target: { target_db: string; target_active_bucket: string; target_archive_bucket: string },
) =>
  reqJSON<RecoveryPlan>('/system/recovery/preflight', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ backup_id: backupId, ...target }),
  })

export const apiRevokeRecoveryPreflight = (planId: string) =>
  reqJSON<void>(`/system/recovery/plans/${planId}`, { method: 'DELETE' })

export const apiListBackupActivityLogs = (params: { category?: string; status?: string; q?: string; page?: number; per_page?: number }) =>
  reqJSON<PaginatedResponse<BackupActivityLog>>(`/activity-logs${buildQS(params)}`)

// --- Tenant Backup & Independent RT Restore ---

export interface TenantBackupRTOption {
  id: string
  name: string
}

export interface TenantBackup {
  id: string
  backup_code: string
  scope: 'tenant'
  tenant_type: 'rt'
  rt_id: string
  rt_name?: string
  trigger_type: 'manual' | 'scheduled'
  app_version: string
  db_schema_version: number
  format_version: string
  status: string
  integrity_status: string
  hmac_status: string
  backup_bucket: string
  prefix_key: string
  object_count: number
  shared_object_count: number
  db_size_bytes: number
  objects_size_bytes: number
  total_size_bytes: number
  retention_hold: boolean
  error_message?: string | null
  started_at?: string | null
  finished_at?: string | null
  verified_at?: string | null
  created_at: string
  updated_at: string
}

export interface TenantRestoreJournal {
  id: string
  tenant_backup_id: string
  backup_code?: string
  rt_id: string
  rt_name?: string
  actor_role: string
  phase: string
  status: string
  objects_restored: number
  objects_skipped_shared: number
  error_message?: string | null
  correlation_id?: string | null
  started_at?: string | null
  finished_at?: string | null
  created_at: string
  updated_at: string
}

export const apiListTenantBackupRTs = () =>
  reqJSON<{ data: TenantBackupRTOption[] }>('/tenants/rts')

export const apiListTenantBackups = (params: {
  rt_id?: string
  status?: string
  date_from?: string
  date_to?: string
  page?: number
  per_page?: number
}) => reqJSON<PaginatedResponse<TenantBackup>>(`/tenants${buildQS(params)}`)

export const apiCreateTenantBackup = (payload: { rt_id?: string }) =>
  reqJSON<TenantBackup>('/tenants', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  })

export const apiGetTenantBackupDetail = (backupId: string) =>
  reqJSON<TenantBackup>(`/tenants/${backupId}`)

export const apiVerifyTenantBackup = (backupId: string) =>
  reqJSON<TenantBackup>(`/tenants/${backupId}/verify`, { method: 'POST' })

export const apiRequestTenantRestore = (backupId: string, payload: { rt_id: string; confirm: boolean }) =>
  reqJSON<TenantRestoreJournal>(`/tenants/${backupId}/restore`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  })

export const apiListTenantRestoreJournals = (params: { rt_id?: string; page?: number; per_page?: number }) =>
  reqJSON<PaginatedResponse<TenantRestoreJournal>>(`/tenants/restores${buildQS(params)}`)

export interface RetryTenantRestoreOptions {
  acknowledgeLegacyRecovery?: boolean
}

export const apiRetryTenantRestore = (
  journalId: string,
  options?: RetryTenantRestoreOptions,
) => {
  const acknowledgeLegacy = options?.acknowledgeLegacyRecovery === true
  return reqJSON<TenantRestoreJournal>(`/tenants/restores/${journalId}/retry`, {
    method: 'POST',
    ...(acknowledgeLegacy
      ? {
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ acknowledge_legacy_recovery: true }),
        }
      : {}),
  })
}

export interface TenantBackupDeleteResult {
  backup_id: string
  backup_code: string
  rt_id: string
  status: 'deleted' | 'deleting'
  artifacts_deleted: number
  freed_bytes: number
  message: string
}

export const apiArchiveTenantBackup = (backupId: string) =>
  reqJSON<TenantBackup>(`/tenants/${backupId}/archive`, { method: 'POST' })

export const apiDeleteTenantBackup = (backupId: string) =>
  reqJSON<TenantBackupDeleteResult>(`/tenants/${backupId}`, { method: 'DELETE' })

export interface HistoricalFinancialSummary {
  total_income_rupiah: number
  total_expense_rupiah: number
  balance_rupiah: number
  balance_verifiable?: boolean
  balance_verification_note?: string
  transaction_count: number
  posted_transaction_count?: number
  income_transaction_count?: number
  expense_transaction_count?: number
  excluded_transaction_count?: number
  bill_count: number
  paid_bill_count?: number
  unpaid_bill_count?: number
  payment_count: number
  approved_payment_count?: number
  fund_location_count: number
  opening_balance_record_count?: number
}

export interface HistoricalTableSummary {
  table: string
  label: string
  record_count: number
}

export interface HistoricalModuleNode {
  key: string
  label: string
  total_records: number
  tables: HistoricalTableSummary[]
}

export interface HistoricalExplorerSnapshot {
  id: string
  backup_type: 'tenant' | 'system'
  backup_id: string
  backup_code: string
  scope: 'rt' | 'system'
  rt_id?: string | null
  rt_name?: string | null
  snapshot_at: string
  status: string
  is_archived: boolean
  archive_bucket?: string | null
  archive_prefix?: string | null
  archived_at?: string | null
  pinned_in_explorer: boolean
  financial_summary: HistoricalFinancialSummary
  modules: HistoricalModuleNode[]
  indexed_object_count: number
  indexed_bytes: number
  manifest_sha256?: string | null
  root_sha256?: string | null
  error_message?: string | null
  restored_by_role?: string | null
  last_indexed_at?: string | null
  created_at: string
  updated_at: string
}

export interface HistoricalExplorerObject {
  id: string
  snapshot_id: string
  backup_type: 'tenant' | 'system'
  backup_id: string
  rt_id?: string | null
  module: string
  original_key: string
  source_backup_bucket: string
  source_backup_key: string
  explorer_bucket: string
  explorer_key: string
  content_type: string
  size_bytes: number
  sha256: string
  is_shared: boolean
  created_at: string
}

export const apiRestoreSystemBackupToExplorer = (backupId: string) =>
  reqJSON<HistoricalExplorerSnapshot>(`/system/backups/${backupId}/restore-explorer`, {
    method: 'POST',
  })

export const apiListExplorerSnapshots = (scope?: string) =>
  reqJSON<{ data: HistoricalExplorerSnapshot[] }>(
    `/explorer/snapshots${buildQS({ scope })}`,
  )

export const apiGetExplorerSnapshot = (snapshotId: string) =>
  reqJSON<HistoricalExplorerSnapshot>(`/explorer/snapshots/${snapshotId}`)

export const apiGetExplorerTableRecords = (
  snapshotId: string,
  tableName: string,
  page = 1,
  per_page = 20,
  q?: string,
) =>
  reqJSON<PaginatedResponse<Record<string, unknown>>>(
    `/explorer/snapshots/${snapshotId}/tables/${encodeURIComponent(tableName)}${buildQS({ page, per_page, q })}`,
  )

export const apiListExplorerObjects = (
  snapshotId: string,
  params: { module?: string; q?: string; page?: number; per_page?: number } = {},
) =>
  reqJSON<PaginatedResponse<HistoricalExplorerObject>>(
    `/explorer/snapshots/${snapshotId}/objects${buildQS(params)}`,
  )

export async function apiFetchExplorerObjectBlob(
  snapshotId: string,
  objectId: string,
  download = false,
): Promise<{ blob: Blob; contentType: string }> {
  const endpoint = `${BASE}/explorer/snapshots/${snapshotId}/objects/${objectId}/${download ? 'download' : 'preview'}`
  const res = await authenticatedApiRequest(endpoint, { method: 'GET' })
  if (!res.ok) {
    throw new Error(`Gagal memuat file historis (HTTP ${res.status})`)
  }
  const blob = await res.blob()
  return { blob, contentType: res.headers.get('Content-Type') || blob.type || 'application/octet-stream' }
}

export function formatBytes(bytes?: number | null): string {
  if (bytes === undefined || bytes === null || bytes <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let val = bytes
  let idx = 0
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024
    idx++
  }
  return `${val >= 10 || idx === 0 ? val.toFixed(0) : val.toFixed(2)} ${units[idx]}`
}
