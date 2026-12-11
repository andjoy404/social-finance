import { describe, expect, it, vi, beforeEach } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { HouseholdCreate } from './HouseholdCreate'
import * as api from '@/app/api'

const mockNavigate = vi.fn()
let mockUser: Record<string, unknown> = {}

vi.mock('react-router-dom', async () => {
  const actual = await vi.importActual<typeof import('react-router-dom')>('react-router-dom')
  return {
    ...actual,
    useNavigate: () => mockNavigate,
  }
})

vi.mock('@/app/AuthContext', () => ({
  useAuth: () => ({ user: mockUser }),
  hasPermission: (u: { effective_permissions?: string[]; role?: string } | null, code: string) =>
    Boolean(u?.role === 'super_admin' || u?.effective_permissions?.includes(code)),
}))

vi.mock('@/app/api', async () => {
  const actual = await vi.importActual<typeof import('@/app/api')>('@/app/api')
  return {
    ...actual,
    getSessionPair: vi.fn(() => ({ accessToken: 'tok-123', refreshToken: 'ref-123' })),
    createHousehold: vi.fn(),
    apiUploadResidentPhoto: vi.fn(),
  }
})

function fillValidForm() {
  fireEvent.change(screen.getByLabelText(/Nomor Rumah\s*\*/i), { target: { value: 'A-10' } })
  fireEvent.change(screen.getByLabelText(/Nama Lengkap Warga\s*\*/i), { target: { value: 'Budi Santoso' } })
  fireEvent.change(screen.getByLabelText(/KTP \/ NIK\s*\*/i), { target: { value: '3201010101900001' } })
  fireEvent.change(screen.getByLabelText(/Nomor Telepon\s*\*/i), { target: { value: '081234567890' } })
  fireEvent.change(screen.getByLabelText(/Email\s*\*/i), { target: { value: 'budi@urena.id' } })
  fireEvent.change(screen.getByLabelText(/Tanggal Mulai (Hunian|Menempati Rumah)\s*\*/i), {
    target: { value: '2026-01-01' },
  })
}

