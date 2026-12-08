import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { ActivityModal } from '@/features/kegiatan/ActivityModal'
import { AnnouncementModal } from '@/features/pengumuman/AnnouncementModal'
import {
  CommunityLocationAndLinksDisplay,
  CopyScheduleButton,
  formatExecutionScheduleRange,
  validateAdditionalLinks,
  validateOrganizerContacts,
} from '@/components/CommunityFormExtras'
import * as api from '@/app/api'

const leafletState = vi.hoisted(() => ({
  clickHandlers: [] as Array<(e: { latlng: { lat: number; lng: number } }) => void>,
  dragEndHandlers: [] as Array<() => void>,
  markerLatLng: { lat: 0, lng: 0 },
  setViewCalls: [] as Array<[number, number]>,
  markerRemoved: 0,
}))

vi.mock('leaflet', () => {
  const createMarker = (latlng: [number, number]) => {
    leafletState.markerLatLng = { lat: latlng[0], lng: latlng[1] }
    const marker = {
      on: vi.fn((event: string, cb: () => void) => {
        if (event === 'dragend') leafletState.dragEndHandlers.push(cb)
        return marker
      }),
      addTo: vi.fn(() => marker),
      setLatLng: vi.fn((next: [number, number]) => {
        leafletState.markerLatLng = { lat: next[0], lng: next[1] }
        return marker
      }),
      getLatLng: vi.fn(() => leafletState.markerLatLng),
      remove: vi.fn(() => {
        leafletState.markerRemoved++
      }),
    }
    return marker
  }
  const createMap = () => {
    let zoom = 12
    const map = {
      on: vi.fn((event: string, cb: (e: { latlng: { lat: number; lng: number } }) => void) => {
        if (event === 'click') leafletState.clickHandlers.push(cb)
        return map
      }),
      setView: vi.fn((center: [number, number], z: number) => {
        zoom = z
        leafletState.setViewCalls.push(center)
        return map
      }),
      getZoom: vi.fn(() => zoom),
      invalidateSize: vi.fn(),
      remove: vi.fn(),
    }
    return map
  }
  const createTileLayer = () => {
    const layer = {
      on: vi.fn(() => layer),
      addTo: vi.fn(() => layer),
    }
    return layer
  }
  return {
    default: {
      map: vi.fn(createMap),
      tileLayer: vi.fn(createTileLayer),
      marker: vi.fn(createMarker),
      divIcon: vi.fn(() => ({})),
    },
  }
})

vi.mock('leaflet/dist/leaflet.css', () => ({}))

vi.mock('@/components/BannerStyleEditor', () => ({
  BannerStyleEditor: () => <div data-testid="banner-style-editor" />,
  computeNeonGradient: () => ({ from: '#00F0FF', to: '#1A0B2E', angle: 135, glow: true }),
}))

