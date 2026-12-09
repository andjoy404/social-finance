import { describe, expect, it, vi, beforeEach } from 'vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { TenantBackupTab } from './TenantBackupTab'
import * as backupApi from './backupApi'

vi.mock('./backupApi', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./backupApi')>()
  return {
    ...actual,
    apiListTenantBackupRTs: vi.fn(),
    apiListTenantBackups: vi.fn(),
    apiListTenantRestoreJournals: vi.fn(),
    apiCreateTenantBackup: vi.fn(),
    apiGetTenantBackupDetail: vi.fn(),
    apiVerifyTenantBackup: vi.fn(),
    apiRequestTenantRestore: vi.fn(),
    apiRetryTenantRestore: vi.fn(),
    apiDeleteTenantBackup: vi.fn(),
  }
})

const sampleBackup: backupApi.TenantBackup = {
  id: 'bkp-1',
  backup_code: 'sf-rtbkp-20261207-001',
  scope: 'tenant',
  tenant_type: 'rt',
  rt_id: '11111111-1111-1111-1111-111111111111',
  rt_name: '001',
  trigger_type: 'manual',
  app_version: 'urena-dev',
  db_schema_version: 103,
  format_version: '2.0',
  status: 'completed',
  integrity_status: 'verified',
  hmac_status: 'verified',
  backup_bucket: 'social-finance-backups',
  prefix_key: 'tenants/11111111-1111-1111-1111-111111111111/bkp-1',
  object_count: 2,
  shared_object_count: 0,
  db_size_bytes: 1024,
  objects_size_bytes: 2048,
  total_size_bytes: 3072,
  retention_hold: false,
  created_at: '2026-12-07T07:00:00Z',
  updated_at: '2026-12-07T07:01:00Z',
}

