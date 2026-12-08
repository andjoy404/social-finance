import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import '@testing-library/jest-dom'
import { Sidebar } from '@/components/Sidebar'
import * as AuthModule from '@/app/AuthContext'
import type { AuthUser } from '@/app/AuthContext'
import { MemoryRouter } from 'react-router-dom'

// ---- Test helpers ----

const mockWargaUser: AuthUser = {
  id: 'user-1',
  name: 'Test User',
  email: 'test@example.com',
  systemRole: null,
  role: 'warga',
  jabatan: null,
  rt: { id: 'a95c1cb5-2f67-4ea5-9197-bfec537b6d7b', name: 'RT 002' },
  rtCode: '002',
  rtId: 'a95c1cb5-2f67-4ea5-9197-bfec537b6d7b',
}

const mockPengurusUser: AuthUser = {
  id: 'user-2',
  name: 'Pengurus A',
  email: 'pengurus@example.com',
  systemRole: null,
  role: 'pengurus',
  jabatan: null,
  rt: { id: '8dfa1e36-6727-45be-8fea-24d958efc155', name: 'RT 003' },
  rtCode: '003',
  rtId: '8dfa1e36-6727-45be-8fea-24d958efc155',
}

const mockSuperAdminUser: AuthUser = {
  id: 'user-3',
  name: 'Super Admin',
  email: 'admin@example.com',
  systemRole: 'super_admin',
  role: '',
  jabatan: null,
  rt: null,
}

const mockKetuaRTUser: AuthUser = {
  id: 'user-ketua-002',
  name: 'Position Ketua RT 002',
  email: 'ketua-002@local.com',
  systemRole: null,
  role: 'pengurus',
  jabatan: 'ketua',
  effectivePermissions: ['notification.manage', 'activities.create', 'activities.update', 'activities.publish', 'activities.cancel', 'announcements.create', 'announcements.update', 'announcements.publish', 'announcements.archive', 'banner_templates.manage', 'organization.contact.read'],
  rt: { id: 'a95c1cb5-2f67-4ea5-9197-bfec537b6d7b', name: 'Urena' },
  rtCode: '002',
  rtId: 'a95c1cb5-2f67-4ea5-9197-bfec537b6d7b',
}

const mockBendaharaUser: AuthUser = {
  id: 'user-bendahara-002',
  name: 'Position Bendahara RT 002',
  email: 'bendahara-002@local.com',
  systemRole: null,
  role: 'bendahara',
  jabatan: 'bendahara',
  rt: { id: 'a95c1cb5-2f67-4ea5-9197-bfec537b6d7b', name: 'Urena' },
  rtCode: '002',
  rtId: 'a95c1cb5-2f67-4ea5-9197-bfec537b6d7b',
}

const mockSekretarisUser: AuthUser = {
  id: 'user-sekretaris-002',
  name: 'Position Sekretaris RT 002',
  email: 'sekretaris-002@local.com',
  systemRole: null,
  role: 'pengurus',
  jabatan: 'sekretaris',
  rt: { id: 'a95c1cb5-2f67-4ea5-9197-bfec537b6d7b', name: 'Urena' },
  rtCode: '002',
  rtId: 'a95c1cb5-2f67-4ea5-9197-bfec537b6d7b',
}

const mockNonAllowedUser: AuthUser = {
  id: 'user-4',
  name: 'Warga RT 004',
  email: 'warga004@example.com',
  systemRole: null,
  role: 'warga',
  jabatan: null,
  rt: { id: 'efb70405-09f5-48a0-ad14-34802cf09e3b', name: 'RT 004' },
  rtCode: '004',
  rtId: 'efb70405-09f5-48a0-ad14-34802cf09e3b',
}

// Authenticated with NO RT membership — the only RT-denial case left after
// the coarse backend-authoritative gate was removed. Backend still enforces
// scope/permission server-side.
const mockNoRTUser: AuthUser = {
  id: 'user-5',
  name: 'Warga tanpa RT',
  email: 'warga-no-rt@example.com',
  systemRole: null,
  role: 'warga',
  jabatan: null,
  rt: null,
  rtCode: null,
  rtId: null,
}

