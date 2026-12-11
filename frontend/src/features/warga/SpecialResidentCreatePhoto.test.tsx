import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import * as api from '@/app/api'
import { SpecialResidentCreate } from './SpecialResidentCreate'

const mockNavigate = vi.fn()
vi.mock('react-router-dom', async () => {
  const actual = await vi.importActual<typeof import('react-router-dom')>('react-router-dom')
  return {
    ...actual,
    useNavigate: () => mockNavigate,
  }
})

let mockUser: {
  id: string
  role: string
  systemRole: string
  jabatan: string
  effectivePermissions: string[]
  rt?: { id: string; rt: string; rw: number; name: string }
} | null = null

vi.mock('@/app/AuthContext', async () => {
  const actual = await vi.importActual<typeof import('@/app/AuthContext')>('@/app/AuthContext')
  return {
    ...actual,
    useAuth: () => ({
      user: mockUser,
      refreshUser: vi.fn(),
    }),
  }
})

vi.mock('@/app/api', async () => {
  const actual = await vi.importActual<typeof import('@/app/api')>('@/app/api')
  return {
    ...actual,
    getSessionPair: vi.fn(() => ({ accessToken: 'tok-test', refreshToken: 'ref-test' })),
    createSpecialResident: vi.fn(),
    apiUploadResidentPhoto: vi.fn(),
    apiListRTs: vi.fn().mockResolvedValue({ data: [], pagination: { page: 1, page_size: 100, total: 0, total_pages: 1 } }),
  }
})

function fillValidSpecialForm() {
  fireEvent.change(screen.getByLabelText(/Nama Lengkap/i), { target: { value: 'Pak Satpam' } })
  fireEvent.change(screen.getByLabelText(/NIK/i), { target: { value: '3201010101900002' } })
  fireEvent.change(screen.getByLabelText(/Telepon/i), { target: { value: '081234567891' } })
  fireEvent.change(screen.getByLabelText(/Email/i), { target: { value: 'satpam@urena.id' } })
  fireEvent.change(screen.getByLabelText(/Kata Sandi/i), { target: { value: 'rahasia123' } })
}

