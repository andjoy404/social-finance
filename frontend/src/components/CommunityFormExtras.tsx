import { useEffect, useState } from 'react'
import {
  AimOutlined,
  CheckCircleOutlined,
  CompressOutlined,
  CopyOutlined,
  DeleteOutlined,
  EnvironmentOutlined,
  ExclamationCircleOutlined,
  ExpandAltOutlined,
  LinkOutlined,
  LoadingOutlined,
  MailOutlined,
  PhoneOutlined,
  PlusOutlined,
  UserOutlined,
} from '@ant-design/icons'
import type { CommunityAdditionalLink, CommunityOrganizerContact } from '@/app/api'
import { VisualLocationMapPicker } from '@/components/VisualLocationMapPicker'
import {
  isValidLatLngRange,
  parseCoordinateNumber,
  parseGoogleMapsUrl,
} from '@/components/googleMapsParser'

function isValidCoordinate(lat: number, lon: number): boolean {
  return (
    Number.isFinite(lat) &&
    Number.isFinite(lon) &&
    lat >= -90 &&
    lat <= 90 &&
    lon >= -180 &&
    lon <= 180
  )
}

export interface GpsLocationValue {
  latitude: number | null
  longitude: number | null
  address: string | null
}

export function buildGoogleMapsCoordinateUrl(latitude: number, longitude: number): string {
  return `https://www.google.com/maps/search/?api=1&query=${latitude.toFixed(6)},${longitude.toFixed(6)}`
}

export function isSafeHttpUrl(raw: string): boolean {
  const trimmed = raw.trim()
  if (!trimmed) return false
  try {
    const parsed = new URL(trimmed)
    return (parsed.protocol === 'http:' || parsed.protocol === 'https:') && Boolean(parsed.host)
  } catch {
    return false
  }
}

export function validateAdditionalLinks(links: CommunityAdditionalLink[]): {
  normalized: CommunityAdditionalLink[]
  error: string | null
} {
  const normalized: CommunityAdditionalLink[] = []
  for (let i = 0; i < links.length; i++) {
    const title = (links[i].title || '').trim()
    const url = (links[i].url || '').trim()
    if (!title && !url) continue
    if (!title) {
      return {
        normalized: [],
        error: `Judul Link #${i + 1} wajib diisi apabila URL diisi.`,
      }
    }
    if (!url) {
      return {
        normalized: [],
        error: `URL Link #${i + 1} wajib diisi apabila judul diisi.`,
      }
    }
    if (!isSafeHttpUrl(url)) {
      return {
        normalized: [],
        error: `URL Link #${i + 1} harus berupa tautan http:// atau https:// yang valid.`,
      }
    }
    normalized.push({ title, url })
  }
  return { normalized, error: null }
}

const ORGANIZER_PHONE_REGEX = /^\+?[0-9][0-9\s\-()]{5,24}$/
const ORGANIZER_EMAIL_REGEX = /^[^\s@<>]+@[^\s@<>]+\.[^\s@<>]+$/

export function isValidOrganizerPhone(raw: string): boolean {
  const trimmed = raw.trim()
  if (!ORGANIZER_PHONE_REGEX.test(trimmed)) return false
  const digits = trimmed.replace(/\D/g, '').length
  return digits >= 6 && digits <= 20
}

export function isValidOrganizerEmail(raw: string): boolean {
  const trimmed = raw.trim()
  return ORGANIZER_EMAIL_REGEX.test(trimmed)
}

export function buildTelHref(phone: string): string {
  const sanitized = phone.trim().replace(/[^+0-9]/g, '')
  return `tel:${sanitized}`
}

export function buildMailtoHref(email: string): string {
  return `mailto:${encodeURIComponent(email.trim())}`
}

export function validateOrganizerContacts(contacts: CommunityOrganizerContact[]): {
  normalized: CommunityOrganizerContact[]
  error: string | null
} {
  const normalized: CommunityOrganizerContact[] = []
  for (let i = 0; i < contacts.length; i++) {
    const name = (contacts[i].name || '').trim()
    const type = contacts[i].type
    const value = (contacts[i].value || '').trim()
    if (!name && !value) continue
    if (!name) {
      return { normalized: [], error: `Nama Kontak #${i + 1} wajib diisi.` }
    }
    if (!value) {
      return { normalized: [], error: `Nilai Kontak #${i + 1} wajib diisi.` }
    }
    if (type !== 'phone' && type !== 'email') {
      return { normalized: [], error: `Jenis Kontak #${i + 1} harus Nomor Telepon atau Email.` }
    }
    if (type === 'phone' && !isValidOrganizerPhone(value)) {
      return {
        normalized: [],
        error: `Nomor telepon pada Kontak #${i + 1} tidak valid (gunakan 6–20 digit, boleh diawali + atau 0).`,
      }
    }
    if (type === 'email' && !isValidOrganizerEmail(value)) {
      return {
        normalized: [],
        error: `Alamat email pada Kontak #${i + 1} tidak valid.`,
      }
    }
    normalized.push({ name, type, value })
  }
  return { normalized, error: null }
}

export function formatLocalDateTimeInput(iso?: string | null): string {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
}

