import { describe, it, expect, vi, beforeEach, beforeAll } from 'vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { BackupPage } from './BackupPage'
import type { SystemBackup } from './backupApi'

beforeAll(() => {
  Object.defineProperty(window, 'matchMedia', {
    writable: true,
    value: vi.fn().mockImplementation((query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addListener: vi.fn(),
      removeListener: vi.fn(),
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      dispatchEvent: vi.fn(),
    })),
  })
})

const mockUseAuth = vi.fn()
const mockGetOverview = vi.fn()
const mockGetSysConfig = vi.fn()
const mockListSysBackups = vi.fn()
const mockListImportSessions = vi.fn()
const mockGetSysDetail = vi.fn()
const mockBrowseObjects = vi.fn()
const mockVerifySysBackup = vi.fn()

vi.mock('@/app/AuthContext', () => ({
  useAuth: () => mockUseAuth(),
  isSuperAdminUser: (u: { system_role?: string } | null) => u?.system_role === 'super_admin',
  hasPermission: (u: { effectivePermissions?: string[] } | null, perm: string) =>
    Boolean(u?.effectivePermissions?.includes(perm)),
}))

vi.mock('./backupApi', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./backupApi')>()
  return {
    ...actual,
    apiGetBackupOverview: (...args: unknown[]) => mockGetOverview(...args),
    apiGetSystemBackupConfig: (...args: unknown[]) => mockGetSysConfig(...args),
    apiListSystemBackups: (...args: unknown[]) => mockListSysBackups(...args),
    apiListImportSessions: (...args: unknown[]) => mockListImportSessions(...args),
    apiGetSystemBackupDetail: (...args: unknown[]) => mockGetSysDetail(...args),
    apiBrowseBackupObjects: (...args: unknown[]) => mockBrowseObjects(...args),
    apiVerifySystemBackup: (...args: unknown[]) => mockVerifySysBackup(...args),
  }
})

function makeBackup(overrides: Partial<SystemBackup> = {}): SystemBackup {
  return {
    id: 'bkp-101',
    backup_code: 'sf-bkp-20261207-101730-0e1432',
    source: 'generated',
    original_backup_id: 'bkp-101',
    trigger_type: 'manual',
    app_version: 'urena-dev',
    db_schema_version: 103,
    status: 'completed',
    integrity_status: 'verified',
    hmac_status: 'verified',
    backup_bucket: 'social-finance-backups',
    prefix_key: 'backups/2026/12/sf-bkp-20261207-101730-0e1432',
    manifest_sha256: 'abc123manifestsha256',
    root_sha256: 'def456rootsha256',
    manifest: { format_version: '1.0' },
    db_summary: {
      generated_at: '2026-12-07T10:17:30Z',
      db_schema_version: 103,
      rt_count: 3,
      rw_count: 1,
      table_counts: { households: 42, payments: 120 },
    },
    db_size_bytes: 639422,
    active_storage_size_bytes: 32246288,
    archive_storage_size_bytes: 32,
    total_size_bytes: 32894584,
    is_same_host_warning: true,
    download_count: 1,
    original_backup_at: '2026-12-07T10:17:30Z',
    verified_at: '2026-12-07T10:20:00Z',
    created_at: '2026-12-07T10:17:30Z',
    components: [
      {
        id: 'c1',
        component_type: 'postgres',
        object_key: 'backups/2026/12/sf-bkp-20261207-101730-0e1432/postgres.dump',
        size_bytes: 639422,
        sha256_checksum: 'pgsha256',
        status: 'verified',
      },
    ],
    ...overrides,
  }
}