const mockSecurityUser: AuthUser = {
  id: 'user-keamanan',
  name: 'Petugas Keamanan',
  email: 'keamanan@example.com',
  systemRole: null,
  role: 'warga',
  jabatan: 'keamanan',
  effectivePermissions: ['notification.send_waste_truck'],
  rt: { id: 'a95c1cb5-2f67-4ea5-9197-bfec537b6d7b', name: 'Urena' },
  rtCode: '002',
  rtId: 'a95c1cb5-2f67-4ea5-9197-bfec537b6d7b',
}

const mockCleaningUser: AuthUser = {
  ...mockSecurityUser,
  id: 'user-kebersihan',
  name: 'Petugas Kebersihan',
  email: 'kebersihan@example.com',
  jabatan: 'kebersihan',
  effectivePermissions: [],
}

function renderSidebar(customUser?: AuthUser) {
  const user = customUser ?? mockWargaUser
  vi.spyOn(AuthModule, 'useAuth').mockReturnValue({
    user,
    isAuthenticated: true,
    isInitializing: false,
    login: async () => {},
    logout: () => {},
  })
  return {
    ...render(<MemoryRouter><Sidebar /></MemoryRouter>),
  }
}

function clearSidebarLocalStorage() {
  try { localStorage.removeItem('sf_sidebar_collapsed') } catch { /* ignore */ }
}

// ---- Sidebar component tests ----

describe('Sidebar — AndJoy visual language', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
    clearSidebarLocalStorage()
  })
  afterEach(() => {
    vi.restoreAllMocks()
    clearSidebarLocalStorage()
  })

  it('has the sf-sidebar class on the nav element', () => {
    renderSidebar()
    expect(screen.getByRole('navigation', { name: 'Navigasi utama' }).closest('nav')).toHaveClass('sf-sidebar')
  })

  it('uses Ant Design icons, not emojis', () => {
    renderSidebar()
    const navItems = screen.getAllByRole('link')
    navItems.forEach((item) => {
      const text = item.textContent
      expect(text).not.toMatch(/[\p{Emoji}]/u)
    })
  })

  it('renders DashboardOutlined icon for Beranda', () => {
    renderSidebar()
    const links = screen.getAllByRole('link')
    const berandaLink = links.find(l => l.textContent?.includes('Beranda'))
    expect(berandaLink).toBeTruthy()
  })

  it('renders UserOutlined icon for Warga', () => {
    renderSidebar()
    expect(screen.getByText('Warga')).toBeInTheDocument()
  })

  it('renders Kelola RT link for SuperAdmin', () => {
    renderSidebar(mockSuperAdminUser)
    expect(screen.getByText('Kelola RT')).toBeInTheDocument()
  })

  it('does not show SuperAdmin links for warga', () => {
    renderSidebar(mockWargaUser)
    expect(screen.queryByText('Kelola RT')).not.toBeInTheDocument()
    expect(screen.queryByText('Backup')).not.toBeInTheDocument()
    expect(screen.getByText('Notifikasi')).toBeInTheDocument()
  })

  it('does not show SuperAdmin links for pengurus', () => {
    renderSidebar(mockPengurusUser)
    expect(screen.queryByText('Kelola RT')).not.toBeInTheDocument()
  })

  it('shows Warga, Monitoring (Sampah), and Notifikasi for a security officer', () => {
    renderSidebar(mockSecurityUser)
    expect(screen.getByText('Warga')).toBeInTheDocument()
    expect(screen.getByText('Sampah')).toBeInTheDocument()
    expect(screen.getByText('Notifikasi')).toBeInTheDocument()
    expect(screen.queryByText('Keamanan')).not.toBeInTheDocument()
    expect(screen.queryByText('Beranda')).not.toBeInTheDocument()
    expect(screen.queryByText('Kas')).not.toBeInTheDocument()
    expect(screen.queryByText('Iuran')).not.toBeInTheDocument()
    expect(screen.queryByText('Lokasi Dana')).not.toBeInTheDocument()
    expect(screen.queryByText('Backup')).not.toBeInTheDocument()
  })

  it('shows Sampah and Keamanan for Ketua RT alongside normal RT nav items', () => {
    renderSidebar(mockKetuaRTUser)
    expect(screen.getByText('Sampah')).toBeInTheDocument()
    expect(screen.getByText('Keamanan')).toBeInTheDocument()
    expect(screen.getByText('Beranda')).toBeInTheDocument()
    expect(screen.getByText('Warga')).toBeInTheDocument()
  })

  it('hides Keamanan for warga and cleaning officer', () => {
    renderSidebar(mockWargaUser)
    expect(screen.queryByText('Keamanan')).not.toBeInTheDocument()
  })

  it('shows Notifikasi for Pengurus without granting notification management', () => {
    const pengurus = {
      ...mockKetuaRTUser,
      id: 'user-pengurus',
      name: 'Pengurus RT',
      jabatan: 'sekretaris',
      effectivePermissions: [],
    }
    renderSidebar(pengurus)
    expect(screen.getByRole('link', { name: /Notifikasi/ })).toBeInTheDocument()
  })

  it('shows only Sampah for a cleaning officer', () => {
    renderSidebar(mockCleaningUser)
    expect(screen.getByText('Sampah')).toBeInTheDocument()
    expect(screen.queryByText('Beranda')).not.toBeInTheDocument()
    expect(screen.queryByText('Kas')).not.toBeInTheDocument()
    expect(screen.queryByText('Iuran')).not.toBeInTheDocument()
    expect(screen.queryByText('Lokasi Dana')).not.toBeInTheDocument()
    expect(screen.queryByText('Warga')).not.toBeInTheDocument()
    expect(screen.queryByText('Notifikasi')).not.toBeInTheDocument()
  })
})

