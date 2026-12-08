import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { Sidebar } from '@/components/Sidebar'
import { canAccessBackupMenu, type AuthUser } from '@/app/AuthContext'

const mockUseAuth = vi.fn()

vi.mock('@/app/AuthContext', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/app/AuthContext')>()
  return {
    ...actual,
    useAuth: () => mockUseAuth(),
  }
})

vi.mock('@/contexts/UnsavedChangesContext', () => ({
  useUnsavedChangesContext: () => ({
    hasUnsavedChanges: false,
    confirmNavigation: (cb: () => void) => cb(),
  }),
}))

function makeUser(overrides: Partial<AuthUser> = {}): AuthUser {
  return {
    id: 'u-1',
    name: 'Test User',
    email: 'test@local.com',
    systemRole: null,
    role: 'warga',
    jabatan: null,
    effectivePermissions: [],
    rt: { id: 'rt-1', name: '001' },
    rtId: 'rt-1',
    rwId: 'rw-1',
    rwMemberships: [],
    ...overrides,
  }
}

describe('Backup Menu & Route Guard RBAC Matrix', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('shows Backup menu in Sidebar for Ketua RT (with role=warga, jabatan=ketua and backup.* permissions)', () => {
    const ketua = makeUser({
      role: 'warga',
      jabatan: 'ketua',
      effectivePermissions: ['backup.overview.read', 'backup.archive.read', 'backup.archive.restore', 'backup.activity.read'],
    })
    mockUseAuth.mockReturnValue({ user: ketua, isAuthenticated: true })

    render(
      <MemoryRouter initialEntries={['/']}>
        <Sidebar />
      </MemoryRouter>,
    )

    expect(screen.getByRole('link', { name: /Backup/i })).toHaveAttribute('href', '/backup')
    expect(canAccessBackupMenu(ketua)).toBe(true)
  })

  it('shows Backup menu for active Ketua RT even before stale session refreshes effective_permissions', () => {
    const ketuaStale = makeUser({
      role: 'warga',
      jabatan: 'ketua',
      effectivePermissions: [],
      rtId: 'rt-1',
    })
    mockUseAuth.mockReturnValue({ user: ketuaStale, isAuthenticated: true })

    render(
      <MemoryRouter initialEntries={['/']}>
        <Sidebar />
      </MemoryRouter>,
    )

    expect(screen.getByRole('link', { name: /Backup/i })).toBeInTheDocument()
    expect(canAccessBackupMenu(ketuaStale)).toBe(true)
  })

  it('shows Backup menu for SuperAdmin', () => {
    const sa = makeUser({
      systemRole: 'super_admin',
      role: 'super_admin',
      jabatan: null,
      rt: null,
      rtId: null,
    })
    mockUseAuth.mockReturnValue({ user: sa, isAuthenticated: true })

    render(
      <MemoryRouter initialEntries={['/']}>
        <Sidebar />
      </MemoryRouter>,
    )

    expect(screen.getByRole('link', { name: /Backup/i })).toHaveAttribute('href', '/backup')
    expect(canAccessBackupMenu(sa)).toBe(true)
  })

  it.each([
    ['bendahara', makeUser({ role: 'bendahara', jabatan: 'bendahara' })],
    ['wakil_ketua', makeUser({ role: 'pengurus', jabatan: 'wakil_ketua' })],
    ['sekretaris', makeUser({ role: 'pengurus', jabatan: 'sekretaris' })],
    ['anggota_rt', makeUser({ role: 'warga', jabatan: 'anggota_rt' })],
    ['warga', makeUser({ role: 'warga', jabatan: null })],
    ['keamanan', makeUser({ role: 'warga', jabatan: 'keamanan' })],
    ['kebersihan', makeUser({ role: 'warga', jabatan: 'kebersihan' })],
    ['revoked_ketua_no_rt', makeUser({ role: 'warga', jabatan: 'ketua', rt: null, rtId: null, effectivePermissions: [] })],
  ])('hides Backup menu and blocks route access for %s', (_label, user) => {
    mockUseAuth.mockReturnValue({ user, isAuthenticated: true })

    render(
      <MemoryRouter initialEntries={['/']}>
        <Sidebar />
      </MemoryRouter>,
    )

    expect(screen.queryByRole('link', { name: /Backup/i })).not.toBeInTheDocument()
    expect(canAccessBackupMenu(user)).toBe(false)
  })
})
