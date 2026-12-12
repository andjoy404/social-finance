import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import * as api from '@/app/api'
import { Dashboard } from './Dashboard'

let mockUser: {
  id: string
  fullName: string
  systemRole: string
  tenantRole: string
  jabatan: string
  effectivePermissions: string[]
  rt: { id: string; rt: string; rw: number; name: string }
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
    apiGetHomeDashboard: vi.fn(),
  }
})

function makeDashboardData(): api.HomeDashboardData {
  return {
    greeting: 'Selamat Siang',
    user_full_name: 'Pengguna Test',
    user_role: 'warga',
    user_jabatan: '',
    rt_name: 'RT 001 Urena',
    rt_number: '001',
    rw_number: '001',
    banners: [],
    upcoming_activities: [],
    security_on_duty: {
      is_available: true,
      message: 'Petugas keamanan sedang bertugas.',
      officers: [
        {
          user_id: 'u-sec-1',
          full_name: 'Pak Satpam Bertugas',
          shift_name: 'Siang',
          shift_start: '08:00',
          shift_end: '20:00',
          status: 'hadir',
          phone_number: '081234567890',
        },
        {
          user_id: 'u-sec-2',
          full_name: 'Pak Satpam Tanpa HP',
          shift_name: 'Siang',
          shift_start: '08:00',
          shift_end: '20:00',
          status: 'hadir',
          phone_number: null,
        },
      ],
    },
    organization: {
      rt_id: 'rt-1',
      rt_name: 'RT 001 Urena',
      rt_number: '001',
      rw_number: '001',
      nodes: [
        {
          position: 'ketua',
          position_label: 'Ketua RT',
          level: 1,
          parent_position: '',
          members: [
            {
              user_id: 'u-ketua',
              membership_id: 'm-ketua',
              full_name: 'Pak Ketua RT',
              jabatan: 'ketua',
              phone: '081111111111', // Even if present, UI must NOT display non-Keamanan phone
            },
          ],
        },
        {
          position: 'kebersihan',
          position_label: 'Kebersihan',
          level: 4,
          parent_position: 'ketua',
          members: [
            {
              user_id: 'u-keb',
              membership_id: 'm-keb',
              full_name: 'Pak Kebersihan',
              jabatan: 'kebersihan',
              phone: '084444444444', // Must NOT display
            },
          ],
        },
        {
          position: 'keamanan',
          position_label: 'Keamanan',
          level: 4,
          parent_position: 'ketua',
          members: [
            {
              user_id: 'u-sec-org-1',
              membership_id: 'm-sec-1',
              full_name: 'Pak Keamanan Org',
              jabatan: 'keamanan',
              phone: '086666666666',
            },
            {
              user_id: 'u-sec-org-2',
              membership_id: 'm-sec-2',
              full_name: 'Pak Keamanan Org Kosong',
              jabatan: 'keamanan',
              phone: null,
            },
          ],
        },
      ],
    },
  }
}

describe('Dashboard — Security Officer Phone Visibility & Privacy', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.mocked(api.apiGetHomeDashboard).mockResolvedValue(makeDashboardData())
  })

  it.each([
    { label: 'warga', systemRole: 'user', tenantRole: 'warga', jabatan: '' },
    { label: 'bendahara', systemRole: 'user', tenantRole: 'pengurus', jabatan: 'bendahara' },
    { label: 'sekretaris', systemRole: 'user', tenantRole: 'pengurus', jabatan: 'sekretaris' },
    { label: 'keamanan', systemRole: 'user', tenantRole: 'pengurus', jabatan: 'keamanan' },
    { label: 'ketua', systemRole: 'user', tenantRole: 'pengurus', jabatan: 'ketua' },
  ])(
    'shows security phone on Beranda & Org Chart Keamanan node for $label, and hides non-Keamanan phones',
    async ({ systemRole, tenantRole, jabatan }) => {
      mockUser = {
        id: `u-${jabatan || tenantRole}`,
        fullName: 'User Test',
        systemRole,
        tenantRole,
        jabatan,
        effectivePermissions: [],
        rt: { id: 'rt-1', rt: '001', rw: 1, name: 'RT 001 Urena' },
      }

      render(
        <MemoryRouter>
          <Dashboard />
        </MemoryRouter>,
      )

      // Beranda: on-duty security officer phone + fallback for missing phone
      await waitFor(() => {
        expect(screen.getByText('Pak Satpam Bertugas')).toBeInTheDocument()
      })
      expect(screen.getByText('081234567890')).toBeInTheDocument()
      expect(screen.getByText('Pak Satpam Tanpa HP')).toBeInTheDocument()

      // Org Chart: Keamanan node shows phone + fallback
      expect(screen.getByText('Pak Keamanan Org')).toBeInTheDocument()
      expect(screen.getByText('086666666666')).toBeInTheDocument()
      expect(screen.getByText('Pak Keamanan Org Kosong')).toBeInTheDocument()
      expect(screen.getAllByText('Nomor telepon tidak tersedia').length).toBe(2)

      // Privacy: non-Keamanan nodes (Ketua RT, Kebersihan) NEVER render phone numbers
      expect(screen.getByText('Pak Ketua RT')).toBeInTheDocument()
      expect(screen.getByText('Pak Kebersihan')).toBeInTheDocument()
      expect(screen.queryByText('081111111111')).toBeNull()
      expect(screen.queryByText('084444444444')).toBeNull()
    },
  )
})