const ID_MONTHS = [
  'Januari',
  'Februari',
  'Maret',
  'April',
  'Mei',
  'Juni',
  'Juli',
  'Agustus',
  'September',
  'Oktober',
  'November',
  'Desember',
]

function formatSingleWibDateTime(date: Date): string {
  const pad = (n: number) => String(n).padStart(2, '0')
  // Convert to WIB (UTC+7) deterministically regardless of host timezone
  const wibMs = date.getTime() + 7 * 60 * 60 * 1000
  const w = new Date(wibMs)
  const day = w.getUTCDate()
  const month = ID_MONTHS[w.getUTCMonth()]
  const year = w.getUTCFullYear()
  const hh = pad(w.getUTCHours())
  const mm = pad(w.getUTCMinutes())
  return `${day} ${month} ${year}, ${hh}.${mm}`
}

/**
 * Formats the execution schedule range (NEVER publication schedule) for clipboard copy:
 * e.g. "20 Januari 2027, 09.00 – 20 Januari 2027, 15.00 WIB"
 */
export function formatExecutionScheduleRange(
  startsAt?: string | Date | null,
  endsAt?: string | Date | null,
): string {
  if (!startsAt) return ''
  const start = startsAt instanceof Date ? startsAt : new Date(startsAt)
  if (Number.isNaN(start.getTime())) return ''
  const startText = formatSingleWibDateTime(start)
  if (!endsAt) return `${startText} WIB`
  const end = endsAt instanceof Date ? endsAt : new Date(endsAt)
  if (Number.isNaN(end.getTime())) return `${startText} WIB`
  return `${startText} – ${formatSingleWibDateTime(end)} WIB`
}

export function CopyScheduleButton({
  startsAt,
  endsAt,
}: {
  startsAt?: string | Date | null
  endsAt?: string | Date | null
}) {
  const [copied, setCopied] = useState(false)
  const formatted = formatExecutionScheduleRange(startsAt, endsAt)
  if (!formatted) return null

  const handleCopy = async () => {
    try {
      if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(formatted)
      }
      setCopied(true)
      window.setTimeout(() => setCopied(false), 2000)
    } catch {
      // Clipboard may be unavailable in restricted contexts
    }
  }

  return (
    <button
      type="button"
      className="sf-btn sf-btn-outline"
      onClick={() => void handleCopy()}
      style={{ fontSize: 12, padding: '5px 10px', display: 'inline-flex', alignItems: 'center', gap: 6 }}
    >
      <CopyOutlined />
      <span>{copied ? 'Jadwal berhasil disalin' : 'Copy Jadwal Kegiatan'}</span>
    </button>
  )
}

export function PublishScheduleSection({
  publishStartsAt,
  publishEndsAt,
  onChangeStart,
  onChangeEnd,
}: {
  publishStartsAt: string
  publishEndsAt: string
  onChangeStart: (v: string) => void
  onChangeEnd: (v: string) => void
}) {
  return (
    <div
      style={{
        padding: 14,
        borderRadius: 10,
        border: '1px solid var(--sf-border)',
        background: 'var(--sf-bg)',
        display: 'flex',
        flexDirection: 'column',
        gap: 10,
      }}
    >
      <div>
        <div style={{ fontSize: 13, fontWeight: 600 }}>Jadwal Publikasi (Banner Beranda)</div>
        <div style={{ fontSize: 12, color: 'var(--sf-text-muted)', marginTop: 2 }}>
          Atur kapan konten mulai dan berhenti tampil di Banner Beranda secara independen dari jadwal pelaksanaan.
        </div>
      </div>
      <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(180px, 1fr))', gap: 10 }}>
        <div>
          <label htmlFor="community-publish-starts-at" style={{ display: 'block', fontSize: 12, fontWeight: 600, marginBottom: 4 }}>
            Mulai Publikasi (Opsional)
          </label>
          <input
            id="community-publish-starts-at"
            type="datetime-local"
            className="sf-form-input"
            value={publishStartsAt}
            onChange={(e) => onChangeStart(e.target.value)}
            style={{
              width: '100%',
              padding: '8px 10px',
              borderRadius: 8,
              border: '1px solid var(--sf-border)',
              background: 'var(--sf-surface)',
              color: 'var(--sf-text)',
              fontSize: 12,
              boxSizing: 'border-box',
            }}
          />
        </div>
        <div>
          <label htmlFor="community-publish-ends-at" style={{ display: 'block', fontSize: 12, fontWeight: 600, marginBottom: 4 }}>
            Selesai Publikasi (Opsional)
          </label>
          <input
            id="community-publish-ends-at"
            type="datetime-local"
            className="sf-form-input"
            value={publishEndsAt}
            onChange={(e) => onChangeEnd(e.target.value)}
            style={{
              width: '100%',
              padding: '8px 10px',
              borderRadius: 8,
              border: '1px solid var(--sf-border)',
              background: 'var(--sf-surface)',
              color: 'var(--sf-text)',
              fontSize: 12,
              boxSizing: 'border-box',
            }}
          />
        </div>
      </div>
    </div>
  )
}

interface ExpandableDescriptionFieldProps {
  id?: string
  label: string
  required?: boolean
  value: string
  onChange: (value: string) => void
  placeholder?: string
  expanded: boolean
  onToggleExpand: () => void
}

