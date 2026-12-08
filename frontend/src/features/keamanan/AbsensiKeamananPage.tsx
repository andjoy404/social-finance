import { useState, useEffect, useCallback } from 'react'
import {
  EnvironmentOutlined,
  ReloadOutlined,
  CheckCircleOutlined,
  ClockCircleOutlined,
  QrcodeOutlined,
  AimOutlined,
  ExclamationCircleOutlined,
} from '@ant-design/icons'
import {
  AttendanceMethodConfig,
  OfficerAttendanceOverview,
  SecurityGpsLocation,
  AttendanceOccurrence,
  AttendanceRecord,
  apiGetAttendanceSettings,
  apiGetMyAttendanceOverview,
  apiListGpsLocations,
  apiSubmitGpsAttendance,
} from './securityApi'
import {
  isValidCoordinate,
  evaluateGpsAgainstLocations,
  GpsEvaluationResult,
} from './gpsUtils'
import { Badge } from '@/components/Badge'

const GPS_FIX_MAX_CLIENT_AGE_MS = 20_000

interface CapturedPosition {
  latitude: number
  longitude: number
  accuracyMeters: number
  capturedAt: string
}

function generateIdempotencyKey(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID()
  }
  return `gps-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`
}

function formatDateTime(iso?: string | null): string {
  if (!iso) return '—'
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

function formatShiftStatus(
  item?: {
    status?: string
    status_label?: string
    checked_in_at?: string | null
    checked_out_at?: string | null
  } | null,
): {
  label: string
  variant: 'green' | 'blue' | 'amber' | 'red' | 'gray'
} {
  if (!item) return { label: 'Tidak Ada Shift', variant: 'gray' }
  if (item.checked_in_at && item.checked_out_at) {
    return { label: item.status_label || 'Sudah Check-Out', variant: 'green' }
  }
  if (item.checked_in_at) {
    if (item.status === 'late') {
      return { label: item.status_label || 'Sudah Check-In (Terlambat)', variant: 'amber' }
    }
    return { label: item.status_label || 'Sudah Check-In (Aktif Jaga)', variant: 'blue' }
  }
  if (item.status === 'absent') {
    return { label: item.status_label || 'Tidak Hadir', variant: 'red' }
  }
  return { label: item.status_label || 'Belum Check-In', variant: 'gray' }
}

function selectActiveOccurrence(overview: OfficerAttendanceOverview | null): AttendanceOccurrence | null {
  if (!overview) return null
  const occurrences = overview.occurrences ?? []
  if (occurrences.length > 0) {
    const actionable = occurrences.find((o) => o.can_check_out || o.can_check_in)
    return actionable ?? occurrences[0]
  }
  if (overview.current_record) {
    const r: AttendanceRecord = overview.current_record
    return {
      schedule_id: r.schedule_id,
      shift_config_id: r.shift_config_id,
      shift_date: r.shift_date,
      date_label: r.shift_date,
      date_label_id: r.shift_date,
      shift_name: r.shift_name,
      start_time: r.start_time,
      end_time: r.end_time,
      crosses_midnight: r.crosses_midnight,
      status: r.status,
      status_label: r.status_label,
      checked_in_at: r.checked_in_at,
      checked_out_at: r.checked_out_at,
      can_check_in: !r.checked_in_at,
      can_check_out: Boolean(r.checked_in_at) && !r.checked_out_at,
      attendance_id: r.id,
    }
  }
  return null
}

function mapGeolocationError(err: GeolocationPositionError | { code?: number; message?: string }): string {
  switch (err.code) {
    case 1:
      return 'Izin lokasi ditolak di browser. Aktifkan izin lokasi pada pengaturan browser lalu coba lagi.'
    case 2:
      return 'Lokasi GPS tidak tersedia saat ini. Pastikan layanan lokasi perangkat aktif dan coba lagi.'
    case 3:
      return 'Waktu pengambilan lokasi GPS habis (timeout). Silakan coba lagi di area yang lebih terbuka.'
    default:
      return err.message || 'Gagal mengambil koordinat GPS dari browser.'
  }
}

function mapBackendAttendanceError(err: unknown, fallback: string): string {
  const status =
    err && typeof err === 'object' && 'status' in err
      ? (err as { status?: number }).status
      : undefined
  const raw = err instanceof Error ? err.message : ''
  if (status === 401) {
    return 'Sesi Anda telah berakhir. Silakan login kembali.'
  }
  if (status === 403) {
    return raw || 'Anda tidak memiliki izin untuk melakukan absensi GPS.'
  }
  if (status === 409) {
    return raw || 'Status absensi sudah tercatat (konflik). Memuat ulang data terbaru.'
  }
  if (status === 400) {
    return raw || 'Permintaan absensi GPS ditolak oleh server. Periksa lokasi dan akurasi GPS Anda.'
  }
  return raw || fallback
}

function isInsecureContextForGeolocation(): boolean {
  if (typeof window === 'undefined') return false
  if (window.isSecureContext === false) {
    const host = window.location?.hostname ?? ''
    if (host !== 'localhost' && host !== '127.0.0.1') {
      return true
    }
  }
  return false
}

export function AbsensiKeamananPage() {
  const [loading, setLoading] = useState(true)
  const [settings, setSettings] = useState<AttendanceMethodConfig | null>(null)
  const [overview, setOverview] = useState<OfficerAttendanceOverview | null>(null)
  const [locations, setLocations] = useState<SecurityGpsLocation[]>([])
  const [pageError, setPageError] = useState<string | null>(null)

  // Browser Geolocation state
  const [geoLoading, setGeoLoading] = useState(false)
  const [geoError, setGeoError] = useState<string | null>(null)
  const [position, setPosition] = useState<CapturedPosition | null>(null)

  // Submit state
  const [submittingAction, setSubmittingAction] = useState<'check_in' | 'check_out' | null>(null)
  const [submitSuccess, setSubmitSuccess] = useState<string | null>(null)
  const [submitError, setSubmitError] = useState<string | null>(null)

  const loadData = useCallback(async () => {
    setLoading(true)
    setPageError(null)
    try {
      const [cfg, myOverview] = await Promise.all([
        apiGetAttendanceSettings(),
        apiGetMyAttendanceOverview(),
      ])
      setSettings(cfg)
      setOverview(myOverview)

      if (cfg.active_method === 'gps') {
        try {
          const locs = await apiListGpsLocations(true)
          setLocations(locs)
        } catch {
          setLocations([])
        }
      } else {
        setLocations([])
      }
    } catch (err) {
      setPageError(
        err instanceof Error ? err.message : 'Gagal memuat status absensi keamanan.',
      )
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void loadData()
  }, [loadData])

  const requestBrowserLocation = useCallback((): Promise<CapturedPosition> => {
    return new Promise((resolve, reject) => {
      if (isInsecureContextForGeolocation()) {
        reject(new Error('Akses lokasi GPS membutuhkan koneksi HTTPS yang aman.'))
        return
      }
      if (typeof navigator === 'undefined' || !navigator.geolocation) {
        reject(new Error('Browser Anda tidak mendukung fitur Geolocation GPS.'))
        return
      }
      setGeoLoading(true)
      setGeoError(null)
      navigator.geolocation.getCurrentPosition(
        (pos) => {
          const lat = pos.coords.latitude
          const lng = pos.coords.longitude
          const acc = pos.coords.accuracy
          if (!isValidCoordinate(lat, lng) || !Number.isFinite(acc) || acc <= 0) {
            setGeoLoading(false)
            const msg = 'Koordinat atau nilai akurasi GPS dari browser tidak valid.'
            setGeoError(msg)
            reject(new Error(msg))
            return
          }
          const captured: CapturedPosition = {
            latitude: lat,
            longitude: lng,
            accuracyMeters: acc,
            capturedAt: new Date().toISOString(),
          }
          setPosition(captured)
          setGeoLoading(false)
          resolve(captured)
        },
        (err) => {
          setGeoLoading(false)
          const msg = mapGeolocationError(err)
          setGeoError(msg)
          reject(new Error(msg))
        },
        {
          enableHighAccuracy: true,
          timeout: 15000,
          maximumAge: 0,
        },
      )
    })
  }, [])

  const handleFetchLocation = useCallback(async () => {
    setSubmitError(null)
    try {
      await requestBrowserLocation()
    } catch {
      // Error already reflected in geoError state
    }
  }, [requestBrowserLocation])

  const maxAccuracyMeters = settings?.max_gps_accuracy_meters ?? 50
  const evaluation: GpsEvaluationResult | null = position
    ? evaluateGpsAgainstLocations(
        position.latitude,
        position.longitude,
        position.accuracyMeters,
        maxAccuracyMeters,
        locations,
      )
    : null

  const currentShift = selectActiveOccurrence(overview)

  const handleSubmitGps = useCallback(
    async (action: 'check_in' | 'check_out') => {
      if (submittingAction !== null || settings?.active_method !== 'gps') return
      const isRetryAfterError = submitError !== null
      setSubmittingAction(action)
      setSubmitError(null)
      setSubmitSuccess(null)
      try {
        // Capture a fresh browser fix on retry after error, if none exists, or if the cached fix
        // is older than 20s (backend enforces DefaultGPSFixMaxAge = 30s on captured_at).
        const isFreshPosition =
          !isRetryAfterError &&
          position !== null &&
          Number.isFinite(Date.parse(position.capturedAt)) &&
          Date.now() - Date.parse(position.capturedAt) <= GPS_FIX_MAX_CLIENT_AGE_MS
        const activePos = isFreshPosition ? position : await requestBrowserLocation()
        const check = evaluateGpsAgainstLocations(
          activePos.latitude,
          activePos.longitude,
          activePos.accuracyMeters,
          maxAccuracyMeters,
          locations,
        )
        if (!check.valid && locations.length > 0) {
          setSubmitError(check.message)
          return
        }

        const res = await apiSubmitGpsAttendance(
          {
            action,
            latitude: activePos.latitude,
            longitude: activePos.longitude,
            accuracy_meters: activePos.accuracyMeters,
            captured_at: activePos.capturedAt,
            shift_config_id: currentShift?.shift_config_id,
          },
          generateIdempotencyKey(),
        )
        const actionLabel = action === 'check_in' ? 'Check-In' : 'Check-Out'
        setSubmitSuccess(
          res.message ||
            `${actionLabel} GPS berhasil dicatat${res.location_name ? ` di ${res.location_name}` : ''}.`,
        )
        await loadData()
      } catch (err) {
        setSubmitError(
          mapBackendAttendanceError(
            err,
            `Gagal mengirim ${action === 'check_in' ? 'Check-In' : 'Check-Out'} GPS.`,
          ),
        )
        // Refresh overview on 409 conflict to sync authoritative backend state
        if (
          err &&
          typeof err === 'object' &&
          'status' in err &&
          (err as { status?: number }).status === 409
        ) {
          await loadData()
        }
      } finally {
        setSubmittingAction(null)
      }
    },
    [
      submittingAction,
      submitError,
      settings?.active_method,
      position,
      requestBrowserLocation,
      locations,
      maxAccuracyMeters,
      currentShift?.shift_config_id,
      loadData,
    ],
  )

  const shiftStatus = formatShiftStatus(currentShift)
  const canCheckIn =
    settings?.active_method === 'gps' &&
    Boolean(currentShift) &&
    currentShift!.can_check_in &&
    !currentShift?.checked_in_at &&
    submittingAction === null &&
    !geoLoading
  const canCheckOut =
    settings?.active_method === 'gps' &&
    Boolean(currentShift) &&
    currentShift!.can_check_out &&
    Boolean(currentShift?.checked_in_at) &&
    !currentShift?.checked_out_at &&
    submittingAction === null &&
    !geoLoading

  return (
    <>
      {/* PageHeader */}
      <div className="sf-page-header-surface">
        <div className="sf-page-header-left">
          <span className="sf-page-header-icon">
            <EnvironmentOutlined style={{ fontSize: 14 }} />
          </span>
          <div className="sf-page-header-copy">
            <div className="sf-page-header-title-text">Absensi Keamanan</div>
            <div className="sf-page-header-subtitle">
              Status jaga, absensi GPS browser, dan riwayat kehadiran petugas keamanan
            </div>
          </div>
        </div>
        <div className="sf-page-header-actions">
          <button
            type="button"
            className="sf-btn-secondary"
            onClick={() => void loadData()}
            disabled={loading}
            style={{ padding: '6px 14px', fontSize: 12, display: 'inline-flex', alignItems: 'center', gap: 6 }}
          >
            <ReloadOutlined style={{ fontSize: 13 }} />
            Refresh
          </button>
        </div>
      </div>

      <div className="sf-content-surface" style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
        {loading && (
          <div className="sf-loading-banner">Memuat data absensi keamanan...</div>
        )}

        {pageError && (
          <div className="sf-error-banner" role="alert">
            {pageError}
          </div>
        )}

        {!loading && settings && (
          <>
            {/* Active Attendance Method Banner */}
            <div
              data-testid="attendance-method-card"
              style={{
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'space-between',
                flexWrap: 'wrap',
                gap: 12,
                padding: '14px 16px',
                borderRadius: 'var(--sf-radius-md)',
                border: '1px solid var(--sf-border)',
                background: 'var(--sf-surface-subtle, #f8fafc)',
              }}
            >
              <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
                {settings.active_method === 'gps' ? (
                  <EnvironmentOutlined style={{ fontSize: 20, color: '#16a34a' }} />
                ) : (
                  <QrcodeOutlined style={{ fontSize: 20, color: '#2563eb' }} />
                )}
                <div>
                  <div style={{ fontWeight: 700, fontSize: 14 }}>
                    Metode Absensi Aktif:{' '}
                    {settings.active_method === 'gps' ? 'GPS (Browser / Mobile)' : 'QR Code (Perangkat Pos)'}
                  </div>
                  <div style={{ fontSize: 12, color: 'var(--sf-text-muted)' }}>
                    {settings.active_method === 'gps'
                      ? `Batas akurasi GPS RT: maksimal ±${settings.max_gps_accuracy_meters} meter.`
                      : 'RT ini menggunakan metode scan QR Code pada perangkat Pos Keamanan.'}
                  </div>
                </div>
              </div>
              <Badge variant={settings.active_method === 'gps' ? 'green' : 'blue'}>
                {settings.active_method === 'gps' ? 'Mode GPS' : 'Mode QR Code'}
              </Badge>
            </div>

            {/* QR Mode Notice — Hide GPS actions completely */}
            {settings.active_method === 'qr_code' && (
              <div
                data-testid="attendance-qr-mode-notice"
                style={{
                  padding: '20px 18px',
                  borderRadius: 'var(--sf-radius-md)',
                  border: '1px solid #bfdbfe',
                  background: '#eff6ff',
                  color: '#1e3a8a',
                }}
              >
                <div style={{ fontWeight: 700, fontSize: 14, marginBottom: 6 }}>
                  Absensi GPS Tidak Aktif pada RT Ini
                </div>
                <div style={{ fontSize: 13 }}>
                  Silakan lakukan Check-In dan Check-Out menggunakan QR Code pada aplikasi mobile atau perangkat Pos Keamanan.
                  Riwayat kehadiran Anda tetap dapat dipantau di bawah ini.
                </div>
              </div>
            )}

            {/* Current Shift Card */}
            <div
              data-testid="attendance-shift-card"
              style={{
                padding: '16px',
                borderRadius: 'var(--sf-radius-md)',
                border: '1px solid var(--sf-border)',
                background: 'var(--sf-surface)',
              }}
            >
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 10, gap: 8, flexWrap: 'wrap' }}>
                <div style={{ fontWeight: 700, fontSize: 14, display: 'inline-flex', alignItems: 'center', gap: 6 }}>
                  <ClockCircleOutlined />
                  Shift Aktif
                </div>
                <Badge variant={shiftStatus.variant}>{shiftStatus.label}</Badge>
              </div>
              {currentShift ? (
                <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(180px, 1fr))', gap: 10, fontSize: 13 }}>
                  <div>
                    <div style={{ color: 'var(--sf-text-muted)', fontSize: 11 }}>SHIFT</div>
                    <div style={{ fontWeight: 600 }}>{currentShift.shift_name} ({currentShift.shift_date})</div>
                  </div>
                  <div>
                    <div style={{ color: 'var(--sf-text-muted)', fontSize: 11 }}>JADWAL</div>
                    <div>{currentShift.start_time} — {currentShift.end_time}</div>
                  </div>
                  <div>
                    <div style={{ color: 'var(--sf-text-muted)', fontSize: 11 }}>CHECK-IN</div>
                    <div style={{ fontWeight: 600 }}>{formatDateTime(currentShift.checked_in_at)}</div>
                  </div>
                  <div>
                    <div style={{ color: 'var(--sf-text-muted)', fontSize: 11 }}>CHECK-OUT</div>
                    <div style={{ fontWeight: 600 }}>{formatDateTime(currentShift.checked_out_at)}</div>
                  </div>
                </div>
              ) : (
                <div style={{ fontSize: 13, color: 'var(--sf-text-muted)' }}>
                  Tidak ada shift aktif saat ini.
                </div>
              )}
            </div>

            {/* GPS Action Section — ONLY shown when active_method === 'gps' */}
            {settings.active_method === 'gps' && (
              <div
                data-testid="attendance-gps-section"
                style={{
                  padding: '16px',
                  borderRadius: 'var(--sf-radius-md)',
                  border: '1px solid var(--sf-border)',
                  background: 'var(--sf-surface)',
                  display: 'flex',
                  flexDirection: 'column',
                  gap: 12,
                }}
              >
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: 8 }}>
                  <div>
                    <div style={{ fontWeight: 700, fontSize: 14 }}>Absensi GPS Browser</div>
                    <div style={{ fontSize: 12, color: 'var(--sf-text-muted)' }}>
                      Koordinat browser dikirim ke backend untuk validasi otoritatif terhadap radius lokasi dan batas akurasi RT.
                    </div>
                  </div>
                  <button
                    type="button"
                    data-testid="gps-fetch-location"
                    className="sf-btn-secondary"
                    disabled={geoLoading || submittingAction !== null}
                    onClick={() => void handleFetchLocation()}
                    style={{ padding: '6px 14px', fontSize: 12, display: 'inline-flex', alignItems: 'center', gap: 6 }}
                  >
                    <AimOutlined />
                    {geoLoading ? 'Mengambil Lokasi...' : 'Ambil Lokasi GPS'}
                  </button>
                </div>

                {/* Geolocation Error */}
                {geoError && (
                  <div className="sf-error-banner" role="alert" data-testid="gps-geo-error">
                    <ExclamationCircleOutlined style={{ marginRight: 6 }} />
                    {geoError}
                  </div>
                )}

                {/* Captured GPS Preview */}
                {position && evaluation && (
                  <div
                    data-testid="gps-position-preview"
                    style={{
                      padding: '12px 14px',
                      borderRadius: 8,
                      border: `1px solid ${evaluation.valid ? '#86efac' : '#fcd34d'}`,
                      background: evaluation.valid ? '#f0fdf4' : '#fffbeb',
                      fontSize: 12,
                      display: 'grid',
                      gridTemplateColumns: 'repeat(auto-fit, minmax(170px, 1fr))',
                      gap: 8,
                    }}
                  >
                    <div>
                      <div style={{ color: 'var(--sf-text-muted)', fontSize: 11 }}>KOORDINAT</div>
                      <div style={{ fontFamily: 'monospace', fontWeight: 600 }}>
                        {position.latitude.toFixed(6)}, {position.longitude.toFixed(6)}
                      </div>
                    </div>
                    <div>
                      <div style={{ color: 'var(--sf-text-muted)', fontSize: 11 }}>AKURASI GPS</div>
                      <div style={{ fontWeight: 600, color: evaluation.reason !== 'poor_accuracy' ? '#15803d' : '#b45309' }}>
                        ±{Math.round(position.accuracyMeters)} m (maks {evaluation.effectiveAccuracyLimit ?? maxAccuracyMeters} m)
                      </div>
                    </div>
                    <div>
                      <div style={{ color: 'var(--sf-text-muted)', fontSize: 11 }}>LOKASI TERDEKAT</div>
                      <div style={{ fontWeight: 600 }}>
                        {evaluation.nearestLocation
                          ? `${evaluation.nearestLocation.name} (${Math.round(evaluation.nearestDistanceMeters ?? 0)} m / radius ${evaluation.nearestLocation.radius_meters} m)`
                          : 'Belum ada lokasi GPS aktif'}
                      </div>
                    </div>
                    <div>
                      <div style={{ color: 'var(--sf-text-muted)', fontSize: 11 }}>STATUS LOKASI</div>
                      <div style={{ fontWeight: 600, color: evaluation.valid ? '#15803d' : '#b45309' }}>
                        {evaluation.message}
                      </div>
                    </div>
                  </div>
                )}

                {/* Submit Success / Error */}
                {submitSuccess && (
                  <div className="sf-success-banner" role="status" data-testid="gps-submit-success">
                    <CheckCircleOutlined style={{ marginRight: 6 }} />
                    {submitSuccess}
                  </div>
                )}
                {submitError && (
                  <div className="sf-error-banner" role="alert" data-testid="gps-submit-error">
                    <ExclamationCircleOutlined style={{ marginRight: 6 }} />
                    {submitError}
                  </div>
                )}

                {/* Action Buttons */}
                <div style={{ display: 'flex', gap: 10, flexWrap: 'wrap' }}>
                  <button
                    type="button"
                    data-testid="gps-checkin-btn"
                    disabled={!canCheckIn}
                    onClick={() => void handleSubmitGps('check_in')}
                    style={{
                      padding: '8px 18px',
                      fontSize: 13,
                      fontWeight: 600,
                      borderRadius: 6,
                      border: '1px solid #16a34a',
                      background: '#16a34a',
                      color: '#ffffff',
                      cursor: canCheckIn ? 'pointer' : 'not-allowed',
                      opacity: canCheckIn ? 1 : 0.5,
                    }}
                  >
                    {submittingAction === 'check_in' ? 'Memproses Check-In...' : 'Check-In GPS'}
                  </button>
                  <button
                    type="button"
                    data-testid="gps-checkout-btn"
                    disabled={!canCheckOut}
                    onClick={() => void handleSubmitGps('check_out')}
                    style={{
                      padding: '8px 18px',
                      fontSize: 13,
                      fontWeight: 600,
                      borderRadius: 6,
                      border: '1px solid #2563eb',
                      background: '#2563eb',
                      color: '#ffffff',
                      cursor: canCheckOut ? 'pointer' : 'not-allowed',
                      opacity: canCheckOut ? 1 : 0.5,
                    }}
                  >
                    {submittingAction === 'check_out' ? 'Memproses Check-Out...' : 'Check-Out GPS'}
                  </button>
                </div>
              </div>
            )}

            {/* Recent Attendance History */}
            <div
              style={{
                padding: '16px',
                borderRadius: 'var(--sf-radius-md)',
                border: '1px solid var(--sf-border)',
                background: 'var(--sf-surface)',
              }}
            >
              <div style={{ fontWeight: 700, fontSize: 14, marginBottom: 10 }}>
                Riwayat Absensi Terbaru
              </div>
              {!overview?.recent_history || overview.recent_history.length === 0 ? (
                <div className="sf-empty-banner">Belum ada riwayat absensi.</div>
              ) : (
                <div className="table-wrapper">
                  <table className="sf-warga-table" style={{ width: '100%' }}>
                    <thead>
                      <tr>
                        <th>TANGGAL</th>
                        <th>SHIFT</th>
                        <th>CHECK-IN</th>
                        <th>CHECK-OUT</th>
                        <th>STATUS</th>
                      </tr>
                    </thead>
                    <tbody>
                      {overview.recent_history.map((item) => {
                        const badge = formatShiftStatus(item)
                        return (
                          <tr key={item.id}>
                            <td>{item.shift_date}</td>
                            <td style={{ fontWeight: 600 }}>{item.shift_name}</td>
                            <td>{formatDateTime(item.checked_in_at)}</td>
                            <td>{formatDateTime(item.checked_out_at)}</td>
                            <td>
                              <Badge variant={badge.variant}>{badge.label}</Badge>
                            </td>
                          </tr>
                        )
                      })}
                    </tbody>
                  </table>
                </div>
              )}
            </div>
          </>
        )}
      </div>
    </>
  )
}
