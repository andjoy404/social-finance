import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, waitFor, fireEvent } from '@testing-library/react'
import '@testing-library/jest-dom'
import { MemoryRouter } from 'react-router-dom'
import * as AuthModule from '@/app/AuthContext'
import type { AuthUser } from '@/app/AuthContext'
import * as SecurityApi from './securityApi'
import * as GpsUtils from './gpsUtils'
import { BukuTamuPage } from './BukuTamuPage'
import { PaketPage } from './PaketPage'
import { AbsensiKeamananPage } from './AbsensiKeamananPage'
import { AttendanceGpsSettingsSection } from './AttendanceGpsSettingsSection'

vi.mock('./securityApi', async () => {
  const actual = await vi.importActual<typeof import('./securityApi')>('./securityApi')
  return {
    ...actual,
    apiGetGuestBookAccess: vi.fn(),
    apiListSecurityGuestBooks: vi.fn(),
    apiExportGuestBooks: vi.fn(),
    apiListPaketReports: vi.fn(),
    apiExportPaketReports: vi.fn(),
    apiGetAttendanceSettings: vi.fn(),
    apiSwitchAttendanceMethod: vi.fn(),
    apiUpdateGpsAccuracy: vi.fn(),
    apiListGpsLocations: vi.fn(),
    apiCreateGpsLocation: vi.fn(),
    apiUpdateGpsLocation: vi.fn(),
    apiDeleteGpsLocation: vi.fn(),
    apiGetMyAttendanceOverview: vi.fn(),
    apiSubmitGpsAttendance: vi.fn(),
  }
})

const ketuaUser: AuthUser = {
  id: 'ketua-1',
  name: 'Ketua RT 002',
  email: 'ketua@local.com',
  systemRole: null,
  role: 'pengurus',
  jabatan: 'ketua',
  effectivePermissions: [
    'security.guest_book',
    'security.device.manage',
    'paket.read',
    'paket.create',
    'paket.status_change',
  ],
  rt: { id: 'rt-002', name: 'RT 002' },
  rtCode: '002',
  rtId: 'rt-002',
}

const wargaUser: AuthUser = {
  id: 'warga-1',
  name: 'Warga Biasa',
  email: 'warga@local.com',
  systemRole: null,
  role: 'warga',
  jabatan: null,
  effectivePermissions: [],
  rt: { id: 'rt-002', name: 'RT 002' },
  rtCode: '002',
  rtId: 'rt-002',
}

function mockAuthUser(user: AuthUser) {
  vi.spyOn(AuthModule, 'useAuth').mockReturnValue({
    user,
    isAuthenticated: true,
    isInitializing: false,
    login: vi.fn(),
    logout: vi.fn(),
    refreshUser: vi.fn(),
  } as unknown as ReturnType<typeof AuthModule.useAuth>)
}

function mockGeolocationSuccess(latitude: number, longitude: number, accuracy: number) {
  const getCurrentPosition = vi.fn((success: PositionCallback) => {
    success({
      coords: {
        latitude,
        longitude,
        accuracy,
        altitude: null,
        altitudeAccuracy: null,
        heading: null,
        speed: null,
        toJSON: () => ({}),
      },
      timestamp: Date.now(),
      toJSON: () => ({}),
    } as GeolocationPosition)
  })
  Object.defineProperty(navigator, 'geolocation', {
    configurable: true,
    value: { getCurrentPosition },
  })
  return getCurrentPosition
}

function mockGeolocationError(code: number, message: string) {
  const getCurrentPosition = vi.fn((_success: PositionCallback, error?: PositionErrorCallback) => {
    error?.({
      code,
      message,
      PERMISSION_DENIED: 1,
      POSITION_UNAVAILABLE: 2,
      TIMEOUT: 3,
    } as GeolocationPositionError)
  })
  Object.defineProperty(navigator, 'geolocation', {
    configurable: true,
    value: { getCurrentPosition },
  })
  return getCurrentPosition
}

