import { useState, useEffect, useCallback, useRef } from 'react'
import { useAuth, isKetuaRTUser, isSuperAdminUser } from '@/app/AuthContext'
import { hasWargaWriteAccess } from '@/app/wargaAuth'
import { isSnapshotDirty, useUnsavedChangesGuard } from '@/hooks/useUnsavedChangesGuard'
import {
  getResident,
  updateResident,
  updateSpecialResident,
  getHousehold,
  updateHousehold,
  ApiError,
  clearSessionPair,
  getSessionPair,
  apiGenerateResidentResetCode,
  notifyIuranDataUpdated,
  type ApiGenerateResetCodeResponse,
  type ApiResident,
  type ApiUpdateHouseholdBody,
  type ApiHousehold,
} from '@/app/api'
import { useNavigate, useParams } from 'react-router-dom'
import { Modal, ModalHeader, ModalBody, ModalFooter } from '@/components/Modal'
import { ResidentDetailFields } from './ResidentDetailFields'
import { ResidentAvatar } from '@/components/ResidentAvatar'
import { ResidentPhotoManage } from '@/components/ResidentPhotoManage'
import { SpecialResidentForm, type SpecialResidentFormValues, type JabatanValue } from './SpecialResidentForm'
import {
  HomeOutlined,
  UserOutlined,
  IdcardOutlined,
  PhoneOutlined,
  MailOutlined,
  EditOutlined,
  LockOutlined,
  CalendarOutlined,
  EnvironmentOutlined,
  KeyOutlined,
  CopyOutlined,
  CheckOutlined,
} from '@ant-design/icons'
import { formatPhoneDisplay } from '@/styles/format'

type OccupancyStatus = 'OWNER' | 'TENANT'

function formatPhoneForInput(raw: string | null | undefined): string {
  if (!raw || !raw.trim()) return ''
  const formatted = formatPhoneDisplay(raw)
  return formatted === '-' || formatted === '\u2014' ? '' : formatted
}