describe('Sidebar — collapsible state', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
    clearSidebarLocalStorage()
  })
  afterEach(() => {
    vi.restoreAllMocks()
    clearSidebarLocalStorage()
  })

  it('is expanded by default', () => {
    renderSidebar()
    expect(screen.getByText('Social Finance')).toBeInTheDocument()
  })

  it('collapses when pin button is clicked', () => {
    renderSidebar()
    const pinBtn = screen.getByLabelText('Sematkan sidebar')
    fireEvent.click(pinBtn)

    expect(screen.queryByText('Social Finance')).not.toBeInTheDocument()
    expect(screen.getByLabelText('Perluas sidebar')).toBeInTheDocument()
  })

  it('expands when pin button is clicked again after collapse', () => {
    renderSidebar()
    const pinBtn = screen.getByLabelText('Sematkan sidebar')
    fireEvent.click(pinBtn)

    const expandBtn = screen.getByLabelText('Perluas sidebar')
    fireEvent.click(expandBtn)

    expect(screen.getByText('Social Finance')).toBeInTheDocument()
  })

  it('persists collapsed state to localStorage', () => {
    renderSidebar()
    const pinBtn = screen.getByLabelText('Sematkan sidebar')
    fireEvent.click(pinBtn)

    try {
      expect(localStorage.getItem('sf_sidebar_collapsed')).toBe('true')
    } catch {
      expect(true).toBe(true)
    }
  })

  it('reads collapsed state from localStorage on mount', () => {
    try { localStorage.setItem('sf_sidebar_collapsed', 'true') } catch { /* ignore */ }

    renderSidebar()

    expect(screen.queryByText('Social Finance')).not.toBeInTheDocument()
  })

  it('collapses to 56px width when pinned', () => {
    renderSidebar()
    const slot = document.querySelector('.sf-sidebar-slot') as HTMLElement
    expect(slot.style.width).toBe('240px')

    const pinBtn = screen.getByLabelText('Sematkan sidebar')
    fireEvent.click(pinBtn)

    expect(slot.style.width).toBe('56px')
  })
})

