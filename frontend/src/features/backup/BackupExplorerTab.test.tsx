import { describe, it, expect, vi, beforeEach } from 'vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { BackupExplorerTab } from './BackupExplorerTab'
import * as backupApi from './backupApi'
import {
  EXPLORER_SEARCH_PLACEHOLDER,
  matchesExplorerObject,
  matchesExplorerRecord,
  normalizeSearchQuery,
} from './explorerSearch'

describe('BackupExplorerTab (Read-Only Historical Browser)', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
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

  it('renders historical snapshot balance (Rp12 jt), modules, and read-only files without live mutation controls', async () => {
    const snap: backupApi.HistoricalExplorerSnapshot = {
      id: 'snap-1',
      backup_type: 'tenant',
      backup_id: 'bkp-1',
      backup_code: 'sf-rtbkp-20261208-12jt',
      scope: 'rt',
      rt_id: 'rt-1',
      rt_name: '001',
      snapshot_at: '2026-12-08T05:00:00Z',
      status: 'ready',
      is_archived: true,
      pinned_in_explorer: false,
      financial_summary: {
        total_income_rupiah: 12000000,
        total_expense_rupiah: 0,
        balance_rupiah: 12000000,
        transaction_count: 1,
        bill_count: 0,
        payment_count: 0,
        fund_location_count: 1,
      },
      modules: [
        {
          key: 'keuangan',
          label: 'Keuangan',
          total_records: 1,
          tables: [{ table: 'transactions', label: 'Transaksi KAS', record_count: 1 }],
        },
      ],
      indexed_object_count: 1,
      indexed_bytes: 1024,
      created_at: '2026-12-08T05:00:00Z',
      updated_at: '2026-12-08T05:00:00Z',
    }

    vi.spyOn(backupApi, 'apiListExplorerSnapshots').mockResolvedValue({ data: [snap] })
    vi.spyOn(backupApi, 'apiGetExplorerSnapshot').mockResolvedValue(snap)
    vi.spyOn(backupApi, 'apiGetExplorerTableRecords').mockResolvedValue({
      data: [{ id: 'tx-1', description: 'Saldo Awal 12 Juta', amount: '12000000.00', status: 'posted' }],
      pagination: { page: 1, per_page: 15, total: 1, total_pages: 1 },
    })
    vi.spyOn(backupApi, 'apiListExplorerObjects').mockResolvedValue({
      data: [
        {
          id: 'obj-1',
          snapshot_id: 'snap-1',
          backup_type: 'tenant',
          backup_id: 'bkp-1',
          rt_id: 'rt-1',
          module: 'keuangan',
          original_key: 'community/rt-1/profile/bukti.png',
          source_backup_bucket: 'social-finance-backups',
          source_backup_key: 'tenants/rt-1/bkp-1/objects/bukti.png',
          explorer_bucket: 'social-finance-archive',
          explorer_key: 'explorer/tenant/bkp-1/community/rt-1/profile/bukti.png',
          content_type: 'image/png',
          size_bytes: 1024,
          sha256: 'abc123',
          is_shared: false,
          created_at: '2026-12-08T05:00:00Z',
        },
      ],
      pagination: { page: 1, per_page: 15, total: 1, total_pages: 1 },
    })

    render(<BackupExplorerTab isSuperAdmin={false} />)

    await waitFor(
      () => {
        expect(screen.getByText(/Backup Explorer — Mode Read-Only Terisolasi/i)).toBeInTheDocument()
        expect(screen.getByText(/Ringkasan Snapshot — sf-rtbkp-20261208-12jt/i)).toBeInTheDocument()
        expect(screen.getByText('Saldo Awal 12 Juta')).toBeInTheDocument()
      },
      { timeout: 3000 },
    )

    // Ensure ZERO destructive/write controls exist in Backup Explorer
    expect(screen.queryByRole('button', { name: /Hapus/i })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /Upload/i })).not.toBeInTheDocument()
  })

  it('displays transaction reference numbers for KAS Masuk, KAS Keluar, Pembayaran Iuran, fallback for missing reference, and Detail modal', async () => {
    const snap: backupApi.HistoricalExplorerSnapshot = {
      id: 'snap-rt2',
      backup_type: 'tenant',
      backup_id: 'bkp-rt2',
      backup_code: 'sf-rtbkp-20261208-052506-7aae33',
      scope: 'rt',
      rt_id: 'rt-2',
      rt_name: '002',
      snapshot_at: '2026-12-08T05:25:06Z',
      status: 'ready',
      is_archived: false,
      pinned_in_explorer: false,
      financial_summary: {
        total_income_rupiah: 1500000,
        total_expense_rupiah: 300000,
        balance_rupiah: 1200000,
        balance_verifiable: true,
        balance_verification_note: 'Terverifikasi dari buku besar snapshot.',
        transaction_count: 3,
        posted_transaction_count: 3,
        income_transaction_count: 2,
        expense_transaction_count: 1,
        bill_count: 2,
        payment_count: 1,
        fund_location_count: 1,
      },
      modules: [
        {
          key: 'keuangan',
          label: 'Keuangan',
          total_records: 5,
          tables: [
            { table: 'kas_masuk', label: 'KAS Masuk', record_count: 1 },
            { table: 'kas_keluar', label: 'KAS Keluar', record_count: 2 },
            { table: 'payments', label: 'Pembayaran Iuran', record_count: 1 },
            { table: 'bills', label: 'Tagihan Iuran', record_count: 1 },
          ],
        },
      ],
      indexed_object_count: 0,
      indexed_bytes: 0,
      created_at: '2026-12-08T05:25:06Z',
      updated_at: '2026-12-08T05:25:06Z',
    }

    vi.spyOn(backupApi, 'apiListExplorerSnapshots').mockResolvedValue({ data: [snap] })
    vi.spyOn(backupApi, 'apiGetExplorerSnapshot').mockResolvedValue(snap)
    vi.spyOn(backupApi, 'apiListExplorerObjects').mockResolvedValue({
      data: [],
      pagination: { page: 1, per_page: 15, total: 0, total_pages: 0 },
    })
    vi.spyOn(backupApi, 'apiGetExplorerTableRecords').mockImplementation(async (_id, table) => {
      if (table === 'kas_masuk') {
        return {
          data: [
            {
              id: 'tx-in-1',
              reference_no: 'KAS-20261110-00001',
              occurred_at: '2026-11-10T05:00:00Z',
              category_name: 'Iuran Warga',
              amount: '1500000.00',
              status: 'posted',
              description: 'Setoran Iuran Bulanan',
              actor_label: 'bendahara-002',
            },
          ],
          pagination: { page: 1, per_page: 15, total: 1, total_pages: 1 },
        }
      }
      if (table === 'kas_keluar') {
        return {
          data: [
            {
              id: 'tx-out-1',
              reference_no: 'KAS-20261112-00001',
              occurred_at: '2026-11-12T05:00:00Z',
              category_name: 'Kebersihan',
              amount: '300000.00',
              status: 'posted',
              description: 'Beli Sapu',
            },
            {
              id: 'tx-out-legacy',
              reference_no: null,
              occurred_at: '2026-11-13T05:00:00Z',
              category_name: 'Kebersihan',
              amount: '50000.00',
              status: 'posted',
              description: 'Transaksi Lama',
            },
          ],
          pagination: { page: 1, per_page: 15, total: 2, total_pages: 1 },
        }
      }
      if (table === 'payments') {
        return {
          data: [
            {
              id: 'pay-1',
              payment_no: 'PAY-20261110-00001',
              paid_at: '2026-11-10T06:00:00Z',
              payer_label: 'Budi Santoso (Blok A-01)',
              due_name: 'IPL 2026',
              period: '2026-11',
              amount: '1200000.00',
              status: 'APPROVED',
              notes: 'Lunas',
            },
          ],
          pagination: { page: 1, per_page: 15, total: 1, total_pages: 1 },
        }
      }
      return {
        data: [
          {
            id: 'bill-1',
            period: '2026-11',
            due_name: 'IPL 2026',
            household_label: 'Budi Santoso (Blok A-01)',
            amount: '100000.00',
            due_date: '2026-11-10',
            status: 'paid',
            payment_numbers: 'PAY-20261110-00001',
          },
        ],
        pagination: { page: 1, per_page: 15, total: 1, total_pages: 1 },
      }
    })

    render(<BackupExplorerTab isSuperAdmin={false} />)

    // KAS Masuk renders reference_no and snapshot disclaimer.
    await waitFor(() => {
      expect(screen.getByText('KAS-20261110-00001')).toBeInTheDocument()
      expect(screen.getByText(/bukan saldo operasional saat ini/i)).toBeInTheDocument()
    })

    // Switch to KAS Keluar -> shows genuine reference + honest fallback for null reference_no.
    fireEvent.click(screen.getByRole('button', { name: /KAS Keluar \(2\)/i }))
    await waitFor(() => {
      expect(screen.getByText('KAS-20261112-00001')).toBeInTheDocument()
      expect(screen.getByText('Tidak tersedia pada data historis')).toBeInTheDocument()
    })

    // Switch to Pembayaran Iuran -> shows PAY-... reference + enriched payer.
    fireEvent.click(screen.getByRole('button', { name: /Pembayaran Iuran \(1\)/i }))
    await waitFor(() => {
      expect(screen.getByText('PAY-20261110-00001')).toBeInTheDocument()
      expect(screen.getByText('Budi Santoso (Blok A-01)')).toBeInTheDocument()
    })

    // Open Detail modal -> renders Indonesian label-value descriptions.
    fireEvent.click(screen.getByRole('button', { name: /Detail/i }))
    await waitFor(() => {
      expect(screen.getByText(/Detail Data Historis — Pembayaran Iuran/i)).toBeInTheDocument()
    })
  })

  it('displays unverifiable balance warning when balance_verifiable is false (e.g. System Backup)', async () => {
    const sysSnap: backupApi.HistoricalExplorerSnapshot = {
      id: 'snap-sys',
      backup_type: 'system',
      backup_id: 'bkp-sys',
      backup_code: 'sf-sysbkp-20261208-001',
      scope: 'system',
      snapshot_at: '2026-12-08T05:00:00Z',
      status: 'ready',
      is_archived: false,
      pinned_in_explorer: false,
      financial_summary: {
        total_income_rupiah: 0,
        total_expense_rupiah: 0,
        balance_rupiah: 0,
        balance_verifiable: false,
        balance_verification_note: 'Snapshot System Backup hanya memuat ringkasan jumlah tabel.',
        transaction_count: 10,
        bill_count: 20,
        payment_count: 5,
        fund_location_count: 2,
      },
      modules: [],
      indexed_object_count: 0,
      indexed_bytes: 0,
      created_at: '2026-12-08T05:00:00Z',
      updated_at: '2026-12-08T05:00:00Z',
    }

    vi.spyOn(backupApi, 'apiListExplorerSnapshots').mockResolvedValue({ data: [sysSnap] })
    vi.spyOn(backupApi, 'apiGetExplorerSnapshot').mockResolvedValue(sysSnap)
    vi.spyOn(backupApi, 'apiListExplorerObjects').mockResolvedValue({
      data: [],
      pagination: { page: 1, per_page: 15, total: 0, total_pages: 0 },
    })

    render(<BackupExplorerTab isSuperAdmin={true} />)

    await waitFor(() => {
      expect(screen.getByText(/Saldo Historis Belum Dapat Diverifikasi/i)).toBeInTheDocument()
      expect(screen.getByText(/Snapshot System Backup hanya memuat ringkasan jumlah tabel/i)).toBeInTheDocument()
    })
  })

  it('supports universal live search across modules, clear search, empty state, and preserves financial summary', async () => {
    const snap: backupApi.HistoricalExplorerSnapshot = {
      id: 'snap-search',
      backup_type: 'tenant',
      backup_id: 'bkp-search',
      backup_code: 'sf-rtbkp-20261208-search',
      scope: 'rt',
      rt_id: 'rt-2',
      rt_name: '002',
      snapshot_at: '2026-12-08T05:25:06Z',
      status: 'ready',
      is_archived: false,
      pinned_in_explorer: false,
      financial_summary: {
        total_income_rupiah: 1500000,
        total_expense_rupiah: 300000,
        balance_rupiah: 1200000,
        balance_verifiable: true,
        transaction_count: 2,
        posted_transaction_count: 2,
        income_transaction_count: 1,
        expense_transaction_count: 1,
        bill_count: 1,
        payment_count: 1,
        fund_location_count: 1,
      },
      modules: [
        {
          key: 'keuangan',
          label: 'Keuangan',
          total_records: 2,
          tables: [
            { table: 'kas_masuk', label: 'KAS Masuk', record_count: 2 },
            { table: 'payments', label: 'Pembayaran Iuran', record_count: 1 },
          ],
        },
      ],
      indexed_object_count: 1,
      indexed_bytes: 2048,
      created_at: '2026-12-08T05:25:06Z',
      updated_at: '2026-12-08T05:25:06Z',
    }

    const allKasMasuk = [
      {
        id: 'tx-1',
        reference_no: 'PAY-20261110-00001',
        occurred_at: '2026-11-10T05:00:00Z',
        category_name: 'Iuran Warga',
        amount: '1200000.00',
        status: 'posted',
        description: 'Pembayaran Iuran Budi',
      },
      {
        id: 'tx-2',
        reference_no: 'KAS-20261111-00001',
        occurred_at: '2026-11-11T05:00:00Z',
        category_name: 'Donasi',
        amount: '300000.00',
        status: 'posted',
        description: 'Sumbangan Pos Kamling',
      },
    ]

    vi.spyOn(backupApi, 'apiListExplorerSnapshots').mockResolvedValue({ data: [snap] })
    vi.spyOn(backupApi, 'apiGetExplorerSnapshot').mockResolvedValue(snap)
    vi.spyOn(backupApi, 'apiListExplorerObjects').mockResolvedValue({
      data: [],
      pagination: { page: 1, per_page: 15, total: 0, total_pages: 0 },
    })
    const tableSpy = vi.spyOn(backupApi, 'apiGetExplorerTableRecords').mockImplementation(
      async (_id, _table, _page, _perPage, q) => {
        const filtered = q ? allKasMasuk.filter((r) => matchesExplorerRecord(r, q)) : allKasMasuk
        return {
          data: filtered,
          pagination: { page: 1, per_page: 15, total: filtered.length, total_pages: 1 },
        }
      },
    )

    render(<BackupExplorerTab isSuperAdmin={false} />)

    const searchInput = await screen.findByPlaceholderText(EXPLORER_SEARCH_PLACEHOLDER)
    await waitFor(() => expect(screen.getByText('PAY-20261110-00001')).toBeInTheDocument())

    // Live search with extra spaces & mixed case -> filters to 1 row, keeps financial summary intact.
    fireEvent.change(searchInput, { target: { value: '  pay-20261110   budi  ' } })
    await waitFor(() => {
      expect(tableSpy).toHaveBeenCalledWith('snap-search', 'kas_masuk', 1, 15, 'pay-20261110 budi')
      expect(screen.getByText(/hasil pencarian untuk/i)).toBeInTheDocument()
      expect(screen.getByText('PAY-20261110-00001')).toBeInTheDocument()
      expect(screen.queryByText('KAS-20261111-00001')).not.toBeInTheDocument()
    })
    // Financial summary must NOT change when filtering.
    expect(screen.getAllByText(/Rp\s*1\.200\.000/).length).toBeGreaterThanOrEqual(1)
    expect(screen.getByText(/Rp\s*1\.500\.000/)).toBeInTheDocument()
    expect(screen.getByText(/Rp\s*300\.000/)).toBeInTheDocument()

    // Unmatched search shows informative empty state + Hapus Pencarian button.
    fireEvent.change(searchInput, { target: { value: 'tidak-cocok-xyz' } })
    await waitFor(() => {
      expect(screen.getByText(/Tidak ditemukan data yang cocok dengan "tidak-cocok-xyz"/i)).toBeInTheDocument()
    })

    // Click Hapus Pencarian -> resets query & restores both rows.
    fireEvent.click(screen.getByRole('button', { name: /Hapus Pencarian/i }))
    await waitFor(() => {
      expect(screen.getByText('KAS-20261111-00001')).toBeInTheDocument()
      expect(screen.getByText('PAY-20261110-00001')).toBeInTheDocument()
    })
  })
})

