import { useState, useEffect, useCallback } from 'react'
import {
  EnvironmentOutlined,
  QrcodeOutlined,
  PlusOutlined,
  DeleteOutlined,
  EditOutlined,
  AimOutlined,
  CheckCircleOutlined,
  ExclamationCircleOutlined,
  ReloadOutlined,
} from '@ant-design/icons'
import { useAuth, hasPermission } from '@/app/AuthContext'
import {
  AttendanceMethodConfig,
  SecurityGpsLocation,
  apiGetAttendanceSettings,
  apiSwitchAttendanceMethod,
  apiUpdateGpsAccuracy,
  apiListGpsLocations,
  apiCreateGpsLocation,
  apiUpdateGpsLocation,
  apiDeleteGpsLocation,
} from './securityApi'
import { isValidCoordinate } from './gpsUtils'
import { Badge } from '@/components/Badge'

interface AttendanceGpsSettingsSectionProps {
  canManageOverride?: boolean
}

interface LocationFormState {
  id: string | null
  name: string
  latitude: string
  longitude: string
  radius_meters: string
  is_active: boolean
}

const emptyForm: LocationFormState = {
  id: null,
  name: '',
  latitude: '',
  longitude: '',
  radius_meters: '100',
  is_active: true,
}

function getErrorStatus(err: unknown): number | undefined {
  if (err && typeof err === 'object' && 'status' in err) {
    const s = (err as { status?: unknown }).status
    if (typeof s === 'number') return s
  }
  return undefined
}

function mapSettingsError(err: unknown, fallback: string): string {
  const status = getErrorStatus(err)
  const raw = err instanceof Error ? err.message : ''
  if (status === 403) {
    return raw || 'Anda tidak memiliki izin (security.device.manage) untuk mengubah pengaturan ini.'
  }
  if (status === 409) {
    return raw || 'Perubahan ditolak karena masih terdapat sesi absensi aktif atau konflik data.'
  }
  return raw || fallback
}