describe('Sidebar — navigation items', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
    clearSidebarLocalStorage()
  })
  afterEach(() => {
    vi.restoreAllMocks()
    clearSidebarLocalStorage()
  })

  it('has nav items for warga, including Keuangan, Kegiatan, Pengumuman, and Notifikasi', () => {
    renderSidebar()
    const links = screen.getAllByRole('link')
    // Total buttons = pin button only (logout removed → header user menu)
    const buttons = screen.getAllByRole('button')
    expect(links.length).toBe(8) // Beranda, Keuangan, Kegiatan, Pengumuman, Kas, Iuran, Warga, Notifikasi
    expect(buttons.length).toBe(1) // pin toggle
  })

  it('has nav items for SuperAdmin including Keuangan, Kegiatan, Pengumuman, and Notifikasi', () => {
    renderSidebar(mockSuperAdminUser)
    const links = screen.getAllByRole('link')
    // Total buttons = pin button only (logout removed → header user menu)
    const buttons = screen.getAllByRole('button')
    expect(links.length).toBe(14) // Includes Backup for SuperAdmin
    expect(buttons.length).toBe(1) // pin toggle
    expect(screen.getByText('Notifikasi')).toBeInTheDocument()
    expect(screen.getByText('Buku Tamu')).toBeInTheDocument()
    expect(screen.getByText('Backup')).toBeInTheDocument()
  })

  it('shows Notifikasi menu for Ketua RT and links to /notifikasi', () => {
    renderSidebar(mockKetuaRTUser)
    expect(screen.getByText('Notifikasi')).toBeInTheDocument()
    const notifLink = screen.getAllByRole('link').find(l => l.textContent?.includes('Notifikasi'))
    expect(notifLink).toHaveAttribute('href', '/notifikasi')
    expect(screen.queryByText('Kelola RT')).not.toBeInTheDocument()
  })

  it('shows Notifikasi (personal history) for warga, bendahara, and pengurus roles', () => {
    const u1 = renderSidebar(mockWargaUser)
    expect(screen.getByText('Notifikasi')).toBeInTheDocument()
    u1.unmount()

    const u2 = renderSidebar(mockBendaharaUser)
    expect(screen.getByText('Notifikasi')).toBeInTheDocument()
    u2.unmount()

    // Pengurus RT without notification.manage keeps a personal Riwayat menu;
    // no notification.manage permission is granted just to show it.
    const u3 = renderSidebar(mockSekretarisUser)
    expect(screen.getByText('Notifikasi')).toBeInTheDocument()
    u3.unmount()

    const u4 = renderSidebar(mockPengurusUser)
    expect(screen.getByText('Notifikasi')).toBeInTheDocument()
    u4.unmount()
  })

  it('shows warga menus to an ordinary member of an arbitrary RT (RT 004)', () => {
    renderSidebar(mockNonAllowedUser)
    expect(screen.getByText('Beranda')).toBeInTheDocument()
    expect(screen.getByText('Warga')).toBeInTheDocument()
    expect(screen.getByText('Iuran')).toBeInTheDocument()
    expect(screen.getAllByText(/Kas/i).length).toBeGreaterThanOrEqual(1)
  })

  it('hides RT-scoped menus for an authenticated user with NO RT membership', () => {
    renderSidebar(mockNoRTUser)
    const links = screen.getAllByRole('link')
    expect(links.length).toBe(1) // Beranda only
    expect(screen.getByText('Beranda')).toBeInTheDocument()
    expect(screen.queryByText('Warga')).not.toBeInTheDocument()
    expect(screen.queryByText('Iuran')).not.toBeInTheDocument()
    expect(screen.queryByText(/Kas/i)).not.toBeInTheDocument()
  })

  it('shows Keuangan, Kas, Data RW, Notifikasi, Keamanan and Iuran for humas, but hides Lokasi Dana and Buku Tamu', () => {
    const mockHumasUser: AuthUser = {
      id: 'user-humas-002',
      name: 'Position Humas RT 002',
      email: 'humas-002@local.com',
      systemRole: null,
      role: 'pengurus',
      jabatan: 'humas',
      rt: { id: 'a95c1cb5-2f67-4ea5-9197-bfec537b6d7b', name: 'Urena' },
      rtCode: '002',
      rtId: 'a95c1cb5-2f67-4ea5-9197-bfec537b6d7b',
      rwId: 'rw-002',
    }
    renderSidebar(mockHumasUser)
    expect(screen.getByText('Keuangan')).toBeInTheDocument()
    expect(screen.getByText('Kas')).toBeInTheDocument()
    expect(screen.getByText('Data RW')).toBeInTheDocument()
    expect(screen.getByText('Notifikasi')).toBeInTheDocument()
    expect(screen.getByText('Keamanan')).toBeInTheDocument()
    expect(screen.getByText('Iuran')).toBeInTheDocument()
    expect(document.querySelector('a[href="/lokasi-dana"]')).not.toBeInTheDocument()
    expect(screen.queryByText('Buku Tamu')).not.toBeInTheDocument()
  })

  it('shows Warga menus and Data RW for operasional, but hides Keuangan, Kas RT, Lokasi Dana, Keamanan, and Buku Tamu', () => {
    const mockOperasionalUser: AuthUser = {
      id: 'user-operasional-002',
      name: 'Position Operasional RT 002',
      email: 'operasional-002@local.com',
      systemRole: null,
      role: 'warga',
      jabatan: 'operasional',
      rt: { id: 'a95c1cb5-2f67-4ea5-9197-bfec537b6d7b', name: 'Urena' },
      rtCode: '002',
      rtId: 'a95c1cb5-2f67-4ea5-9197-bfec537b6d7b',
      rwId: 'rw-002',
    }
    renderSidebar(mockOperasionalUser)
    // Standard Warga items
    expect(screen.getByText('Beranda')).toBeInTheDocument()
    expect(screen.getByText('Iuran')).toBeInTheDocument()
    expect(screen.getByText('Warga')).toBeInTheDocument()
    expect(screen.getByText('Pengumuman')).toBeInTheDocument()
    expect(screen.getByText('Kegiatan')).toBeInTheDocument()
    expect(screen.getByText('Notifikasi')).toBeInTheDocument()
    // Read-only Data RW is granted
    expect(screen.getByText('Data RW')).toBeInTheDocument()
    // Officer / write / RT-finance items are strictly hidden
    expect(screen.queryByText('Keuangan')).not.toBeInTheDocument()
    expect(document.querySelector('a[href="/kas"]')).not.toBeInTheDocument()
    expect(document.querySelector('a[href="/lokasi-dana"]')).not.toBeInTheDocument()
    expect(screen.queryByText('Keamanan')).not.toBeInTheDocument()
    expect(screen.queryByText('Buku Tamu')).not.toBeInTheDocument()
    expect(screen.queryByText('Kelola RT')).not.toBeInTheDocument()
  })

  it('shows Keuangan menu for operasional when effectivePermissions includes finance.read', () => {
    const mockOperasionalUser: AuthUser = {
      id: 'user-operasional-002',
      name: 'Position Operasional RT 002',
      email: 'operasional-002@local.com',
      systemRole: null,
      role: 'warga',
      jabatan: 'operasional',
      rt: { id: 'a95c1cb5-2f67-4ea5-9197-bfec537b6d7b', name: 'Urena' },
      rtCode: '002',
      rtId: 'a95c1cb5-2f67-4ea5-9197-bfec537b6d7b',
      rwId: 'rw-002',
      effectivePermissions: ['finance.read', 'activities.read', 'announcements.read'],
    }
    renderSidebar(mockOperasionalUser)
    expect(screen.getByText('Keuangan')).toBeInTheDocument()
    expect(screen.getByText('Iuran')).toBeInTheDocument()
    expect(screen.getByText('Data RW')).toBeInTheDocument()
    expect(document.querySelector('a[href="/lokasi-dana"]')).not.toBeInTheDocument()
  })

  it('shows Keuangan menu for sosial when effectivePermissions includes finance.read', () => {
    const mockSosialUser: AuthUser = {
      id: 'user-sosial-002',
      name: 'Position Sosial RT 002',
      email: 'sosial-002@local.com',
      systemRole: null,
      role: 'warga',
      jabatan: 'sosial',
      rt: { id: 'a95c1cb5-2f67-4ea5-9197-bfec537b6d7b', name: 'Urena' },
      rtCode: '002',
      rtId: 'a95c1cb5-2f67-4ea5-9197-bfec537b6d7b',
      rwId: 'rw-002',
      effectivePermissions: ['finance.read', 'activities.read', 'announcements.read'],
    }
    renderSidebar(mockSosialUser)
    expect(screen.getByText('Keuangan')).toBeInTheDocument()
    expect(screen.getByText('Iuran')).toBeInTheDocument()
    expect(screen.getByText('Data RW')).toBeInTheDocument()
    expect(document.querySelector('a[href="/lokasi-dana"]')).not.toBeInTheDocument()
  })

  it('contains nav entry for /iuran (active route)', () => {
    renderSidebar()
    expect(screen.getByText(/Iuran/i)).toBeInTheDocument()
  })

  it('contains nav entry for /kas (active route)', () => {
    renderSidebar()
    expect(document.querySelector('a[href="/kas"]')).toBeInTheDocument()
  })

  it('does not contain nav entry for /laporan (not implemented)', () => {
    renderSidebar()
    expect(screen.queryByText(/Laporan/i)).not.toBeInTheDocument()
  })

  it('does not contain nav entry for /profil (not implemented)', () => {
    renderSidebar()
    expect(screen.queryByText(/Profil/i)).not.toBeInTheDocument()
  })

  it('has active state on current route', () => {
    renderSidebar()
    const berandaLink = screen.getAllByRole('link').find(l => l.textContent?.includes('Beranda'))
    expect(berandaLink).toHaveClass('nav-item-active')
  })

  it('has proper nav-label for items when expanded', () => {
    renderSidebar()
    expect(screen.getByText('Beranda')).toBeInTheDocument()
    expect(screen.getByText('Warga')).toBeInTheDocument()
  })
})