describe('System Backup Detail Regression Suite', () => {
  const backup1 = makeBackup({
    id: 'bkp-101',
    backup_code: 'sf-bkp-20261207-101730-0e1432',
    status: 'completed',
    integrity_status: 'verified',
  })
  const backupImported = makeBackup({
    id: 'bkp-202',
    backup_code: 'sf-bkp-20261207-084218-7bcb1a',
    source: 'imported',
    imported_at: '2026-12-07T09:00:00Z',
    status: 'completed',
    integrity_status: 'verified',
  })

  beforeEach(() => {
    vi.clearAllMocks()
    mockUseAuth.mockReturnValue({
      user: { id: 'sa-1', system_role: 'super_admin', role: 'super_admin' },
    })
    mockGetOverview.mockResolvedValue({
      scope: 'global',
      active_storage_bytes: 1024,
      active_files_count: 1,
      archive_storage_bytes: 0,
      archive_files_count: 0,
      bytes_freed_by_archive: 0,
      bytes_saved_by_optimization: 0,
      eligible_for_archive_count: 0,
      eligible_for_archive_bytes: 0,
      is_same_host_warning: false,
      same_host_warning_message: '',
    })
    mockGetSysConfig.mockResolvedValue({
      config: {
        id: 'cfg-1',
        scope: 'global',
        max_backup_sets: 10,
        max_backup_storage_gb: 20,
        warning_threshold_percent: 80,
        min_free_disk_gb: 8,
        count_imported_toward_set_limit: false,
        auto_prune_enabled: false,
        schedule_enabled: false,
        schedule_interval_hours: 24,
        schedule_time_wib: '02:00',
        updated_at: '2026-12-07T00:00:00Z',
      },
      capacity: {
        status: 'ok',
        can_create_backup: true,
        can_import_backup: true,
        generated_sets_used: 1,
        imported_sets_count: 1,
        sets_counted_toward_cap: 1,
        max_backup_sets: 10,
        sets_percent: 10,
        backup_storage_used_bytes: 32894584,
        max_backup_storage_bytes: 20 * 1024 * 1024 * 1024,
        storage_percent: 1,
        host_disk_total_bytes: 60 * 1024 * 1024 * 1024,
        host_disk_free_bytes: 40 * 1024 * 1024 * 1024,
        host_disk_used_percent: 33,
        min_free_disk_bytes: 8 * 1024 * 1024 * 1024,
        warning_threshold_percent: 80,
        reasons: [],
      },
    })
    mockListSysBackups.mockResolvedValue({
      data: [backup1, backupImported],
      pagination: { page: 1, per_page: 20, total: 2, total_pages: 1 },
    })
    mockListImportSessions.mockResolvedValue({
      data: [],
      pagination: { page: 1, per_page: 10, total: 0, total_pages: 0 },
    })
  })

  async function openSystemBackupTab() {
    render(<BackupPage />)
    fireEvent.click(screen.getByRole('tab', { name: 'System Backup' }))
    await waitFor(() => {
      expect(screen.getByText('sf-bkp-20261207-101730-0e1432')).toBeInTheDocument()
    })
  }

  it('opens Detail modal for completed + verified backup EVEN WHEN browse/objects returns 403 AccessDenied', async () => {
    mockGetSysDetail.mockResolvedValueOnce(backup1)
    mockBrowseObjects.mockRejectedValueOnce(new Error('storage access denied (requires backup-worker identity)'))

    await openSystemBackupTab()

    const detailButtons = screen.getAllByRole('button', { name: /Detail/i })
    fireEvent.click(detailButtons[0])

    await waitFor(() => {
      expect(mockGetSysDetail).toHaveBeenCalledWith('bkp-101')
      expect(screen.getByText('Detail System Backup: sf-bkp-20261207-101730-0e1432')).toBeInTheDocument()
      expect(screen.getByText('def456rootsha256')).toBeInTheDocument()
      expect(screen.getByText('abc123manifestsha256')).toBeInTheDocument()
      expect(screen.getByText('Object Index Browser tidak tersedia dari API')).toBeInTheDocument()
    })
    // Clicking Detail must NEVER trigger Verify
    expect(mockVerifySysBackup).not.toHaveBeenCalled()
  })

  it('opens Detail modal for imported backup with matching backup ID', async () => {
    mockGetSysDetail.mockResolvedValueOnce(backupImported)
    mockBrowseObjects.mockResolvedValueOnce({ data: [], pagination: { page: 1, per_page: 25, total: 0, total_pages: 0 } })

    await openSystemBackupTab()

    const detailButtons = screen.getAllByRole('button', { name: /Detail/i })
    fireEvent.click(detailButtons[1])

    await waitFor(() => {
      expect(mockGetSysDetail).toHaveBeenCalledWith('bkp-202')
      expect(screen.getByText('Detail System Backup: sf-bkp-20261207-084218-7bcb1a')).toBeInTheDocument()
    })
  })

  it('displays visible error state inside modal when apiGetSystemBackupDetail fails', async () => {
    mockGetSysDetail.mockRejectedValueOnce(new Error('Internal server error 500'))

    await openSystemBackupTab()

    const detailButtons = screen.getAllByRole('button', { name: /Detail/i })
    fireEvent.click(detailButtons[0])

    await waitFor(() => {
      expect(screen.getByText('Gagal memuat detail System Backup')).toBeInTheDocument()
      expect(screen.getByText('Internal server error 500')).toBeInTheDocument()
      expect(screen.getByRole('button', { name: /Coba Lagi/i })).toBeInTheDocument()
    })
  })

  it('keeps Verify working and Detail opening cleanly right after Verify completes', async () => {
    mockVerifySysBackup.mockResolvedValueOnce(backup1)
    mockGetSysDetail.mockResolvedValueOnce(backup1)
    mockBrowseObjects.mockRejectedValueOnce(new Error('403 Forbidden'))

    await openSystemBackupTab()

    const verifyButtons = screen.getAllByRole('button', { name: /Verify/i })
    fireEvent.click(verifyButtons[0])
    await waitFor(() => expect(mockVerifySysBackup).toHaveBeenCalledWith('bkp-101'))

    const detailButtons = screen.getAllByRole('button', { name: /Detail/i })
    fireEvent.click(detailButtons[0])

    await waitFor(() => {
      expect(mockGetSysDetail).toHaveBeenCalledWith('bkp-101')
      expect(screen.getByText('Detail System Backup: sf-bkp-20261207-101730-0e1432')).toBeInTheDocument()
    })
  })

  it('prevents stale response from overwriting newer clicked backup', async () => {
    let resolveFirst!: (val: SystemBackup) => void
    const firstPromise = new Promise<SystemBackup>((res) => {
      resolveFirst = res
    })
    mockGetSysDetail.mockReturnValueOnce(firstPromise)
    mockGetSysDetail.mockResolvedValueOnce(backupImported)
    mockBrowseObjects.mockResolvedValue({ data: [], pagination: { page: 1, per_page: 25, total: 0, total_pages: 0 } })

    await openSystemBackupTab()

    const detailButtons = screen.getAllByRole('button', { name: /Detail/i })
    fireEvent.click(detailButtons[0]) // slow request for bkp-101
    // Close modal while loading, then click bkp-202
    fireEvent.keyDown(document.body, { key: 'Escape' })
    fireEvent.click(detailButtons[1]) // fast request for bkp-202

    await waitFor(() => {
      expect(screen.getByText('Detail System Backup: sf-bkp-20261207-084218-7bcb1a')).toBeInTheDocument()
    })

    // Now resolve the stale first request; modal MUST still display bkp-202!
    resolveFirst(backup1)
    await waitFor(() => {
      expect(screen.getByText('Detail System Backup: sf-bkp-20261207-084218-7bcb1a')).toBeInTheDocument()
    })
  })
})