beforeEach(() => {
  vi.clearAllMocks()
  mockAuthUser(ketuaUser)
  vi.spyOn(GpsUtils, 'triggerBrowserBlobDownload').mockImplementation(() => {})
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('gpsUtils helpers', () => {
  it('parses filename from Content-Disposition header with fallback', () => {
    expect(
      GpsUtils.extractFilenameFromContentDisposition(
        'attachment; filename="Laporan-Buku-Tamu-2026-04.pdf"',
        'fallback.pdf',
      ),
    ).toBe('Laporan-Buku-Tamu-2026-04.pdf')
    expect(
      GpsUtils.extractFilenameFromContentDisposition(
        "attachment; filename*=UTF-8''Laporan-Paket-2026-04.xlsx",
        'fallback.xlsx',
      ),
    ).toBe('Laporan-Paket-2026-04.xlsx')
    expect(GpsUtils.extractFilenameFromContentDisposition(null, 'fallback.pdf')).toBe('fallback.pdf')
  })

  it('evaluates GPS accuracy and radius against active RT locations', () => {
    const locations = [
      { id: 'loc-1', name: 'Pos Gerbang', latitude: -6.2, longitude: 106.816666, radius_meters: 100, is_active: true },
    ]
    const inside = GpsUtils.evaluateGpsAgainstLocations(-6.2001, 106.816666, 20, 50, locations)
    expect(inside.valid).toBe(true)
    expect(inside.matchedLocation?.id).toBe('loc-1')

    const outside = GpsUtils.evaluateGpsAgainstLocations(-6.21, 106.816666, 20, 50, locations)
    expect(outside.valid).toBe(false)
    expect(outside.reason).toBe('outside_radius')

    const poorAccuracy = GpsUtils.evaluateGpsAgainstLocations(-6.2, 106.816666, 250, 50, locations)
    expect(poorAccuracy.valid).toBe(false)
    expect(poorAccuracy.reason).toBe('poor_accuracy')

    const inactiveOnly = GpsUtils.evaluateGpsAgainstLocations(-6.2, 106.816666, 15, 50, [
      { ...locations[0], is_active: false },
    ])
    expect(inactiveOnly.valid).toBe(false)
    expect(inactiveOnly.reason).toBe('no_active_location')
  })
})

describe('BukuTamuPage — Export PDF/XLSX & Access Guard', () => {
  it('renders locked state and hides export buttons when guest book access is denied', async () => {
    vi.mocked(SecurityApi.apiGetGuestBookAccess).mockResolvedValue({
      active_method: 'gps',
      can_access: false,
      can_write: false,
      is_on_duty: false,
      access_mode: 'denied',
      reason: 'off_duty',
      message: 'Anda harus Check-In GPS terlebih dahulu untuk membuka Buku Tamu.',
    })

    render(<BukuTamuPage />)

    await waitFor(() => {
      expect(screen.getByTestId('guest-book-access-blocked')).toBeInTheDocument()
    })
    expect(screen.queryByTestId('guest-book-export-pdf')).not.toBeInTheDocument()
    expect(screen.queryByTestId('guest-book-export-xlsx')).not.toBeInTheDocument()
    expect(SecurityApi.apiListSecurityGuestBooks).not.toHaveBeenCalled()
  })

  it('exports PDF and XLSX with active filters and prevents double clicks', async () => {
    vi.mocked(SecurityApi.apiGetGuestBookAccess).mockResolvedValue({
      active_method: 'gps',
      can_access: true,
      can_write: true,
      is_on_duty: true,
      access_mode: 'gps_officer',
    })
    vi.mocked(SecurityApi.apiListSecurityGuestBooks).mockResolvedValue({
      data: [
        {
          id: 'gb-1',
          rt_id: 'rt-002',
          device_id: 'dev-1',
          guest_name: 'Tamu Satu',
          purpose: 'Antar Barang',
          destination_label: 'Blok A1',
          checked_in_at: '2026-04-01T08:00:00Z',
          checked_out_at: null,
        },
      ],
      pagination: { total: 1, page: 1, per_page: 20, total_pages: 1 },
    })

    let resolvePdf!: (val: { blob: Blob; filename: string }) => void
    vi.mocked(SecurityApi.apiExportGuestBooks).mockImplementation((format) => {
      if (format === 'pdf') {
        return new Promise((res) => {
          resolvePdf = res
        })
      }
      return Promise.resolve({
        blob: new Blob(['xlsx-bytes']),
        filename: 'Laporan-Buku-Tamu-2026-04.xlsx',
      })
    })

    render(<BukuTamuPage />)

    await waitFor(() => {
      expect(screen.getByText('Tamu Satu')).toBeInTheDocument()
    })

    fireEvent.change(screen.getByTestId('guest-book-date-from'), { target: { value: '2026-04-01' } })
    fireEvent.change(screen.getByTestId('guest-book-date-to'), { target: { value: '2026-04-30' } })

    const pdfBtn = screen.getByTestId('guest-book-export-pdf')
    await waitFor(() => {
      expect(pdfBtn).toBeEnabled()
    })
    fireEvent.click(pdfBtn)
    fireEvent.click(pdfBtn) // Double click should be ignored while in-flight

    expect(SecurityApi.apiExportGuestBooks).toHaveBeenCalledTimes(1)
    expect(SecurityApi.apiExportGuestBooks).toHaveBeenCalledWith('pdf', {
      status: undefined,
      search: undefined,
      date_from: '2026-04-01',
      date_to: '2026-04-30',
    })

    resolvePdf({
      blob: new Blob(['%PDF-1.4']),
      filename: 'Laporan-Buku-Tamu-2026-04.pdf',
    })

    await waitFor(() => {
      expect(GpsUtils.triggerBrowserBlobDownload).toHaveBeenCalledWith(
        expect.any(Blob),
        'Laporan-Buku-Tamu-2026-04.pdf',
      )
    })

    fireEvent.click(screen.getByTestId('guest-book-export-xlsx'))
    await waitFor(() => {
      expect(SecurityApi.apiExportGuestBooks).toHaveBeenCalledWith('xlsx', {
        status: undefined,
        search: undefined,
        date_from: '2026-04-01',
        date_to: '2026-04-30',
      })
    })
  })

  it('locks page when export returns 403 forbidden', async () => {
    vi.mocked(SecurityApi.apiGetGuestBookAccess).mockResolvedValue({
      active_method: 'gps',
      can_access: true,
      can_write: true,
      is_on_duty: true,
      access_mode: 'gps_officer',
    })
    vi.mocked(SecurityApi.apiListSecurityGuestBooks).mockResolvedValue({
      data: [
        {
          id: 'gb-1',
          rt_id: 'rt-002',
          device_id: 'dev-1',
          guest_name: 'Tamu Satu',
          purpose: 'Kunjungan',
          destination_label: 'Blok A1',
          checked_in_at: '2026-04-01T08:00:00Z',
        },
      ],
      pagination: { total: 1, page: 1, per_page: 20, total_pages: 1 },
    })
    const forbiddenErr = Object.assign(new Error('Sesi jaga berakhir'), { status: 403 })
    vi.mocked(SecurityApi.apiExportGuestBooks).mockRejectedValue(forbiddenErr)

    render(<BukuTamuPage />)

    await waitFor(() => {
      expect(screen.getByTestId('guest-book-export-pdf')).toBeInTheDocument()
    })

    fireEvent.click(screen.getByTestId('guest-book-export-pdf'))

    await waitFor(() => {
      expect(screen.getByTestId('guest-book-access-blocked')).toBeInTheDocument()
    })
  })
})

describe('PaketPage — Export PDF/XLSX', () => {
  it('exports PDF and XLSX forwarding active status filter and date range', async () => {
    vi.mocked(SecurityApi.apiListPaketReports).mockResolvedValue({
      data: [
        {
          id: 'pkt-1',
          rt_id: 'rt-002',
          receiver_warga_id: 'w-1',
          receiver_name: 'Pak Budi',
          created_by: 'officer-1',
          overall_status: 'dititipkan',
          total_items: 1,
          created_at: '2026-04-02T10:00:00Z',
          updated_at: '2026-04-02T10:00:00Z',
        },
      ],
      pagination: { total: 1, page: 1, per_page: 20, total_pages: 1 },
    })
    vi.mocked(SecurityApi.apiExportPaketReports).mockResolvedValue({
      blob: new Blob(['xlsx-bytes']),
      filename: 'Laporan-Paket-2026-04.xlsx',
    })

    render(
      <MemoryRouter>
        <PaketPage />
      </MemoryRouter>,
    )

    await waitFor(() => {
      expect(screen.getByTestId('paket-export-xlsx')).toBeInTheDocument()
    })

    fireEvent.click(screen.getByRole('button', { name: 'Dititipkan' }))
    fireEvent.change(screen.getByTestId('paket-date-from'), { target: { value: '2026-04-01' } })
    fireEvent.change(screen.getByTestId('paket-date-to'), { target: { value: '2026-04-30' } })
    fireEvent.click(screen.getByTestId('paket-export-xlsx'))

    await waitFor(() => {
      expect(SecurityApi.apiExportPaketReports).toHaveBeenCalledWith('xlsx', {
        status: 'dititipkan',
        search: undefined,
        date_from: '2026-04-01',
        date_to: '2026-04-30',
      })
    })
    expect(GpsUtils.triggerBrowserBlobDownload).toHaveBeenCalledWith(
      expect.any(Blob),
      'Laporan-Paket-2026-04.xlsx',
    )
  })
})

describe('AbsensiKeamananPage — Browser Geolocation GPS & QR Non-Regression', () => {
  const activeShift: SecurityApi.AttendanceOccurrence = {
    schedule_id: 'sched-1',
    shift_config_id: 'shift-1',
    shift_date: '2026-04-10',
    date_label: '2026-04-10',
    date_label_id: '10 Apr 2026',
    shift_name: 'Shift Pagi',
    start_time: '07:00',
    end_time: '15:00',
    crosses_midnight: false,
    status: 'scheduled',
    status_label: 'Belum Check-In',
    checked_in_at: null,
    checked_out_at: null,
    can_check_in: true,
    can_check_out: false,
  }

  const checkedInRecord: SecurityApi.AttendanceRecord = {
    id: 'att-1',
    rt_id: 'rt-002',
    schedule_id: 'sched-1',
    user_id: 'officer-1',
    shift_config_id: 'shift-1',
    shift_version: 1,
    shift_date: '2026-04-10',
    shift_name: 'Shift Pagi',
    start_time: '07:00',
    end_time: '15:00',
    crosses_midnight: false,
    status: 'present',
    status_label: 'Hadir',
    late_minutes: 0,
    correction_locked: false,
    checked_in_at: '2026-04-10T07:05:00Z',
    checked_out_at: null,
  }

  const posLocation: SecurityApi.SecurityGpsLocation = {
    id: 'loc-1',
    rt_id: 'rt-002',
    name: 'Pos Gerbang Utama',
    latitude: -6.2,
    longitude: 106.816666,
    radius_meters: 100,
    is_active: true,
  }

  it('hides GPS actions completely when RT active method is qr_code', async () => {
    vi.mocked(SecurityApi.apiGetAttendanceSettings).mockResolvedValue({
      rt_id: 'rt-002',
      active_method: 'qr_code',
      max_gps_accuracy_meters: 50,
    })
    vi.mocked(SecurityApi.apiGetMyAttendanceOverview).mockResolvedValue({
      server_time: '2026-04-10T07:00:00Z',
      timezone: 'Asia/Jakarta',
      occurrences: [activeShift],
      recent_history: [],
    })

    render(<AbsensiKeamananPage />)

    await waitFor(() => {
      expect(screen.getByTestId('attendance-qr-mode-notice')).toBeInTheDocument()
    })
    expect(screen.queryByTestId('gps-checkin-btn')).not.toBeInTheDocument()
    expect(screen.queryByTestId('gps-checkout-btn')).not.toBeInTheDocument()
  })

  it('performs GPS Check-In with browser geolocation and refreshes backend overview', async () => {
    mockGeolocationSuccess(-6.20005, 106.816666, 15)
    vi.mocked(SecurityApi.apiGetAttendanceSettings).mockResolvedValue({
      rt_id: 'rt-002',
      active_method: 'gps',
      max_gps_accuracy_meters: 50,
    })
    vi.mocked(SecurityApi.apiListGpsLocations).mockResolvedValue([posLocation])
    vi.mocked(SecurityApi.apiGetMyAttendanceOverview)
      .mockResolvedValueOnce({
        server_time: '2026-04-10T07:00:00Z',
        timezone: 'Asia/Jakarta',
        occurrences: [activeShift],
        recent_history: [],
      })
      .mockResolvedValueOnce({
        server_time: '2026-04-10T07:05:00Z',
        timezone: 'Asia/Jakarta',
        occurrences: [
          {
            ...activeShift,
            status: 'present',
            status_label: 'Sudah Check-In',
            checked_in_at: '2026-04-10T07:05:00Z',
            can_check_in: false,
            can_check_out: true,
          },
        ],
        recent_history: [checkedInRecord],
      })
    vi.mocked(SecurityApi.apiSubmitGpsAttendance).mockResolvedValue({
      success: true,
      attendance_method: 'gps',
      action: 'check_in',
      distance_meters: 5.5,
      location_id: 'loc-1',
      location_name: 'Pos Gerbang Utama',
      attendance_status: 'present',
      record: checkedInRecord,
      server_time: '2026-04-10T07:05:00Z',
      message: 'Check-In GPS berhasil dicatat.',
    })

    render(<AbsensiKeamananPage />)

    await waitFor(() => {
      expect(screen.getByTestId('gps-checkin-btn')).toBeEnabled()
    })

    fireEvent.click(screen.getByTestId('gps-checkin-btn'))

    await waitFor(() => {
      expect(SecurityApi.apiSubmitGpsAttendance).toHaveBeenCalledWith(
        {
          action: 'check_in',
          latitude: -6.20005,
          longitude: 106.816666,
          accuracy_meters: 15,
          captured_at: expect.any(String),
          shift_config_id: 'shift-1',
        },
        expect.any(String),
      )
    })

    await waitFor(() => {
      expect(screen.getByTestId('gps-submit-success')).toHaveTextContent('Check-In GPS berhasil dicatat.')
      expect(screen.getByTestId('gps-checkout-btn')).toBeEnabled()
    })
  })

  it('shows clear error when browser geolocation permission is denied', async () => {
    mockGeolocationError(1, 'User denied Geolocation')
    vi.mocked(SecurityApi.apiGetAttendanceSettings).mockResolvedValue({
      rt_id: 'rt-002',
      active_method: 'gps',
      max_gps_accuracy_meters: 50,
    })
    vi.mocked(SecurityApi.apiListGpsLocations).mockResolvedValue([posLocation])
    vi.mocked(SecurityApi.apiGetMyAttendanceOverview).mockResolvedValue({
      server_time: '2026-04-10T07:00:00Z',
      timezone: 'Asia/Jakarta',
      occurrences: [activeShift],
      recent_history: [],
    })

    render(<AbsensiKeamananPage />)

    await waitFor(() => {
      expect(screen.getByTestId('gps-fetch-location')).toBeInTheDocument()
    })

    fireEvent.click(screen.getByTestId('gps-fetch-location'))

    await waitFor(() => {
      expect(screen.getByTestId('gps-geo-error')).toHaveTextContent(/Izin lokasi ditolak/i)
    })
  })

  it('blocks GPS submit when accuracy is worse than RT max accuracy limit', async () => {
    mockGeolocationSuccess(-6.2, 106.816666, 250)
    vi.mocked(SecurityApi.apiGetAttendanceSettings).mockResolvedValue({
      rt_id: 'rt-002',
      active_method: 'gps',
      max_gps_accuracy_meters: 50,
    })
    vi.mocked(SecurityApi.apiListGpsLocations).mockResolvedValue([posLocation])
    vi.mocked(SecurityApi.apiGetMyAttendanceOverview).mockResolvedValue({
      server_time: '2026-04-10T07:00:00Z',
      timezone: 'Asia/Jakarta',
      occurrences: [activeShift],
      recent_history: [],
    })

    render(<AbsensiKeamananPage />)

    await waitFor(() => {
      expect(screen.getByTestId('gps-checkin-btn')).toBeEnabled()
    })

    fireEvent.click(screen.getByTestId('gps-checkin-btn'))

    await waitFor(() => {
      expect(screen.getByTestId('gps-submit-error')).toHaveTextContent(/Akurasi GPS terlalu rendah/i)
    })
    expect(SecurityApi.apiSubmitGpsAttendance).not.toHaveBeenCalled()
  })

  it('blocks GPS submit when officer is outside all active GPS location radii', async () => {
    mockGeolocationSuccess(-6.22, 106.816666, 15)
    vi.mocked(SecurityApi.apiGetAttendanceSettings).mockResolvedValue({
      rt_id: 'rt-002',
      active_method: 'gps',
      max_gps_accuracy_meters: 50,
    })
    vi.mocked(SecurityApi.apiListGpsLocations).mockResolvedValue([posLocation])
    vi.mocked(SecurityApi.apiGetMyAttendanceOverview).mockResolvedValue({
      server_time: '2026-04-10T07:00:00Z',
      timezone: 'Asia/Jakarta',
      occurrences: [activeShift],
      recent_history: [],
    })

    render(<AbsensiKeamananPage />)

    await waitFor(() => {
      expect(screen.getByTestId('gps-checkin-btn')).toBeEnabled()
    })

    fireEvent.click(screen.getByTestId('gps-checkin-btn'))

    await waitFor(() => {
      expect(screen.getByTestId('gps-submit-error')).toHaveTextContent(/di luar radius/i)
    })
    expect(SecurityApi.apiSubmitGpsAttendance).not.toHaveBeenCalled()
  })
})

describe('AttendanceGpsSettingsSection — Admin GPS Config Management', () => {
  const loc1: SecurityApi.SecurityGpsLocation = {
    id: 'loc-1',
    rt_id: 'rt-002',
    name: 'Pos Gerbang',
    latitude: -6.2,
    longitude: 106.816666,
    radius_meters: 100,
    is_active: true,
  }

  it('allows Ketua RT to switch method, update accuracy, create, toggle, and delete GPS locations', async () => {
    vi.mocked(SecurityApi.apiGetAttendanceSettings).mockResolvedValue({
      rt_id: 'rt-002',
      active_method: 'qr_code',
      max_gps_accuracy_meters: 50,
    })
    vi.mocked(SecurityApi.apiListGpsLocations).mockResolvedValue([loc1])
    vi.mocked(SecurityApi.apiSwitchAttendanceMethod).mockResolvedValue({
      rt_id: 'rt-002',
      active_method: 'gps',
      max_gps_accuracy_meters: 50,
    })
    vi.mocked(SecurityApi.apiUpdateGpsAccuracy).mockResolvedValue({
      rt_id: 'rt-002',
      active_method: 'gps',
      max_gps_accuracy_meters: 80,
    })
    vi.mocked(SecurityApi.apiCreateGpsLocation).mockResolvedValue({
      ...loc1,
      id: 'loc-2',
      name: 'Pos Selatan',
    })
    vi.mocked(SecurityApi.apiUpdateGpsLocation).mockResolvedValue({
      ...loc1,
      is_active: false,
    })
    vi.mocked(SecurityApi.apiDeleteGpsLocation).mockResolvedValue(undefined)

    render(<AttendanceGpsSettingsSection />)

    await waitFor(() => {
      expect(screen.getByTestId('gps-settings-method-gps')).toBeEnabled()
    })

    // Switch QR -> GPS
    fireEvent.click(screen.getByTestId('gps-settings-method-gps'))
    await waitFor(() => {
      expect(SecurityApi.apiSwitchAttendanceMethod).toHaveBeenCalledWith('gps')
    })

    // Update accuracy
    fireEvent.change(screen.getByTestId('gps-settings-accuracy-input'), { target: { value: '80' } })
    fireEvent.click(screen.getByTestId('gps-settings-accuracy-save'))
    await waitFor(() => {
      expect(SecurityApi.apiUpdateGpsAccuracy).toHaveBeenCalledWith(80)
    })

    // Create new GPS location
    fireEvent.click(screen.getByTestId('gps-location-add-btn'))
    fireEvent.change(screen.getByTestId('gps-location-name-input'), { target: { value: 'Pos Selatan' } })
    fireEvent.change(screen.getByTestId('gps-location-lat-input'), { target: { value: '-6.201' } })
    fireEvent.change(screen.getByTestId('gps-location-lng-input'), { target: { value: '106.817' } })
    fireEvent.change(screen.getByTestId('gps-location-radius-input'), { target: { value: '120' } })
    fireEvent.click(screen.getByTestId('gps-location-save-btn'))
    await waitFor(() => {
      expect(SecurityApi.apiCreateGpsLocation).toHaveBeenCalledWith({
        name: 'Pos Selatan',
        latitude: -6.201,
        longitude: 106.817,
        radius_meters: 120,
      })
    })

    // Toggle active status
    fireEvent.click(screen.getByTestId('gps-location-toggle-loc-1'))
    await waitFor(() => {
      expect(SecurityApi.apiUpdateGpsLocation).toHaveBeenCalledWith('loc-1', { is_active: false })
    })

    // Delete location
    fireEvent.click(screen.getByTestId('gps-location-delete-loc-1'))
    await waitFor(() => {
      expect(SecurityApi.apiDeleteGpsLocation).toHaveBeenCalledWith('loc-1')
    })
  })

  it('handles 409 open_attendance_session_exists conflict when switching method and reloads settings', async () => {
    vi.mocked(SecurityApi.apiGetAttendanceSettings).mockResolvedValue({
      rt_id: 'rt-002',
      active_method: 'gps',
      max_gps_accuracy_meters: 50,
    })
    vi.mocked(SecurityApi.apiListGpsLocations).mockResolvedValue([loc1])
    const conflictErr = Object.assign(
      new Error('tidak dapat mengganti metode absensi karena masih terdapat 1 sesi absensi aktif yang belum check-out'),
      { status: 409 },
    )
    vi.mocked(SecurityApi.apiSwitchAttendanceMethod).mockRejectedValue(conflictErr)

    render(<AttendanceGpsSettingsSection />)

    await waitFor(() => {
      expect(screen.getByTestId('gps-settings-method-qr')).toBeEnabled()
    })

    fireEvent.click(screen.getByTestId('gps-settings-method-qr'))

    await waitFor(() => {
      expect(screen.getByTestId('gps-settings-error')).toHaveTextContent(/sesi absensi aktif/i)
    })
    // Authoritative reload triggered after 409 conflict
    expect(SecurityApi.apiGetAttendanceSettings).toHaveBeenCalledTimes(2)
  })

  it('disables management controls for users without security.device.manage permission', async () => {
    mockAuthUser(wargaUser)
    vi.mocked(SecurityApi.apiGetAttendanceSettings).mockResolvedValue({
      rt_id: 'rt-002',
      active_method: 'gps',
      max_gps_accuracy_meters: 50,
    })
    vi.mocked(SecurityApi.apiListGpsLocations).mockResolvedValue([loc1])

    render(<AttendanceGpsSettingsSection />)

    await waitFor(() => {
      expect(screen.getByTestId('gps-settings-method-gps')).toBeDisabled()
    })
    expect(screen.queryByTestId('gps-location-add-btn')).not.toBeInTheDocument()
    expect(screen.queryByTestId('gps-settings-accuracy-save')).not.toBeInTheDocument()
  })
})