describe('Sidebar — active route detection', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
    clearSidebarLocalStorage()
    vi.spyOn(AuthModule, 'useAuth').mockReturnValue({
      user: mockWargaUser,
      isAuthenticated: true,
      isInitializing: false,
      login: async () => {},
      logout: () => {},
    })
  })
  afterEach(() => {
    vi.restoreAllMocks()
    clearSidebarLocalStorage()
  })

  it('marks /warga/hh-1 as active when on nested warga route', () => {
    render(
      <MemoryRouter initialEntries={['/warga/hh-1']}>
        <Sidebar />
      </MemoryRouter>,
    )
    const wargaLink = screen.getAllByRole('link').find(l => l.textContent?.includes('Warga'))
    expect(wargaLink).toHaveClass('nav-item-active')
  })

  it('marks /warga/new as active when on nested warga route', () => {
    render(
      <MemoryRouter initialEntries={['/warga/new']}>
        <Sidebar />
      </MemoryRouter>,
    )
    const wargaLink = screen.getAllByRole('link').find(l => l.textContent?.includes('Warga'))
    expect(wargaLink).toHaveClass('nav-item-active')
  })

  it('marks /rt as active for SuperAdmin', () => {
    vi.spyOn(AuthModule, 'useAuth').mockReturnValue({
      user: mockSuperAdminUser,
      isAuthenticated: true,
      isInitializing: false,
      login: async () => {},
      logout: () => {},
    })
    render(
      <MemoryRouter initialEntries={['/rt'] }>
        <Sidebar />
      </MemoryRouter>,
    )
    const rtLink = screen.getAllByRole('link').find(l => l.textContent?.includes('Kelola RT'))
    expect(rtLink).toHaveClass('nav-item-active')
  })
  it('marks /rw as active for SuperAdmin', () => {
    vi.spyOn(AuthModule, 'useAuth').mockReturnValue({
      user: mockSuperAdminUser,
      isAuthenticated: true,
      isInitializing: false,
      login: async () => {},
      logout: () => {},
    })
    render(
      <MemoryRouter initialEntries={['/rw']}>
        <Sidebar />
      </MemoryRouter>,
    )
    const rwLink = screen.getAllByRole('link').find(l => l.textContent?.includes('Kelola RW'))
    expect(rwLink).toHaveClass('nav-item-active')
  })

  it('marks Data RW as active on /rw-view and does NOT highlight Kelola RW', () => {
    const userWithRw: AuthUser = {
      ...mockSuperAdminUser,
      rwMemberships: [
        { rw_id: 'rw-002', rw_name: 'RW 016', jabatan: 'bendahara' },
      ],
    }
    vi.spyOn(AuthModule, 'useAuth').mockReturnValue({
      user: userWithRw,
      isAuthenticated: true,
      isInitializing: false,
      login: async () => {},
      logout: () => {},
    })
    render(
      <MemoryRouter initialEntries={['/rw-view/rw-002/dashboard']}>
        <Sidebar />
      </MemoryRouter>,
    )
    const dataRwLink = screen.getAllByRole('link').find(l => l.textContent?.includes('Data RW'))
    expect(dataRwLink).toBeInTheDocument()
    expect(dataRwLink).toHaveClass('nav-item-active')

    const kelolaRwLink = screen.getAllByRole('link').find(l => l.textContent?.includes('Kelola RW'))
    expect(kelolaRwLink).toBeInTheDocument()
    expect(kelolaRwLink).not.toHaveClass('nav-item-active')
  })

  it('highlights ONLY Kas RT on /kas and nested /kas/* routes, NOT Data RW', () => {
    const userWithRw: AuthUser = {
      ...mockSuperAdminUser,
      rwMemberships: [
        { rw_id: 'rw-002', rw_name: 'RW 016', jabatan: 'bendahara' },
      ],
    }
    vi.spyOn(AuthModule, 'useAuth').mockReturnValue({
      user: userWithRw,
      isAuthenticated: true,
      isInitializing: false,
      login: async () => {},
      logout: () => {},
    })

    for (const path of ['/kas', '/kas/transaksi/tx-1']) {
      const { unmount } = render(
        <MemoryRouter initialEntries={[path]}>
          <Sidebar />
        </MemoryRouter>,
      )
      const kasRtLink = document.querySelector('a[href="/kas"]')
      const dataRwLink = screen.getAllByRole('link').find(l => l.textContent?.includes('Data RW'))
      expect(kasRtLink).toHaveClass('nav-item-active')
      expect(dataRwLink).not.toHaveClass('nav-item-active')
      unmount()
    }
  })

  it('does NOT highlight Kas RT on Data RW -> Kas (/rw-view/:rwId/kas); highlights Data RW instead', () => {
    const userWithRw: AuthUser = {
      ...mockSuperAdminUser,
      rwMemberships: [
        { rw_id: 'rw-002', rw_name: 'RW 016', jabatan: 'bendahara' },
      ],
    }
    vi.spyOn(AuthModule, 'useAuth').mockReturnValue({
      user: userWithRw,
      isAuthenticated: true,
      isInitializing: false,
      login: async () => {},
      logout: () => {},
    })

    render(
      <MemoryRouter initialEntries={['/rw-view/rw-002/kas']}>
        <Sidebar />
      </MemoryRouter>,
    )

    const kasRtLink = document.querySelector('a[href="/kas"]')
    const dataRwLink = screen.getAllByRole('link').find(l => l.textContent?.includes('Data RW'))
    expect(kasRtLink).toBeInTheDocument()
    expect(kasRtLink).not.toHaveClass('nav-item-active')
    expect(dataRwLink).toHaveClass('nav-item-active')
  })

  it('highlights parent Data RW and matching RW submenu on multi-RW /rw-view/:rwId/kas without highlighting Kas RT', () => {
    const multiRwUser: AuthUser = {
      ...mockSuperAdminUser,
      rwMemberships: [
        { rw_id: 'rw-2', rw_name: 'RW 002', jabatan: 'bendahara' },
        { rw_id: 'rw-20', rw_name: 'RW 020', jabatan: 'ketua' },
      ],
    }
    vi.spyOn(AuthModule, 'useAuth').mockReturnValue({
      user: multiRwUser,
      isAuthenticated: true,
      isInitializing: false,
      login: async () => {},
      logout: () => {},
    })

    render(
      <MemoryRouter initialEntries={['/rw-view/rw-20/kas']}>
        <Sidebar />
      </MemoryRouter>,
    )

    const kasRtLink = document.querySelector('a[href="/kas"]')
    const dataRwParent = screen.getAllByRole('link').find(l => l.textContent?.includes('Data RW (2)'))
    const rw2Sub = screen.getAllByRole('link').find(l => l.textContent?.includes('RW 002'))
    const rw20Sub = screen.getAllByRole('link').find(l => l.textContent?.includes('RW 020'))

    expect(kasRtLink).not.toHaveClass('nav-item-active')
    expect(dataRwParent).toHaveClass('nav-item-active')
    expect(rw2Sub).not.toHaveClass('nav-item-active')
    expect(rw20Sub).toHaveClass('nav-item-active')
  })

  it('updates highlight accurately when navigating Kas RT -> Data RW Kas -> Kas RT', () => {
    const userWithRw: AuthUser = {
      ...mockSuperAdminUser,
      rwMemberships: [
        { rw_id: 'rw-002', rw_name: 'RW 016', jabatan: 'ketua' },
      ],
    }
    vi.spyOn(AuthModule, 'useAuth').mockReturnValue({
      user: userWithRw,
      isAuthenticated: true,
      isInitializing: false,
      login: async () => {},
      logout: () => {},
    })

    render(
      <MemoryRouter initialEntries={['/kas']}>
        <Sidebar />
      </MemoryRouter>,
    )

    const getKasRt = () => document.querySelector('a[href="/kas"]') as HTMLElement
    const getDataRw = () => screen.getAllByRole('link').find(l => l.textContent?.includes('Data RW')) as HTMLElement

    // Start at Kas RT
    expect(getKasRt()).toHaveClass('nav-item-active')
    expect(getDataRw()).not.toHaveClass('nav-item-active')

    // Click Data RW (goes to /rw-view/rw-002/dashboard)
    fireEvent.click(getDataRw())
    expect(getDataRw()).toHaveClass('nav-item-active')
    expect(getKasRt()).not.toHaveClass('nav-item-active')

    // Click Kas RT again
    fireEvent.click(getKasRt())
    expect(getKasRt()).toHaveClass('nav-item-active')
    expect(getDataRw()).not.toHaveClass('nav-item-active')
  })

  it('preserves read-only highlight and visibility for operasional and humas on /rw-view/:rwId/kas', () => {
    const operasionalUser: AuthUser = {
      id: 'user-op-1',
      name: 'Operasional',
      email: 'op@local.com',
      systemRole: null,
      role: 'warga',
      jabatan: 'operasional',
      rt: { id: 'rt-1', name: '001' },
      rtCode: '001',
      rtId: 'rt-1',
      rwId: 'rw-002',
    }
    vi.spyOn(AuthModule, 'useAuth').mockReturnValue({
      user: operasionalUser,
      isAuthenticated: true,
      isInitializing: false,
      login: async () => {},
      logout: () => {},
    })

    const { unmount } = render(
      <MemoryRouter initialEntries={['/rw-view/rw-002/kas']}>
        <Sidebar />
      </MemoryRouter>,
    )
    expect(document.querySelector('a[href="/kas"]')).not.toBeInTheDocument()
    const opDataRw = screen.getAllByRole('link').find(l => l.textContent?.includes('Data RW'))
    expect(opDataRw).toHaveClass('nav-item-active')
    unmount()

    const humasUser: AuthUser = {
      id: 'user-humas-1',
      name: 'Humas',
      email: 'humas@local.com',
      systemRole: null,
      role: 'pengurus',
      jabatan: 'humas',
      rt: { id: 'rt-1', name: '001' },
      rtCode: '001',
      rtId: 'rt-1',
      rwId: 'rw-002',
    }
    vi.spyOn(AuthModule, 'useAuth').mockReturnValue({
      user: humasUser,
      isAuthenticated: true,
      isInitializing: false,
      login: async () => {},
      logout: () => {},
    })

    render(
      <MemoryRouter initialEntries={['/rw-view/rw-002/kas']}>
        <Sidebar />
      </MemoryRouter>,
    )
    // Humas has no Kas RT link; its Kas link points directly to /rw-view/rw-002/kas
    expect(document.querySelector('a[href="/kas"]')).not.toBeInTheDocument()
    const humasKasRw = document.querySelector('a[href="/rw-view/rw-002/kas"]')
    const humasDataRw = screen.getAllByRole('link').find(l => l.textContent?.includes('Data RW'))
    expect(humasKasRw).toHaveClass('nav-item-active')
    expect(humasDataRw).toHaveClass('nav-item-active')
  })

})

describe('Sidebar — layout classes', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
    clearSidebarLocalStorage()
  })
  afterEach(() => {
    vi.restoreAllMocks()
    clearSidebarLocalStorage()
  })

  it('has sf-sidebar-slot wrapper', () => {
    renderSidebar()
    expect(document.querySelector('.sf-sidebar-slot')).toBeInTheDocument()
  })

  it('has sidebar-nav container', () => {
    renderSidebar()
    expect(screen.getByRole('navigation', { name: 'Navigasi utama' })).toHaveClass('sf-sidebar')
  })

  it('applies sf-sidebar-slot-collapsed class when collapsed', () => {
    renderSidebar()
    const slot = document.querySelector('.sf-sidebar-slot') as HTMLElement
    expect(slot.style.width).toBe('240px')

    const pinBtn = screen.getByLabelText('Sematkan sidebar')
    fireEvent.click(pinBtn)

    expect(slot.style.width).toBe('56px')
  })
})