export function ExpandableDescriptionField({
  id,
  label,
  required,
  value,
  onChange,
  placeholder,
  expanded,
  onToggleExpand,
}: ExpandableDescriptionFieldProps) {
  return (
    <div>
      <div
        style={{
          display: 'flex',
          justifyContent: 'space-between',
          alignItems: 'center',
          gap: 8,
          marginBottom: 6,
          flexWrap: 'wrap',
        }}
      >
        <label htmlFor={id} style={{ fontSize: 13, fontWeight: 600 }}>
          {label} {required && <span style={{ color: 'var(--sf-danger)' }}>*</span>}
        </label>
        <button
          type="button"
          onClick={onToggleExpand}
          aria-expanded={expanded}
          style={{
            display: 'inline-flex',
            alignItems: 'center',
            gap: 6,
            padding: '4px 10px',
            borderRadius: 6,
            border: '1px solid var(--sf-border)',
            background: 'var(--sf-bg)',
            color: 'var(--sf-accent)',
            fontSize: 12,
            fontWeight: 600,
            cursor: 'pointer',
          }}
        >
          {expanded ? <CompressOutlined /> : <ExpandAltOutlined />}
          <span>{expanded ? 'Ukuran Normal' : 'Perbesar Editor'}</span>
        </button>
      </div>
      <textarea
        id={id}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        rows={expanded ? 14 : 6}
        placeholder={placeholder}
        required={required}
        style={{
          width: '100%',
          minHeight: expanded ? 300 : 136,
          maxHeight: expanded ? '55vh' : '32vh',
          padding: '10px 12px',
          borderRadius: 8,
          border: '1px solid var(--sf-border)',
          background: 'var(--sf-bg)',
          color: 'var(--sf-text)',
          boxSizing: 'border-box',
          resize: 'vertical',
          lineHeight: 1.6,
          fontFamily: 'inherit',
          overflowY: 'auto',
        }}
      />
    </div>
  )
}

interface GpsLocationPickerFieldProps {
  value: GpsLocationValue
  onChange: (next: GpsLocationValue) => void
}