export function ResidentDetail() {
  const { user } = useAuth()
  const navigate = useNavigate()
  const { id } = useParams<{ id: string }>()

  if (!user || !id) return null

  const isSuperAdmin = isSuperAdminUser(user)
  const isKetua = isKetuaRTUser(user)
  const isPengurus = user.role === 'pengurus'
  const isSecurity = (user.jabatan ?? '').trim().toLowerCase() === 'keamanan'
  // Strict privacy rule: NIK is viewable ONLY by Ketua RT in their active RT.
  // Super Admin and other roles (Sekretaris, Bendahara, Keamanan, regular Warga, etc.) MUST NOT see NIK.
  const showNik = isKetua && !isSuperAdmin
  const canWrite = hasWargaWriteAccess(user)

  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<ApiError | null>(null)
  const [resident, setResident] = useState<ApiResident | null>(null)
  const [notFound, setNotFound] = useState(false)

  // Ketua RT, Pengurus, and Super Admin can see phone.
  // Warga can see phone only from residents whose jabatan is 'keamanan'.
  const showPhone = (() => {
    if (isKetua || isPengurus || isSuperAdmin) return true
    if (!resident?.jabatan) return false
    return resident.jabatan.trim().toLowerCase() === 'keamanan'
  })()

  // Warga can NEVER see email — only Ketua RT / pengurus / super_admin.
  const showEmail = isKetua || isPengurus || isSuperAdmin

  // Edit mode state
  const [isEditing, setIsEditing] = useState(false)
  const [saving, setSaving] = useState(false)
  const [editError, setEditError] = useState<string | null>(null)
  const [validationErrors, setValidationErrors] = useState<string[]>([])

  // Reset password code state
  const [resetCodeData, setResetCodeData] = useState<ApiGenerateResetCodeResponse | null>(null)
  const [generatingCode, setGeneratingCode] = useState(false)
  const [copiedCode, setCopiedCode] = useState(false)
  const [resetCodeError, setResetCodeError] = useState<string | null>(null)
  const [editForm, setEditForm] = useState({
    fullName: '',
    nik: '',
    phone: '',
    email: '',
    isActive: true,
    password: '',
    // Household-level fields (from "Tambah Warga" form)
    houseNumber: '',
    occupancyStatus: 'OWNER' as OccupancyStatus,
    address: '',
    startDate: '',
    endDate: '',
  })
  const editSnapshotRef = useRef(editForm)

  const isEditDirty = isEditing && isSnapshotDirty(editForm, editSnapshotRef.current)
  const { guardedClose, confirmModal } = useUnsavedChangesGuard({
    isDirty: isEditDirty,
    isSaving: saving,
    active: isEditing,
  })

  // Determine whether this record needs household fields.
  // Non-resident personnel (jabatan + no household_id) do not need these.
  const isNonResident = !!(resident?.jabatan && !resident.household_id)

  const handleStartEdit = () => {
    if (!resident) return
    const loadedEdit = {
      fullName: resident.full_name || '',
      nik: resident.nik || '',
      phone: formatPhoneForInput(resident.phone),
      email: resident.email || '',
      isActive: resident.is_active,
      password: '',
      // Household-level fields
      houseNumber: resident.house_number ?? '',
      occupancyStatus: (resident.occupancy_status as OccupancyStatus) || 'OWNER',
      address: editForm.address || '',
      startDate: resident.start_date ? resident.start_date.slice(0, 10) : '',
      endDate: resident.end_date ? resident.end_date.slice(0, 10) : '',
    }
    setEditForm(loadedEdit)
    editSnapshotRef.current = loadedEdit
    setValidationErrors([])
    setEditError(null)
    setIsEditing(true)
  }

  const handleCancelEdit = () => {
    void guardedClose(() => {
      setIsEditing(false)
      setValidationErrors([])
      setEditError(null)
    })
  }

  const handleGenerateResetCode = async () => {
    if (!resident) return
    setGeneratingCode(true)
    setResetCodeError(null)
    try {
      const session = getSessionPair()
      if (!session?.accessToken) return
      const res = await apiGenerateResidentResetCode(session.accessToken, resident.id)
      setResetCodeData(res)
      setCopiedCode(false)
    } catch (err: any) {
      setResetCodeError(err.message || 'Gagal membuat kode reset password')
    } finally {
      setGeneratingCode(false)
    }
  }

  const handleCopyCode = async () => {
    if (!resetCodeData) return
    try {
      await navigator.clipboard.writeText(resetCodeData.code)
      setCopiedCode(true)
      setTimeout(() => setCopiedCode(false), 2000)
    } catch {}
  }

  const handleClose = useCallback(() => {
    void guardedClose(() => navigate('/warga'))
  }, [guardedClose, navigate])

  const fetchResident = useCallback(async () => {
    const pair = getSessionPair()
    if (!pair?.accessToken) {
      setError(new ApiError('auth_expired', 'Sesi telah berakhir. Silakan masuk kembali.'))
      return
    }

    setLoading(true)
    setError(null)
    setNotFound(false)

    try {
      const searchParams = typeof window !== 'undefined' ? new URLSearchParams(window.location.search) : null
      const rtIdParam = searchParams?.get('rt_id') || undefined
      const data = await getResident(pair.accessToken, id, rtIdParam)
      setResident(data)

      // Fetch household data to populate address field (from "Tambah Warga" form).
      // Anggota RW and any resident without household_id must never trigger GET /households/{id}.
      const normalizedJabatan = (data.jabatan ?? '').trim().toLowerCase()
      const requiresHousehold = Boolean(data.household_id) && normalizedJabatan !== 'anggota_rw'
      if (requiresHousehold && data.household_id) {
        try {
          const household: ApiHousehold = await getHousehold(pair.accessToken, data.household_id)
          if (editForm.address === '') {
            setEditForm((prev) => ({ ...prev, address: household.address ?? '' }))
          }
        } catch {
          // Household fetch failure is non-fatal; address stays empty
        }
      }
    } catch (err) {
      if (err instanceof ApiError && err.code === 'auth_expired') {
        clearSessionPair()
        navigate('/login')
      } else if (err instanceof ApiError && (err.code === 'not_found' || err.code === 'unauthorized')) {
        setNotFound(true)
      } else if (err instanceof ApiError && err.code === 'forbidden') {
        setError(new ApiError('access_denied', 'Anda tidak memiliki akses ke halaman ini.'))
      } else {
        setError(new ApiError('unexpected', 'Gagal memuat detail warga.'))
      }
    } finally {
      setLoading(false)
    }
  }, [id, navigate])

  useEffect(() => {
    void fetchResident()
  }, [fetchResident])

  return (
    <Modal open onClose={handleClose} width={560}>
      <ModalHeader
        title={resident?.jabatan && !resident.household_id ? 'Detail Petugas' : 'Detail Warga'}
        subtitle={resident?.full_name}
        onClose={handleClose}
      />
      {resident && (
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: 16,
            padding: '16px 20px 0',
          }}
        >
          <ResidentAvatar
            name={resident.full_name}
            avatarPath={resident.avatar_path ?? null}
            avatarThumbPath={resident.avatar_thumb_path ?? null}
            size={84}
          />
          <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
            <ResidentPhotoManage
              residentId={resident.id}
              fullName={resident.full_name}
              avatarPath={resident.avatar_path ?? null}
              onChanged={(newPath, newThumb) =>
                setResident((prev) => (prev ? { ...prev, avatar_path: newPath, avatar_thumb_path: newThumb } : prev))
              }
            />
          </div>
        </div>
      )}
      {loading && (
        <>
          <ModalBody>
            <div style={{ textAlign: 'center', padding: '24px 0', color: 'var(--sf-text-muted)', fontSize: 13 }}>
              Memuat detail warga...
            </div>
          </ModalBody>
          <ModalFooter>
            <button type="button" className="sf-btn-ghost" onClick={handleClose}>
              Batal
            </button>
          </ModalFooter>
        </>
      )}
      {notFound && (
        <>
          <ModalBody>
            <div style={{ textAlign: 'center', padding: '24px 0', color: 'var(--sf-text-muted)', fontSize: 13 }}>
              Warga tidak ditemukan.
            </div>
          </ModalBody>
          <ModalFooter>
            <button type="button" className="sf-btn-ghost" onClick={handleClose}>
              Batal
            </button>
          </ModalFooter>
        </>
      )}
      {error && (
        <>
          <ModalBody>
            <div style={{
              background: 'var(--color-expense-subtle)',
              color: 'var(--color-expense)',
              border: '1px solid rgba(255,59,48,0.3)',
              borderRadius: 'var(--radius-sm)',
              padding: '10px 14px',
              fontSize: '13px',
            }}>
              {error.message}
            </div>
          </ModalBody>
          <ModalFooter>
            <button type="button" className="sf-btn-ghost" onClick={handleClose}>
              Batal
            </button>
          </ModalFooter>
        </>
      )}
      {resident && !isEditing && resident.jabatan && !resident.household_id && (
        <>
          <SpecialResidentForm
            key={`detail-${resident.id}`}
            mode="detail"
            subtitle="Profil Petugas"
            initialValues={{
              full_name: resident.full_name || '',
              nik: resident.nik || '',
              phone: formatPhoneForInput(resident.phone),
              email: resident.email || '',
              jabatan: (resident.jabatan as JabatanValue) || 'keamanan',
              is_active: resident.is_active,
              rt_id: resident.rt_id || '',
              password: '',
            }}
          />
          {canWrite && (
            <div style={{ display: 'flex', justifyContent: 'flex-end', padding: '0 20px 16px' }}>
              <button type="button" className="sf-btn-primary" onClick={handleStartEdit}>
                <EditOutlined style={{ marginRight: 4 }} />
                Ubah
              </button>
            </div>
          )}
        </>
      )}

      {resident && !isEditing && !(resident.jabatan && !resident.household_id) && (
        <>
          <ModalBody>
            {resetCodeData && (
              <div style={{
                background: 'var(--sf-surface, #1e293b)',
                border: '1px solid var(--sf-accent, #3b82f6)',
                borderRadius: '8px',
                padding: '16px',
                marginBottom: '16px',
                textAlign: 'center',
              }}>
                <div style={{ fontSize: '13px', color: 'var(--sf-text-muted, #94a3b8)', marginBottom: '4px' }}>
                  Kode Reset Kata Sandi Warga (Berlaku 24 Jam)
                </div>
                <div style={{
                  fontSize: '32px',
                  fontWeight: 'bold',
                  letterSpacing: '8px',
                  fontFamily: 'monospace',
                  color: 'var(--sf-accent, #38bdf8)',
                  margin: '8px 0',
                }}>
                  {resetCodeData.code}
                </div>
                <div style={{ fontSize: '12px', color: 'var(--sf-text-muted, #94a3b8)', marginBottom: '12px' }}>
                  Berikan kode ini kepada warga untuk mereset kata sandi melalui menu &apos;Lupa Kata Sandi?&apos; pada halaman Login. Kode berlaku 24 jam dan hanya dapat digunakan 1 kali.
                </div>
                <div style={{ display: 'flex', justifyContent: 'center', gap: '8px' }}>
                  <button
                    type="button"
                    className="sf-btn-primary"
                    onClick={handleCopyCode}
                    style={{ fontSize: '12px', padding: '6px 14px' }}
                  >
                    {copiedCode ? <CheckOutlined style={{ marginRight: 4 }} /> : <CopyOutlined style={{ marginRight: 4 }} />}
                    {copiedCode ? 'Tersalin!' : 'Salin Kode'}
                  </button>
                  <button
                    type="button"
                    className="sf-btn-ghost"
                    onClick={() => setResetCodeData(null)}
                    style={{ fontSize: '12px', padding: '6px 14px' }}
                  >
                    Tutup
                  </button>
                </div>
              </div>
            )}
            {resetCodeError && (
              <div style={{
                background: 'var(--color-expense-subtle, rgba(255, 59, 48, 0.1))',
                color: 'var(--color-expense, #ff3b30)',
                border: '1px solid rgba(255, 59, 48, 0.3)',
                borderRadius: 'var(--radius-sm, 6px)',
                padding: '10px 14px',
                fontSize: '13px',
                marginBottom: '16px',
              }}>
                {resetCodeError}
              </div>
            )}
            <ResidentDetailFields resident={resident} showNik={showNik} showPhone={showPhone} showEmail={showEmail} />
          </ModalBody>
          <ModalFooter>
            <button type="button" className="sf-btn-ghost" onClick={handleClose}>
              Tutup
            </button>
            {canWrite && (
              <>
                <button
                  type="button"
                  className="sf-btn-ghost"
                  onClick={handleGenerateResetCode}
                  disabled={generatingCode}
                  title="Buat kode reset kata sandi 4 digit untuk warga"
                >
                  <KeyOutlined style={{ marginRight: 4 }} />
                  {generatingCode ? 'Membuat Kode...' : 'Reset Password'}
                </button>
                <button
                  type="button"
                  className="sf-btn-primary"
                  onClick={handleStartEdit}
                >
                  <EditOutlined style={{ marginRight: 4 }} />
                  Ubah
                </button>
              </>
            )}
          </ModalFooter>
        </>
      )}

      {resident && isEditing && resident.jabatan && !resident.household_id && (
        <SpecialResidentForm
          key={resident.id}
          mode="edit"
          subtitle="Profil Petugas"
          initialValues={{
            full_name: resident.full_name || '',
            nik: resident.nik || '',
            phone: formatPhoneForInput(resident.phone),
            email: resident.email || '',
            jabatan: (resident.jabatan as JabatanValue) || 'keamanan',
            is_active: resident.is_active,
            rt_id: resident.rt_id || '',
            password: '',
          }}
          onSubmit={async (values: SpecialResidentFormValues) => {
            const pair = getSessionPair()
            if (!pair?.accessToken) { clearSessionPair(); navigate('/login'); return }
            const body: Record<string, unknown> = {
              full_name: values.full_name,
              jabatan: values.jabatan,
              is_active: values.is_active,
            }
            if (values.nik.trim()) body.nik = values.nik.trim()
            if (values.phone.trim()) body.phone = values.phone.trim()
            if (values.email.trim()) body.email = values.email.trim()
            if (values.password.trim()) body.password = values.password.trim()
            await updateSpecialResident(pair.accessToken, resident.id, body)
            const searchParams = typeof window !== 'undefined' ? new URLSearchParams(window.location.search) : null
            const rtIdParam = searchParams?.get('rt_id') || resident.rt_id || undefined
            const updated = await getResident(pair.accessToken, resident.id, rtIdParam)
            setResident(updated)
            setIsEditing(false)
            window.dispatchEvent(new CustomEvent('warga:refresh'))
          }}
        />
      )}

      {resident && isEditing && !(resident.jabatan && !resident.household_id) && (
        <form
          onSubmit={async (e) => {
            e.preventDefault()
            const errs: string[] = []
            if (!editForm.fullName.trim()) errs.push('Nama lengkap harus diisi.')
            if (showNik && editForm.nik.trim() && !/^[0-9]{16}$/.test(editForm.nik.trim())) {
              errs.push('KTP / NIK harus berupa 16 digit angka.')
            }
            if (editForm.email.trim() && !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(editForm.email.trim())) {
              errs.push('Format email tidak valid.')
            }
            // Only require household fields when the resident is linked to a household
            // AND the record is not a non-resident personnel (jabatan without household).
            if (resident.household_id && !isNonResident) {
              if (!editForm.houseNumber.trim()) errs.push('Nomor rumah harus diisi.')
              if (!editForm.startDate.trim()) errs.push('Tanggal mulai hunian harus diisi.')
              if (editForm.endDate.trim() && editForm.startDate.trim() && editForm.endDate.trim() <= editForm.startDate.trim()) {
                errs.push('Tanggal selesai tidak boleh sebelum tanggal mulai.')
              }
            }
            if (editForm.password && editForm.password.trim().length > 0 && editForm.password.trim().length < 8) {
              errs.push('Kata sandi minimal 8 karakter.')
            }
            if (errs.length > 0) {
              setValidationErrors(errs)
              return
            }

            setSaving(true)
            setEditError(null)
            try {
              const pair = getSessionPair()
              if (!pair?.accessToken) {
                clearSessionPair()
                navigate('/login')
                return
              }

              // ── Update resident (resident-level fields) ──
              // Special endpoint (/api/v1/residents/special/:id) requires NO active residency period.
              // Only use it for residents with jabatan AND no household_id.
              // Residents with jabatan AND household_id use the regular endpoint + household endpoint.
              let updatedResident: ApiResident | null = null
              if (resident.jabatan && !resident.household_id) {
                const specialBody: Record<string, unknown> = {
                  full_name: editForm.fullName.trim(),
                  nik: editForm.nik.trim() || undefined,
                  phone: editForm.phone.trim() || undefined,
                  email: editForm.email.trim() || undefined,
                  jabatan: resident.jabatan as JabatanValue,
                  is_active: editForm.isActive,
                }
                if (editForm.password.trim()) {
                  specialBody.password = editForm.password.trim()
                }
                updatedResident = await updateSpecialResident(pair.accessToken, resident.id, specialBody)
              } else {
                updatedResident = await updateResident(pair.accessToken, resident.id, {
                  full_name: editForm.fullName.trim(),
                  nik: editForm.nik.trim() || undefined,
                  phone: editForm.phone.trim() || undefined,
                  email: editForm.email.trim() || undefined,
                  start_date: editForm.startDate.trim() || undefined,
                  end_date: editForm.endDate.trim() || "",
                  is_active: editForm.isActive,
                  password: editForm.password.trim() || undefined,
                })
              }

              // ── Update household (household-level fields from "Tambah Warga" form) ──
              if (resident.household_id) {
                const householdBody: ApiUpdateHouseholdBody = {
                  house_number: editForm.houseNumber.trim(),
                  head_name: editForm.fullName.trim(),
                  nik: editForm.nik.trim() || undefined,
                  phone: editForm.phone.trim() || undefined,
                  email: editForm.email.trim() || undefined,
                  address: editForm.address.trim() || null,
                  occupancy_status: editForm.occupancyStatus,
                  start_date: editForm.startDate.trim() || undefined,
                  end_date: editForm.endDate.trim() || "",
                  is_active: editForm.isActive,
                }
                await updateHousehold(pair.accessToken, resident.household_id, householdBody)
              }

              // Refresh resident details from API
              const searchParams = typeof window !== 'undefined' ? new URLSearchParams(window.location.search) : null
            const rtIdParam = searchParams?.get('rt_id') || resident.rt_id || undefined
            const updated = await getResident(pair.accessToken, resident.id, rtIdParam)
              setResident(updated || updatedResident)
            notifyIuranDataUpdated()
            setIsEditing(false)
            window.dispatchEvent(new CustomEvent('warga:refresh'))
            } catch (err: any) {
              setEditError(err?.message || 'Gagal menyimpan perubahan data warga.')
            } finally {
              setSaving(false)
            }
          }}
        >
          <ModalBody>
            {validationErrors.length > 0 && (
              <div className="sf-form-error-list">
                <ul>{validationErrors.map((err, i) => <li key={i}>{err}</li>)}</ul>
              </div>
            )}
            {editError && (
              <div className="sf-form-error-list">{editError}</div>
            )}

            {/* Nama Lengkap */}
            <div className="sf-form-field">
              <label className="sf-form-label" htmlFor="edit-name">
                <UserOutlined style={{ marginRight: 4 }} />
                Nama Lengkap <span style={{ color: 'var(--sf-danger)' }}>*</span>
              </label>
              <input
                id="edit-name"
                className="sf-form-input"
                type="text"
                value={editForm.fullName}
                onChange={(e) => setEditForm((prev) => ({ ...prev, fullName: e.target.value }))}
                required
                disabled={saving}
                autoFocus
              />
            </div>

            {/* Nomor Rumah + Status Hunian — only for residents with a household */}
            {resident.household_id && (
              <div className="sf-form-grid-2">
                <div className="sf-form-field">
                  <label className="sf-form-label" htmlFor="edit-house-number">
                    <HomeOutlined />
                    Nomor Rumah <span style={{ color: 'var(--sf-danger)' }}>*</span>
                  </label>
                  <input
                    id="edit-house-number"
                    className="sf-form-input"
                    type="text"
                    value={editForm.houseNumber}
                    onChange={(e) => setEditForm((prev) => ({ ...prev, houseNumber: e.target.value }))}
                    required
                    disabled={saving}
                    placeholder="Contoh: 001"
                  />
                </div>
                <div className="sf-form-field">
                  <label className="sf-form-label" htmlFor="edit-occupancy">
                    Status Hunian <span style={{ color: 'var(--sf-danger)' }}>*</span>
                  </label>
                  <select
                    id="edit-occupancy"
                    className="sf-form-select"
                    value={editForm.occupancyStatus}
                    onChange={(e) => setEditForm((prev) => ({ ...prev, occupancyStatus: e.target.value as OccupancyStatus }))}
                    disabled={saving}
                  >
                    <option value="OWNER">Pemilik</option>
                    <option value="TENANT">Penyewa</option>
                  </select>
                </div>
              </div>
            )}

            {/* NIK + Telepon */}
            <div className="sf-form-grid-2">
              {showNik && (
                <div className="sf-form-field">
                  <label className="sf-form-label" htmlFor="edit-nik">
                    <IdcardOutlined style={{ marginRight: 4 }} />
                    NIK
                  </label>
                  <input
                    id="edit-nik"
                    className="sf-form-input"
                    type="text"
                    maxLength={16}
                    value={editForm.nik}
                    onChange={(e) => setEditForm((prev) => ({ ...prev, nik: e.target.value.replace(/\D/g, '') }))}
                    disabled={saving}
                  />
                </div>
              )}
              <div className="sf-form-field">
                <label className="sf-form-label" htmlFor="edit-phone">
                  <PhoneOutlined style={{ marginRight: 4 }} />
                  Telepon
                </label>
                <input
                  id="edit-phone"
                  className="sf-form-input"
                  type="text"
                  value={editForm.phone}
                  onChange={(e) => setEditForm((prev) => ({ ...prev, phone: e.target.value }))}
                  disabled={saving}
                  placeholder="Contoh: 08123456789"
                />
              </div>
            </div>

            {/* Email + Alamat */}
            <div className="sf-form-grid-2">
              <div className="sf-form-field">
                <label className="sf-form-label" htmlFor="edit-email">
                  <MailOutlined style={{ marginRight: 4 }} />
                  Email
                </label>
                <input
                  id="edit-email"
                  className="sf-form-input"
                  type="email"
                  value={editForm.email}
                  onChange={(e) => setEditForm((prev) => ({ ...prev, email: e.target.value }))}
                  disabled={saving}
                  placeholder="nama@email.com"
                />
              </div>
              <div className="sf-form-field">
                <label className="sf-form-label" htmlFor="edit-address">
                  <EnvironmentOutlined style={{ marginRight: 4 }} />
                  Alamat
                </label>
                <input
                  id="edit-address"
                  className="sf-form-input"
                  type="text"
                  value={editForm.address}
                  onChange={(e) => setEditForm((prev) => ({ ...prev, address: e.target.value }))}
                  disabled={saving}
                  placeholder="Tidak diisi jika kosong"
                />
              </div>
            </div>

            {/* Tanggal Mulai Hunian — only for residents with a household */}
            {resident.household_id && (
              <div className="sf-form-field">
                <label className="sf-form-label" htmlFor="edit-start-date">
                  <CalendarOutlined style={{ marginRight: 4 }} />
                  Tanggal Mulai Hunian <span style={{ color: 'var(--sf-danger)' }}>*</span>
                </label>
                <input
                  id="edit-start-date"
                  className="sf-form-input"
                  type="date"
                  value={editForm.startDate}
                  onChange={(e) => setEditForm((prev) => ({ ...prev, startDate: e.target.value }))}
                  required
                  disabled={saving}
                />
              </div>
            )}

            {/* Tanggal Selesai Hunian (Opsional) */}
            {resident.household_id && (
              <div className="sf-form-field">
                <label className="sf-form-label" htmlFor="edit-end-date">
                  <CalendarOutlined style={{ marginRight: 4 }} />
                  Tanggal Selesai Hunian (Opsional)
                </label>
                <input
                  id="edit-end-date"
                  className="sf-form-input"
                  type="date"
                  value={editForm.endDate}
                  onChange={(e) => setEditForm((prev) => ({ ...prev, endDate: e.target.value }))}
                  disabled={saving}
                />
              </div>
            )}

            {/* Kata Sandi Baru (Opsional) — selalu kosong saat dibuka; kosong = tidak ubah */}
            <div className="sf-form-field">
              <label className="sf-form-label" htmlFor="edit-password">
                <LockOutlined style={{ marginRight: 4 }} />
                Kata Sandi Baru (Opsional)
              </label>
              <input
                id="edit-password"
                className="sf-form-input"
                type="password"
                placeholder="Kosongkan jika tidak ingin mengubah kata sandi"
                autoComplete="new-password"
                value={editForm.password}
                onChange={(e) => setEditForm((prev) => ({ ...prev, password: e.target.value }))}
                disabled={saving}
              />
            </div>

            {/* Status Aktif */}
            <div className="sf-form-field">
              <label className="sf-form-label" htmlFor="edit-status">Status</label>
              <select
                id="edit-status"
                className="sf-form-select"
                value={editForm.isActive ? 'true' : 'false'}
                onChange={(e) => setEditForm((prev) => ({ ...prev, isActive: e.target.value === 'true' }))}
                disabled={saving}
              >
                <option value="true">Aktif</option>
                <option value="false">Tidak Aktif</option>
              </select>
            </div>
          </ModalBody>
          <ModalFooter>
            <button
              type="button"
              className="sf-btn-ghost sf-btn-cancel-red"
              onClick={handleCancelEdit}
              disabled={saving}
            >
              Batal
            </button>
            <button
              type="submit"
              className="sf-btn-primary"
              disabled={saving}
            >
              {saving ? 'Menyimpan...' : 'Simpan Perubahan'}
            </button>
          </ModalFooter>
        </form>
      )}
      {confirmModal}
    </Modal>
  )
}