describe('SpecialResidentCreate — Profile Photo Management', () => {
  const originalCreateObjectURL = URL.createObjectURL
  const originalRevokeObjectURL = URL.revokeObjectURL

  beforeEach(() => {
    vi.clearAllMocks()
    URL.createObjectURL = vi.fn(() => 'blob:mock-petugas-photo')
    URL.revokeObjectURL = vi.fn()
  })

  afterEach(() => {
    URL.createObjectURL = originalCreateObjectURL
    URL.revokeObjectURL = originalRevokeObjectURL
  })

  it('hides photo controls for users without resident.profile_photo.manage permission', () => {
    mockUser = {
      id: 'u-sek',
      role: 'pengurus',
      systemRole: 'pengurus',
      jabatan: 'sekretaris',
      effectivePermissions: ['warga.write'],
      rt: { id: 'rt-1', rt: '001', rw: 1, name: 'RT 001' },
    }
    render(
      <MemoryRouter>
        <SpecialResidentCreate />
      </MemoryRouter>,
    )
    expect(screen.queryByTestId('resident-photo-draft-section')).toBeNull()
    expect(screen.queryByTestId('resident-photo-draft-input')).toBeNull()
    expect(screen.queryByRole('button', { name: /Pilih Foto/i })).toBeNull()
  })

  it('allows authorized user to pick, preview, replace, and remove photo before submit', async () => {
    mockUser = {
      id: 'u-ketua',
      role: 'pengurus',
      systemRole: 'pengurus',
      jabatan: 'ketua',
      effectivePermissions: ['warga.write', 'resident.profile_photo.manage'],
      rt: { id: 'rt-1', rt: '001', rw: 1, name: 'RT 001' },
    }
    render(
      <MemoryRouter>
        <SpecialResidentCreate />
      </MemoryRouter>,
    )

    expect(screen.getByTestId('resident-photo-draft-input')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Pilih Foto/i })).toBeInTheDocument()

    const file1 = new File(['jpg-bytes'], 'petugas1.jpg', { type: 'image/jpeg' })
    fireEvent.change(screen.getByTestId('resident-photo-draft-input'), {
      target: { files: [file1] },
    })

    expect(screen.getByTestId('resident-photo-draft-preview')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Ganti Foto/i })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Hapus/i })).toBeInTheDocument()

    // Replace photo
    const file2 = new File(['png-bytes'], 'petugas2.png', { type: 'image/png' })
    fireEvent.change(screen.getByTestId('resident-photo-draft-input'), {
      target: { files: [file2] },
    })
    expect(screen.getByTestId('resident-photo-draft-preview')).toBeInTheDocument()

    // Remove photo before submit
    fireEvent.click(screen.getByRole('button', { name: /Hapus/i }))
    expect(screen.queryByTestId('resident-photo-draft-preview')).toBeNull()
    expect(screen.getByRole('button', { name: /Pilih Foto/i })).toBeInTheDocument()
    expect(api.apiUploadResidentPhoto).not.toHaveBeenCalled()
  })

  it('creates Petugas without photo and does NOT call photo upload API', async () => {
    mockUser = {
      id: 'u-ketua',
      role: 'pengurus',
      systemRole: 'pengurus',
      jabatan: 'ketua',
      effectivePermissions: ['warga.write', 'resident.profile_photo.manage'],
      rt: { id: 'rt-1', rt: '001', rw: 1, name: 'RT 001' },
    }
    vi.mocked(api.createSpecialResident).mockResolvedValueOnce({
      id: 'petugas-1',
    } as api.ApiResident)

    render(
      <MemoryRouter>
        <SpecialResidentCreate />
      </MemoryRouter>,
    )
    fillValidSpecialForm()
    fireEvent.click(screen.getByRole('button', { name: /^Simpan$/i }))

    await waitFor(() => {
      expect(api.createSpecialResident).toHaveBeenCalledTimes(1)
    })
    expect(api.apiUploadResidentPhoto).not.toHaveBeenCalled()
    expect(mockNavigate).toHaveBeenCalledWith('/warga')
  })

  it('does NOT call photo upload when create Petugas fails', async () => {
    mockUser = {
      id: 'u-ketua',
      role: 'pengurus',
      systemRole: 'pengurus',
      jabatan: 'ketua',
      effectivePermissions: ['warga.write', 'resident.profile_photo.manage'],
      rt: { id: 'rt-1', rt: '001', rw: 1, name: 'RT 001' },
    }
    vi.mocked(api.createSpecialResident).mockRejectedValueOnce(
      new api.ApiError('conflict', 'Email sudah terdaftar', 409),
    )

    render(
      <MemoryRouter>
        <SpecialResidentCreate />
      </MemoryRouter>,
    )
    const file = new File(['jpg-bytes'], 'petugas.jpg', { type: 'image/jpeg' })
    fireEvent.change(screen.getByTestId('resident-photo-draft-input'), {
      target: { files: [file] },
    })
    fillValidSpecialForm()
    fireEvent.click(screen.getByRole('button', { name: /^Simpan$/i }))

    await waitFor(() => {
      expect(api.createSpecialResident).toHaveBeenCalledTimes(1)
    })
    expect(api.apiUploadResidentPhoto).not.toHaveBeenCalled()
    expect(screen.queryByTestId('resident-photo-draft-retry')).toBeNull()
  })

  it('runs create -> upload in order, and retry after upload failure NEVER duplicates Petugas', async () => {
    mockUser = {
      id: 'u-ketua',
      role: 'pengurus',
      systemRole: 'pengurus',
      jabatan: 'ketua',
      effectivePermissions: ['warga.write', 'resident.profile_photo.manage'],
      rt: { id: 'rt-1', rt: '001', rw: 1, name: 'RT 001' },
    }
    const callOrder: string[] = []
    vi.mocked(api.createSpecialResident).mockImplementation(async () => {
      callOrder.push('create')
      return { id: 'petugas-77' } as api.ApiResident
    })
    vi.mocked(api.apiUploadResidentPhoto)
      .mockImplementationOnce(async (_tok, resId) => {
        callOrder.push(`upload:${resId}:fail`)
        throw new api.ApiError('internal', 'storage unavailable', 500)
      })
      .mockImplementationOnce(async (_tok, resId) => {
        callOrder.push(`upload:${resId}:ok`)
        return {
          status: 'ok',
          avatar_path: 'community/rt1/profile/petugas-77.jpg',
          key: 'community/rt1/profile/petugas-77.jpg',
        }
      })

    render(
      <MemoryRouter>
        <SpecialResidentCreate />
      </MemoryRouter>,
    )

    const file = new File(['jpg-bytes'], 'petugas.jpg', { type: 'image/jpeg' })
    fireEvent.change(screen.getByTestId('resident-photo-draft-input'), {
      target: { files: [file] },
    })
    fillValidSpecialForm()

    // 1st Submit -> create succeeds, upload fails
    fireEvent.click(screen.getByRole('button', { name: /^Simpan$/i }))

    await waitFor(() => {
      expect(screen.getByTestId('resident-photo-draft-error')).toHaveTextContent(
        /Data petugas sudah berhasil dibuat, tetapi foto profil gagal diunggah/i,
      )
    })
    expect(api.createSpecialResident).toHaveBeenCalledTimes(1)
    expect(api.apiUploadResidentPhoto).toHaveBeenCalledTimes(1)
    expect(mockNavigate).not.toHaveBeenCalled()

    // Retry via "Coba Unggah Ulang" -> ONLY upload is called again, NO duplicate create!
    fireEvent.click(screen.getByRole('button', { name: /Coba Unggah Ulang/i }))

    await waitFor(() => {
      expect(api.apiUploadResidentPhoto).toHaveBeenCalledTimes(2)
      expect(mockNavigate).toHaveBeenCalledWith('/warga')
    })
    expect(api.createSpecialResident).toHaveBeenCalledTimes(1)
    expect(callOrder).toEqual(['create', 'upload:petugas-77:fail', 'upload:petugas-77:ok'])
  })
})