export function GpsLocationPickerField({ value, onChange }: GpsLocationPickerFieldProps) {
  const [loading, setLoading] = useState(false)
  const [errorMsg, setErrorMsg] = useState<string | null>(null)
  const [statusMsg, setStatusMsg] = useState<string | null>(null)
  const [mapsLinkInput, setMapsLinkInput] = useState('')
  const [mapsLinkError, setMapsLinkError] = useState<string | null>(null)
  const [latInput, setLatInput] = useState(
    value.latitude != null ? String(value.latitude) : '',
  )
  const [lngInput, setLngInput] = useState(
    value.longitude != null ? String(value.longitude) : '',
  )
  const [coordError, setCoordError] = useState<string | null>(null)

  const hasCoordinates =
    value.latitude != null &&
    value.longitude != null &&
    isValidCoordinate(value.latitude, value.longitude)

  // Keep editable coordinate inputs synchronized with external coordinate updates
  // (map tap, marker drag, Current Location, Edit prefill, or Hapus Lokasi).
  useEffect(() => {
    if (value.latitude != null && value.longitude != null && isValidCoordinate(value.latitude, value.longitude)) {
      setLatInput(String(value.latitude))
      setLngInput(String(value.longitude))
      setCoordError(null)
    } else {
      setLatInput('')
      setLngInput('')
      setCoordError(null)
    }
  }, [value.latitude, value.longitude])

  const handleCaptureGps = () => {
    setErrorMsg(null)
    setMapsLinkError(null)
    setCoordError(null)
    setStatusMsg(null)

    if (typeof navigator === 'undefined' || !navigator.geolocation) {
      setErrorMsg('Browser atau perangkat ini tidak mendukung pengambilan lokasi GPS.')
      return
    }

    setLoading(true)
    navigator.geolocation.getCurrentPosition(
      (pos) => {
        const lat = Number(pos.coords.latitude.toFixed(6))
        const lng = Number(pos.coords.longitude.toFixed(6))
        if (!isValidCoordinate(lat, lng)) {
          setLoading(false)
          setErrorMsg('Koordinat GPS yang diperoleh tidak valid. Silakan coba lagi.')
          return
        }
        onChange({
          latitude: lat,
          longitude: lng,
          address: value.address,
        })
        setStatusMsg('Lokasi GPS berhasil diperoleh.')
        setLoading(false)
      },
      (err) => {
        setLoading(false)
        if (err.code === 1) {
          setErrorMsg(
            'Izin lokasi ditolak. Aktifkan izin lokasi untuk situs ini di pengaturan browser lalu coba lagi.',
          )
        } else if (err.code === 2) {
          setErrorMsg(
            'Lokasi tidak tersedia. Pastikan layanan GPS perangkat aktif dan coba lagi.',
          )
        } else if (err.code === 3) {
          setErrorMsg(
            'Waktu pengambilan lokasi habis. Pastikan sinyal GPS baik lalu coba lagi.',
          )
        } else {
          setErrorMsg('Gagal mengambil lokasi GPS. Silakan coba lagi.')
        }
      },
      {
        enableHighAccuracy: true,
        timeout: 15000,
        maximumAge: 0,
      },
    )
  }

  const handleManualMapSelect = (lat: number, lng: number) => {
    setErrorMsg(null)
    setMapsLinkError(null)
    setCoordError(null)
    setStatusMsg('Titik lokasi dipilih melalui peta.')
    onChange({
      latitude: lat,
      longitude: lng,
      address: value.address,
    })
  }

  const handleApplyGoogleMapsLink = (rawOverride?: string) => {
    const raw = rawOverride ?? mapsLinkInput
    const result = parseGoogleMapsUrl(raw)
    if (!result.ok) {
      setMapsLinkError(result.error)
      return
    }
    setMapsLinkError(null)
    setErrorMsg(null)
    setCoordError(null)
    setStatusMsg('Koordinat berhasil diambil dari link Google Maps.')
    onChange({
      latitude: result.latitude,
      longitude: result.longitude,
      address: value.address,
    })
  }

  const handleApplyManualCoordinates = () => {
    if (!latInput.trim() && !lngInput.trim()) {
      setCoordError('Masukkan Latitude dan Longitude terlebih dahulu, atau gunakan tombol Hapus Lokasi untuk mengosongkan.')
      return
    }
    const lat = parseCoordinateNumber(latInput)
    const lng = parseCoordinateNumber(lngInput)
    if (lat == null || lng == null) {
      setCoordError('Latitude dan Longitude harus berupa angka desimal yang valid (mendukung tanda minus).')
      return
    }
    if (!isValidLatLngRange(lat, lng)) {
      setCoordError('Koordinat di luar rentang valid (Latitude -90..90, Longitude -180..180).')
      return
    }
    setCoordError(null)
    setErrorMsg(null)
    setMapsLinkError(null)
    setStatusMsg('Koordinat manual berhasil diterapkan.')
    onChange({
      latitude: lat,
      longitude: lng,
      address: value.address,
    })
  }

  const handleClear = () => {
    setErrorMsg(null)
    setMapsLinkError(null)
    setCoordError(null)
    setStatusMsg(null)
    setMapsLinkInput('')
    setLatInput('')
    setLngInput('')
    onChange({ latitude: null, longitude: null, address: null })
  }

  return (
    <div
      style={{
        padding: 14,
        borderRadius: 10,
        border: '1px solid var(--sf-border)',
        background: 'var(--sf-bg)',
        display: 'flex',
        flexDirection: 'column',
        gap: 10,
      }}
    >
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 6, fontSize: 13, fontWeight: 600 }}>
          <EnvironmentOutlined style={{ color: 'var(--sf-accent)' }} />
          <span>Titik Lokasi GPS (Opsional)</span>
        </div>
        <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
          <button
            type="button"
            className="sf-btn sf-btn-outline"
            onClick={handleCaptureGps}
            disabled={loading}
            style={{ fontSize: 12, padding: '6px 10px' }}
          >
            {loading ? <LoadingOutlined /> : <AimOutlined />}
            <span>{loading ? 'Mengambil Lokasi...' : hasCoordinates ? 'Ambil Ulang Lokasi' : 'Ambil Lokasi Saat Ini'}</span>
          </button>
          {hasCoordinates && (
            <button
              type="button"
              className="sf-btn sf-btn-outline"
              onClick={handleClear}
              disabled={loading}
              style={{ fontSize: 12, padding: '6px 10px', color: 'var(--sf-danger)' }}
            >
              <DeleteOutlined />
              <span>Hapus Lokasi</span>
            </button>
          )}
        </div>
      </div>

      {statusMsg && hasCoordinates && (
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: 6,
            fontSize: 12,
            color: 'var(--sf-success, #16a34a)',
            fontWeight: 500,
          }}
        >
          <CheckCircleOutlined />
          <span>{statusMsg}</span>
        </div>
      )}

      {errorMsg && (
        <div
          role="alert"
          style={{
            display: 'flex',
            alignItems: 'flex-start',
            gap: 6,
            padding: '8px 10px',
            borderRadius: 8,
            background: 'rgba(235, 94, 40, 0.1)',
            border: '1px solid rgba(235, 94, 40, 0.3)',
            color: 'var(--sf-danger)',
            fontSize: 12,
          }}
        >
          <ExclamationCircleOutlined style={{ marginTop: 2 }} />
          <span>{errorMsg}</span>
        </div>
      )}

      <VisualLocationMapPicker
        latitude={hasCoordinates ? value.latitude : null}
        longitude={hasCoordinates ? value.longitude : null}
        onSelectPoint={handleManualMapSelect}
      />

      {/* Paste Google Maps Link */}
      <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
        <label style={{ fontSize: 12, fontWeight: 600, color: 'var(--sf-text)' }}>
          Paste Link Google Maps
        </label>
        <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
          <input
            type="url"
            value={mapsLinkInput}
            onChange={(e) => {
              setMapsLinkInput(e.target.value)
              if (mapsLinkError) setMapsLinkError(null)
            }}
            onPaste={(e) => {
              const pasted = e.clipboardData?.getData('text')
              if (pasted && pasted.trim()) {
                setMapsLinkInput(pasted.trim())
                handleApplyGoogleMapsLink(pasted.trim())
              }
            }}
            onKeyDown={(e) => {
              if (e.key === 'Enter') {
                e.preventDefault()
                handleApplyGoogleMapsLink()
              }
            }}
            placeholder="https://www.google.com/maps?q=-6.200000,106.816666"
            aria-label="Paste Link Google Maps"
            style={{
              flex: '1 1 220px',
              minWidth: 0,
              padding: '8px 10px',
              borderRadius: 8,
              border: '1px solid var(--sf-border)',
              background: 'var(--sf-surface)',
              color: 'var(--sf-text)',
              fontSize: 12,
              boxSizing: 'border-box',
            }}
          />
          <button
            type="button"
            className="sf-btn sf-btn-outline"
            onClick={() => handleApplyGoogleMapsLink()}
            style={{ fontSize: 12, padding: '6px 10px' }}
          >
            <LinkOutlined />
            <span>Ambil dari Link</span>
          </button>
        </div>
        {mapsLinkError && (
          <div role="alert" style={{ fontSize: 12, color: 'var(--sf-danger)' }}>
            {mapsLinkError}
          </div>
        )}
      </div>

      {/* Editable Latitude & Longitude */}
      <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
        <div
          style={{
            display: 'grid',
            gridTemplateColumns: 'repeat(auto-fit, minmax(140px, 1fr))',
            gap: 8,
          }}
        >
          <div>
            <label
              htmlFor="community-gps-latitude"
              style={{ display: 'block', fontSize: 12, fontWeight: 600, color: 'var(--sf-text-muted)', marginBottom: 4 }}
            >
              Latitude
            </label>
            <input
              id="community-gps-latitude"
              type="text"
              inputMode="decimal"
              value={latInput}
              onChange={(e) => {
                setLatInput(e.target.value)
                if (coordError) setCoordError(null)
              }}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault()
                  handleApplyManualCoordinates()
                }
              }}
              placeholder="-6.208800"
              style={{
                width: '100%',
                padding: '8px 10px',
                borderRadius: 8,
                border: '1px solid var(--sf-border)',
                background: 'var(--sf-surface)',
                color: 'var(--sf-text)',
                fontSize: 12,
                fontFamily: 'monospace',
                boxSizing: 'border-box',
              }}
            />
          </div>
          <div>
            <label
              htmlFor="community-gps-longitude"
              style={{ display: 'block', fontSize: 12, fontWeight: 600, color: 'var(--sf-text-muted)', marginBottom: 4 }}
            >
              Longitude
            </label>
            <input
              id="community-gps-longitude"
              type="text"
              inputMode="decimal"
              value={lngInput}
              onChange={(e) => {
                setLngInput(e.target.value)
                if (coordError) setCoordError(null)
              }}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault()
                  handleApplyManualCoordinates()
                }
              }}
              placeholder="106.845600"
              style={{
                width: '100%',
                padding: '8px 10px',
                borderRadius: 8,
                border: '1px solid var(--sf-border)',
                background: 'var(--sf-surface)',
                color: 'var(--sf-text)',
                fontSize: 12,
                fontFamily: 'monospace',
                boxSizing: 'border-box',
              }}
            />
          </div>
        </div>
        <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
          <button
            type="button"
            className="sf-btn sf-btn-outline"
            onClick={handleApplyManualCoordinates}
            style={{ fontSize: 12, padding: '6px 10px' }}
          >
            Terapkan Koordinat
          </button>
          {coordError && (
            <span role="alert" style={{ fontSize: 12, color: 'var(--sf-danger)' }}>
              {coordError}
            </span>
          )}
        </div>
      </div>

      {hasCoordinates && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
          <input
            type="text"
            value={value.address || ''}
            onChange={(e) =>
              onChange({
                latitude: value.latitude,
                longitude: value.longitude,
                address: e.target.value,
              })
            }
            placeholder="Label / alamat singkat lokasi (opsional)"
            style={{
              width: '100%',
              padding: '8px 10px',
              borderRadius: 8,
              border: '1px solid var(--sf-border)',
              background: 'var(--sf-surface)',
              color: 'var(--sf-text)',
              fontSize: 12,
              boxSizing: 'border-box',
            }}
          />

          <div>
            <a
              href={buildGoogleMapsCoordinateUrl(value.latitude!, value.longitude!)}
              target="_blank"
              rel="noopener noreferrer"
              style={{ fontSize: 12, color: 'var(--sf-accent)', fontWeight: 600, textDecoration: 'none' }}
            >
              <EnvironmentOutlined /> Lihat koordinat di Google Maps ({value.latitude!.toFixed(6)}, {value.longitude!.toFixed(6)})
            </a>
          </div>
        </div>
      )}
    </div>
  )
}

