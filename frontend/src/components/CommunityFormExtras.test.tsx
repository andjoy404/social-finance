import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { ActivityModal } from '@/features/kegiatan/ActivityModal'
import { AnnouncementModal } from '@/features/pengumuman/AnnouncementModal'
import {
  CommunityLocationAndLinksDisplay,
  validateAdditionalLinks,
} from '@/components/CommunityFormExtras'
import * as api from '@/app/api'

vi.mock('@/components/BannerStyleEditor', () => ({
  BannerStyleEditor: () => <div data-testid="banner-style-editor" />,
  computeNeonGradient: () => ({ from: '#00F0FF', to: '#1A0B2E', angle: 135, glow: true }),
}))

describe('Community Enhancements — Web Forms & Display', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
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
      expect(screen.getByText('-6.208800')).toBeInTheDocument()
      expect(screen.getByText('106.845600')).toBeInTheDocument()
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
    expect(screen.getByText('-6.208800')).toBeInTheDocument()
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
})