describe('TenantBackupTab RBAC, States & Actions', () => {
  beforeEach(() => {
    vi.clearAllMocks()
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
    vi.mocked(backupApi.apiListTenantBackupRTs).mockResolvedValue({
      data: [
        { id: '11111111-1111-1111-1111-111111111111', name: '001' },
        { id: '22222222-2222-2222-2222-222222222222', name: '002' },
      ],
    })
    vi.mocked(backupApi.apiListTenantBackups).mockResolvedValue({
      data: [sampleBackup],
      pagination: { page: 1, per_page: 50, total: 1, total_pages: 1 },
    })
    vi.mocked(backupApi.apiListTenantRestoreJournals).mockResolvedValue({
      data: [],
      pagination: { page: 1, per_page: 20, total: 0, total_pages: 0 },
    })
  })

  it('Ketua RT sees Backup RT, active RT label, Buat Backup Sekarang, and NO RT target dropdown', async () => {
    vi.mocked(backupApi.apiListTenantBackupRTs).mockResolvedValueOnce({
      data: [{ id: '11111111-1111-1111-1111-111111111111', name: '001' }],
    })

    render(<TenantBackupTab isSuperAdmin={false} />)

    await waitFor(() => {
      expect(screen.getByText('Backup RT')).toBeInTheDocument()
      expect(screen.getByText('RT 001')).toBeInTheDocument()
      expect(screen.getByRole('button', { name: /Buat Backup Sekarang/i })).toBeEnabled()
      expect(screen.getByText('sf-rtbkp-20261207-001')).toBeInTheDocument()
    })

    expect(screen.queryByLabelText('Pilih RT Target')).not.toBeInTheDocument()
  })

  it('SuperAdmin sees RT selector dropdown and Buat Backup RT disabled until RT is selected', async () => {
    render(<TenantBackupTab isSuperAdmin={true} />)

    await waitFor(() => {
      expect(screen.getByText(/Tenant Backup & Restore/i)).toBeInTheDocument()
      expect(screen.getByText('sf-rtbkp-20261207-001')).toBeInTheDocument()
    })

    expect(screen.getByRole('button', { name: /Buat Backup RT/i })).toBeDisabled()
  })

  it('renders empty state when no tenant backups exist', async () => {
    vi.mocked(backupApi.apiListTenantBackups).mockResolvedValueOnce({
      data: [],
      pagination: { page: 1, per_page: 50, total: 0, total_pages: 0 },
    })

    render(<TenantBackupTab isSuperAdmin={false} />)

    await waitFor(() => {
      expect(screen.getByText('Belum ada riwayat backup RT.')).toBeInTheDocument()
    })
  })

  it('renders error alert when API fails', async () => {
    vi.mocked(backupApi.apiListTenantBackups).mockRejectedValueOnce(new Error('Network error 503'))

    render(<TenantBackupTab isSuperAdmin={false} />)

    await waitFor(() => {
      expect(screen.getByText('Gagal memuat data Backup RT')).toBeInTheDocument()
      expect(screen.getByText('Network error 503')).toBeInTheDocument()
    })
  })

  it('Ketua RT can trigger create backup, verify, and open/confirm restore modal', async () => {
    vi.mocked(backupApi.apiCreateTenantBackup).mockResolvedValueOnce(sampleBackup)
    vi.mocked(backupApi.apiVerifyTenantBackup).mockResolvedValueOnce(sampleBackup)
    vi.mocked(backupApi.apiRequestTenantRestore).mockResolvedValueOnce({
      id: 'journal-1',
      tenant_backup_id: 'bkp-1',
      rt_id: sampleBackup.rt_id,
      actor_role: 'ketua',
      phase: 'pending',
      status: 'pending',
      objects_restored: 0,
      objects_skipped_shared: 0,
      created_at: '2026-12-07T07:05:00Z',
      updated_at: '2026-12-07T07:05:00Z',
    })

    render(<TenantBackupTab isSuperAdmin={false} />)
    await waitFor(() => expect(screen.getByText('sf-rtbkp-20261207-001')).toBeInTheDocument())

    fireEvent.click(screen.getByRole('button', { name: /Buat Backup Sekarang/i }))
    await waitFor(() => expect(backupApi.apiCreateTenantBackup).toHaveBeenCalledWith({}))

    fireEvent.click(screen.getByRole('button', { name: /Verifikasi/i }))
    await waitFor(() => expect(backupApi.apiVerifyTenantBackup).toHaveBeenCalledWith('bkp-1'))

    fireEvent.click(screen.getByRole('button', { name: /Restore ke Explorer/i }))
    await waitFor(() => expect(screen.getByText(/Buka Snapshot di Backup Explorer/i)).toBeInTheDocument())

    fireEvent.click(screen.getByRole('button', { name: /Indeks & Buka di Explorer/i }))
    await waitFor(() =>
      expect(backupApi.apiRequestTenantRestore).toHaveBeenCalledWith('bkp-1', {
        rt_id: sampleBackup.rt_id,
        confirm: true,
      }),
    )
  })

  it('legacy needs_recovery retry opens confirmation dialog, Batal sends NO request, Lanjutkan sends acknowledgeLegacyRecovery=true', async () => {
    const legacyJournal: backupApi.TenantRestoreJournal = {
      id: '45e0a8e2-c25a-4d2c-94f5-02a8662f7675',
      tenant_backup_id: '7aae33bb-4025-4168-9e62-2aff555b8550',
      backup_code: 'sf-rtbkp-20261208-052506-7aae33',
      rt_id: '43d1ed42-d982-4299-9b29-30080591fcf9',
      rt_name: '002',
      actor_role: 'ketua',
      phase: 'needs_recovery',
      status: 'needs_recovery',
      objects_restored: 0,
      objects_skipped_shared: 0,
      created_at: '2026-12-08T05:48:05Z',
      updated_at: '2026-12-08T05:48:13Z',
    }
    const queuedJournal: backupApi.TenantRestoreJournal = {
      ...legacyJournal,
      phase: 'pending',
      status: 'pending',
    }
    vi.mocked(backupApi.apiListTenantRestoreJournals)
      .mockResolvedValueOnce({
        data: [legacyJournal],
        pagination: { page: 1, per_page: 20, total: 1, total_pages: 1 },
      })
      .mockResolvedValueOnce({
        data: [queuedJournal],
        pagination: { page: 1, per_page: 20, total: 1, total_pages: 1 },
      })
    vi.mocked(backupApi.apiRetryTenantRestore).mockResolvedValueOnce(queuedJournal)

    render(<TenantBackupTab isSuperAdmin={false} />)
    await waitFor(() => expect(screen.getByText('sf-rtbkp-20261208-052506-7aae33')).toBeInTheDocument())

    // Clicking Retry on needs_recovery must NOT send request immediately; it must open confirmation modal.
    fireEvent.click(screen.getByRole('button', { name: /Retry ke Explorer/i }))
    await waitFor(() => {
      expect(screen.getByText(/Konfirmasi Indeks Historis — Journal Restore Lama/i)).toBeInTheDocument()
      expect(screen.getByText(/Peringatan Audit Forensik/i)).toBeInTheDocument()
      expect(screen.getByText(/File pada Active Bucket tidak akan diubah/i)).toBeInTheDocument()
    })
    expect(backupApi.apiRetryTenantRestore).not.toHaveBeenCalled()

    // Clicking Batal must close modal without sending any request.
    fireEvent.click(screen.getByRole('button', { name: /^Batal$/i }))
    expect(backupApi.apiRetryTenantRestore).not.toHaveBeenCalled()

    // Re-open and click Lanjutkan Indeks Historis -> sends acknowledgeLegacyRecovery: true & refreshes list.
    fireEvent.click(screen.getByRole('button', { name: /Retry ke Explorer/i }))
    await waitFor(() => expect(screen.getByRole('button', { name: /Lanjutkan Indeks Historis/i })).toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: /Lanjutkan Indeks Historis/i }))

    await waitFor(() => {
      expect(backupApi.apiRetryTenantRestore).toHaveBeenCalledTimes(1)
      expect(backupApi.apiRetryTenantRestore).toHaveBeenCalledWith(
        '45e0a8e2-c25a-4d2c-94f5-02a8662f7675',
        { acknowledgeLegacyRecovery: true },
      )
      expect(backupApi.apiListTenantRestoreJournals).toHaveBeenCalledTimes(2)
    })
  })

  it('normal failed journal retry does NOT auto-send acknowledgeLegacyRecovery', async () => {
    const failedJournal: backupApi.TenantRestoreJournal = {
      id: 'journal-failed-1',
      tenant_backup_id: 'bkp-1',
      backup_code: 'sf-rtbkp-20261207-001',
      rt_id: sampleBackup.rt_id,
      actor_role: 'ketua',
      phase: 'failed',
      status: 'failed',
      objects_restored: 0,
      objects_skipped_shared: 0,
      created_at: '2026-12-08T06:00:00Z',
      updated_at: '2026-12-08T06:01:00Z',
    }
    vi.mocked(backupApi.apiListTenantRestoreJournals).mockResolvedValue({
      data: [failedJournal],
      pagination: { page: 1, per_page: 20, total: 1, total_pages: 1 },
    })
    vi.mocked(backupApi.apiRetryTenantRestore).mockResolvedValueOnce({
      ...failedJournal,
      phase: 'pending',
      status: 'pending',
    })

    render(<TenantBackupTab isSuperAdmin={false} />)
    await waitFor(() => expect(screen.getByRole('button', { name: /Retry ke Explorer/i })).toBeInTheDocument())

    fireEvent.click(screen.getByRole('button', { name: /Retry ke Explorer/i }))

    await waitFor(() => {
      expect(backupApi.apiRetryTenantRestore).toHaveBeenCalledTimes(1)
      expect(backupApi.apiRetryTenantRestore).toHaveBeenCalledWith('journal-failed-1')
    })
  })

  it('shows Hapus button according to canDelete permission and handles Batal vs Konfirmasi + error retention', async () => {
    vi.mocked(backupApi.apiDeleteTenantBackup).mockResolvedValueOnce({
      backup_id: 'bkp-1',
      backup_code: 'sf-rtbkp-20261207-001',
      rt_id: sampleBackup.rt_id,
      status: 'deleted',
      artifacts_deleted: 5,
      freed_bytes: 3072,
      message: 'Backup RT dan seluruh artifact-nya berhasil dihapus.',
    })

    // 1. When canDelete=false, Hapus button must NOT be rendered.
    const { unmount } = render(<TenantBackupTab isSuperAdmin={false} canDelete={false} />)
    await waitFor(() => expect(screen.getByText('sf-rtbkp-20261207-001')).toBeInTheDocument())
    expect(screen.queryByRole('button', { name: /Hapus/i })).not.toBeInTheDocument()
    unmount()

    // 2. When canDelete=true (default), clicking Hapus opens confirmation modal showing Backup ID & Kode.
    render(<TenantBackupTab isSuperAdmin={false} />)
    await waitFor(() => expect(screen.getByRole('button', { name: /Hapus/i })).toBeInTheDocument())

    fireEvent.click(screen.getByRole('button', { name: /Hapus/i }))
    await waitFor(() => {
      expect(screen.getByText(/Hapus Backup RT/i)).toBeInTheDocument()
      expect(screen.getByText(/Backup tidak lagi tersedia untuk recovery setelah dihapus/i)).toBeInTheDocument()
      expect(screen.getByText('bkp-1')).toBeInTheDocument()
    })

    // 3. Clicking Batal cancels without calling API.
    fireEvent.click(screen.getByRole('button', { name: /^Batal$/i }))
    expect(backupApi.apiDeleteTenantBackup).not.toHaveBeenCalled()

    // 4. Re-open and confirm Hapus -> calls apiDeleteTenantBackup('bkp-1') and refreshes list.
    fireEvent.click(screen.getAllByRole('button', { name: /Hapus/i })[0])
    await waitFor(() => expect(screen.getByText(/Hapus Backup RT/i)).toBeInTheDocument())
    const deleteButtons = screen.getAllByRole('button', { name: /Hapus/i })
    fireEvent.click(deleteButtons[deleteButtons.length - 1])

    await waitFor(() => {
      expect(backupApi.apiDeleteTenantBackup).toHaveBeenCalledTimes(1)
      expect(backupApi.apiDeleteTenantBackup).toHaveBeenCalledWith('bkp-1')
      expect(backupApi.apiListTenantBackups).toHaveBeenCalledTimes(3) // mount1 + mount2 + post-delete refresh
    })
  })

  it('keeps backup row intact in table when delete API returns error', async () => {
    vi.mocked(backupApi.apiDeleteTenantBackup).mockRejectedValueOnce(new Error('Backup sedang digunakan proses restore'))

    render(<TenantBackupTab isSuperAdmin={false} />)
    await waitFor(() => expect(screen.getByText('sf-rtbkp-20261207-001')).toBeInTheDocument())

    fireEvent.click(screen.getByRole('button', { name: /Hapus/i }))
    await waitFor(() => expect(screen.getByText(/Hapus Backup RT/i)).toBeInTheDocument())
    const deleteButtons = screen.getAllByRole('button', { name: /Hapus/i })
    fireEvent.click(deleteButtons[deleteButtons.length - 1])

    await waitFor(() => {
      expect(backupApi.apiDeleteTenantBackup).toHaveBeenCalledWith('bkp-1')
    })
    // Row must remain visible in the table on failure (no optimistic removal).
    expect(screen.getAllByText('sf-rtbkp-20261207-001').length).toBeGreaterThan(0)
  })

  it('disables Hapus button for running/deleting/retention_hold backups and prevents double submission on HTTP 202', async () => {
    const runningBackup: backupApi.TenantBackup = { ...sampleBackup, id: 'bkp-run', backup_code: 'sf-rtbkp-run', status: 'running' }
    const holdBackup: backupApi.TenantBackup = { ...sampleBackup, id: 'bkp-hold', backup_code: 'sf-rtbkp-hold', retention_hold: true }

    vi.mocked(backupApi.apiListTenantBackups).mockResolvedValue({
      data: [sampleBackup, runningBackup, holdBackup],
      pagination: { page: 1, per_page: 50, total: 3, total_pages: 1 },
    })

    let resolveDelete!: (val: backupApi.TenantBackupDeleteResult) => void
    vi.mocked(backupApi.apiDeleteTenantBackup).mockImplementationOnce(
      () => new Promise<backupApi.TenantBackupDeleteResult>((resolve) => { resolveDelete = resolve }),
    )

    render(<TenantBackupTab isSuperAdmin={false} />)
    await waitFor(() => expect(screen.getByText('sf-rtbkp-hold')).toBeInTheDocument())

    const hapusButtons = screen.getAllByRole('button', { name: /Hapus/i })
    expect(hapusButtons).toHaveLength(3)
    expect(hapusButtons[0]).toBeEnabled()
    expect(hapusButtons[1]).toBeDisabled() // running
    expect(hapusButtons[2]).toBeDisabled() // retention_hold

    // Open confirmation modal for sampleBackup and double-click confirm rapidly while in-flight.
    fireEvent.click(hapusButtons[0])
    await waitFor(() => expect(screen.getByText(/Hapus Backup RT/i)).toBeInTheDocument())
    const allHapus = screen.getAllByRole('button', { name: /Hapus/i })
    const confirmBtn = allHapus[allHapus.length - 1]
    fireEvent.click(confirmBtn)
    fireEvent.click(confirmBtn)

    expect(backupApi.apiDeleteTenantBackup).toHaveBeenCalledTimes(1)

    // Resolve with HTTP 202 (status: 'deleting' queued for backup-worker) -> refreshes list.
    resolveDelete({
      backup_id: 'bkp-1',
      backup_code: 'sf-rtbkp-20261207-001',
      rt_id: sampleBackup.rt_id,
      status: 'deleting',
      artifacts_deleted: 0,
      freed_bytes: 0,
      message: 'Penghapusan backup RT masuk antrean backup-worker.',
    })

    await waitFor(() => {
      expect(backupApi.apiListTenantBackups).toHaveBeenCalledTimes(2)
    })
  })
})