describe('explorerSearch reusable utility', () => {
  it('normalizes extra spaces & case and matches PAY/KAS refs, amounts, status aliases, and file metadata', () => {
    expect(normalizeSearchQuery('   PAY-20261110   Budi  ')).toBe('pay-20261110 budi')

    const paymentRow = {
      id: 'pay-1',
      payment_no: 'PAY-20261110-00001',
      payer_label: 'Budi Santoso (Blok A-01)',
      amount: '1200000.00',
      status: 'APPROVED',
      notes: 'Lunas tahunan',
    }
    expect(matchesExplorerRecord(paymentRow, 'pay-20261110')).toBe(true)
    expect(matchesExplorerRecord(paymentRow, 'budi 1200000 disetujui')).toBe(true)
    expect(matchesExplorerRecord(paymentRow, '1.200.000')).toBe(true)
    expect(matchesExplorerRecord(paymentRow, 'tidak-ada')).toBe(false)

    const fileObj: backupApi.HistoricalExplorerObject = {
      id: 'obj-1',
      snapshot_id: 'snap-1',
      backup_type: 'tenant',
      backup_id: 'bkp-1',
      module: 'keuangan',
      original_key: 'payments/rt2/bukti-transfer-nov.png',
      source_backup_bucket: 'social-finance-backups',
      source_backup_key: 'tenants/rt2/bkp/objects/bukti.png',
      explorer_bucket: 'social-finance-archive',
      explorer_key: 'explorer/tenant/bkp/payments/rt2/bukti-transfer-nov.png',
      content_type: 'image/png',
      size_bytes: 2048,
      sha256: 'deadbeef1234',
      is_shared: false,
      created_at: '2026-12-08T05:00:00Z',
    }
    expect(matchesExplorerObject(fileObj, 'bukti-transfer image/png')).toBe(true)
    expect(matchesExplorerObject(fileObj, 'deadbeef')).toBe(true)
    expect(matchesExplorerObject(fileObj, 'application/pdf')).toBe(false)
  })
})
