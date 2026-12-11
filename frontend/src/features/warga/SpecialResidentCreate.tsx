import { useState, useCallback } from 'react'
import { useAuth } from '@/app/AuthContext'
import { hasWargaWriteAccess } from '@/app/wargaAuth'
import {
  createSpecialResident,
  apiUploadResidentPhoto,
  ApiError as ApiErrorType,
  clearSessionPair,
  getSessionPair,
} from '@/app/api'
import { useNavigate } from 'react-router-dom'
import { Modal, ModalHeader, ModalBody, ModalFooter } from '@/components/Modal'
import { toUploadErrorMessage } from '@/components/ResidentPhotoManage'
import { SpecialResidentForm, type SpecialResidentFormValues } from './SpecialResidentForm'

function isSuperAdmin(systemRole: string | null): boolean {
  return systemRole === 'super_admin'
}

export function SpecialResidentCreate() {
  const { user } = useAuth()
  const navigate = useNavigate()
  const [error, setError] = useState<ApiErrorType | null>(null)
  const [pendingPhoto, setPendingPhoto] = useState<File | null>(null)
  const [createdResidentId, setCreatedResidentId] = useState<string | null>(null)
  const [photoUploadError, setPhotoUploadError] = useState<string | null>(null)
  const [uploadingPhoto, setUploadingPhoto] = useState(false)

  const navigateAfterSave = useCallback(() => {
    window.dispatchEvent(new CustomEvent('warga:refresh'))
    if (window.location.pathname === '/warga/baru') {
      navigate('/warga?refresh=1')
    } else {
      navigate('/warga')
    }
  }, [navigate])

  const uploadPendingPhoto = useCallback(
    async (residentId: string, file: File) => {
      const pair = getSessionPair()
      if (!pair?.accessToken) {
        navigate('/login')
        return
      }
      setUploadingPhoto(true)
      setPhotoUploadError(null)
      try {
        await apiUploadResidentPhoto(pair.accessToken, residentId, file)
        navigateAfterSave()
      } catch (err) {
        if (err instanceof ApiErrorType && err.code === 'auth_expired') {
          clearSessionPair()
          navigate('/login')
          return
        }
        window.dispatchEvent(new CustomEvent('warga:refresh'))
        setPhotoUploadError(
          `Data petugas sudah berhasil dibuat, tetapi foto profil gagal diunggah: ${toUploadErrorMessage(err)}`,
        )
      } finally {
        setUploadingPhoto(false)
      }
    },
    [navigate, navigateAfterSave],
  )

  if (!user) return null
  const canWrite = hasWargaWriteAccess(user)

  if (!canWrite) {
    return (
      <Modal open onClose={() => navigate('/warga')} width={560}>
        <ModalHeader
          title="Akses Ditolak"
          subtitle="Halaman ini hanya untuk pengurus yang berwenang"
          onClose={() => navigate('/warga')}
        />
        <ModalBody>
          <div style={{ fontSize: 13, color: 'var(--sf-text-muted)', textAlign: 'center', padding: '24px 0' }}>
            Anda tidak memiliki izin untuk menambah petugas khusus.
          </div>
        </ModalBody>
        <ModalFooter>
          <button type="button" className="sf-btn-ghost" onClick={() => navigate('/warga')}>
            Kembali
          </button>
        </ModalFooter>
      </Modal>
    )
  }

  const handleSubmit = async (values: SpecialResidentFormValues) => {
    setError(null)
    setPhotoUploadError(null)

    // If special resident was already created and only photo upload failed previously,
    // NEVER re-create the resident — only retry photo upload (or finish if photo removed).
    if (createdResidentId) {
      if (pendingPhoto) {
        await uploadPendingPhoto(createdResidentId, pendingPhoto)
        return
      }
      navigateAfterSave()
      return
    }

    const pair = getSessionPair()
    if (!pair?.accessToken) {
      navigate('/login')
      return
    }
    let createdId: string | null = null
    try {
      const body = {
        rt_id: isSuperAdmin(user.systemRole) ? values.rt_id : user.rt?.id ?? '',
        jabatan: values.jabatan,
        full_name: values.full_name,
        nik: values.nik,
        phone: values.phone,
        email: values.email,
        password: values.password,
        is_active: values.is_active,
      }
      const created = await createSpecialResident(pair.accessToken, body)
      createdId = created?.id ?? null
    } catch (err) {
      if (err instanceof ApiErrorType && err.code === 'auth_expired') {
        clearSessionPair()
        navigate('/login')
        return
      }
      setError(
        err instanceof ApiErrorType
          ? new ApiErrorType(err.code, err.message || 'Gagal menambah petugas.')
          : new ApiErrorType('unexpected', 'Gagal menambah petugas.'),
      )
      throw err
    }

    if (pendingPhoto && createdId) {
      setCreatedResidentId(createdId)
      await uploadPendingPhoto(createdId, pendingPhoto)
      return
    }

    navigateAfterSave()
  }

  return (
    <SpecialResidentForm
      mode="create"
      onSubmit={handleSubmit}
      error={error}
      loading={uploadingPhoto}
      draftPhoto={pendingPhoto}
      onDraftPhotoChange={(file) => {
        setPendingPhoto(file)
        setPhotoUploadError(null)
      }}
      photoUploadError={photoUploadError}
      onRetryPhotoUpload={
        createdResidentId && pendingPhoto
          ? () => void uploadPendingPhoto(createdResidentId, pendingPhoto)
          : undefined
      }
    />
  )
}
