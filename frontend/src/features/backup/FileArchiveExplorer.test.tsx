import { describe, it, expect, vi, beforeEach, beforeAll } from 'vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { BackupPage } from './BackupPage'
import type { FileArchive } from './backupApi'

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
  if (typeof URL.createObjectURL !== 'function') {
    URL.createObjectURL = vi.fn(() => 'blob:mock-archive-preview')
  }
  if (typeof URL.revokeObjectURL !== 'function') {
    URL.revokeObjectURL = vi.fn()
  }
})

const mockUseAuth = vi.fn()
const mockGetOverview = vi.fn()
const mockGetArchiveTree = vi.fn()
const mockListArchives = vi.fn()
const mockListRestoreSessions = vi.fn()
const mockGetArchiveDetail = vi.fn()
const mockFetchArchiveContentBlob = vi.fn()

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
    apiGetArchiveTree: (...args: unknown[]) => mockGetArchiveTree(...args),
    apiListArchives: (...args: unknown[]) => mockListArchives(...args),
    apiListRestoreSessions: (...args: unknown[]) => mockListRestoreSessions(...args),
    apiGetArchiveDetail: (...args: unknown[]) => mockGetArchiveDetail(...args),
    apiFetchArchiveContentBlob: (...args: unknown[]) => mockFetchArchiveContentBlob(...args),
  }
})

const pngArchive: FileArchive = {
  id: 'arch-png-1',
  storage_object_id: 'so-1',
  owner_scope: 'rt',
  rt_id: 'rt-001',
  rt_name: '001',
  module_code: 'keuangan',
  submenu_code: 'kas',
  category: 'payment_proof',
  entity_type: 'transaction',
  entity_id: 'tx-1',
  entity_label: 'Bukti Kas RT001',
  original_bucket: 'social-finance-payment-proofs',
  original_object_key: 'proofs/rt-001/bukti-kas-001.png',
  archive_bucket: 'social-finance-archive',
  archive_object_key: 'archive/rt-rt-001/keuangan/2026/12/proofs/rt-001/bukti-kas-001.png',
  original_filename: 'bukti-kas-001.png',
  mime_type: 'image/png',
  size_bytes: 2048,
  sha256_checksum: 'sha256png123456',
  uploaded_at: '2026-12-01T10:00:00Z',
  archived_at: '2026-12-08T05:00:00Z',
  verification_status: 'verified',
  storage_tier: 'active',
  previewable: true,
  transaction_ref: {
    found: true,
    entity_type: 'transaction',
    entity_id: 'tx-1',
    reference_no: 'TRX-001',
    description: 'Bukti Kas RT001',
    amount: '150000.00',
    status: 'posted',
  },
}

const pdfArchive: FileArchive = {
  ...pngArchive,
  id: 'arch-pdf-2',
  original_filename: 'laporan-kas.pdf',
  mime_type: 'application/pdf',
  entity_label: 'Dokumen Tanpa Transaksi',
  transaction_ref: { found: false, entity_type: 'document' },
}

describe('File Archive Explorer — Metadata, Transaction Ref & Direct Preview', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockUseAuth.mockReturnValue({
      user: {
        id: 'ketua-1',
        role: 'warga',
        jabatan: 'ketua',
        effectivePermissions: ['backup.overview.read', 'backup.archive.read', 'backup.archive.restore', 'backup.activity.read'],
      },
    })
    mockGetOverview.mockResolvedValue({
      scope: 'rt',
      rt_id: 'rt-001',
      active_storage_bytes: 4096,
      active_files_count: 2,
      archive_storage_bytes: 4096,
      archive_files_count: 2,
      bytes_freed_by_archive: 0,
      bytes_saved_by_optimization: 0,
      eligible_for_archive_count: 0,
      eligible_for_archive_bytes: 0,
      is_same_host_warning: false,
      same_host_warning_message: '',
    })
    mockGetArchiveTree.mockResolvedValue([
      { module_code: 'keuangan', module_label: 'Keuangan', submenu_code: 'kas', submenu_label: 'Kas', file_count: 2, total_bytes: 4096 },
    ])
    mockListArchives.mockResolvedValue({
      data: [pngArchive, pdfArchive],
      pagination: { page: 1, per_page: 20, total: 2, total_pages: 1 },
    })
    mockListRestoreSessions.mockResolvedValue({
      data: [],
      pagination: { page: 1, per_page: 10, total: 0, total_pages: 0 },
    })
  })

  it('displays RT owner, checksum status, transaction metadata in Detail, and opens PNG/PDF direct preview', async () => {
    mockGetArchiveDetail.mockResolvedValueOnce(pngArchive)
    mockFetchArchiveContentBlob.mockResolvedValueOnce({
      blob: new Blob(['png-bytes'], { type: 'image/png' }),
      contentType: 'image/png',
    })
    mockFetchArchiveContentBlob.mockResolvedValueOnce({
      blob: new Blob(['%PDF-1.4'], { type: 'application/pdf' }),
      contentType: 'application/pdf',
    })

    render(<BackupPage />)
    fireEvent.click(screen.getByRole('tab', { name: 'File Archive' }))

    await waitFor(() => {
      expect(screen.getByText('bukti-kas-001.png')).toBeInTheDocument()
      expect(screen.getByText('laporan-kas.pdf')).toBeInTheDocument()
      expect(screen.getAllByText('RT 001').length).toBeGreaterThan(0)
    })

    // Open Detail and verify enriched transaction metadata
    const detailBtns = screen.getAllByRole('button', { name: /Detail/i })
    fireEvent.click(detailBtns[0])
    await waitFor(() => {
      expect(mockGetArchiveDetail).toHaveBeenCalledWith('arch-png-1')
      expect(screen.getByText(/TRX-001/)).toBeInTheDocument()
      expect(screen.getByText(/Rp 150000\.00/)).toBeInTheDocument()
      expect(screen.getByText('sha256png123456')).toBeInTheDocument()
    })

    // Open PNG direct preview from table row
    const previewBtns = screen
      .getAllByRole('button', { name: /Preview/i })
      .filter((b) => b.textContent?.trim() === 'Preview')
    expect(previewBtns.length).toBeGreaterThanOrEqual(2)
    fireEvent.click(previewBtns[0])
    await waitFor(() => {
      expect(mockFetchArchiveContentBlob).toHaveBeenCalledWith('arch-png-1', false)
      expect(screen.getByAltText('bukti-kas-001.png')).toBeInTheDocument()
    })

    // Open PDF direct preview
    fireEvent.click(previewBtns[1])
    await waitFor(() => {
      expect(mockFetchArchiveContentBlob).toHaveBeenCalledWith('arch-pdf-2', false)
      expect(screen.getByTitle('laporan-kas.pdf')).toBeInTheDocument()
    })
  })
})
