import { describe, it, expect, vi, beforeEach, beforeAll } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import { BackupPage } from './BackupPage'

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
  }
})

describe('BackupPage RBAC & Capacity Warning Popup', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('shows all 6 tabs and pops up capacity warning modal for SuperAdmin when near limit', async () => {
    mockUseAuth.mockReturnValue({
      user: { id: 'u1', system_role: 'super_admin', role: 'super_admin' },
    })
    mockGetOverview.mockResolvedValue({
      scope: 'global',
      active_storage_bytes: 1024 * 1024,
      active_files_count: 12,
      archive_storage_bytes: 2 * 1024 * 1024,
      archive_files_count: 5,
      backup_storage_bytes: 17 * 1024 * 1024 * 1024,
      generated_backup_count: 9,
      imported_backup_count: 1,
      bytes_freed_by_archive: 2 * 1024 * 1024,
      bytes_saved_by_optimization: 512 * 1024,
      eligible_for_archive_count: 3,
      eligible_for_archive_bytes: 300 * 1024,
      is_same_host_warning: true,
      same_host_warning_message: 'Backup berada pada VPS yang sama.',
      capacity_status: {
        status: 'warning',
        can_create_backup: true,
        can_import_backup: true,
        generated_sets_used: 9,
        imported_sets_count: 1,
        sets_counted_toward_cap: 9,
        max_backup_sets: 10,
        sets_percent: 90,
        backup_storage_used_bytes: 17 * 1024 * 1024 * 1024,
        max_backup_storage_bytes: 20 * 1024 * 1024 * 1024,
        storage_percent: 85,
        host_disk_total_bytes: 60 * 1024 * 1024 * 1024,
        host_disk_free_bytes: 12 * 1024 * 1024 * 1024,
        host_disk_used_percent: 80,
        min_free_disk_bytes: 8 * 1024 * 1024 * 1024,
        warning_threshold_percent: 80,
        reasons: ['Jumlah System Backup Sets mencapai 90.0% (9/10).'],
      },
    })

    render(<BackupPage />)

    expect(screen.getByRole('tab', { name: 'Overview' })).toBeInTheDocument()
    expect(screen.getByRole('tab', { name: 'Retention Settings' })).toBeInTheDocument()
    expect(screen.getByRole('tab', { name: 'Archive Storage' })).toBeInTheDocument()
    expect(screen.getByRole('tab', { name: 'File Archive' })).toBeInTheDocument()
    expect(screen.getByRole('tab', { name: 'System Backup' })).toBeInTheDocument()
    expect(screen.getByRole('tab', { name: 'Activity Log' })).toBeInTheDocument()

    await waitFor(() => {
      expect(screen.getByText('Peringatan Kapasitas System Backup')).toBeInTheDocument()
    })
  })

  it('hides System Backup tab for Ketua RT while exposing RT-scoped archive tabs', async () => {
    mockUseAuth.mockReturnValue({
      user: {
        id: 'u2',
        role: 'pengurus',
        jabatan: 'ketua',
        effectivePermissions: ['backup.overview.read', 'backup.archive.read', 'backup.archive.restore', 'backup.activity.read'],
      },
    })
    mockGetOverview.mockResolvedValue({
      scope: 'rt',
      rt_id: 'rt-1',
      active_storage_bytes: 1024,
      active_files_count: 2,
      archive_storage_bytes: 2048,
      archive_files_count: 4,
      bytes_freed_by_archive: 2048,
      bytes_saved_by_optimization: 512,
      eligible_for_archive_count: 0,
      eligible_for_archive_bytes: 0,
      is_same_host_warning: true,
      same_host_warning_message: 'Backup berada pada VPS yang sama.',
    })

    render(<BackupPage />)

    expect(screen.getByRole('tab', { name: 'Overview' })).toBeInTheDocument()
    expect(screen.getByRole('tab', { name: 'File Archive' })).toBeInTheDocument()
    expect(screen.queryByRole('tab', { name: 'System Backup' })).not.toBeInTheDocument()

    await waitFor(() => {
      expect(screen.getByText('4 file arsip')).toBeInTheDocument()
    })
  })
})