interface AdditionalLinksEditorProps {
  links: CommunityAdditionalLink[]
  onChange: (next: CommunityAdditionalLink[]) => void
}

export function AdditionalLinksEditor({ links, onChange }: AdditionalLinksEditorProps) {
  const handleAdd = () => {
    onChange([...links, { title: '', url: '' }])
  }

  const handleUpdate = (index: number, field: 'title' | 'url', val: string) => {
    const next = links.map((item, idx) => (idx === index ? { ...item, [field]: val } : item))
    onChange(next)
  }

  const handleRemove = (index: number) => {
    onChange(links.filter((_, idx) => idx !== index))
  }

  return (
    <div
      style={{
        padding: 14,
        borderRadius: 10,
        border: '1px solid var(--sf-border)',
        background: 'var(--sf-bg)',
        display: 'flex',
        flexDirection: 'column',
        gap: 10,
      }}
    >
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 6, fontSize: 13, fontWeight: 600 }}>
          <LinkOutlined style={{ color: 'var(--sf-accent)' }} />
          <span>Link Tambahan (Opsional)</span>
        </div>
        <button
          type="button"
          className="sf-btn sf-btn-outline"
          onClick={handleAdd}
          style={{ fontSize: 12, padding: '6px 10px' }}
        >
          <PlusOutlined />
          <span>Tambah Link</span>
        </button>
      </div>

      {links.length === 0 ? (
        <div style={{ fontSize: 12, color: 'var(--sf-text-muted)' }}>
          Belum ada link tambahan. Anda dapat menambahkan tautan pendaftaran, panduan, atau informasi lain.
        </div>
      ) : (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
          {links.map((item, idx) => (
            <div
              key={idx}
              style={{
                padding: 10,
                borderRadius: 8,
                background: 'var(--sf-surface)',
                border: '1px solid var(--sf-border)',
                display: 'flex',
                flexDirection: 'column',
                gap: 8,
              }}
            >
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--sf-text-muted)' }}>
                  Link #{idx + 1}
                </span>
                <button
                  type="button"
                  onClick={() => handleRemove(idx)}
                  aria-label={`Hapus Link ${idx + 1}`}
                  style={{
                    background: 'none',
                    border: 'none',
                    color: 'var(--sf-danger)',
                    cursor: 'pointer',
                    fontSize: 12,
                    display: 'inline-flex',
                    alignItems: 'center',
                    gap: 4,
                  }}
                >
                  <DeleteOutlined />
                  <span>Hapus</span>
                </button>
              </div>
              <input
                type="text"
                value={item.title}
                onChange={(e) => handleUpdate(idx, 'title', e.target.value)}
                placeholder="Judul Link (contoh: Pendaftaran Peserta)"
                style={{
                  width: '100%',
                  padding: '8px 10px',
                  borderRadius: 8,
                  border: '1px solid var(--sf-border)',
                  background: 'var(--sf-bg)',
                  color: 'var(--sf-text)',
                  fontSize: 13,
                  boxSizing: 'border-box',
                }}
              />
              <input
                type="url"
                value={item.url}
                onChange={(e) => handleUpdate(idx, 'url', e.target.value)}
                placeholder="https://example.com/..."
                style={{
                  width: '100%',
                  padding: '8px 10px',
                  borderRadius: 8,
                  border: '1px solid var(--sf-border)',
                  background: 'var(--sf-bg)',
                  color: 'var(--sf-text)',
                  fontSize: 13,
                  boxSizing: 'border-box',
                }}
              />
            </div>
          ))}
        </div>
      )}
    </div>
  )
}