describe('HouseholdCreate — Profile Photo Management', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.stubGlobal('URL', {
      ...URL,
      createObjectURL: vi.fn(() => 'blob:mock-preview-url'),
      revokeObjectURL: vi.fn(),
    })
  })

  it('hides photo controls for users without resident.profile_photo.manage permission', () => {
    mockUser = {
      id: 'u-sek',
      role: 'pengurus',
      jabatan: 'sekretaris',
      effective_permissions: ['warga.write'],
    }
    render(
      <MemoryRouter>
        <HouseholdCreate />
      </MemoryRouter>,
    )

    expect(screen.queryByTestId('resident-photo-draft-section')).not.toBeInTheDocument()
  })

  it('allows authorized user to pick, preview, replace, and remove photo before submit', () => {
    mockUser = {
      id: 'u-ketua',
      role: 'pengurus',
      jabatan: 'ketua',
      effective_permissions: ['resident.profile_photo.manage'],
    }
    render(
      <MemoryRouter>
        <HouseholdCreate />
      </MemoryRouter>,
    )

    expect(screen.getByTestId('resident-photo-draft-section')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Pilih Foto/i })).toBeInTheDocument()
    expect(screen.queryByTestId('resident-photo-draft-preview')).not.toBeInTheDocument()

    const file1 = new File(['fake-jpg'], 'avatar1.jpg', { type: 'image/jpeg' })
    const input = screen.getByTestId('resident-photo-draft-input') as HTMLInputElement
    fireEvent.change(input, { target: { files: [file1] } })

    expect(screen.getByTestId('resident-photo-draft-preview')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Ganti Foto/i })).toBeInTheDocument()

    // Replace photo
    const file2 = new File(['fake-png'], 'avatar2.png', { type: 'image/png' })
    fireEvent.change(input, { target: { files: [file2] } })
    expect(screen.getByTestId('resident-photo-draft-preview')).toBeInTheDocument()

    // Remove photo
    fireEvent.click(screen.getByRole('button', { name: /Hapus/i }))
    expect(screen.queryByTestId('resident-photo-draft-preview')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Pilih Foto/i })).toBeInTheDocument()
  })

  it('creates resident without photo normally without calling apiUploadResidentPhoto', async () => {
    mockUser = {
      id: 'u-ketua',
      role: 'pengurus',
      jabatan: 'ketua',
      effective_permissions: ['resident.profile_photo.manage'],
    }
    vi.mocked(api.createHousehold).mockResolvedValueOnce({
      id: 'hh-1',
      head_resident: { id: 'res-1' },
    } as api.ApiHousehold)

    render(
      <MemoryRouter>
        <HouseholdCreate />
      </MemoryRouter>,
    )

    fillValidForm()
    fireEvent.click(screen.getByRole('button', { name: /^Simpan$/i }))

    await waitFor(() => {
      expect(api.createHousehold).toHaveBeenCalledTimes(1)
    })
    expect(api.apiUploadResidentPhoto).not.toHaveBeenCalled()
    expect(mockNavigate).toHaveBeenCalledWith('/warga')
  })

  it('runs create -> upload in order, and retry after upload failure NEVER duplicates resident', async () => {
    mockUser = {
      id: 'u-ketua',
      role: 'pengurus',
      jabatan: 'ketua',
      effective_permissions: ['resident.profile_photo.manage'],
    }
    const callOrder: string[] = []
    vi.mocked(api.createHousehold).mockImplementation(async () => {
      callOrder.push('create')
      return { id: 'hh-99', head_resident: { id: 'res-99' } } as api.ApiHousehold
    })
    vi.mocked(api.apiUploadResidentPhoto)
      .mockImplementationOnce(async (_tok, resId) => {
        callOrder.push(`upload:${resId}:fail`)
        throw new api.ApiError('internal', 'server error', 500)
      })
      .mockImplementationOnce(async (_tok, resId) => {
        callOrder.push(`upload:${resId}:ok`)
        return {
          status: 'ok',
          avatar_path: 'community/rt1/profile/res-99.jpg',
          key: 'community/rt1/profile/res-99.jpg',
        }
      })

    render(
      <MemoryRouter>
        <HouseholdCreate />
      </MemoryRouter>,
    )

    const file = new File(['fake-jpg'], 'avatar.jpg', { type: 'image/jpeg' })
    fireEvent.change(screen.getByTestId('resident-photo-draft-input'), {
      target: { files: [file] },
    })
    fillValidForm()

    // 1st Submit -> create succeeds, photo upload fails
    fireEvent.click(screen.getByRole('button', { name: /^Simpan$/i }))

    await waitFor(() => {
      expect(screen.getByTestId('resident-photo-draft-error')).toHaveTextContent(
        /Data warga sudah berhasil dibuat, tetapi foto profil gagal diunggah/i,
      )
    })
    expect(api.createHousehold).toHaveBeenCalledTimes(1)
    expect(api.apiUploadResidentPhoto).toHaveBeenCalledTimes(1)
    expect(mockNavigate).not.toHaveBeenCalled()

    // Retry via Simpan button -> MUST NOT call createHousehold again, ONLY retries upload with res-99!
    fireEvent.click(screen.getByRole('button', { name: /^Simpan$/i }))

    await waitFor(() => {
      expect(mockNavigate).toHaveBeenCalledWith('/warga')
    })
    expect(api.createHousehold).toHaveBeenCalledTimes(1)
    expect(api.apiUploadResidentPhoto).toHaveBeenCalledTimes(2)
    expect(api.apiUploadResidentPhoto).toHaveBeenLastCalledWith('tok-123', 'res-99', file)
    expect(callOrder).toEqual(['create', 'upload:res-99:fail', 'upload:res-99:ok'])
  })
})
