import { useState, useEffect, useCallback } from 'react'
import {
  ReloadOutlined,
  BookOutlined,
  FilePdfOutlined,
  FileExcelOutlined,
  LockOutlined,
  CheckCircleOutlined,
} from '@ant-design/icons'
import {
  GuestBookEntry,
  GuestBookAccessStatus,
  apiListSecurityGuestBooks,
  apiGetGuestBookAccess,
  apiExportGuestBooks,
} from './securityApi'
import { triggerBrowserBlobDownload, friendlyExportErrorMessage } from './gpsUtils'
import { SearchBox } from '@/components/SearchBox'
import { FilterDropdown } from '@/components/FilterDropdown'
import { Pagination } from '@/components/Pagination'
import { Badge } from '@/components/Badge'

type FilterStatus = 'semua' | 'active' | 'checked_out'

const guestStatusFilterOptions: { value: FilterStatus; label: string }[] = [
  { value: 'semua', label: 'Semua' },
  { value: 'active', label: 'Masih Berkunjung' },
  { value: 'checked_out', label: 'Sudah Keluar' },
]

function formatDateTime(iso?: string | null): string {
  if (!iso) return '-'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleString('id-ID', {
    day: '2-digit',
    month: 'short',
    year: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  })
}

function getErrMsg(err: unknown, fallback: string): string {
  if (err && typeof err === 'object' && 'response' in err) {
    const r = (err as { response?: { data?: { error?: { message?: string } } } }).response
    if (r?.data?.error?.message) return r.data.error.message
  }
  if (err instanceof Error) return err.message
  return fallback
}

// Column width styles matching Warga's approach
const colStyles = {
  guestName: { minWidth: 160, textAlign: 'left' as const, whiteSpace: 'nowrap' as const },
  phone: { width: 140, minWidth: 140, maxWidth: 140, textAlign: 'center' as const, fontFamily: 'monospace', whiteSpace: 'nowrap' as const },
  purpose: { minWidth: 160, textAlign: 'left' as const, whiteSpace: 'nowrap' as const },
  destination: { minWidth: 160, textAlign: 'left' as const, whiteSpace: 'nowrap' as const },
  vehicle: { width: 130, minWidth: 130, maxWidth: 130, textAlign: 'center' as const, whiteSpace: 'nowrap' as const },
  checkedIn: { width: 150, minWidth: 150, maxWidth: 150, textAlign: 'left' as const, whiteSpace: 'nowrap' as const },
  checkedOut: { width: 150, minWidth: 150, maxWidth: 150, textAlign: 'left' as const, whiteSpace: 'nowrap' as const },
  action: { width: 80, minWidth: 80, maxWidth: 80, textAlign: 'center' as const, whiteSpace: 'nowrap' as const },
}