describe('Community Enhancements — Web Forms & Display', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
    leafletState.clickHandlers = []
    leafletState.dragEndHandlers = []
    leafletState.setViewCalls = []
    leafletState.markerRemoved = 0
    vi.spyOn(api, 'getSessionPair').mockReturnValue({
      accessToken: 'test-token',
      refreshToken: 'test-refresh',
    } as any)
  })

  it('validates additional links properly and drops empty rows', () => {
    const ok = validateAdditionalLinks([
      { title: '  Pendaftaran Peserta ', url: ' https://example.com/daftar ' },
      { title: '   ', url: '   ' },
      { title: 'Panduan Kegiatan', url: 'http://example.com/panduan' },
    ])
    expect(ok.error).toBeNull()
    expect(ok.normalized).toEqual([
      { title: 'Pendaftaran Peserta', url: 'https://example.com/daftar' },
      { title: 'Panduan Kegiatan', url: 'http://example.com/panduan' },
    ])

    const missingTitle = validateAdditionalLinks([{ title: '', url: 'https://example.com/x' }])
    expect(missingTitle.error).toMatch(/Judul Link #1 wajib diisi/i)

    const badUrl = validateAdditionalLinks([{ title: 'Bad', url: 'javascript:alert(1)' }])
    expect(badUrl.error).toMatch(/http:\/\/ atau https:\/\//i)
  })

  it('supports expandable description, GPS capture/clear, and multiple customizable links in ActivityModal create & edit', async () => {
    const createSpy = vi.spyOn(api, 'apiCreateActivity').mockResolvedValue({} as any)
    const updateSpy = vi.spyOn(api, 'apiUpdateActivity').mockResolvedValue({} as any)
    const onSuccess = vi.fn()
    const onClose = vi.fn()

    const mockGeo = {
      getCurrentPosition: vi.fn((success: PositionCallback) => {
        success({
          coords: { latitude: -6.2088, longitude: 106.8456 } as GeolocationCoordinates,
          timestamp: Date.now(),
        } as GeolocationPosition)
      }),
    }
    Object.defineProperty(navigator, 'geolocation', { value: mockGeo, configurable: true })

    // 1. Create mode
    const { unmount } = render(<ActivityModal onClose={onClose} onSuccess={onSuccess} />)

    // Verify GPS is NEVER called automatically on mount
    expect(mockGeo.getCurrentPosition).not.toHaveBeenCalled()

    // Expand description & preserve multiline text
    const descBox = screen.getByPlaceholderText('Jelaskan detail kegiatan...') as HTMLTextAreaElement
    fireEvent.change(descBox, { target: { value: 'Baris 1\nBaris 2\nBaris 3' } })
    expect(descBox.rows).toBe(6)
    fireEvent.click(screen.getByRole('button', { name: /Perbesar Editor/i }))
    expect(descBox.rows).toBe(14)
    expect(descBox.value).toBe('Baris 1\nBaris 2\nBaris 3')
    fireEvent.click(screen.getByRole('button', { name: /Ukuran Normal/i }))
    expect(descBox.rows).toBe(6)
    expect(descBox.value).toBe('Baris 1\nBaris 2\nBaris 3')

    // Capture GPS
    fireEvent.click(screen.getByRole('button', { name: /Ambil Lokasi Saat Ini/i }))
    await waitFor(() => {
      expect(screen.getByText(/Lokasi GPS berhasil diperoleh/i)).toBeInTheDocument()
      expect(screen.getByLabelText('Latitude')).toHaveValue('-6.2088')
      expect(screen.getByLabelText('Longitude')).toHaveValue('106.8456')
    })

    // Add 2 custom links
    fireEvent.click(screen.getByRole('button', { name: /Tambah Link/i }))
    fireEvent.click(screen.getByRole('button', { name: /Tambah Link/i }))
    const titleInputs = screen.getAllByPlaceholderText(/Judul Link/i)
    const urlInputs = screen.getAllByPlaceholderText(/https:\/\/example\.com/i)
    fireEvent.change(titleInputs[0], { target: { value: 'Pendaftaran Peserta' } })
    fireEvent.change(urlInputs[0], { target: { value: 'https://example.com/daftar' } })
    fireEvent.change(titleInputs[1], { target: { value: 'Panduan Kegiatan' } })
    fireEvent.change(urlInputs[1], { target: { value: 'https://example.com/panduan' } })

    // Fill required fields & submit
    fireEvent.change(screen.getByPlaceholderText(/Contoh: Kerja Bakti Lingkungan/i), {
      target: { value: 'Kerja Bakti RT' },
    })
    const startInput = document.querySelector('input[type="datetime-local"]') as HTMLInputElement
    fireEvent.change(startInput, { target: { value: '2026-12-20T08:00' } })
    fireEvent.click(screen.getByRole('button', { name: /Tambah Kegiatan/i }))

    await waitFor(() => {
      expect(createSpy).toHaveBeenCalledTimes(1)
    })
    const sentPayload = createSpy.mock.calls[0][1] as any
    expect(sentPayload.location_latitude).toBe(-6.2088)
    expect(sentPayload.location_longitude).toBe(106.8456)
    expect(sentPayload.additional_links).toEqual([
      { title: 'Pendaftaran Peserta', url: 'https://example.com/daftar' },
      { title: 'Panduan Kegiatan', url: 'https://example.com/panduan' },
    ])
    unmount()

    // 2. Edit mode: preloads existing location & links, allows removing link & clearing location
    const existingActivity: api.CommunityActivity = {
      id: 'act-1',
      rt_id: 'rt-1',
      title: 'Kerja Bakti RT',
      description: 'Deskripsi awal',
      starts_at: '2026-12-20T01:00:00Z',
      location: 'Balai Warga',
      location_latitude: -6.2088,
      location_longitude: 106.8456,
      location_address: 'Balai RT 01',
      additional_links: [
        { title: 'Link 1', url: 'https://example.com/1' },
        { title: 'Link 2', url: 'https://example.com/2' },
      ],
      status: 'upcoming',
      publication_status: 'draft',
      show_on_banner: true,
      created_at: '2026-12-01T00:00:00Z',
      updated_at: '2026-12-01T00:00:00Z',
    }

    render(<ActivityModal activity={existingActivity} onClose={onClose} onSuccess={onSuccess} />)
    expect(screen.getByLabelText('Latitude')).toHaveValue('-6.2088')
    expect(screen.getByLabelText('Longitude')).toHaveValue('106.8456')
    expect(screen.getByDisplayValue('Link 1')).toBeInTheDocument()
    expect(screen.getByDisplayValue('Link 2')).toBeInTheDocument()

    // Remove first link & clear GPS
    fireEvent.click(screen.getByLabelText('Hapus Link 1'))
    fireEvent.click(screen.getByRole('button', { name: /Hapus Lokasi/i }))
    fireEvent.click(screen.getByRole('button', { name: /Simpan Perubahan/i }))

    await waitFor(() => {
      expect(updateSpy).toHaveBeenCalledTimes(1)
    })
    const updatedPayload = updateSpy.mock.calls[0][2] as any
    expect(updatedPayload.location_latitude).toBeNull()
    expect(updatedPayload.location_longitude).toBeNull()
    expect(updatedPayload.additional_links).toEqual([
      { title: 'Link 2', url: 'https://example.com/2' },
    ])
  })

  it('handles GPS permission denied cleanly in AnnouncementModal without blocking submit', async () => {
    const createSpy = vi.spyOn(api, 'apiCreateAnnouncement').mockResolvedValue({} as any)
    const mockGeoDenied = {
      getCurrentPosition: vi.fn((_s: PositionCallback, error: PositionErrorCallback) => {
        error({ code: 1, message: 'User denied Geolocation' } as GeolocationPositionError)
      }),
    }
    Object.defineProperty(navigator, 'geolocation', { value: mockGeoDenied, configurable: true })

    render(
      <AnnouncementModal
        templates={[]}
        onClose={vi.fn()}
        onSuccess={vi.fn()}
      />,
    )

    fireEvent.click(screen.getByRole('button', { name: /Ambil Lokasi Saat Ini/i }))
    await waitFor(() => {
      expect(screen.getByRole('alert')).toHaveTextContent(/Izin lokasi ditolak/i)
    })

    // User can still submit announcement without GPS (location is optional)
    fireEvent.change(screen.getByPlaceholderText(/Contoh: Kerja Bakti Akbar/i), {
      target: { value: 'Pengumuman Penting' },
    })
    fireEvent.change(screen.getByPlaceholderText(/Tuliskan pesan lengkap pengumuman/i), {
      target: { value: 'Isi pengumuman tanpa GPS' },
    })
    fireEvent.click(screen.getByRole('button', { name: /Tambah Pengumuman/i }))

    await waitFor(() => {
      expect(createSpy).toHaveBeenCalledTimes(1)
    })
    const payload = createSpy.mock.calls[0][1] as any
    expect(payload.location_latitude).toBeNull()
    expect(payload.location_longitude).toBeNull()
    expect(payload.additional_links).toEqual([])
  })

  it('renders GPS & Links in detail display and hides sections cleanly for legacy items', () => {
    const { container, rerender } = render(
      <CommunityLocationAndLinksDisplay
        latitude={null}
        longitude={null}
        address={null}
        links={[]}
      />,
    )
    expect(container.firstChild).toBeNull()

    rerender(
      <CommunityLocationAndLinksDisplay
        latitude={-6.2088}
        longitude={106.8456}
        address="Balai Warga RT 01"
        links={[
          { title: 'Pendaftaran Peserta', url: 'https://example.com/daftar' },
          { title: 'Unsafe', url: 'javascript:alert(1)' },
        ]}
      />,
    )
    expect(screen.getByText('Balai Warga RT 01')).toBeInTheDocument()
    const mapLink = screen.getByRole('link', { name: /Buka di Google Maps/i })
    expect(mapLink).toHaveAttribute(
      'href',
      'https://www.google.com/maps/search/?api=1&query=-6.208800,106.845600',
    )
    expect(screen.getByRole('link', { name: /Pendaftaran Peserta/i })).toHaveAttribute(
      'href',
      'https://example.com/daftar',
    )
    expect(screen.queryByText('Unsafe')).not.toBeInTheDocument()
  })

  it('allows manual map click & marker drag selection without GPS permission and submits coordinates', async () => {
    const createSpy = vi.spyOn(api, 'apiCreateActivity').mockResolvedValue({} as any)
    const mockGeo = {
      getCurrentPosition: vi.fn(),
    }
    Object.defineProperty(navigator, 'geolocation', { value: mockGeo, configurable: true })

    render(<ActivityModal onClose={vi.fn()} onSuccess={vi.fn()} />)

    const mapEl = screen.getByTestId('visual-map-picker')
    expect(mapEl).toHaveAttribute('data-has-marker', 'false')
    expect(screen.getByText(/Belum ada titik terpilih/i)).toBeInTheDocument()

    // Click on map to pick point manually (no GPS permission requested)
    expect(leafletState.clickHandlers.length).toBeGreaterThan(0)
    leafletState.clickHandlers[leafletState.clickHandlers.length - 1]({
      latlng: { lat: -6.175392, lng: 106.827153 },
    })

    await waitFor(() => {
      expect(screen.getByTestId('visual-map-picker')).toHaveAttribute('data-has-marker', 'true')
      expect(screen.getByTestId('visual-map-picker')).toHaveAttribute('data-marker-lat', '-6.175392')
      expect(screen.getByTestId('visual-map-picker')).toHaveAttribute('data-marker-lng', '106.827153')
      expect(screen.getByLabelText('Latitude')).toHaveValue('-6.175392')
      expect(screen.getByLabelText('Longitude')).toHaveValue('106.827153')
    })
    expect(mockGeo.getCurrentPosition).not.toHaveBeenCalled()

    // Drag marker to fine-tune position
    leafletState.markerLatLng = { lat: -6.181234, lng: 106.831234 }
    leafletState.dragEndHandlers[leafletState.dragEndHandlers.length - 1]()
    await waitFor(() => {
      expect(screen.getByTestId('visual-map-picker')).toHaveAttribute('data-marker-lat', '-6.181234')
      expect(screen.getByTestId('visual-map-picker')).toHaveAttribute('data-marker-lng', '106.831234')
    })

    // Fill required fields and submit
    fireEvent.change(screen.getByPlaceholderText(/Contoh: Kerja Bakti Lingkungan/i), {
      target: { value: 'Rapat Warga Manual Pin' },
    })
    const startInput = document.querySelector('input[type="datetime-local"]') as HTMLInputElement
    fireEvent.change(startInput, { target: { value: '2026-12-21T09:00' } })
    fireEvent.click(screen.getByRole('button', { name: /Tambah Kegiatan/i }))

    await waitFor(() => {
      expect(createSpy).toHaveBeenCalledTimes(1)
    })
    const sentPayload = createSpy.mock.calls[0][1] as any
    expect(sentPayload.location_latitude).toBe(-6.181234)
    expect(sentPayload.location_longitude).toBe(106.831234)
    expect(mockGeo.getCurrentPosition).not.toHaveBeenCalled()
  })

  it('parses pasted Google Maps link, supports editable Latitude/Longitude, and protects existing coordinates on invalid input', async () => {
    render(<ActivityModal onClose={vi.fn()} onSuccess={vi.fn()} />)

    const linkInput = screen.getByLabelText('Paste Link Google Maps')
    const applyLinkBtn = screen.getByRole('button', { name: /Ambil dari Link/i })
    const latInput = screen.getByLabelText('Latitude')
    const lngInput = screen.getByLabelText('Longitude')
    const applyCoordBtn = screen.getByRole('button', { name: /Terapkan Koordinat/i })

    // 1. Valid Google Maps link updates coordinates & marker
    fireEvent.change(linkInput, {
      target: { value: 'https://www.google.com/maps/@-6.200000,106.816666,17z' },
    })
    fireEvent.click(applyLinkBtn)
    await waitFor(() => {
      expect(screen.getByTestId('visual-map-picker')).toHaveAttribute('data-marker-lat', '-6.200000')
      expect(screen.getByTestId('visual-map-picker')).toHaveAttribute('data-marker-lng', '106.816666')
      expect(latInput).toHaveValue('-6.2')
      expect(lngInput).toHaveValue('106.816666')
    })

    // 2. Invalid/short link does NOT overwrite existing coordinates
    fireEvent.change(linkInput, {
      target: { value: 'https://maps.app.goo.gl/shortxyz' },
    })
    fireEvent.click(applyLinkBtn)
    await waitFor(() => {
      expect(screen.getByText(/Link pendek Google Maps/i)).toBeInTheDocument()
      expect(screen.getByTestId('visual-map-picker')).toHaveAttribute('data-marker-lat', '-6.200000')
    })

    // 3. Invalid manual coordinate does NOT move marker
    fireEvent.change(latInput, { target: { value: '99.5' } })
    fireEvent.change(lngInput, { target: { value: '106.816666' } })
    fireEvent.click(applyCoordBtn)
    await waitFor(() => {
      expect(screen.getByText(/di luar rentang valid/i)).toBeInTheDocument()
      expect(screen.getByTestId('visual-map-picker')).toHaveAttribute('data-marker-lat', '-6.200000')
    })

    // 4. Valid manual coordinate moves marker & preserves precision
    fireEvent.change(latInput, { target: { value: '-6.1753924' } })
    fireEvent.change(lngInput, { target: { value: '106.8271528' } })
    fireEvent.click(applyCoordBtn)
    await waitFor(() => {
      expect(screen.getByTestId('visual-map-picker')).toHaveAttribute('data-marker-lat', '-6.175392')
      expect(screen.getByTestId('visual-map-picker')).toHaveAttribute('data-marker-lng', '106.827153')
    })

    // 5. Hapus Lokasi clears marker and all inputs
    fireEvent.click(screen.getByRole('button', { name: /Hapus Lokasi/i }))
    await waitFor(() => {
      expect(screen.getByTestId('visual-map-picker')).toHaveAttribute('data-has-marker', 'false')
      expect(latInput).toHaveValue('')
      expect(lngInput).toHaveValue('')
      expect(linkInput).toHaveValue('')
    })
  })

  it('validates and manages multiple organizer contacts (phone & email) and interactive detail open/copy actions', async () => {
    const check = validateOrganizerContacts([
      { name: 'Ketua Panitia', type: 'phone', value: '081234567890' },
      { name: 'Sekretariat', type: 'email', value: 'panitia@email.com' },
      { name: ' ', type: 'phone', value: ' ' },
    ])
    expect(check.error).toBeNull()
    expect(check.normalized).toEqual([
      { name: 'Ketua Panitia', type: 'phone', value: '081234567890' },
      { name: 'Sekretariat', type: 'email', value: 'panitia@email.com' },
    ])
    expect(
      validateOrganizerContacts([{ name: 'Bad', type: 'email', value: 'not-email' }]).error,
    ).toMatch(/email/i)
    expect(
      validateOrganizerContacts([{ name: 'Bad', type: 'phone', value: '123' }]).error,
    ).toMatch(/telepon/i)

    // Test adding, switching type, and submitting contacts in ActivityModal
    const createSpy = vi.spyOn(api, 'apiCreateActivity').mockResolvedValue({} as any)
    const { unmount } = render(<ActivityModal onClose={vi.fn()} onSuccess={vi.fn()} />)

    fireEvent.click(screen.getByRole('button', { name: /Tambah Kontak/i }))
    fireEvent.click(screen.getByRole('button', { name: /Tambah Kontak/i }))

    fireEvent.change(screen.getByLabelText('Nama Kontak 1'), { target: { value: 'Ketua Panitia' } })
    fireEvent.change(screen.getByLabelText('Nomor Telepon Kontak 1'), { target: { value: '081234567890' } })

    fireEvent.change(screen.getByLabelText('Nama Kontak 2'), { target: { value: 'Sekretariat' } })
    fireEvent.change(screen.getByLabelText('Jenis Kontak 2'), { target: { value: 'email' } })
    fireEvent.change(screen.getByLabelText('Email Kontak 2'), { target: { value: 'panitia@email.com' } })

    fireEvent.change(screen.getByPlaceholderText(/Contoh: Kerja Bakti Lingkungan/i), {
      target: { value: 'Kegiatan Multi Kontak' },
    })
    const startInput = document.querySelector('input[type="datetime-local"]') as HTMLInputElement
    fireEvent.change(startInput, { target: { value: '2026-12-22T08:00' } })
    fireEvent.click(screen.getByRole('button', { name: /Tambah Kegiatan/i }))

    await waitFor(() => {
      expect(createSpy).toHaveBeenCalledTimes(1)
    })
    const sent = createSpy.mock.calls[0][1] as any
    expect(sent.organizer_contacts).toEqual([
      { name: 'Ketua Panitia', type: 'phone', value: '081234567890' },
      { name: 'Sekretariat', type: 'email', value: 'panitia@email.com' },
    ])
    unmount()

    // Test detail display: map preview, tel:, mailto:, URL, Google Maps, and clipboard copy
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
    })

    render(
      <CommunityLocationAndLinksDisplay
        latitude={-6.2088}
        longitude={106.8456}
        address="Balai Warga RT 01"
        contacts={[
          { name: 'Ketua Panitia', type: 'phone', value: '081234567890' },
          { name: 'Sekretariat', type: 'email', value: 'panitia@email.com' },
        ]}
        links={[{ title: 'Pendaftaran Peserta', url: 'https://example.com/daftar' }]}
      />,
    )

    expect(screen.getByTestId('visual-map-picker')).toHaveAttribute('data-marker-lat', '-6.208800')
    expect(screen.getByRole('link', { name: /081234567890/i })).toHaveAttribute('href', 'tel:081234567890')
    expect(screen.getByRole('link', { name: /panitia@email\.com/i })).toHaveAttribute(
      'href',
      'mailto:panitia%40email.com',
    )
    expect(screen.getByRole('link', { name: /Pendaftaran Peserta/i })).toHaveAttribute(
      'href',
      'https://example.com/daftar',
    )

    fireEvent.click(screen.getByLabelText('Salin nomor Ketua Panitia'))
    await waitFor(() => {
      expect(writeText).toHaveBeenCalledWith('081234567890')
      expect(screen.getByText('Berhasil disalin')).toBeInTheDocument()
    })

    fireEvent.click(screen.getByLabelText('Salin Link Google Maps'))
    await waitFor(() => {
      expect(writeText).toHaveBeenCalledWith(
        'https://www.google.com/maps/search/?api=1&query=-6.208800,106.845600',
      )
    })

    fireEvent.click(screen.getByLabelText('Salin URL Pendaftaran Peserta'))
    await waitFor(() => {
      expect(writeText).toHaveBeenCalledWith('https://example.com/daftar')
    })
  })

  it('formats execution schedule range in WIB and copies via single Copy Jadwal Kegiatan button', async () => {
    const formatted = formatExecutionScheduleRange(
      '2027-01-20T02:00:00Z',
      '2027-01-20T08:00:00Z',
    )
    expect(formatted).toBe('20 Januari 2027, 09.00 – 20 Januari 2027, 15.00 WIB')

    const startOnly = formatExecutionScheduleRange('2027-01-20T02:00:00Z', null)
    expect(startOnly).toBe('20 Januari 2027, 09.00 WIB')

    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
    })

    render(
      <CopyScheduleButton
        startsAt="2027-01-20T02:00:00Z"
        endsAt="2027-01-20T08:00:00Z"
      />,
    )

    const copyBtn = screen.getByRole('button', { name: /Copy Jadwal Kegiatan/i })
    fireEvent.click(copyBtn)

    await waitFor(() => {
      expect(writeText).toHaveBeenCalledWith('20 Januari 2027, 09.00 – 20 Januari 2027, 15.00 WIB')
      expect(screen.getByText('Jadwal berhasil disalin')).toBeInTheDocument()
    })

    // Empty schedule: does not copy empty text, displays informative feedback
    writeText.mockClear()
    const { unmount } = render(<CopyScheduleButton startsAt="" endsAt="" />)
    const allCopyBtns = screen.getAllByRole('button', { name: /Copy Jadwal Kegiatan/i })
    fireEvent.click(allCopyBtns[allCopyBtns.length - 1])
    await waitFor(() => {
      expect(screen.getByText('Jadwal kegiatan belum diisi')).toBeInTheDocument()
    })
    expect(writeText).not.toHaveBeenCalled()
    unmount()
  })

  it('orders detail sections Kontak -> Link -> Lokasi & Peta at bottom with label Link and official Google Maps icon', () => {
    render(
      <CommunityLocationAndLinksDisplay
        latitude={-6.2088}
        longitude={106.8456}
        address="Balai Warga RT 01"
        contacts={[{ name: 'Ketua Panitia', type: 'phone', value: '081234567890' }]}
        links={[{ title: 'Pendaftaran Peserta', url: 'https://example.com/daftar' }]}
      />,
    )

    expect(screen.getByText('Link')).toBeInTheDocument()
    expect(screen.queryByText('Link Tambahan')).not.toBeInTheDocument()
    expect(screen.getByTestId('google-maps-icon')).toBeInTheDocument()

    const contacts = screen.getByTestId('community-detail-contacts-section')
    const links = screen.getByTestId('community-detail-links-section')
    const location = screen.getByTestId('community-detail-location-section')

    // Verify DOM order: Kontak < Link < Lokasi & Peta (bottom)
    expect(contacts.compareDocumentPosition(links) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(links.compareDocumentPosition(location) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })

  it('validates and submits independent publish_starts_at and publish_ends_at in ActivityModal and copies live form schedule', async () => {
    const createSpy = vi.spyOn(api, 'apiCreateActivity').mockResolvedValue({} as any)
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
    })

    render(<ActivityModal onClose={vi.fn()} onSuccess={vi.fn()} />)

    fireEvent.change(screen.getByPlaceholderText(/Contoh: Kerja Bakti Lingkungan/i), {
      target: { value: 'Kerja Bakti Terjadwal' },
    })
    const dtInputs = document.querySelectorAll('input[type="datetime-local"]')
    const startInput = dtInputs[0] as HTMLInputElement
    const endInput = dtInputs[1] as HTMLInputElement
    fireEvent.change(startInput, { target: { value: '2027-01-20T09:00' } })
    fireEvent.change(endInput, { target: { value: '2027-01-20T15:00' } })

    const pubStart = screen.getByLabelText(/Mulai Publikasi/i)
    const pubEnd = screen.getByLabelText(/Selesai Publikasi/i)
    fireEvent.change(pubStart, { target: { value: '2027-01-15T10:00' } })
    fireEvent.change(pubEnd, { target: { value: '2027-01-15T09:00' } })

    // Copy Jadwal Kegiatan in form copies execution schedule (NOT publish schedule!)
    fireEvent.click(screen.getByRole('button', { name: /Copy Jadwal Kegiatan/i }))
    await waitFor(() => {
      expect(writeText).toHaveBeenCalledWith(
        formatExecutionScheduleRange('2027-01-20T09:00', '2027-01-20T15:00'),
      )
      expect(screen.getByText('Jadwal berhasil disalin')).toBeInTheDocument()
    })

    // Invalid range: end <= start
    fireEvent.click(screen.getByRole('button', { name: /Tambah Kegiatan/i }))

    await waitFor(() => {
      expect(
        screen.getByText(/Selesai Publikasi harus lebih besar dari Mulai Publikasi/i),
      ).toBeInTheDocument()
    })
    expect(createSpy).not.toHaveBeenCalled()

    // Valid range: end > start
    fireEvent.change(pubEnd, { target: { value: '2027-01-18T18:00' } })
    fireEvent.click(screen.getByRole('button', { name: /Tambah Kegiatan/i }))

    await waitFor(() => {
      expect(createSpy).toHaveBeenCalledTimes(1)
    })
    const sent = createSpy.mock.calls[0][1] as any
    expect(sent.publish_starts_at).toBe(new Date('2027-01-15T10:00').toISOString())
    expect(sent.publish_ends_at).toBe(new Date('2027-01-18T18:00').toISOString())
  })
})