interface OrganizerContactsEditorProps {
  contacts: CommunityOrganizerContact[]
  onChange: (next: CommunityOrganizerContact[]) => void
}

export function OrganizerContactsEditor({ contacts, onChange }: OrganizerContactsEditorProps) {
  const handleAdd = () => {
    onChange([...contacts, { name: '', type: 'phone', value: '' }])
  }

  const handleUpdate = (
    index: number,
    field: keyof CommunityOrganizerContact,
    val: string,
  ) => {
    const next = contacts.map((item, idx) =>
      idx === index
        ? {
            ...item,
            [field]: field === 'type' ? (val === 'email' ? 'email' : 'phone') : val,
          }
        : item,
    )
    onChange(next)
  }

  const handleRemove = (index: number) => {
    onChange(contacts.filter((_, idx) => idx !== index))
  }

  return (
    <div
      style={{
        padding: 14,
        borderRadius: 10,
        border: '1px solid var(--sf-border)',
        background: 'var(--sf-bg)',
        display: 'flex',
        flexDirection: 'column',
        gap: 10,
      }}
    >
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 6, fontSize: 13, fontWeight: 600 }}>
          <UserOutlined style={{ color: 'var(--sf-accent)' }} />
          <span>Kontak Penyelenggara (Opsional)</span>
        </div>
        <button
          type="button"
          className="sf-btn sf-btn-outline"
          onClick={handleAdd}
          style={{ fontSize: 12, padding: '6px 10px' }}
        >
          <PlusOutlined />
          <span>Tambah Kontak</span>
        </button>
      </div>

      {contacts.length === 0 ? (
        <div style={{ fontSize: 12, color: 'var(--sf-text-muted)' }}>
          Belum ada kontak penyelenggara. Tambahkan nomor telepon atau email panitia yang dapat dihubungi warga.
        </div>
      ) : (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
          {contacts.map((item, idx) => {
            const isEmail = item.type === 'email'
            return (
              <div
                key={idx}
                style={{
                  padding: 10,
                  borderRadius: 8,
                  background: 'var(--sf-surface)',
                  border: '1px solid var(--sf-border)',
                  display: 'flex',
                  flexDirection: 'column',
                  gap: 8,
                }}
              >
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                  <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--sf-text-muted)' }}>
                    Kontak #{idx + 1}
                  </span>
                  <button
                    type="button"
                    onClick={() => handleRemove(idx)}
                    aria-label={`Hapus Kontak ${idx + 1}`}
                    style={{
                      background: 'none',
                      border: 'none',
                      color: 'var(--sf-danger)',
                      cursor: 'pointer',
                      fontSize: 12,
                      display: 'inline-flex',
                      alignItems: 'center',
                      gap: 4,
                    }}
                  >
                    <DeleteOutlined />
                    <span>Hapus</span>
                  </button>
                </div>

                <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(150px, 1fr))', gap: 8 }}>
                  <input
                    type="text"
                    value={item.name}
                    onChange={(e) => handleUpdate(idx, 'name', e.target.value)}
                    placeholder="Nama Kontak (contoh: Ketua Panitia)"
                    aria-label={`Nama Kontak ${idx + 1}`}
                    style={{
                      width: '100%',
                      padding: '8px 10px',
                      borderRadius: 8,
                      border: '1px solid var(--sf-border)',
                      background: 'var(--sf-bg)',
                      color: 'var(--sf-text)',
                      fontSize: 13,
                      boxSizing: 'border-box',
                    }}
                  />
                  <select
                    value={item.type}
                    onChange={(e) => handleUpdate(idx, 'type', e.target.value)}
                    aria-label={`Jenis Kontak ${idx + 1}`}
                    style={{
                      width: '100%',
                      padding: '8px 10px',
                      borderRadius: 8,
                      border: '1px solid var(--sf-border)',
                      background: 'var(--sf-bg)',
                      color: 'var(--sf-text)',
                      fontSize: 13,
                      boxSizing: 'border-box',
                    }}
                  >
                    <option value="phone">Nomor Telepon</option>
                    <option value="email">Email</option>
                  </select>
                </div>

                <input
                  type={isEmail ? 'email' : 'tel'}
                  value={item.value}
                  onChange={(e) => handleUpdate(idx, 'value', e.target.value)}
                  placeholder={isEmail ? 'Alamat Email (contoh: panitia@email.com)' : 'Nomor Telepon (contoh: 081234567890 atau +62812...)'}
                  aria-label={isEmail ? `Email Kontak ${idx + 1}` : `Nomor Telepon Kontak ${idx + 1}`}
                  style={{
                    width: '100%',
                    padding: '8px 10px',
                    borderRadius: 8,
                    border: '1px solid var(--sf-border)',
                    background: 'var(--sf-bg)',
                    color: 'var(--sf-text)',
                    fontSize: 13,
                    boxSizing: 'border-box',
                  }}
                />
              </div>
            )
          })}
        </div>
      )}
    </div>
  )
}