export function BukuTamuPage() {
  const [accessChecking, setAccessChecking] = useState(true)
  const [accessStatus, setAccessStatus] = useState<GuestBookAccessStatus | null>(null)
  const [loading, setLoading] = useState(false)
  const [guestBooks, setGuestBooks] = useState<GuestBookEntry[]>([])
  const [guestTotal, setGuestTotal] = useState(0)
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)
  const [guestFilter, setGuestFilter] = useState<{
    status?: string
    search?: string
    date_from?: string
    date_to?: string
  }>({})
  const [filterType, setFilterType] = useState<FilterStatus>('semua')
  const [errorMessage, setErrorMessage] = useState<string | null>(null)
  const [exportingFormat, setExportingFormat] = useState<'pdf' | 'xlsx' | null>(null)
  const [exportSuccess, setExportSuccess] = useState<string | null>(null)

  const canAccess = accessStatus ? accessStatus.can_access : !accessChecking

  const checkAccess = useCallback(async () => {
    setAccessChecking(true)
    setErrorMessage(null)
    try {
      const status = await apiGetGuestBookAccess()
      setAccessStatus(status)
      if (!status.can_access) {
        setGuestBooks([])
        setGuestTotal(0)
      }
      return status.can_access
    } catch (err) {
      const msg = getErrMsg(err, 'Akses Buku Tamu tidak diizinkan.')
      setAccessStatus({
        active_method: 'qr_code',
        can_access: false,
        can_write: false,
        is_on_duty: false,
        access_mode: 'denied',
        reason: 'forbidden',
        message: msg,
      })
      setGuestBooks([])
      setGuestTotal(0)
      return false
    } finally {
      setAccessChecking(false)
    }
  }, [])

  useEffect(() => {
    void checkAccess()
  }, [checkAccess])

  const loadGuestBooks = useCallback(
    async (p = page, size = pageSize) => {
      if (accessChecking || (accessStatus && !accessStatus.can_access)) {
        return
      }
      setLoading(true)
      setErrorMessage(null)
      try {
        const res = await apiListSecurityGuestBooks({
          status: guestFilter.status,
          search: guestFilter.search,
          date_from: guestFilter.date_from,
          date_to: guestFilter.date_to,
          page: p,
          page_size: size,
        })
        setGuestBooks(res.data ?? [])
        setGuestTotal(res.pagination?.total ?? 0)
      } catch (err) {
        const msg = getErrMsg(err, 'Gagal memuat buku tamu')
        const status =
          err && typeof err === 'object' && 'status' in err
            ? (err as { status?: number }).status
            : undefined
        if (status === 403) {
          setAccessStatus({
            active_method: accessStatus?.active_method ?? 'qr_code',
            can_access: false,
            can_write: false,
            is_on_duty: false,
            access_mode: 'denied',
            reason: 'forbidden',
            message: msg,
          })
          setGuestBooks([])
          setGuestTotal(0)
        } else {
          setErrorMessage(msg)
        }
      } finally {
        setLoading(false)
      }
    },
    [accessChecking, accessStatus, guestFilter, page, pageSize],
  )

  useEffect(() => {
    if (!accessChecking && canAccess) {
      void loadGuestBooks(1, pageSize)
    }
  }, [accessChecking, canAccess, loadGuestBooks, pageSize])

  const handleSearch = useCallback((value: string) => {
    setGuestFilter((prev) => ({ ...prev, search: value || undefined }))
    setPage(1)
  }, [])

  const handleFilterChange = useCallback((value: FilterStatus) => {
    setFilterType(value)
    setPage(1)
    setGuestFilter((prev) => ({
      ...prev,
      status: value === 'semua' ? undefined : value,
    }))
  }, [])

  const handleDateChange = useCallback((field: 'date_from' | 'date_to', value: string) => {
    setPage(1)
    setGuestFilter((prev) => ({
      ...prev,
      [field]: value || undefined,
    }))
  }, [])

  const handlePageChange = useCallback((p: number) => {
    if (p >= 1) {
      setPage(p)
      void loadGuestBooks(p, pageSize)
    }
  }, [loadGuestBooks, pageSize])

  const handlePageSizeChange = useCallback((newSize: number) => {
    setPageSize(newSize)
    setPage(1)
  }, [])

  const handleRefresh = useCallback(() => {
    void loadGuestBooks(page, pageSize)
  }, [loadGuestBooks, page, pageSize])

  const handleExport = useCallback(
    async (format: 'pdf' | 'xlsx') => {
      if (exportingFormat !== null || !canAccess) return
      if (guestFilter.date_from && guestFilter.date_to && guestFilter.date_from > guestFilter.date_to) {
        setErrorMessage('Tanggal mulai tidak boleh lebih besar dari tanggal selesai.')
        return
      }
      setExportingFormat(format)
      setErrorMessage(null)
      setExportSuccess(null)
      try {
        const res = await apiExportGuestBooks(format, {
          status: guestFilter.status,
          search: guestFilter.search,
          date_from: guestFilter.date_from,
          date_to: guestFilter.date_to,
        })
        triggerBrowserBlobDownload(res.blob, res.filename)
        setExportSuccess(`Laporan Buku Tamu berhasil diunduh: ${res.filename}`)
      } catch (err) {
        const status =
          err && typeof err === 'object' && 'status' in err
            ? (err as { status?: number }).status
            : undefined
        const msg = friendlyExportErrorMessage(err, `Gagal mengekspor laporan Buku Tamu (${format.toUpperCase()}).`)
        if (status === 403) {
          setAccessStatus({
            active_method: accessStatus?.active_method ?? 'qr_code',
            can_access: false,
            can_write: false,
            is_on_duty: false,
            access_mode: 'denied',
            reason: 'forbidden',
            message: msg,
          })
          setGuestBooks([])
          setGuestTotal(0)
        } else {
          setErrorMessage(msg)
        }
      } finally {
        setExportingFormat(null)
      }
    },
    [exportingFormat, canAccess, guestFilter, accessStatus?.active_method],
  )

  const total = guestTotal
  const totalPages = Math.ceil(total / pageSize) || 1

  return (
    <>
      {/* PageHeader — same pattern as Warga */}
      <div className="sf-page-header-surface">
        <div className="sf-page-header-left">
          <span className="sf-page-header-icon">
            <BookOutlined style={{ fontSize: 14 }} />
          </span>
          <div className="sf-page-header-copy">
            <div className="sf-page-header-title-text">Buku Tamu RT</div>
            <div className="sf-page-header-subtitle">
              Daftar kunjungan tamu dan status checkout di lingkungan RT
            </div>
          </div>
        </div>
      </div>

      {/* Content surface */}
      <div className="sf-content-surface">
        {accessChecking ? (
          <div className="sf-loading-banner">
            Memeriksa akses Buku Tamu...
          </div>
        ) : !canAccess ? (
          <div
            data-testid="guest-book-access-blocked"
            role="alert"
            style={{
              padding: '28px 20px',
              textAlign: 'center',
              borderRadius: 'var(--sf-radius-md)',
              border: '1px solid var(--sf-border)',
              background: 'var(--sf-surface-subtle, #f8fafc)',
            }}
          >
            <LockOutlined style={{ fontSize: 28, color: '#d97706', marginBottom: 10 }} />
            <div style={{ fontWeight: 700, fontSize: 15, marginBottom: 6 }}>
              Akses Buku Tamu Terbatas
            </div>
            <div style={{ color: 'var(--sf-text-muted)', fontSize: 13, maxWidth: 460, margin: '0 auto 14px' }}>
              {accessStatus?.message ||
                'Menu Buku Tamu hanya dapat diakses saat absensi GPS aktif dan Anda sedang dalam sesi jaga (Check-In).'}
            </div>
            <button
              type="button"
              className="sf-btn-secondary"
              onClick={() => void checkAccess()}
              style={{ padding: '6px 14px', fontSize: 12, display: 'inline-flex', alignItems: 'center', gap: 6 }}
            >
              <ReloadOutlined style={{ fontSize: 13 }} />
              Periksa Ulang Akses
            </button>
          </div>
        ) : (
          <>
            {/* Toolbar */}
            <div className="sf-list-toolbar">
              <div className="sf-list-toolbar-left" style={{ display: 'flex', gap: '8px', alignItems: 'center', flexWrap: 'wrap' }}>
                {/* Filter dropdown */}
                <FilterDropdown
                  value={filterType}
                  options={guestStatusFilterOptions}
                  onChange={handleFilterChange}
                  ariaLabel="Status kunjungan"
                />

                {/* Search */}
                <SearchBox
                  value={guestFilter.search ?? ''}
                  onChange={(v) => setGuestFilter((p) => ({ ...p, search: v || undefined }))}
                  onSearch={handleSearch}
                  placeholder="Cari nama / tujuan / plat..."
                />

                {/* Optional Date Range Filter */}
                <input
                  type="date"
                  aria-label="Tanggal mulai"
                  data-testid="guest-book-date-from"
                  value={guestFilter.date_from ?? ''}
                  onChange={(e) => handleDateChange('date_from', e.target.value)}
                  style={{
                    height: 32,
                    padding: '0 8px',
                    fontSize: 12,
                    borderRadius: 6,
                    border: '1px solid var(--sf-border)',
                    background: 'var(--sf-surface)',
                    color: 'var(--sf-text)',
                  }}
                />
                <input
                  type="date"
                  aria-label="Tanggal selesai"
                  data-testid="guest-book-date-to"
                  value={guestFilter.date_to ?? ''}
                  onChange={(e) => handleDateChange('date_to', e.target.value)}
                  style={{
                    height: 32,
                    padding: '0 8px',
                    fontSize: 12,
                    borderRadius: 6,
                    border: '1px solid var(--sf-border)',
                    background: 'var(--sf-surface)',
                    color: 'var(--sf-text)',
                  }}
                />
              </div>

              {/* Action buttons */}
              <div className="sf-list-toolbar-right" style={{ display: 'flex', gap: '8px', alignItems: 'center', flexWrap: 'wrap' }}>
                <button
                  type="button"
                  data-testid="guest-book-export-pdf"
                  disabled={exportingFormat !== null || loading}
                  onClick={() => void handleExport('pdf')}
                  style={{
                    padding: '6px 14px',
                    fontSize: '12px',
                    fontWeight: 600,
                    display: 'inline-flex',
                    alignItems: 'center',
                    gap: '6px',
                    borderRadius: 6,
                    border: '1px solid #dc2626',
                    background: '#dc2626',
                    color: '#ffffff',
                    cursor: exportingFormat !== null || loading ? 'not-allowed' : 'pointer',
                    opacity: exportingFormat !== null || loading ? 0.65 : 1,
                  }}
                >
                  <FilePdfOutlined style={{ fontSize: 13 }} />
                  {exportingFormat === 'pdf' ? 'Mengekspor...' : 'Export PDF'}
                </button>
                <button
                  type="button"
                  data-testid="guest-book-export-xlsx"
                  disabled={exportingFormat !== null || loading}
                  onClick={() => void handleExport('xlsx')}
                  style={{
                    padding: '6px 14px',
                    fontSize: '12px',
                    fontWeight: 600,
                    display: 'inline-flex',
                    alignItems: 'center',
                    gap: '6px',
                    borderRadius: 6,
                    border: '1px solid #16a34a',
                    background: '#16a34a',
                    color: '#ffffff',
                    cursor: exportingFormat !== null || loading ? 'not-allowed' : 'pointer',
                    opacity: exportingFormat !== null || loading ? 0.65 : 1,
                  }}
                >
                  <FileExcelOutlined style={{ fontSize: 13 }} />
                  {exportingFormat === 'xlsx' ? 'Mengekspor...' : 'Export XLSX'}
                </button>
                <button
                  type="button"
                  className="sf-btn-secondary"
                  onClick={handleRefresh}
                  style={{
                    padding: '6px 14px',
                    fontSize: '12px',
                    display: 'inline-flex',
                    alignItems: 'center',
                    gap: '6px',
                  }}
                >
                  <ReloadOutlined style={{ fontSize: 13 }} />
                  Refresh
                </button>
              </div>
            </div>

            {/* Export Success */}
            {exportSuccess && (
              <div className="sf-success-banner" role="status" style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
                <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
                  <CheckCircleOutlined />
                  {exportSuccess}
                </span>
                <button
                  type="button"
                  aria-label="Tutup notifikasi"
                  onClick={() => setExportSuccess(null)}
                  style={{ background: 'none', border: 'none', cursor: 'pointer', color: 'inherit' }}
                >
                  &times;
                </button>
              </div>
            )}

            {/* Error */}
            {errorMessage && (
              <div className="sf-error-banner" role="alert">
                {errorMessage}
              </div>
            )}

            {/* Loading */}
            {loading && (
              <div className="sf-loading-banner">
                Memuat data buku tamu...
              </div>
            )}

            {/* Empty */}
            {!loading && !errorMessage && guestBooks.length === 0 && (
              <div className="sf-empty-banner">
                Tidak ada data buku tamu.
              </div>
            )}

            {/* Guest Book Table */}
            {!loading && guestBooks.length > 0 && (
              <div className="table-wrapper">
                <table className="sf-warga-table" style={{ width: 'max-content', minWidth: '100%', tableLayout: 'auto' }}>
                  <thead>
                    <tr>
                      <th className="col-name" style={colStyles.guestName}>NAMA TAMU</th>
                      <th className="col-phone" style={colStyles.phone}>NO. HP</th>
                      <th className="col-purpose" style={colStyles.purpose}>KEPERLUAN</th>
                      <th className="col-destination" style={colStyles.destination}>TUJUAN</th>
                      <th className="col-vehicle" style={colStyles.vehicle}>KENDARAAN</th>
                      <th className="col-checked-in" style={colStyles.checkedIn}>MASUK</th>
                      <th className="col-checked-out" style={colStyles.checkedOut}>KELUAR</th>
                    </tr>
                  </thead>
                  <tbody>
                    {guestBooks.map((entry) => (
                      <tr key={entry.id}>
                        {/* 1. NAMA TAMU */}
                        <td className="col-name" style={{ ...colStyles.guestName, fontWeight: 600 }}>
                          {entry.guest_name}
                        </td>

                        {/* 2. NO. HP */}
                        <td className="col-phone" style={colStyles.phone}>
                          {entry.phone_masked || entry.phone || '\u2014'}
                        </td>

                        {/* 3. KEPERLUAN */}
                        <td className="col-purpose" style={colStyles.purpose}>
                          {entry.purpose || '\u2014'}
                        </td>

                        {/* 4. TUJUAN */}
                        <td className="col-destination" style={colStyles.destination}>
                          {entry.destination_label || '\u2014'}
                        </td>

                        {/* 5. KENDARAAN */}
                        <td className="col-vehicle" style={colStyles.vehicle}>
                          {entry.vehicle_plate || '\u2014'}
                        </td>

                        {/* 6. MASUK */}
                        <td className="col-checked-in" style={colStyles.checkedIn}>
                          {formatDateTime(entry.checked_in_at)}
                        </td>

                        {/* 7. KELUAR — badge for still inside */}
                        <td className="col-checked-out" style={colStyles.checkedOut}>
                          {entry.checked_out_at ? (
                            formatDateTime(entry.checked_out_at)
                          ) : (
                            <Badge variant="blue">Masih di RT</Badge>
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}

            {/* Pagination */}
            {!loading && guestBooks.length > 0 && (
              <Pagination
                page={page}
                pageSize={pageSize}
                total={total}
                totalPages={totalPages}
                onPageChange={handlePageChange}
                onPageSizeChange={handlePageSizeChange}
                pageSizeOptions={[20, 50, 100]}
              />
            )}
          </>
        )}
      </div>
    </>
  )
}