export function AttendanceGpsSettingsSection({
  canManageOverride,
}: AttendanceGpsSettingsSectionProps = {}) {
  const { user } = useAuth()
  const canManage =
    canManageOverride !== undefined
      ? canManageOverride
      : Boolean(
          hasPermission(user, 'security.device.manage') ||
            user?.role === 'super_admin' ||
            user?.jabatan === 'ketua',
        )

  const [loading, setLoading] = useState(true)
  const [settings, setSettings] = useState<AttendanceMethodConfig | null>(null)
  const [locations, setLocations] = useState<SecurityGpsLocation[]>([])
  const [accuracyInput, setAccuracyInput] = useState('50')
  const [savingMethod, setSavingMethod] = useState(false)
  const [savingAccuracy, setSavingAccuracy] = useState(false)
  const [savingLocation, setSavingLocation] = useState(false)
  const [busyLocationId, setBusyLocationId] = useState<string | null>(null)
  const [errorMsg, setErrorMsg] = useState<string | null>(null)
  const [successMsg, setSuccessMsg] = useState<string | null>(null)

  const [formOpen, setFormOpen] = useState(false)
  const [form, setForm] = useState<LocationFormState>(emptyForm)

  const loadAll = useCallback(async (preserveError = false) => {
    setLoading(true)
    if (!preserveError) {
      setErrorMsg(null)
    }
    try {
      const [cfg, locs] = await Promise.all([
        apiGetAttendanceSettings(),
        apiListGpsLocations(false),
      ])
      setSettings(cfg)
      setAccuracyInput(String(cfg.max_gps_accuracy_meters ?? 50))
      setLocations(locs)
    } catch (err) {
      setErrorMsg(
        err instanceof Error ? err.message : 'Gagal memuat pengaturan absensi GPS.',
      )
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void loadAll()
  }, [loadAll])

  const handleSwitchMethod = async (nextMethod: 'qr_code' | 'gps') => {
    if (!canManage || savingMethod || settings?.active_method === nextMethod) return
    setSavingMethod(true)
    setErrorMsg(null)
    setSuccessMsg(null)
    try {
      const updated = await apiSwitchAttendanceMethod(nextMethod)
      setSettings(updated)
      setSuccessMsg(
        `Metode absensi berhasil diubah ke ${nextMethod === 'gps' ? 'GPS' : 'QR Code'}.`,
      )
    } catch (err) {
      setErrorMsg(mapSettingsError(err, 'Gagal mengubah metode absensi.'))
      if (getErrorStatus(err) === 409) {
        await loadAll(true)
      }
    } finally {
      setSavingMethod(false)
    }
  }

  const handleSaveAccuracy = async () => {
    if (!canManage || savingAccuracy) return
    const parsed = Number(accuracyInput)
    if (!Number.isFinite(parsed) || parsed < 10 || parsed > 500) {
      setErrorMsg('Batas akurasi GPS harus antara 10 hingga 500 meter.')
      return
    }
    setSavingAccuracy(true)
    setErrorMsg(null)
    setSuccessMsg(null)
    try {
      const updated = await apiUpdateGpsAccuracy(Math.round(parsed))
      setSettings(updated)
      setAccuracyInput(String(updated.max_gps_accuracy_meters))
      setSuccessMsg(
        `Batas akurasi GPS diperbarui menjadi ${updated.max_gps_accuracy_meters} meter.`,
      )
    } catch (err) {
      setErrorMsg(
        err instanceof Error ? err.message : 'Gagal menyimpan batas akurasi GPS.',
      )
    } finally {
      setSavingAccuracy(false)
    }
  }

  const openAddForm = () => {
    setForm(emptyForm)
    setFormOpen(true)
    setErrorMsg(null)
  }

  const openEditForm = (loc: SecurityGpsLocation) => {
    setForm({
      id: loc.id,
      name: loc.name,
      latitude: String(loc.latitude),
      longitude: String(loc.longitude),
      radius_meters: String(loc.radius_meters),
      is_active: loc.is_active,
    })
    setFormOpen(true)
    setErrorMsg(null)
  }

  const handleUseCurrentBrowserCoords = () => {
    if (typeof navigator === 'undefined' || !navigator.geolocation) {
      setErrorMsg('Browser tidak mendukung Geolocation.')
      return
    }
    navigator.geolocation.getCurrentPosition(
      (pos) => {
        setForm((prev) => ({
          ...prev,
          latitude: pos.coords.latitude.toFixed(6),
          longitude: pos.coords.longitude.toFixed(6),
        }))
        setErrorMsg(null)
      },
      (err) => {
        setErrorMsg(err.message || 'Gagal mengambil koordinat browser saat ini.')
      },
      { enableHighAccuracy: true, timeout: 15000, maximumAge: 0 },
    )
  }

  const handleSaveLocation = async () => {
    if (!canManage || savingLocation) return
    const trimmedName = form.name.trim()
    const lat = Number(form.latitude)
    const lng = Number(form.longitude)
    const radius = Number(form.radius_meters)
    if (trimmedName.length < 2 || trimmedName.length > 120) {
      setErrorMsg('Nama lokasi GPS harus antara 2 hingga 120 karakter.')
      return
    }
    if (!isValidCoordinate(lat, lng)) {
      setErrorMsg('Koordinat latitude (-90..90) atau longitude (-180..180) tidak valid.')
      return
    }
    if (!Number.isFinite(radius) || radius < 10 || radius > 1000) {
      setErrorMsg('Radius lokasi harus antara 10 hingga 1000 meter.')
      return
    }

    setSavingLocation(true)
    setErrorMsg(null)
    setSuccessMsg(null)
    try {
      if (form.id) {
        await apiUpdateGpsLocation(form.id, {
          name: trimmedName,
          latitude: lat,
          longitude: lng,
          radius_meters: Math.round(radius),
          is_active: form.is_active,
        })
        setSuccessMsg(`Lokasi GPS "${trimmedName}" berhasil diperbarui.`)
      } else {
        await apiCreateGpsLocation({
          name: trimmedName,
          latitude: lat,
          longitude: lng,
          radius_meters: Math.round(radius),
        })
        setSuccessMsg(`Lokasi GPS "${trimmedName}" berhasil ditambahkan.`)
      }
      setFormOpen(false)
      setForm(emptyForm)
      await loadAll()
    } catch (err) {
      setErrorMsg(mapSettingsError(err, 'Gagal menyimpan lokasi GPS.'))
      if (getErrorStatus(err) === 409) {
        await loadAll(true)
      }
    } finally {
      setSavingLocation(false)
    }
  }

  const handleToggleActive = async (loc: SecurityGpsLocation) => {
    if (!canManage || busyLocationId !== null) return
    setBusyLocationId(loc.id)
    setErrorMsg(null)
    setSuccessMsg(null)
    try {
      await apiUpdateGpsLocation(loc.id, { is_active: !loc.is_active })
      setSuccessMsg(
        `Lokasi GPS "${loc.name}" ${!loc.is_active ? 'diaktifkan' : 'dinonaktifkan'}.`,
      )
      await loadAll()
    } catch (err) {
      setErrorMsg(mapSettingsError(err, 'Gagal mengubah status lokasi GPS.'))
      if (getErrorStatus(err) === 409) {
        await loadAll(true)
      }
    } finally {
      setBusyLocationId(null)
    }
  }

  const handleDeleteLocation = async (loc: SecurityGpsLocation) => {
    if (!canManage || busyLocationId !== null) return
    setBusyLocationId(loc.id)
    setErrorMsg(null)
    setSuccessMsg(null)
    try {
      await apiDeleteGpsLocation(loc.id)
      setSuccessMsg(`Lokasi GPS "${loc.name}" berhasil dihapus.`)
      await loadAll()
    } catch (err) {
      setErrorMsg(mapSettingsError(err, 'Gagal menghapus lokasi GPS.'))
      if (getErrorStatus(err) === 409) {
        await loadAll(true)
      }
    } finally {
      setBusyLocationId(null)
    }
  }

  return (
    <div
      data-testid="attendance-gps-settings-section"
      style={{
        marginTop: 16,
        padding: 16,
        borderRadius: 'var(--sf-radius-md)',
        border: '1px solid var(--sf-border)',
        background: 'var(--sf-surface)',
        display: 'flex',
        flexDirection: 'column',
        gap: 14,
      }}
    >
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: 8 }}>
        <div>
          <div style={{ fontWeight: 700, fontSize: 15, display: 'inline-flex', alignItems: 'center', gap: 6 }}>
            <EnvironmentOutlined style={{ color: '#16a34a' }} />
            Pengaturan Metode Absensi & Lokasi GPS
          </div>
          <div style={{ fontSize: 12, color: 'var(--sf-text-muted)' }}>
            Atur metode absensi RT (QR Code atau GPS), batas akurasi GPS, dan titik radius lokasi jaga.
          </div>
        </div>
        <button
          type="button"
          className="sf-btn-secondary"
          onClick={() => void loadAll()}
          disabled={loading}
          style={{ padding: '5px 12px', fontSize: 12, display: 'inline-flex', alignItems: 'center', gap: 6 }}
        >
          <ReloadOutlined />
          Muat Ulang
        </button>
      </div>

      {errorMsg && (
        <div className="sf-error-banner" role="alert" data-testid="gps-settings-error">
          <ExclamationCircleOutlined style={{ marginRight: 6 }} />
          {errorMsg}
        </div>
      )}

      {successMsg && (
        <div className="sf-success-banner" role="status" data-testid="gps-settings-success">
          <CheckCircleOutlined style={{ marginRight: 6 }} />
          {successMsg}
        </div>
      )}

      {loading ? (
        <div className="sf-loading-banner">Memuat pengaturan absensi GPS...</div>
      ) : (
        <>
          {/* Method Switcher & Accuracy */}
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(260px, 1fr))', gap: 12 }}>
            <div style={{ padding: 12, borderRadius: 8, border: '1px solid var(--sf-border)' }}>
              <div style={{ fontWeight: 600, fontSize: 13, marginBottom: 8 }}>Metode Absensi Aktif</div>
              <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
                <button
                  type="button"
                  data-testid="gps-settings-method-qr"
                  disabled={!canManage || savingMethod}
                  onClick={() => void handleSwitchMethod('qr_code')}
                  className={`sf-btn ${settings?.active_method === 'qr_code' ? 'sf-btn-primary' : 'sf-btn-outline'}`}
                  style={{ padding: '6px 14px', fontSize: 12, display: 'inline-flex', alignItems: 'center', gap: 6 }}
                >
                  <QrcodeOutlined />
                  QR Code
                </button>
                <button
                  type="button"
                  data-testid="gps-settings-method-gps"
                  disabled={!canManage || savingMethod}
                  onClick={() => void handleSwitchMethod('gps')}
                  className={`sf-btn ${settings?.active_method === 'gps' ? 'sf-btn-primary' : 'sf-btn-outline'}`}
                  style={{ padding: '6px 14px', fontSize: 12, display: 'inline-flex', alignItems: 'center', gap: 6 }}
                >
                  <EnvironmentOutlined />
                  GPS
                </button>
              </div>
              {!canManage && (
                <div style={{ fontSize: 11, color: 'var(--sf-text-muted)', marginTop: 6 }}>
                  Hanya Ketua RT / Super Admin yang dapat mengubah metode absensi.
                </div>
              )}
            </div>

            <div style={{ padding: 12, borderRadius: 8, border: '1px solid var(--sf-border)' }}>
              <div style={{ fontWeight: 600, fontSize: 13, marginBottom: 8 }}>
                Batas Akurasi GPS Maksimal (meter)
              </div>
              <div style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
                <input
                  type="number"
                  min={10}
                  max={500}
                  aria-label="Batas akurasi GPS (meter)"
                  data-testid="gps-settings-accuracy-input"
                  disabled={!canManage || savingAccuracy}
                  value={accuracyInput}
                  onChange={(e) => setAccuracyInput(e.target.value)}
                  style={{
                    width: 110,
                    height: 32,
                    padding: '0 8px',
                    fontSize: 13,
                    borderRadius: 6,
                    border: '1px solid var(--sf-border)',
                  }}
                />
                {canManage && (
                  <button
                    type="button"
                    data-testid="gps-settings-accuracy-save"
                    className="sf-btn sf-btn-positive"
                    disabled={savingAccuracy}
                    onClick={() => void handleSaveAccuracy()}
                    style={{ padding: '6px 14px', fontSize: 12 }}
                  >
                    {savingAccuracy ? 'Menyimpan...' : 'Simpan Akurasi'}
                  </button>
                )}
              </div>
            </div>
          </div>

          {/* Locations Header */}
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: 8 }}>
            <div style={{ fontWeight: 700, fontSize: 14 }}>Daftar Lokasi GPS RT ({locations.length})</div>
            {canManage && (
              <button
                type="button"
                data-testid="gps-location-add-btn"
                className="sf-btn sf-btn-primary"
                onClick={openAddForm}
                style={{ padding: '6px 14px', fontSize: 12, display: 'inline-flex', alignItems: 'center', gap: 6 }}
              >
                <PlusOutlined />
                Tambah Lokasi GPS
              </button>
            )}
          </div>

          {/* Add/Edit Location Inline Form */}
          {canManage && formOpen && (
            <div
              data-testid="gps-location-form"
              style={{
                padding: 14,
                borderRadius: 8,
                border: '1px solid var(--sf-border)',
                background: 'var(--sf-surface-subtle, #f8fafc)',
                display: 'flex',
                flexDirection: 'column',
                gap: 10,
              }}
            >
              <div style={{ fontWeight: 700, fontSize: 13 }}>
                {form.id ? 'Edit Lokasi GPS' : 'Tambah Lokasi GPS Baru'}
              </div>
              <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(180px, 1fr))', gap: 10 }}>
                <label style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 12 }}>
                  Nama Lokasi
                  <input
                    type="text"
                    data-testid="gps-location-name-input"
                    placeholder="Contoh: Pos Gerbang Utama"
                    value={form.name}
                    onChange={(e) => setForm((p) => ({ ...p, name: e.target.value }))}
                    style={{ height: 32, padding: '0 8px', borderRadius: 6, border: '1px solid var(--sf-border)' }}
                  />
                </label>
                <label style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 12 }}>
                  Latitude
                  <input
                    type="text"
                    data-testid="gps-location-lat-input"
                    placeholder="-6.200000"
                    value={form.latitude}
                    onChange={(e) => setForm((p) => ({ ...p, latitude: e.target.value }))}
                    style={{ height: 32, padding: '0 8px', borderRadius: 6, border: '1px solid var(--sf-border)' }}
                  />
                </label>
                <label style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 12 }}>
                  Longitude
                  <input
                    type="text"
                    data-testid="gps-location-lng-input"
                    placeholder="106.816666"
                    value={form.longitude}
                    onChange={(e) => setForm((p) => ({ ...p, longitude: e.target.value }))}
                    style={{ height: 32, padding: '0 8px', borderRadius: 6, border: '1px solid var(--sf-border)' }}
                  />
                </label>
                <label style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 12 }}>
                  Radius (meter)
                  <input
                    type="number"
                    min={10}
                    max={1000}
                    data-testid="gps-location-radius-input"
                    value={form.radius_meters}
                    onChange={(e) => setForm((p) => ({ ...p, radius_meters: e.target.value }))}
                    style={{ height: 32, padding: '0 8px', borderRadius: 6, border: '1px solid var(--sf-border)' }}
                  />
                </label>
              </div>
              <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap', alignItems: 'center' }}>
                <button
                  type="button"
                  className="sf-btn-secondary"
                  onClick={handleUseCurrentBrowserCoords}
                  style={{ padding: '6px 12px', fontSize: 12, display: 'inline-flex', alignItems: 'center', gap: 6 }}
                >
                  <AimOutlined />
                  Ambil Koordinat Browser
                </button>
                <button
                  type="button"
                  data-testid="gps-location-save-btn"
                  className="sf-btn sf-btn-positive"
                  disabled={savingLocation}
                  onClick={() => void handleSaveLocation()}
                  style={{ padding: '6px 14px', fontSize: 12 }}
                >
                  {savingLocation ? 'Menyimpan...' : 'Simpan Lokasi'}
                </button>
                <button
                  type="button"
                  className="sf-btn-secondary"
                  onClick={() => {
                    setFormOpen(false)
                    setForm(emptyForm)
                  }}
                  style={{ padding: '6px 12px', fontSize: 12 }}
                >
                  Batal
                </button>
              </div>
            </div>
          )}

          {/* Locations Table */}
          {locations.length === 0 ? (
            <div className="sf-empty-banner">Belum ada lokasi GPS yang dikonfigurasi untuk RT ini.</div>
          ) : (
            <div className="table-wrapper">
              <table className="sf-warga-table" style={{ width: '100%' }}>
                <thead>
                  <tr>
                    <th>NAMA LOKASI</th>
                    <th>KOORDINAT</th>
                    <th>RADIUS</th>
                    <th>STATUS</th>
                    {canManage && <th>AKSI</th>}
                  </tr>
                </thead>
                <tbody>
                  {locations.map((loc) => (
                    <tr key={loc.id} data-testid={`gps-location-row-${loc.id}`}>
                      <td style={{ fontWeight: 600 }}>{loc.name}</td>
                      <td style={{ fontFamily: 'monospace', fontSize: 12 }}>
                        {loc.latitude.toFixed(6)}, {loc.longitude.toFixed(6)}
                      </td>
                      <td>{loc.radius_meters} m</td>
                      <td>
                        <Badge variant={loc.is_active ? 'green' : 'gray'}>
                          {loc.is_active ? 'Aktif' : 'Nonaktif'}
                        </Badge>
                      </td>
                      {canManage && (
                        <td>
                          <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
                            <button
                              type="button"
                              data-testid={`gps-location-edit-${loc.id}`}
                              className="sf-btn-secondary"
                              disabled={busyLocationId === loc.id}
                              onClick={() => openEditForm(loc)}
                              style={{ padding: '4px 8px', fontSize: 11, display: 'inline-flex', alignItems: 'center', gap: 4 }}
                            >
                              <EditOutlined />
                              Edit
                            </button>
                            <button
                              type="button"
                              data-testid={`gps-location-toggle-${loc.id}`}
                              className="sf-btn-secondary"
                              disabled={busyLocationId === loc.id}
                              onClick={() => void handleToggleActive(loc)}
                              style={{ padding: '4px 8px', fontSize: 11 }}
                            >
                              {loc.is_active ? 'Nonaktifkan' : 'Aktifkan'}
                            </button>
                            <button
                              type="button"
                              data-testid={`gps-location-delete-${loc.id}`}
                              disabled={busyLocationId === loc.id}
                              onClick={() => void handleDeleteLocation(loc)}
                              style={{
                                padding: '4px 8px',
                                fontSize: 11,
                                borderRadius: 4,
                                border: '1px solid #dc2626',
                                background: '#fff',
                                color: '#dc2626',
                                cursor: 'pointer',
                                display: 'inline-flex',
                                alignItems: 'center',
                                gap: 4,
                              }}
                            >
                              <DeleteOutlined />
                              Hapus
                            </button>
                          </div>
                        </td>
                      )}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </>
      )}
    </div>
  )
}