interface CommunityLocationAndLinksDisplayProps {
  latitude?: number | null
  longitude?: number | null
  address?: string | null
  links?: CommunityAdditionalLink[] | null
  contacts?: CommunityOrganizerContact[] | null
}

export function CommunityLocationAndLinksDisplay({
  latitude,
  longitude,
  address,
  links,
  contacts,
}: CommunityLocationAndLinksDisplayProps) {
  const [copiedKey, setCopiedKey] = useState<string | null>(null)

  const hasGps =
    latitude != null && longitude != null && isValidCoordinate(latitude, longitude)
  const validLinks = (links ?? []).filter(
    (l) => l && l.title?.trim() && isSafeHttpUrl(l.url || ''),
  )
  const validContacts = (contacts ?? []).filter(
    (c) =>
      c &&
      c.name?.trim() &&
      ((c.type === 'phone' && isValidOrganizerPhone(c.value || '')) ||
        (c.type === 'email' && isValidOrganizerEmail(c.value || ''))),
  )

  if (!hasGps && validLinks.length === 0 && validContacts.length === 0) return null

  const handleCopy = async (key: string, text: string) => {
    try {
      if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(text)
      }
      setCopiedKey(key)
      window.setTimeout(() => {
        setCopiedKey((prev) => (prev === key ? null : prev))
      }, 2000)
    } catch {
      // Clipboard write may fail in restricted browser contexts
    }
  }

  const mapsUrl = hasGps ? buildGoogleMapsCoordinateUrl(latitude!, longitude!) : ''

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
      {validContacts.length > 0 && (
        <div
          style={{
            padding: 12,
            borderRadius: 10,
            border: '1px solid var(--sf-border)',
            background: 'var(--sf-bg)',
            display: 'flex',
            flexDirection: 'column',
            gap: 8,
          }}
        >
          <div style={{ display: 'flex', alignItems: 'center', gap: 6, fontSize: 13, fontWeight: 600 }}>
            <UserOutlined style={{ color: 'var(--sf-accent)' }} />
            <span>Kontak Penyelenggara</span>
          </div>
          <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
            {validContacts.map((contact, idx) => {
              const isEmail = contact.type === 'email'
              const copyKey = `contact-${idx}`
              const href = isEmail ? buildMailtoHref(contact.value) : buildTelHref(contact.value)
              return (
                <div
                  key={`${contact.type}-${contact.value}-${idx}`}
                  style={{
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'space-between',
                    gap: 8,
                    flexWrap: 'wrap',
                    padding: '8px 10px',
                    borderRadius: 8,
                    border: '1px solid var(--sf-border)',
                    background: 'var(--sf-surface)',
                  }}
                >
                  <div style={{ minWidth: 0, flex: '1 1 180px' }}>
                    <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--sf-text)' }}>
                      {contact.name}
                    </div>
                    <a
                      href={href}
                      style={{
                        display: 'inline-flex',
                        alignItems: 'center',
                        gap: 6,
                        fontSize: 13,
                        color: 'var(--sf-accent)',
                        fontWeight: 600,
                        textDecoration: 'none',
                        wordBreak: 'break-word',
                        marginTop: 2,
                      }}
                    >
                      {isEmail ? <MailOutlined /> : <PhoneOutlined />}
                      <span>{contact.value}</span>
                    </a>
                  </div>
                  <button
                    type="button"
                    className="sf-btn sf-btn-outline"
                    onClick={() => void handleCopy(copyKey, contact.value)}
                    aria-label={`Salin ${isEmail ? 'email' : 'nomor'} ${contact.name}`}
                    style={{ fontSize: 12, padding: '5px 9px' }}
                  >
                    <CopyOutlined />
                    <span>{copiedKey === copyKey ? 'Berhasil disalin' : 'Salin'}</span>
                  </button>
                </div>
              )
            })}
          </div>
        </div>
      )}

      {hasGps && (
        <div
          style={{
            padding: 12,
            borderRadius: 10,
            border: '1px solid var(--sf-border)',
            background: 'var(--sf-bg)',
            display: 'flex',
            flexDirection: 'column',
            gap: 8,
          }}
        >
          <div style={{ display: 'flex', alignItems: 'center', gap: 6, fontSize: 13, fontWeight: 600 }}>
            <EnvironmentOutlined style={{ color: 'var(--sf-accent)' }} />
            <span>Lokasi & Peta</span>
          </div>
          <VisualLocationMapPicker
            latitude={latitude!}
            longitude={longitude!}
            onSelectPoint={() => {}}
            height={200}
            readOnly
          />
          {address && (
            <div style={{ fontSize: 13, color: 'var(--sf-text)' }}>{address}</div>
          )}
          <div style={{ fontSize: 12, color: 'var(--sf-text-muted)', fontFamily: 'monospace' }}>
            {latitude!.toFixed(6)}, {longitude!.toFixed(6)}
          </div>
          <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
            <a
              href={mapsUrl}
              target="_blank"
              rel="noopener noreferrer"
              className="sf-btn sf-btn-outline"
              style={{
                display: 'inline-flex',
                alignItems: 'center',
                gap: 6,
                fontSize: 12,
                padding: '6px 10px',
                textDecoration: 'none',
              }}
            >
              <EnvironmentOutlined />
              <span>Buka di Google Maps</span>
            </a>
            <button
              type="button"
              className="sf-btn sf-btn-outline"
              onClick={() => void handleCopy('maps-url', mapsUrl)}
              aria-label="Salin Link Google Maps"
              style={{ fontSize: 12, padding: '6px 10px' }}
            >
              <CopyOutlined />
              <span>{copiedKey === 'maps-url' ? 'Berhasil disalin' : 'Salin Link Maps'}</span>
            </button>
          </div>
        </div>
      )}

      {validLinks.length > 0 && (
        <div
          style={{
            padding: 12,
            borderRadius: 10,
            border: '1px solid var(--sf-border)',
            background: 'var(--sf-bg)',
            display: 'flex',
            flexDirection: 'column',
            gap: 8,
          }}
        >
          <div style={{ display: 'flex', alignItems: 'center', gap: 6, fontSize: 13, fontWeight: 600 }}>
            <LinkOutlined style={{ color: 'var(--sf-accent)' }} />
            <span>Link Tambahan</span>
          </div>
          <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
            {validLinks.map((link, idx) => {
              const copyKey = `link-${idx}`
              return (
                <div
                  key={`${link.url}-${idx}`}
                  style={{
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'space-between',
                    gap: 8,
                    flexWrap: 'wrap',
                    padding: '8px 10px',
                    borderRadius: 8,
                    border: '1px solid var(--sf-border)',
                    background: 'var(--sf-surface)',
                  }}
                >
                  <a
                    href={link.url}
                    target="_blank"
                    rel="noopener noreferrer"
                    style={{
                      display: 'inline-flex',
                      alignItems: 'center',
                      gap: 8,
                      color: 'var(--sf-accent)',
                      fontSize: 13,
                      fontWeight: 600,
                      textDecoration: 'none',
                      wordBreak: 'break-word',
                      flex: '1 1 180px',
                    }}
                  >
                    <LinkOutlined />
                    <span>{link.title}</span>
                  </a>
                  <button
                    type="button"
                    className="sf-btn sf-btn-outline"
                    onClick={() => void handleCopy(copyKey, link.url)}
                    aria-label={`Salin URL ${link.title}`}
                    style={{ fontSize: 12, padding: '5px 9px' }}
                  >
                    <CopyOutlined />
                    <span>{copiedKey === copyKey ? 'Berhasil disalin' : 'Salin'}</span>
                  </button>
                </div>
              )
            })}
          </div>
        </div>
      )}
    </div>
  )
}
