import { useState, useEffect, useCallback, useMemo, useRef } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import {
  BellOutlined,
  PlusOutlined,
  EditOutlined,
  DeleteOutlined,
  CheckCircleOutlined,
  StopOutlined,
  HistoryOutlined,
  AppstoreOutlined,
  MobileOutlined,
  ReloadOutlined,
  SendOutlined,
  ExperimentOutlined,
  PictureOutlined,
  EyeOutlined,
  ScheduleOutlined,
} from '@ant-design/icons'
import { useAuth, isSuperAdminUser, isKetuaRTUser, canAccessNotificationAdmin } from '@/app/AuthContext'
import { Modal, ModalHeader, ModalBody, ModalFooter } from '@/components/Modal'
import { Badge } from '@/components/Badge'
import {
  getSessionPair,
  apiGetNotificationSystemTypes,
  apiGetNotificationTemplates,
  apiCreateNotificationTemplate,
  apiUpdateNotificationTemplate,
  apiToggleNotificationTemplateActive,
  apiDeleteNotificationTemplate,
  apiGetNotificationLogs,
  apiGetNotificationManagementHistory,
  apiUploadNotificationImage,
  apiTriggerManualPush,
  apiTriggerManualPushRTPerangkat,
  apiTestPush,
  apiMarkNotificationAsRead,
  apiMarkAllNotificationsAsRead,
  apiGetNotificationUnreadCount,
  apiGetNotificationSchedules,
  apiCreateNotificationSchedule,
  apiUpdateNotificationSchedule,
  apiToggleNotificationScheduleActive,
  apiDeleteNotificationSchedule,
  type ApiSystemNotificationType,
  type ApiNotificationTemplate,
  type ApiNotificationLog,
  type ApiNotificationSchedule,
  type ApiCreateNotificationScheduleBody,
  type CommunityActivity,
  apiListActivities,
} from '@/app/api'
import { formatJakartaDateTime } from '@/utils/jakartaTime'
import { PaketDetailModal } from '@/features/keamanan/PaketDetailModal'
import { CorrectionDetailModal } from '@/features/keamanan/CorrectionDetailModal'
import { NotificationImage } from './NotificationImage'
import { apiGetSecurityCorrectionById } from '@/features/keamanan/securityApi'
import type { AttendanceCorrection } from '@/features/keamanan/securityApi'
import { renderNotificationBody } from './notificationUrl'
import {
  isBySystemTriggerEvent,
  getNotificationBadgeVariant,
  sortSystemTypesLast,
} from './notificationSeverity'
import { apiResetNotificationTemplate } from '@/app/api'
import { SystemEventSelect } from './SystemEventSelect'
import { TriggerCategoryBadge } from './TriggerCategoryBadge'
import { isSnapshotDirty, useUnsavedChangesGuard } from '@/hooks/useUnsavedChangesGuard'

function getDeliveryStatusDisplay(status: string | null | undefined, isAdmin = false) {
  // Warga (non-admin): always hide internal delivery status, show TERKIRIM for everything.
  // Admin/Ketua RT: show detailed status from the ledger.
  if (!isAdmin) {
    return { label: 'TERKIRIM', variant: 'green' as const }
  }
  const normalized = status?.trim().toUpperCase() || 'UNKNOWN'
  switch (normalized) {
    case 'SENT':
      return { label: 'TERKIRIM', variant: 'green' as const }
    case 'FAILED':
      return { label: 'GAGAL', variant: 'red' as const }
    case 'PARTIAL':
      return { label: 'SEBAGIAN GAGAL', variant: 'amber' as const }
    case 'APPROVED':
      return { label: 'DISETUJUI', variant: 'green' as const }
    case 'REJECTED':
      return { label: 'DITOLAK', variant: 'red' as const }
    case 'RECORDED':
      return { label: 'TERCATAT', variant: 'green' as const }
    case 'NO_DEVICE':
      return { label: 'PERANGKAT TIDAK TERSEDIA', variant: 'amber' as const }
    case 'UNKNOWN':
    case 'PENDING':
      return { label: 'TIDAK DIKETAHUI', variant: 'amber' as const }
    default:
      return { label: 'TIDAK DIKETAHUI', variant: 'amber' as const }
  }
}

export function NotificationScreen() {
  const { user } = useAuth()
  const navigate = useNavigate()
  const [searchParams] = useSearchParams()
  const isSuperAdmin = isSuperAdminUser(user)
  const isAdmin = canAccessNotificationAdmin(user)

  // Deep link support: ?openPaket={reportId} opens PaketDetailModal automatically
  useEffect(() => {
    const openPaket = searchParams.get('openPaket')
    if (openPaket) {
      setPaketDetailReportId(openPaket)
      setShowPaketDetailModal(true)
      // Clear the URL param so closing the modal doesn't reopen it
      searchParams.delete('openPaket')
      const newUrl = searchParams.toString()
        ? `${window.location.pathname}?${searchParams.toString()}`
        : window.location.pathname
      navigate(newUrl, { replace: true })
    }
  }, [searchParams, navigate])

  const [activeTab, setActiveTab] = useState<'system' | 'templates' | 'logs' | 'mine' | 'schedules'>(isAdmin ? 'system' : 'logs')

  // Keep activeTab synced if role resolves
  useEffect(() => {
    if (!isAdmin && activeTab !== 'logs') {
      setActiveTab('logs')
    }
  }, [isAdmin, activeTab])

  // Data states
  const [systemTypes, setSystemTypes] = useState<ApiSystemNotificationType[]>([])
  const [templates, setTemplates] = useState<ApiNotificationTemplate[]>([])
  const [logs, setLogs] = useState<ApiNotificationLog[]>([])
  const [logsTotal, setLogsTotal] = useState(0)
  const [logsPage, setLogsPage] = useState(1)
  const [logsPageSize] = useState(15)
  const [logsEventType, setLogsEventType] = useState('')
  const [logsStatusFilter, setLogsStatusFilter] = useState<'all' | 'unread' | 'read'>('all')
  const [unreadCount, setUnreadCount] = useState(0)

  // Schedule states
  const [schedules, setSchedules] = useState<ApiNotificationSchedule[]>([])
  const [schedulesLoading, setSchedulesLoading] = useState(false)
  const [schedulesError, setSchedulesError] = useState<string | null>(null)

  // Schedule form states
  const [showScheduleModal, setShowScheduleModal] = useState(false)
  const [editingSchedule, setEditingSchedule] = useState<ApiNotificationSchedule | null>(null)
  const [scheduleForm, setScheduleForm] = useState({
    name: '',
    event_type: '',
    template_id: '',
    send_days: [] as number[],
    send_hour: 8,
    send_minute: 0,
    timezone: 'Asia/Jakarta',
    is_active: true,
    activity_id: '',
    execution_at: '', // datetime-local (YYYY-MM-DDTHH:mm)
  })
  const [activities, setActivities] = useState<CommunityActivity[]>([])
  const [scheduleFormSubmitting, setScheduleFormSubmitting] = useState(false)
  const [scheduleFormError, setScheduleFormError] = useState<string | null>(null)

  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [successMsg, setSuccessMsg] = useState<string | null>(null)

  // Modals
  const [showCreateModal, setShowCreateModal] = useState(false)
  const [createForm, setCreateForm] = useState({
    name: '',
    event_type: '',
    title: '',
    body: '',
    image_url: '',
  })
  const [editingTemplate, setEditingTemplate] = useState<ApiNotificationTemplate | null>(null)
  const [editForm, setEditForm] = useState({
    name: '',
    title: '',
    body: '',
    image_url: '',
    is_active: true,
  })
  const [deletingTemplate, setDeletingTemplate] = useState<ApiNotificationTemplate | null>(null)
  const [resettingTemplate, setResettingTemplate] = useState<ApiNotificationTemplate | null>(null)
  const [previewItem, setPreviewItem] = useState<{
    id?: string
    title: string
    body: string
    eventName: string
    eventType?: string | null
    dedupKey?: string | null
    imageUrl?: string | null
    payload?: any
  } | null>(null)

  const [uploadingImage, setUploadingImage] = useState(false)
  const createImageInputRef = useRef<HTMLInputElement>(null)
  const editImageInputRef = useRef<HTMLInputElement>(null)
  const [testPushSubmitting, setTestPushSubmitting] = useState(false)
  const [broadcastSubmitting, setBroadcastSubmitting] = useState(false)
  const [confirmBroadcastItem, setConfirmBroadcastItem] = useState<{
    event_type: string
    title: string
    body: string
    image_url?: string
  } | null>(null)

  const [formSubmitting, setFormSubmitting] = useState(false)
  const [formError, setFormError] = useState<string | null>(null)
  const [fullImagePreviewSrc, setFullImagePreviewSrc] = useState<string | null>(null)

  const createInitialRef = useRef({
    name: '',
    event_type: '',
    title: '',
    body: '',
    image_url: '',
  })
  const editInitialRef = useRef({
    name: '',
    title: '',
    body: '',
    image_url: '',
    is_active: true,
  })
  const scheduleInitialRef = useRef({
    name: '',
    event_type: '',
    template_id: '',
    send_days: [] as number[],
    send_hour: 8,
    send_minute: 0,
    timezone: 'Asia/Jakarta',
    is_active: true,
    activity_id: '',
    execution_at: '',
  })

  const createTemplateGuard = useUnsavedChangesGuard({
    active: showCreateModal,
    isDirty: showCreateModal && isSnapshotDirty(createForm, createInitialRef.current),
    isSaving: formSubmitting || uploadingImage,
  })
  const editTemplateGuard = useUnsavedChangesGuard({
    active: Boolean(editingTemplate),
    isDirty: Boolean(editingTemplate) && isSnapshotDirty(editForm, editInitialRef.current),
    isSaving: formSubmitting || uploadingImage,
  })
  const scheduleGuard = useUnsavedChangesGuard({
    active: showScheduleModal,
    isDirty: showScheduleModal && isSnapshotDirty(scheduleForm, scheduleInitialRef.current),
    isSaving: scheduleFormSubmitting,
  })

  const closeCreateModal = () => {
    void createTemplateGuard.guardedClose(() => setShowCreateModal(false))
  }
  const closeEditModal = () => {
    void editTemplateGuard.guardedClose(() => setEditingTemplate(null))
  }
  const closeScheduleModal = () => {
    void scheduleGuard.guardedClose(() => {
      setShowScheduleModal(false)
      setEditingSchedule(null)
    })
  }

  // Paket detail modal state
  const [paketDetailReportId, setPaketDetailReportId] = useState<string | null>(null)
  const [showPaketDetailModal, setShowPaketDetailModal] = useState(false)

  // Correction detail modal state
  const [correctionDetailId, setCorrectionDetailId] = useState<string | null>(null)
  const [showCorrectionDetailModal, setShowCorrectionDetailModal] = useState(false)
  const [correctionDetailData, setCorrectionDetailData] = useState<AttendanceCorrection | null>(null)
  const [, setCorrectionDetailLoading] = useState(false)

  // Load correction detail when modal opens
  useEffect(() => {
    if (showCorrectionDetailModal && correctionDetailId && !correctionDetailData) {
      setCorrectionDetailLoading(true)
      apiGetSecurityCorrectionById(correctionDetailId)
        .then(setCorrectionDetailData)
        .catch(() => setCorrectionDetailData(null))
        .finally(() => setCorrectionDetailLoading(false))
    }
  }, [showCorrectionDetailModal, correctionDetailId, correctionDetailData])

  const openFullImagePreview = (imageUrl: string) => {
    setFullImagePreviewSrc(imageUrl)
  }

  const closeFullImagePreview = () => {
    setFullImagePreviewSrc(null)
  }

  // Convert ISO 8601 datetime to a local "YYYY-MM-DDTHH:mm" string usable by <input type="datetime-local" />.
function toLocalDateTimeInput(d?: string | null): string {
  if (!d) return ''
  const t = new Date(d)
  if (Number.isNaN(t.getTime())) return ''
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${t.getFullYear()}-${pad(t.getMonth() + 1)}-${pad(t.getDate())}T${pad(t.getHours())}:${pad(t.getMinutes())}`
}

const knownEventNames: Record<string, string> = {
    iuran_bill_created: 'Tagihan Iuran Baru',
    iuran_payment_reminder: 'Pengingat Pembayaran Iuran',
    iuran_upcoming_due_3_months: 'Pengingat Pembayaran Iuran (3 Bulan Sebelum Jatuh Tempo)',
    iuran_overdue_3_months: 'Pengingat Tunggakan Iuran (3 Bulan+)',
    payment_verified: 'Pembayaran Diverifikasi',
    payment_rejected: 'Pembayaran Ditolak',
    manual_push: 'Pengumuman Pengurus',
    manual_push_rt_perangkat: 'Pengumuman Perangkat RT Manual',
    rw_cash_in: 'Kas Masuk RW',
    rw_cash_out: 'Kas Keluar RW',
    waste_truck_arrival: 'Truk Sampah Tiba',
    patrol_bundle_submitted: 'Laporan Patroli Wilayah',
    paket_received: 'Titipan Paket Masuk',
    paket_picked_up: 'Paket Telah Diambil',
    correction_submitted: 'Pengajuan Koreksi Absensi',
  }

  const customizableSystemTypes = useMemo(
    () => systemTypes.filter((st) => !isBySystemTriggerEvent(st.event_type)),
    [systemTypes]
  )
  const schedulableSystemTypes = useMemo(
    () => systemTypes.filter((st) => !isBySystemTriggerEvent(st.event_type)),
    [systemTypes]
  )

  // Notifikasi Sistem list ordering: By-System events placed at the very bottom,
  // preserving the relative order of the rest (previous ordering requirement).
  const orderedSystemTypes = useMemo(
    () => sortSystemTypesLast(systemTypes),
    [systemTypes]
  )
  const customTemplates = useMemo(
    () => templates.filter((t) => !isBySystemTriggerEvent(t.event_type)),
    [templates]
  )

  // Load Data
  const loadData = useCallback(async () => {
    setLoading(true)
    setError(null)
    const token = getSessionPair()?.accessToken
    if (!token) {
      setLoading(false)
      return
    }

    try {
      if (isAdmin) {
        const [typesData, tmplData] = await Promise.all([
          apiGetNotificationSystemTypes(token).catch(() => []),
          apiGetNotificationTemplates(token).catch(() => []),
        ])
        setSystemTypes(typesData)
        setTemplates(tmplData)
      } else {
        setSystemTypes([])
        setTemplates([])
      }

      // Also load logs and unread count
      const historyCategory = activeTab === 'mine' ? 'mine' : 'system'
      const historyPromise = isAdmin
        ? apiGetNotificationManagementHistory(token, historyCategory, logsPage, logsPageSize)
        : apiGetNotificationLogs(
            token,
            logsPage,
            logsPageSize,
            logsEventType || undefined,
            logsStatusFilter !== 'all' ? logsStatusFilter : undefined,
          )
      const [logsResp, unreadResp] = await Promise.all([
        historyPromise,
        apiGetNotificationUnreadCount(token).catch(() => ({ unread_count: 0 })),
      ])
      setLogs(logsResp.data || [])
      setLogsTotal(logsResp.pagination?.total || 0)
      setUnreadCount(unreadResp.unread_count)
    } catch (err: any) {
      setError(err?.message || 'Gagal memuat data notifikasi')
    } finally {
      setLoading(false)
    }
  }, [isAdmin, activeTab, logsPage, logsPageSize, logsEventType, logsStatusFilter])

  // ── Schedules ───────────────────────────────────────────────────────────
  const loadSchedules = useCallback(async () => {
    setSchedulesLoading(true)
    setSchedulesError(null)
    const token = getSessionPair()?.accessToken
    if (!token) {
      setSchedulesLoading(false)
      return
    }
    try {
      const data = await apiGetNotificationSchedules(token).catch(() => ({ data: [], pagination: { page: 1, page_size: 15, total: 0, total_pages: 1 } }))
      setSchedules(data.data || [])
    } catch (err: any) {
      setSchedulesError(err?.message || 'Gagal memuat jadwal notifikasi')
    } finally {
      setSchedulesLoading(false)
    }
  }, [])

  const handleSaveSchedule = async (e: React.FormEvent) => {
    e.preventDefault()
    setScheduleFormError(null)
    const token = getSessionPair()?.accessToken
    if (!token) return

    if (!scheduleForm.name.trim()) {
      setScheduleFormError('Nama jadwal wajib diisi')
      return
    }
    if (!scheduleForm.event_type) {
      setScheduleFormError('Jenis notifikasi wajib dipilih')
      return
    }
    if (!scheduleForm.template_id) {
      setScheduleFormError('Template wajib dipilih')
      return
    }
    const isActivityReminder = scheduleForm.event_type === 'activity_reminder'
    if (isActivityReminder) {
      if (!scheduleForm.activity_id) {
        setScheduleFormError('Pilih kegiatan yang valid untuk pengingat ini')
        return
      }
      if (!scheduleForm.execution_at) {
        setScheduleFormError('Pilih waktu pengiriman pengingat')
        return
      }
      const ts = new Date(scheduleForm.execution_at).getTime()
      if (!Number.isFinite(ts) || ts <= Date.now()) {
        setScheduleFormError('Waktu pengiriman harus di masa depan')
        return
      }
    } else if (scheduleForm.send_days.length === 0) {
      setScheduleFormError('Pilih minimal satu tanggal pengiriman')
      return
    }

    setScheduleFormSubmitting(true)
    try {
      const isActivityReminder = scheduleForm.event_type === 'activity_reminder'
      const activityId = isActivityReminder ? (scheduleForm.activity_id || null) : null
      const executionAt = isActivityReminder && scheduleForm.execution_at
        ? new Date(scheduleForm.execution_at).toISOString()
        : null
      const sendDays = isActivityReminder ? [] : scheduleForm.send_days
      const body: ApiCreateNotificationScheduleBody = {
        event_type: scheduleForm.event_type,
        template_id: scheduleForm.template_id,
        name: scheduleForm.name.trim(),
        send_days: sendDays,
        send_hour: scheduleForm.send_hour,
        send_minute: scheduleForm.send_minute,
        timezone: scheduleForm.timezone || 'Asia/Jakarta',
        activity_id: activityId,
        execution_at: executionAt,
      }
      if (editingSchedule) {
        await apiUpdateNotificationSchedule(token, editingSchedule.id, {
          name: scheduleForm.name.trim(),
          is_active: scheduleForm.is_active,
          send_days: sendDays,
          send_hour: scheduleForm.send_hour,
          send_minute: scheduleForm.send_minute,
          timezone: scheduleForm.timezone || 'Asia/Jakarta',
          activity_id: activityId,
          execution_at: executionAt,
        })
      } else {
        await apiCreateNotificationSchedule(token, body)
      }
      scheduleGuard.exitAfterSave(() => {
        setShowScheduleModal(false)
        setEditingSchedule(null)
        setScheduleForm({
          name: '',
          event_type: '',
          template_id: '',
          send_days: [],
          send_hour: 8,
          send_minute: 0,
          timezone: 'Asia/Jakarta',
          is_active: true,
          activity_id: '',
          execution_at: '',
        })
      })
      await loadSchedules()
      setSuccessMsg(`Jadwal ${editingSchedule ? 'diperbarui' : 'dibuat'} berhasil`)
    } catch (err: any) {
      setScheduleFormError(err?.message || 'Gagal menyimpan jadwal notifikasi')
    } finally {
      setScheduleFormSubmitting(false)
    }
  }

  const handleToggleSchedule = async (s: ApiNotificationSchedule) => {
    const token = getSessionPair()?.accessToken
    if (!token) return
    const confirm = window.confirm(
      s.is_active
        ? `Apakah Anda yakin ingin menonaktifkan jadwal "${s.name}"?`
        : `Apakah Anda yakin ingin mengaktifkan jadwal "${s.name}"?`,
    )
    if (!confirm) return
    try {
      await apiToggleNotificationScheduleActive(token, s.id)
      setSchedules((prev) =>
        prev.map((x) => (x.id === s.id ? { ...x, is_active: !x.is_active } : x)),
      )
      setSuccessMsg(`Jadwal "${s.name}" ${s.is_active ? 'dinonaktifkan' : 'diaktifkan'}`)
    } catch (err: any) {
      setError(err?.message || 'Gagal mengubah status jadwal')
    }
  }

  const handleDeleteSchedule = async (id: string) => {
    const confirm = window.confirm('Apakah Anda yakin ingin menghapus jadwal ini?')
    if (!confirm) return
    const token = getSessionPair()?.accessToken
    if (!token) return
    try {
      await apiDeleteNotificationSchedule(token, id)
      setSchedules((prev) => prev.filter((x) => x.id !== id))
      setSuccessMsg('Jadwal berhasil dihapus')
    } catch (err: any) {
      setError(err?.message || 'Gagal menghapus jadwal')
    }
  }

  const markingReadIdsRef = useRef<Set<string>>(new Set())

  const handleMarkAsRead = async (log: ApiNotificationLog) => {
    if (log.is_read) return
    if (markingReadIdsRef.current.has(log.id)) return
    const token = getSessionPair()?.accessToken
    if (!token) return
    markingReadIdsRef.current.add(log.id)
    try {
      await apiMarkNotificationAsRead(token, log.id)
      setLogs((prev) =>
        prev.map((l) => (l.id === log.id ? { ...l, is_read: true, read_at: new Date().toISOString() } : l))
      )
      setUnreadCount((c) => Math.max(0, c - 1))
    } catch {
      // ignore
    } finally {
      markingReadIdsRef.current.delete(log.id)
    }
  }

  const handleMarkAllAsRead = async () => {
    const token = getSessionPair()?.accessToken
    if (!token) return
    try {
      await apiMarkAllNotificationsAsRead(token)
      setLogs((prev) =>
        prev.map((l) => ({ ...l, is_read: true, read_at: l.read_at || new Date().toISOString() }))
      )
      setUnreadCount(0)
      setSuccessMsg('Semua notifikasi ditandai sebagai sudah dibaca')
    } catch (err: any) {
      setError(err?.message || 'Gagal menandai semua notifikasi')
    }
  }

  const handleOpenLogPreview = (log: ApiNotificationLog) => {
    const eventName =
      systemTypes.find((st) => st.event_type === log.event_type)?.name ||
      knownEventNames[log.event_type] ||
      log.event_type
    setPreviewItem({
      id: log.id,
      title: log.title,
      body: log.body,
      eventName,
      eventType: log.event_type,
      dedupKey: log.dedup_key,
      imageUrl: log.image_url || (log as any).payload?.image_url || (log as any).payload?.image,
      payload: (log as any).payload,
    })
    if (!isAdmin || activeTab === 'mine') handleMarkAsRead(log)
  }

  useEffect(() => {
    loadData()
    if (isAdmin) loadSchedules()
  }, [loadData, isAdmin, loadSchedules])

  // Clear toast after 4s
  useEffect(() => {
    if (successMsg) {
      const timer = setTimeout(() => setSuccessMsg(null), 4000)
      return () => clearTimeout(timer)
    }
  }, [successMsg])

  // Open Create Modal
  const handleOpenCreate = (presetEventType?: string) => {
    setFormError(null)
    const ev = presetEventType || customizableSystemTypes[0]?.event_type || 'iuran_payment_reminder'
    const found = systemTypes.find((t) => t.event_type === ev)
    const init = {
      name: found ? `Template ${found.name}` : '',
      event_type: ev,
      title: found?.default_title || '',
      body: found?.default_body || '',
      image_url: '',
    }
    createInitialRef.current = init
    setCreateForm(init)
    setShowCreateModal(true)
  }

  // Open Schedule Create Modal
  // Load upcoming/ongoing published activities when the modal opens or the user switches to activity_reminder.
  useEffect(() => {
    if (!showScheduleModal) return
    const ev = scheduleForm.event_type
    if (ev !== 'activity_reminder') return
    const token = getSessionPair()?.accessToken
    if (!token) return
    let cancelled = false
    apiListActivities(token, { status: 'upcoming', publication_status: 'published', page_size: 100 })
      .then((res) => {
        if (cancelled) return
        const sorted = [...res.data].sort((a, b) => new Date(a.starts_at).getTime() - new Date(b.starts_at).getTime())
        setActivities(sorted)
      })
      .catch(() => setActivities([]))
    return () => { cancelled = true }
    // intentionally depend on modal visibility + event type to avoid over-fetching
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [showScheduleModal, scheduleForm.event_type])

  const handleOpenScheduleCreate = () => {
    setEditingSchedule(null)
    const defaultEv = schedulableSystemTypes[0]?.event_type || 'iuran_payment_reminder'
    const init = {
      name: '',
      event_type: defaultEv,
      template_id: '',
      send_days: [] as number[],
      send_hour: 8,
      send_minute: 0,
      timezone: 'Asia/Jakarta',
      is_active: true,
      activity_id: '',
      execution_at: '',
    }
    scheduleInitialRef.current = init
    setScheduleForm(init)
    setShowScheduleModal(true)
  }

  // Handle Create Submit
  const handleCreateSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    setFormError(null)
    const token = getSessionPair()?.accessToken
    if (!token) return

    if (!createForm.name.trim()) {
      setFormError('Nama template wajib diisi')
      return
    }
    if (!createForm.title.trim()) {
      setFormError('Judul notifikasi wajib diisi')
      return
    }
    if (!createForm.body.trim()) {
      setFormError('Isi pesan notifikasi wajib diisi')
      return
    }

    setFormSubmitting(true)
    try {
      const created = await apiCreateNotificationTemplate(token, {
        name: createForm.name.trim(),
        event_type: createForm.event_type,
        title: createForm.title.trim(),
        body: createForm.body.trim(),
        channel: 'push',
        image_url: createForm.image_url ? createForm.image_url.trim() : undefined,
      })
      setTemplates((prev) => [created, ...prev])
      createTemplateGuard.exitAfterSave(() => setShowCreateModal(false))
      setSuccessMsg(`Template "${created.name}" berhasil dibuat`)
    } catch (err: any) {
      setFormError(err?.message || 'Gagal membuat template notifikasi')
    } finally {
      setFormSubmitting(false)
    }
  }

  // Open Edit Modal
  const handleOpenEdit = (t: ApiNotificationTemplate) => {
    setFormError(null)
    setEditingTemplate(t)
    const init = {
      name: t.name,
      title: t.title,
      body: t.body,
      image_url: t.image_url || '',
      is_active: t.is_active,
    }
    editInitialRef.current = init
    setEditForm(init)
  }

  // Handle Edit Submit
  const handleEditSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!editingTemplate) return
    setFormError(null)
    const token = getSessionPair()?.accessToken
    if (!token) return

    if (!editForm.name.trim()) {
      setFormError('Nama template wajib diisi')
      return
    }
    if (!editForm.title.trim()) {
      setFormError('Judul notifikasi wajib diisi')
      return
    }
    if (!editForm.body.trim()) {
      setFormError('Isi pesan notifikasi wajib diisi')
      return
    }

    setFormSubmitting(true)
    try {
      const updated = await apiUpdateNotificationTemplate(token, editingTemplate.id, {
        name: editForm.name.trim(),
        title: editForm.title.trim(),
        body: editForm.body.trim(),
        image_url: editForm.image_url.trim() || null,
        is_active: editForm.is_active,
      })
      setTemplates((prev) => prev.map((item) => (item.id === updated.id ? updated : item)))
      editTemplateGuard.exitAfterSave(() => setEditingTemplate(null))
      setSuccessMsg(`Template "${updated.name}" berhasil diperbarui`)
    } catch (err: any) {
      setFormError(err?.message || 'Gagal memperbarui template notifikasi')
    } finally {
      setFormSubmitting(false)
    }
  }

  // Handle Image File Upload to RustFS
  const handleFileUpload = async (e: React.ChangeEvent<HTMLInputElement>, targetForm: 'create' | 'edit') => {
    const file = e.target.files?.[0]
    if (!file) return
    if (file.size > 5 * 1024 * 1024) {
      setUploadingImage(false)
      setFormError('Gambar maksimal 5 MB')
      e.target.value = ''
      return
    }
    const token = getSessionPair()?.accessToken
    if (!token) return

    const eventType = targetForm === 'create' ? createForm.event_type : editingTemplate?.event_type
    if (!eventType) return

    setUploadingImage(true)
    setFormError(null)
    try {
      const resp = await apiUploadNotificationImage(token, eventType, file)
      if (targetForm === 'create') {
        setCreateForm((prev) => ({ ...prev, image_url: resp.image_url }))
      } else {
        setEditForm((prev) => ({ ...prev, image_url: resp.image_url }))
      }
    } catch (err: any) {
      setFormError(err?.message || 'Gagal mengunggah gambar')
    } finally {
      setUploadingImage(false)
      e.target.value = ''
    }
  }

  // Handle Test Push (Super Admin Only)
  const handleTestPush = async (eventType: string, title: string, body: string, imageUrl?: string) => {
    const token = getSessionPair()?.accessToken
    if (!token) return
    setTestPushSubmitting(true)
    setError(null)
    setSuccessMsg(null)
    try {
      const resp = await apiTestPush(token, {
        event_type: eventType,
        title,
        body,
        image_url: imageUrl || undefined,
      })
      setSuccessMsg(`Uji notifikasi berhasil dikirim (${resp.dispatched_count} perangkat aktif Anda).`)
    } catch (err: any) {
      setError(err?.message || 'Gagal mengirim uji notifikasi')
    } finally {
      setTestPushSubmitting(false)
    }
  }

  // Handle Broadcast Push to all RT residents
  const handleBroadcastPush = async () => {
    if (!confirmBroadcastItem) return
    const token = getSessionPair()?.accessToken
    if (!token) return
    setBroadcastSubmitting(true)
    setError(null)
    setSuccessMsg(null)
    try {
      const payload = {
        title: confirmBroadcastItem.title,
        body: confirmBroadcastItem.body,
        image_url: confirmBroadcastItem.image_url || undefined,
      }
      if (confirmBroadcastItem.event_type === 'manual_push_rt_perangkat') {
        await apiTriggerManualPushRTPerangkat(token, payload)
        setSuccessMsg('Notifikasi berhasil disiarkan ke perangkat RT!')
      } else {
        await apiTriggerManualPush(token, payload)
        setSuccessMsg('Notifikasi berhasil disiarkan ke seluruh warga RT!')
      }
      setConfirmBroadcastItem(null)
      loadData()
    } catch (err: any) {
      setError(err?.message || 'Gagal menyiarkan notifikasi')
    } finally {
      setBroadcastSubmitting(false)
    }
  }

  // Handle Toggle Active
  const handleToggleActive = async (t: ApiNotificationTemplate) => {
    const token = getSessionPair()?.accessToken
    if (!token) return

    try {
      const updated = await apiToggleNotificationTemplateActive(token, t.id)
      setTemplates((prev) => prev.map((item) => (item.id === updated.id ? updated : item)))
      setSuccessMsg(`Status template "${updated.name}" diubah menjadi ${updated.is_active ? 'Aktif' : 'Nonaktif'}`)
    } catch (err: any) {
      setError(err?.message || 'Gagal mengubah status template')
    }
  }

  // Handle Delete Submit
  const handleDeleteSubmit = async () => {
    if (!deletingTemplate) return
    const token = getSessionPair()?.accessToken
    if (!token) return

    setFormSubmitting(true)
    try {
      await apiDeleteNotificationTemplate(token, deletingTemplate.id)
      setTemplates((prev) => prev.filter((item) => item.id !== deletingTemplate.id))
      setSuccessMsg(`Template "${deletingTemplate.name}" berhasil dihapus`)
      setDeletingTemplate(null)
    } catch (err: any) {
      setError(err?.message || 'Gagal menghapus template')
    } finally {
      setFormSubmitting(false)
    }
  }

  const handleResetSubmit = async () => {
    if (!resettingTemplate) return
    const token = getSessionPair()?.accessToken
    if (!token) return

    setFormSubmitting(true)
    try {
      const result = await apiResetNotificationTemplate(token, resettingTemplate.id)
      setSuccessMsg(result.message || 'Template berhasil direset ke pengaturan default')
      setResettingTemplate(null)
      // Update templates list with new defaults
      setTemplates((prev) =>
        prev.map((t) =>
          t.id === resettingTemplate.id
            ? { ...t, title: result.title, body: result.body, image_url: result.image_url, variables: result.allowed_variables }
            : t
        )
      )
      // Also update editing form if editing this template
      if (editingTemplate?.id === resettingTemplate.id) {
        setEditForm((prev) => ({
          ...prev,
          title: result.title,
          body: result.body,
          image_url: result.image_url || '',
        }))
      }
      await loadData()
    } catch (err: any) {
      setError(err?.message || 'Gagal mereset template')
    } finally {
      setFormSubmitting(false)
    }
  }

  // Active variables for create form
  const createAllowedVars = useMemo(() => {
    const found = systemTypes.find((t) => t.event_type === createForm.event_type)
    return found?.allowed_variables || []
  }, [systemTypes, createForm.event_type])

  // Active variables for edit form
  const editAllowedVars = useMemo(() => {
    if (!editingTemplate) return []
    const found = systemTypes.find((t) => t.event_type === editingTemplate.event_type)
    return found?.allowed_variables || []
  }, [systemTypes, editingTemplate])

  return (
    <div style={{ padding: '1px 1px' }}>
      {/* Header */}
      <div className="sf-page-header-surface">
        <div className="sf-page-header-left">
          <span className="sf-page-header-icon">
            <BellOutlined style={{ fontSize: 16 }} />
          </span>
          <div className="sf-page-header-copy">
            <div className="sf-page-header-title-text">{isAdmin ? 'Kelola Notifikasi' : 'Notifikasi'}</div>
            <div className="sf-page-header-subtitle">
              {isAdmin
                ? 'Pusat Pengelolaan Notifikasi Sistem, Template Pesan, dan Riwayat Pengiriman RT'
                : 'Riwayat Notifikasi dan Pengumuman Warga RT'}
            </div>
          </div>
        </div>
        <div className="sf-page-header-actions">
          <button
            type="button"
            className="sf-btn-outline"
            onClick={loadData}
            title="Muat ulang data"
          >
            <ReloadOutlined style={{ marginRight: 6 }} /> Segarkan
          </button>
        </div>
      </div>

      {/* Alert Banners */}
      {error && (
        <div style={{ padding: 12, background: 'rgba(242, 73, 92, 0.1)', border: '1px solid var(--sf-danger)', borderRadius: 6, color: 'var(--sf-danger)', marginBottom: 16 }}>
          {error}
        </div>
      )}
      {successMsg && (
        <div style={{ padding: 12, background: 'rgba(115, 191, 105, 0.12)', border: '1px solid var(--sf-success)', borderRadius: 6, color: 'var(--sf-success)', marginBottom: 16 }}>
          {successMsg}
        </div>
      )}

      {/* Tabs (Rendered for Admins only) */}
      {isAdmin ? (
        <div style={{ marginTop: 4, marginBottom: 16 }}>
          {/* Top-level tabs: TEMPLATES / RIWAYAT SISTEM / RIWAYAT SAYA */}
          <div
            style={{
              display: 'flex',
              gap: 4,
              borderBottom: '1px solid var(--sf-border)',
            }}
          >
            {[
              { key: 'templates', label: 'TEMPLATE', icon: <BellOutlined /> },
              { key: 'logs', label: 'RIWAYAT SISTEM', icon: <HistoryOutlined /> },
              { key: 'mine', label: 'RIWAYAT SAYA', icon: <HistoryOutlined /> },
            ].map((tab) => {
              const selected = tab.key === 'templates'
                ? activeTab === 'system' || activeTab === 'templates' || activeTab === 'schedules'
                : activeTab === tab.key
              return (
                <button
                  key={tab.key}
                  type="button"
                  onClick={() => {
                    if (tab.key === 'logs' || tab.key === 'mine') setLogsPage(1)
                    setActiveTab(tab.key as typeof activeTab)
                  }}
                  style={{
                    display: 'flex',
                    gap: 6,
                    padding: '10px 16px',
                    fontSize: 13,
                    fontWeight: selected ? 600 : 400,
                    fontStyle: 'normal',
                    color: selected ? 'var(--sf-accent)' : 'var(--sf-text-muted)',
                    border: 'none',
                    borderBottom: selected ? '2px solid var(--sf-accent)' : '2px solid transparent',
                    borderRadius: 'var(--sf-radius-sm) var(--sf-radius-sm) 0 0',
                    background: selected ? 'var(--sf-surface-hover)' : 'transparent',
                    cursor: 'pointer',
                    transition: 'all 0.2s ease',
                  }}
                >
                  {tab.icon}
                  {tab.label}
                </button>
              )
            })}
          </div>
          {/* Sub-tabs: NOTIFIKASI SISTEM / TEMPLATE KUSTOM / PENJADWALAN */}
          {(activeTab === 'system' || activeTab === 'templates' || activeTab === 'schedules') && (
            <div
              style={{
                display: 'flex',
                gap: 4,
                margin: '12px 0 0 0',
              }}
            >
              {[
                { key: 'system', label: `NOTIFIKASI SISTEM (${systemTypes.length})`, icon: <AppstoreOutlined /> },
                { key: 'templates', label: `TEMPLATE KUSTOM (${customTemplates.length})`, icon: <BellOutlined /> },
                { key: 'schedules', label: `PENJADWALAN (${schedules.length})`, icon: <ScheduleOutlined /> },
              ].map((tab) => (
                <button
                  key={tab.key}
                  type="button"
                  onClick={() => setActiveTab(tab.key as typeof activeTab)}
                  style={{
                    display: 'flex',
                    gap: 6,
                    padding: '10px 16px',
                    fontSize: 13,
                    fontWeight: activeTab === tab.key ? 600 : 400,
                    fontStyle: 'normal',
                    color: activeTab === tab.key ? 'var(--sf-accent)' : 'var(--sf-text-muted)',
                    border: 'none',
                    borderBottom: activeTab === tab.key ? '2px solid var(--sf-accent)' : '2px solid transparent',
                    borderRadius: 'var(--sf-radius-sm) var(--sf-radius-sm) 0 0',
                    background: activeTab === tab.key ? 'var(--sf-surface-hover)' : 'transparent',
                    cursor: 'pointer',
                    transition: 'all 0.2s ease',
                  }}
                >
                  {tab.icon}
                  {tab.label}
                </button>
              ))}
            </div>
          )}
        </div>
      ) : (
        <div className="sf-content-surface" style={{ padding: '0 20px', marginBottom: 16 }}>
          <div className="sf-list-toolbar">
            <div className="sf-list-toolbar-left">
              <span style={{ fontSize: 15, fontWeight: 600, color: 'var(--sf-text)', display: 'flex', alignItems: 'center', gap: 8 }}>
                RIWAYAT NOTIFIKASI
                {unreadCount > 0 && (
                  <Badge variant="blue">{unreadCount} belum dibaca</Badge>
                )}
              </span>
            </div>
          </div>
        </div>
      )}

      {loading ? (
        <div style={{ textAlign: 'center', padding: '40px 0', color: 'var(--sf-text-muted)' }}>
          Memuat data notifikasi...
        </div>
      ) : (
        <>
          {/* TAB 1: NOTIFIKASI SISTEM */}
          {activeTab === 'system' && (
            <div>
              <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(320px, 1fr))', gap: 16 }}>
                {orderedSystemTypes.map((st) => (
                  <div
                    key={st.event_type}
                    style={{
                      background: 'var(--sf-card-bg)',
                      border: '1px solid var(--sf-border)',
                      borderRadius: 'var(--sf-radius-md)',
                      padding: 16,
                      display: 'flex',
                      flexDirection: 'column',
                      justifyContent: 'space-between',
                    }}
                  >
                    <div>
                      <div style={{ display: 'flex', alignItems: 'flex-start', justifyContent: 'space-between', gap: 8, marginBottom: 8 }}>
                        <div style={{ fontWeight: 600, fontSize: 16, color: 'var(--sf-text)' }}>
                          {st.name}
                        </div>
                        <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'flex-end', gap: 6 }}>
                          <TriggerCategoryBadge eventType={st.event_type} />
                        </div>
                      </div>

                      <div style={{ fontSize: 13, color: 'var(--sf-text-muted)', marginBottom: 12 }}>
                        {st.trigger}
                      </div>

                      <div style={{ fontSize: 12, background: 'rgba(0,0,0,0.03)', padding: 10, borderRadius: 6, marginBottom: 12 }}>
                        <div style={{ fontWeight: 600, color: 'var(--sf-text-muted)', marginBottom: 2 }}>Penerima:</div>
                        <div style={{ color: 'var(--sf-text)' }}>{st.recipients_rule}</div>
                      </div>

                      <div style={{ fontSize: 12, borderLeft: '3px solid var(--sf-accent)', paddingLeft: 8, marginBottom: 12 }}>
                        <div style={{ fontWeight: 600, color: 'var(--sf-text)' }}>{st.default_title}</div>
                        <div style={{ color: 'var(--sf-text-muted)' }}>
                          {renderNotificationBody(st.default_body, st.event_type)}
                        </div>
                      </div>

                      {st.allowed_variables.length > 0 && (
                        <div style={{ display: 'flex', flexWrap: 'wrap', gap: 4, marginBottom: 12 }}>
                          {st.allowed_variables.map((v) => (
                            <span key={v} style={{ fontSize: 11, background: 'var(--sf-tag-bg, rgba(255,255,255,0.08))', padding: '2px 6px', borderRadius: 4, fontFamily: 'monospace' }}>
                              {'{{' + v + '}}'}
                            </span>
                          ))}
                        </div>
                      )}
                    </div>

                    <div style={{ display: 'flex', flexDirection: 'column', gap: 6, marginTop: 8 }}>
                      <div style={{ display: 'flex', gap: 8 }}>
                        <button
                          type="button"
                          style={{
                            flex: 1,
                            padding: '8px 20px',
                            fontSize: 13,
                            fontWeight: 600,
                            fontFamily: 'inherit',
                            color: '#fff',
                            background: '#3b82f6',
                            border: 'none',
                            borderRadius: 'var(--sf-radius-sm)',
                            cursor: 'pointer',
                            transition: 'background 150ms ease',
                          }}
                          onClick={() => setPreviewItem({ title: st.default_title, body: st.default_body, eventName: st.name, eventType: st.event_type })}
                        >
                          Preview Banner
                        </button>
                        {!isBySystemTriggerEvent(st.event_type) && (
                          <button
                            type="button"
                            className="sf-btn-primary"
                            style={{ flex: 1 }}
                            onClick={() => handleOpenCreate(st.event_type)}
                          >
                            Kustomisasi
                          </button>
                        )}
                        {isBySystemTriggerEvent(st.event_type) && isAdmin && (
                          <button
                            type="button"
                            className="sf-btn-primary"
                            style={{ flex: 1 }}
                            onClick={() => handleOpenCreate(st.event_type)}
                          >
                            Kustomisasi
                          </button>
                        )}
                      </div>

                    </div>
                  </div>
                ))}
              </div>
            </div>
          )}

          {/* TAB 2: TEMPLATE KUSTOM */}
          {activeTab === 'templates' && (
            <div>
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 16 }}>
                <div>
                  <div style={{ fontWeight: 600, fontSize: 16, color: 'var(--sf-text)' }}>
                    Template Notifikasi ({customTemplates.length})
                  </div>
                  <div style={{ fontSize: 13, color: 'var(--sf-text-muted)' }}>
                    Kelola template pesan kustom untuk notifikasi push RT.
                  </div>
                </div>
                {isAdmin && (
                  <button
                    type="button"
                    className="sf-btn-primary"
                    onClick={() => handleOpenCreate()}
                  >
                    <PlusOutlined style={{ marginRight: 6 }} /> Tambah Template
                  </button>
                )}
              </div>
              {customTemplates.length === 0 ? (
                <div style={{ textAlign: 'center', padding: '60px 20px', background: 'var(--sf-card-bg)', border: '1px dashed var(--sf-border)', borderRadius: 8 }}>
                  <BellOutlined style={{ fontSize: 36, color: 'var(--sf-text-muted)', marginBottom: 12 }} />
                  <div style={{ fontSize: 16, fontWeight: 600, color: 'var(--sf-text)', marginBottom: 4 }}>
                    Belum Ada Template Kustom
                  </div>
                  <div style={{ fontSize: 13, color: 'var(--sf-text-muted)', marginBottom: 16, maxWidth: 440, margin: '0 auto 16px' }}>
                    Sistem saat ini menggunakan pesan default standar Urena. Anda dapat menambahkan template kustom untuk mengubah judul dan isi pesan notifikasi push.
                  </div>
                  <button
                    type="button"
                    className="sf-btn-primary"
                    onClick={() => handleOpenCreate()}
                  >
                    <PlusOutlined style={{ marginRight: 6 }} /> Buat Template Pertama
                  </button>
                </div>
              ) : (
                <div style={{ overflowX: 'auto', background: 'var(--sf-card-bg)', border: '1px solid var(--sf-border)', borderRadius: 8 }}>
                  <table style={{ width: '100%', borderCollapse: 'collapse', textAlign: 'left', fontSize: 13 }}>
                    <thead>
                      <tr style={{ borderBottom: '1px solid var(--sf-border)', background: 'rgba(0,0,0,0.02)' }}>
                        <th style={{ padding: '12px 16px', fontWeight: 600 }}>Nama Template</th>
                        <th style={{ padding: '12px 16px', fontWeight: 600 }}>Jenis Notifikasi</th>
                        <th style={{ padding: '12px 16px', fontWeight: 600 }}>Judul & Pesan</th>
                        <th style={{ padding: '12px 16px', fontWeight: 600 }}>Status</th>
                        <th style={{ padding: '12px 16px', fontWeight: 600, textAlign: 'right' }}>Aksi</th>
                      </tr>
                    </thead>
                    <tbody>
                      {customTemplates.map((t) => (
                        <tr key={t.id} style={{ borderBottom: '1px solid var(--sf-border)' }}>
                          <td style={{ padding: '14px 16px', fontWeight: 600, color: 'var(--sf-text)' }}>
                            {t.name}
                          </td>
                          <td style={{ padding: '14px 16px' }}>
                            <Badge variant={getNotificationBadgeVariant(t.event_type)}>
                              {systemTypes.find((st) => st.event_type === t.event_type)?.name || t.event_type}
                            </Badge>
                          </td>
                          <td style={{ padding: '14px 16px', maxWidth: 360 }}>
                            <div style={{ display: 'flex', alignItems: 'center', gap: 6, marginBottom: 2 }}>
                              <span style={{ fontWeight: 600, color: 'var(--sf-text)' }}>{t.title}</span>
                              {t.image_url && <PictureOutlined style={{ color: 'var(--sf-accent)', fontSize: 13 }} title="Memiliki lampiran gambar" />}
                            </div>
                            <div style={{ color: 'var(--sf-text-muted)', whiteSpace: 'nowrap', overflow: 'hidden', textOverflow: 'ellipsis' }}>
                              {renderNotificationBody(t.body, t.event_type)}
                            </div>
                          </td>
                          <td style={{ padding: '14px 16px' }}>
                            {t.is_active ? (
                              <Badge variant="green">Aktif</Badge>
                            ) : (
                              <Badge variant="gray">Tidak Aktif</Badge>
                            )}
                          </td>
                          <td style={{ padding: '14px 16px', textAlign: 'right' }}>
                            <div style={{ display: 'flex', gap: 6, justifyContent: 'flex-end' }}>
                              <button
                                type="button"
                                className="sf-btn-outline"
                                style={{ padding: '4px 8px', fontSize: 12 }}
                                onClick={() => setPreviewItem({ title: t.title, body: t.body, eventName: t.name, eventType: t.event_type, imageUrl: t.image_url })}
                                title="Lihat Tampilan Banner"
                              >
                                <MobileOutlined />
                              </button>
                              {(t.event_type === 'waste_truck_arrival' || t.event_type === 'manual_push' || t.event_type === 'manual_push_rt_perangkat') && isSuperAdmin && (
                                <button
                                  type="button"
                                  className="sf-btn-outline"
                                  style={{ padding: '4px 8px', fontSize: 12, color: 'var(--sf-accent)' }}
                                  onClick={() => handleTestPush(t.event_type, t.title, t.body, t.image_url || undefined)}
                                  disabled={testPushSubmitting}
                                  title="Test Notifikasi (Hanya Super Admin)"
                                >
                                  <ExperimentOutlined />
                                </button>
                              )}
                              {(t.event_type === 'waste_truck_arrival' || t.event_type === 'manual_push' || t.event_type === 'manual_push_rt_perangkat') && (
                                <button
                                  type="button"
                                  className="sf-btn-outline"
                                  style={{ padding: '4px 8px', fontSize: 12, color: 'var(--sf-success)' }}
                                  onClick={() => setConfirmBroadcastItem({ event_type: t.event_type, title: t.title, body: t.body, image_url: t.image_url || undefined })}
                                  disabled={broadcastSubmitting}
                                  title="Kirim Notifikasi Siaran ke Warga"
                                >
                                  <SendOutlined />
                                </button>
                              )}
                              <button
                                type="button"
                                className="sf-btn-outline"
                                style={{ padding: '4px 8px', fontSize: 12 }}
                                onClick={() => handleToggleActive(t)}
                                title={t.is_active ? 'Nonaktifkan template' : 'Aktifkan template'}
                              >
                                {t.is_active ? <StopOutlined style={{ color: 'var(--sf-warning)' }} /> : <CheckCircleOutlined style={{ color: 'var(--sf-success)' }} />}
                              </button>
                              <button
                                type="button"
                                className="sf-btn-outline"
                                style={{ padding: '4px 8px', fontSize: 12 }}
                                onClick={() => handleOpenEdit(t)}
                                title="Edit template"
                              >
                                <EditOutlined />
                              </button>
                              <button
                                type="button"
                                className="sf-btn-outline"
                                style={{ padding: '4px 8px', fontSize: 12, color: 'var(--sf-danger)' }}
                                onClick={() => setDeletingTemplate(t)}
                                title="Hapus template"
                              >
                                <DeleteOutlined />
                              </button>
                            </div>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </div>
          )}

          {/* TAB 4: PENJADWALAN NOTIFIKASI */}
          {activeTab === 'schedules' && (
            <div>
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 16 }}>
                <div>
                  <div style={{ fontWeight: 600, fontSize: 16, color: 'var(--sf-text)' }}>
                    Jadwal Notifikasi ({schedules.length})
                  </div>
                  <div style={{ fontSize: 13, color: 'var(--sf-text-muted)' }}>
                    Atur jadwal pengiriman notifikasi pengingat secara otomatis.
                  </div>
                </div>
                {isAdmin && (
                  <button
                    type="button"
                    className="sf-btn-primary"
                    onClick={handleOpenScheduleCreate}
                  >
                    <PlusOutlined style={{ marginRight: 6 }} /> Tambah Jadwal
                  </button>
                )}
              </div>
              {schedulesLoading ? (
                <div style={{ textAlign: 'center', padding: '40px 0', color: 'var(--sf-text-muted)' }}>
                  Memuat jadwal notifikasi...
                </div>
              ) : schedulesError ? (
                <div style={{ textAlign: 'center', padding: '40px 0', color: 'var(--sf-danger)' }}>
                  {schedulesError}
                  <button
                    type="button"
                    onClick={loadSchedules}
                    style={{ marginTop: 12, padding: '6px 12px', background: 'var(--sf-accent)', color: '#fff', border: 'none', borderRadius: 4, cursor: 'pointer' }}
                  >
                    Coba Lagi
                  </button>
                </div>
              ) : schedules.length === 0 ? (
                <div style={{ textAlign: 'center', padding: '60px 20px', background: 'var(--sf-card-bg)', border: '1px dashed var(--sf-border)', borderRadius: 8 }}>
                  <ScheduleOutlined style={{ fontSize: 36, color: 'var(--sf-text-muted)', marginBottom: 12 }} />
                  <div style={{ fontSize: 16, fontWeight: 600, color: 'var(--sf-text)', marginBottom: 4 }}>
                    Belum Ada Jadwal Notifikasi
                  </div>
                  <div style={{ fontSize: 13, color: 'var(--sf-text-muted)', marginBottom: 16, maxWidth: 440, margin: '0 auto 16px' }}>
                    Buat jadwal untuk mengirim notifikasi otomatis (misal pengingat pembayaran iuran) sesuai tanggal dan jam yang ditentukan.
                  </div>
                  <button
                    type="button"
                    className="sf-btn-primary"
                    onClick={() => {
                      setEditingSchedule(null)
                      const defaultEv = schedulableSystemTypes[0]?.event_type || 'iuran_payment_reminder'
                      const init = {
                        name: '',
                        event_type: defaultEv,
                        template_id: '',
                        send_days: [] as number[],
                        send_hour: 8,
                        send_minute: 0,
                        timezone: 'Asia/Jakarta',
                        is_active: true,
                        activity_id: '',
                        execution_at: '',
                      }
                      scheduleInitialRef.current = init
                      setScheduleForm(init)
                      setShowScheduleModal(true)
                    }}
                  >
                    <PlusOutlined style={{ marginRight: 6 }} /> Buat Jadwal Pertama
                  </button>
                </div>
              ) : (
                <div style={{ overflowX: 'auto', background: 'var(--sf-card-bg)', border: '1px solid var(--sf-border)', borderRadius: 8 }}>
                  <table style={{ width: '100%', borderCollapse: 'collapse', textAlign: 'left', fontSize: 13 }}>
                    <thead>
                      <tr style={{ borderBottom: '1px solid var(--sf-border)', background: 'rgba(0,0,0,0.02)' }}>
                        <th style={{ padding: '12px 16px', fontWeight: 600 }}>Nama Jadwal</th>
                        <th style={{ padding: '12px 16px', fontWeight: 600 }}>Jenis Notifikasi</th>
                        <th style={{ padding: '12px 16px', fontWeight: 600 }}>Template</th>
                        <th style={{ padding: '12px 16px', fontWeight: 600 }}>Tanggal Pengiriman</th>
                        <th style={{ padding: '12px 16px', fontWeight: 600 }}>Jam</th>
                        <th style={{ padding: '12px 16px', fontWeight: 600 }}>Timezone</th>
                        <th style={{ padding: '12px 16px', fontWeight: 600 }}>Status</th>
                        <th style={{ padding: '12px 16px', fontWeight: 600, textAlign: 'right' }}>Terakhir Dieksekusi</th>
                        <th style={{ padding: '12px 16px', fontWeight: 600, textAlign: 'right' }}>Aksi</th>
                      </tr>
                    </thead>
                    <tbody>
                      {schedules.map((s) => {
                        const eventName =
                          systemTypes.find((st) => st.event_type === s.event_type)?.name ||
                          knownEventNames[s.event_type] ||
                          s.event_type
                        const templateName = templates.find((t) => t.id === s.template_id)?.name || s.template_id
                        const days = s.send_days.join(', ')
                        const timeStr = `${s.send_hour.toString().padStart(2, '0')}:${s.send_minute.toString().padStart(2, '0')}`
                        return (
                          <tr key={s.id} style={{ borderBottom: '1px solid var(--sf-border)' }}>
                            <td style={{ padding: '12px 16px', fontWeight: 600, color: 'var(--sf-text)' }}>{s.name}</td>
                            <td style={{ padding: '12px 16px' }}>
                              <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'flex-start', gap: 6 }}>
                                <Badge variant={getNotificationBadgeVariant(s.event_type)}>{eventName}</Badge>
                                <TriggerCategoryBadge eventType={s.event_type} />
                              </div>
                            </td>
                            <td style={{ padding: '12px 16px', fontSize: 12, color: 'var(--sf-text-muted)' }}>{templateName}</td>
                            <td style={{ padding: '12px 16px', fontSize: 12 }}>{days}</td>
                            <td style={{ padding: '12px 16px', fontSize: 12 }}>{timeStr}</td>
                            <td style={{ padding: '12px 16px', fontSize: 12 }}>{s.timezone}</td>
                            <td style={{ padding: '12px 16px' }}>
                              {s.is_active ? <Badge variant="green">Aktif</Badge> : <Badge variant="gray">Nonaktif</Badge>}
                            </td>
                            <td style={{ padding: '12px 16px', fontSize: 12, color: 'var(--sf-text-muted)' }}>
                              {!s.last_executed_at && !s.last_executed_status ? (
                                <span>-</span>
                              ) : (
                                <div style={{ display: 'flex', flexDirection: 'column', gap: 2 }}>
                                  <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                                    <span>
                                      {formatJakartaDateTime(s.last_executed_at)}
                                    </span>
                                    {s.last_executed_status && (
                                      <span
                                        style={{
                                          fontSize: 10,
                                          fontWeight: 600,
                                          padding: '1px 6px',
                                          borderRadius: 4,
                                          background:
                                            s.last_executed_status === 'success'
                                              ? 'rgba(34, 197, 94, 0.12)'
                                              : s.last_executed_status === 'partial'
                                              ? 'rgba(234, 179, 8, 0.15)'
                                              : s.last_executed_status === 'no_device'
                                              ? 'rgba(59, 130, 246, 0.12)'
                                              : s.last_executed_status === 'no_recipients'
                                              ? 'rgba(107, 114, 128, 0.12)'
                                              : 'rgba(239, 68, 68, 0.12)',
                                          color:
                                            s.last_executed_status === 'success'
                                              ? 'var(--sf-success)'
                                              : s.last_executed_status === 'partial'
                                              ? '#d97706'
                                              : s.last_executed_status === 'no_device'
                                              ? '#2563eb'
                                              : s.last_executed_status === 'no_recipients'
                                              ? 'var(--sf-text-muted)'
                                              : 'var(--sf-danger)',
                                          border: `1px solid ${
                                            s.last_executed_status === 'success'
                                              ? 'rgba(34, 197, 94, 0.25)'
                                              : s.last_executed_status === 'partial'
                                              ? 'rgba(234, 179, 8, 0.3)'
                                              : s.last_executed_status === 'no_device'
                                              ? 'rgba(59, 130, 246, 0.25)'
                                              : s.last_executed_status === 'no_recipients'
                                              ? 'rgba(107, 114, 128, 0.25)'
                                              : 'rgba(239, 68, 68, 0.25)'
                                          }`,
                                          textTransform: 'uppercase',
                                        }}
                                        title={s.last_executed_error || undefined}
                                      >
                                        {s.last_executed_status === 'success'
                                          ? 'BERHASIL'
                                          : s.last_executed_status === 'partial'
                                          ? 'SEBAGIAN'
                                          : s.last_executed_status === 'no_device'
                                          ? 'IN-APP'
                                          : s.last_executed_status === 'no_recipients'
                                          ? 'NIHIL'
                                          : 'GAGAL'}
                                      </span>
                                    )}
                                  </div>
                                  {s.last_executed_summary && (
                                    <span style={{ fontSize: 11, color: 'var(--sf-text-muted)' }}>
                                      {s.last_executed_status === 'no_recipients'
                                        ? 'Tidak ada penerima memenuhi kriteria'
                                        : s.last_executed_status === 'no_device'
                                        ? `${s.last_executed_summary.no_device_count} warga (tanpa perangkat)`
                                        : `${s.last_executed_summary.sent_count} terkirim${
                                            s.last_executed_summary.failed_count > 0 ? `, ${s.last_executed_summary.failed_count} gagal` : ''
                                          }${s.last_executed_summary.no_device_count > 0 ? `, ${s.last_executed_summary.no_device_count} tanpa perangkat` : ''}`}
                                    </span>
                                  )}
                                  {s.last_executed_error && !s.last_executed_summary && (
                                    <span style={{ fontSize: 11, color: 'var(--sf-danger)' }} title={s.last_executed_error}>
                                      {s.last_executed_error}
                                    </span>
                                  )}
                                </div>
                              )}
                            </td>
                            <td style={{ padding: '12px 16px', textAlign: 'right' }}>
                              <div style={{ display: 'flex', gap: 6, justifyContent: 'flex-end' }}>
                                {s.template_id && (
                                  <button
                                    type="button"
                                    className="sf-btn-outline"
                                    style={{ padding: '4px 8px', fontSize: 12 }}
                                    onClick={() => {
                                      const template = templates.find((t) => t.id === s.template_id)
                                      if (template) {
                                        setPreviewItem({
                                          title: template.title,
                                          body: template.body,
                                          eventName: s.name,
                                          eventType: s.event_type,
                                          dedupKey: `schedule:${s.id}`,
                                          imageUrl: template.image_url,
                                        })
                                      }
                                    }}
                                    title="Lihat Tampilan Banner"
                                  >
                                    <MobileOutlined />
                                  </button>
                                )}
                                <button
                                  type="button"
                                  className="sf-btn-outline"
                                  style={{ padding: '4px 8px', fontSize: 12 }}
                                  onClick={() => {
                                    setEditingSchedule(s)
                                    const init = {
                                      name: s.name,
                                      event_type: s.event_type,
                                      template_id: s.template_id ?? '',
                                      send_days: s.send_days,
                                      send_hour: s.send_hour,
                                      send_minute: s.send_minute,
                                      timezone: s.timezone,
                                      is_active: s.is_active,
                                      activity_id: s.activity_id ?? '',
                                      execution_at: toLocalDateTimeInput(s.execution_at),
                                    }
                                    scheduleInitialRef.current = init
                                    setScheduleForm(init)
                                    setShowScheduleModal(true)
                                  }}
                                  title="Edit jadwal"
                                >
                                  <EditOutlined />
                                </button>
                                <button
                                  type="button"
                                  className="sf-btn-outline"
                                  style={{ padding: '4px 8px', fontSize: 12 }}
                                  onClick={() => handleToggleSchedule(s)}
                                  title={s.is_active ? 'Nonaktifkan jadwal' : 'Aktifkan jadwal'}
                                >
                                  {s.is_active ? <StopOutlined style={{ color: 'var(--sf-warning)' }} /> : <CheckCircleOutlined style={{ color: 'var(--sf-success)' }} />}
                                </button>
                                <button
                                  type="button"
                                  className="sf-btn-outline"
                                  style={{ padding: '4px 8px', fontSize: 12, color: 'var(--sf-danger)' }}
                                  onClick={() => handleDeleteSchedule(s.id)}
                                  title="Hapus jadwal"
                                >
                                  <DeleteOutlined />
                                </button>
                              </div>
                            </td>
                          </tr>
                        )
                      })}
                    </tbody>
                  </table>
                </div>
              )}
            </div>
          )}
        </>
      )}

          {/* TAB 3: RIWAYAT PENGIRIMAN */}
          {(activeTab === 'logs' || activeTab === 'mine') && (
            <div>
              {/* Filter bar */}
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 12, flexWrap: 'wrap', gap: 12 }}>
                {!isAdmin && (
                  <div style={{ display: 'flex', gap: 12, alignItems: 'center', flexWrap: 'wrap' }}>
                  <div style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
                    <span style={{ fontSize: 13, color: 'var(--sf-text-muted)' }}>Filter Jenis:</span>
                    <select
                      value={logsEventType}
                      onChange={(e) => {
                        setLogsEventType(e.target.value)
                        setLogsPage(1)
                      }}
                      style={{
                        padding: '6px 12px',
                        borderRadius: 6,
                        border: '1px solid var(--sf-border)',
                        background: 'var(--sf-card-bg)',
                        color: 'var(--sf-text)',
                        fontSize: 13,
                      }}
                    >
                      <option value="">Semua Jenis Notifikasi</option>
                      {systemTypes.length > 0
                        ? systemTypes.map((st) => (
                            <option key={st.event_type} value={st.event_type}>
                              {st.name}
                            </option>
                          ))
                        : Object.entries(knownEventNames).map(([key, label]) => (
                            <option key={key} value={key}>
                              {label}
                            </option>
                          ))}
                    </select>
                  </div>

                  <div style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
                    <span style={{ fontSize: 13, color: 'var(--sf-text-muted)' }}>Status:</span>
                    <select
                      value={logsStatusFilter}
                      onChange={(e) => {
                        setLogsStatusFilter(e.target.value as any)
                        setLogsPage(1)
                      }}
                      style={{
                        padding: '6px 12px',
                        borderRadius: 6,
                        border: '1px solid var(--sf-border)',
                        background: 'var(--sf-card-bg)',
                        color: 'var(--sf-text)',
                        fontSize: 13,
                      }}
                    >
                      <option value="all">Semua Status</option>
                      <option value="unread">Belum Dibaca</option>
                      <option value="read">Sudah Dibaca</option>
                    </select>
                  </div>
                  </div>
                )}

                {isAdmin && (
                  <h3 style={{ margin: 0, fontSize: 16 }}>
                    {activeTab === 'mine' ? 'Riwayat Saya' : 'Riwayat Sistem'}
                  </h3>
                )}
                <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
                  {!isAdmin && <button
                    type="button"
                    className="sf-btn-outline"
                    onClick={handleMarkAllAsRead}
                    disabled={unreadCount === 0}
                    style={{
                      display: 'inline-flex',
                      alignItems: 'center',
                      gap: 6,
                      fontSize: 13,
                      opacity: unreadCount === 0 ? 0.6 : 1,
                      cursor: unreadCount === 0 ? 'not-allowed' : 'pointer',
                    }}
                    title="Tandai semua notifikasi sebagai sudah dibaca"
                  >
                    <CheckCircleOutlined /> Tandai Semua Dibaca
                  </button>}
                  <div style={{ fontSize: 12, color: 'var(--sf-text-muted)' }}>
                    Total riwayat tersimpan: {logsTotal}
                  </div>
                </div>
              </div>

              {logs.length === 0 ? (
                <div style={{ textAlign: 'center', padding: '60px 20px', background: 'var(--sf-card-bg)', border: '1px solid var(--sf-border)', borderRadius: 8 }}>
                  <HistoryOutlined style={{ fontSize: 36, color: 'var(--sf-text-muted)', marginBottom: 12 }} />
                  <div style={{ fontSize: 15, fontWeight: 600, color: 'var(--sf-text)', marginBottom: 4 }}>
                    Belum Ada Riwayat Notifikasi
                  </div>
                  <div style={{ fontSize: 13, color: 'var(--sf-text-muted)' }}>
                    Riwayat akan tercatat secara otomatis setiap kali sistem mengirimkan notifikasi ke perangkat warga.
                  </div>
                </div>
              ) : (
                <div style={{ overflowX: 'auto', background: 'var(--sf-card-bg)', border: '1px solid var(--sf-border)', borderRadius: 8 }}>
                  <table style={{ width: '100%', borderCollapse: 'collapse', textAlign: 'left', fontSize: 13 }}>
                    <thead>
                      <tr style={{ borderBottom: '1px solid var(--sf-border)', background: 'rgba(0,0,0,0.02)' }}>
                        <th style={{ padding: '12px 16px', fontWeight: 600 }}>Waktu Kirim</th>
                        <th style={{ padding: '12px 16px', fontWeight: 600 }}>Event</th>
                        <th style={{ padding: '12px 16px', fontWeight: 600 }}>Judul & Pesan</th>
                        <th style={{ padding: '12px 16px', fontWeight: 600 }}>Status Kirim</th>
                        <th style={{ padding: '12px 16px', fontWeight: 600 }}>
                          {isAdmin && activeTab !== 'mine' ? 'Hasil Pengiriman' : 'Status Baca'}
                        </th>
                        <th style={{ padding: '12px 16px', fontWeight: 600 }}>Aksi</th>
                      </tr>
                    </thead>
                    <tbody>
                      {logs.map((l) => {
                        const statusDisplay = getDeliveryStatusDisplay(l.status, isAdmin)
                        const isPersonalUnread = (!isAdmin || activeTab === 'mine') && !l.is_read
                        return (
                          <tr
                            key={l.id}
                            onClick={() => handleOpenLogPreview(l)}
                            style={{
                              borderBottom: '1px solid var(--sf-border)',
                              cursor: 'pointer',
                              background: isPersonalUnread ? 'rgba(56, 132, 255, 0.04)' : undefined,
                            }}
                          >
                          <td style={{ padding: '12px 16px', whiteSpace: 'nowrap', color: 'var(--sf-text-muted)', fontSize: 12 }}>
                            {formatJakartaDateTime(l.created_at)}
                          </td>
                          <td style={{ padding: '12px 16px', whiteSpace: 'nowrap' }}>
                            <div style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
                              {l.source === 'rw' || !!l.rw_id ? (
                                <Badge variant="violet">RW</Badge>
                              ) : (
                                <Badge variant="blue">RT</Badge>
                              )}
                              <Badge variant={getNotificationBadgeVariant(l.event_type)}>
                                {systemTypes.find((st) => st.event_type === l.event_type)?.name || knownEventNames[l.event_type] || l.event_type}
                              </Badge>
                            </div>
                          </td>
                          <td style={{ padding: '12px 16px' }}>
                            <div style={{ display: 'flex', alignItems: 'center', gap: 6, marginBottom: 2 }}>
                              {isPersonalUnread && (
                                <span
                                  style={{
                                    width: 8,
                                    height: 8,
                                    borderRadius: '50%',
                                    backgroundColor: 'var(--sf-accent)',
                                    display: 'inline-block',
                                    flexShrink: 0,
                                  }}
                                  title="Belum dibaca"
                                />
                              )}
                              <span style={{ fontWeight: isPersonalUnread ? 700 : 500, color: 'var(--sf-text)' }}>
                                {l.title}
                              </span>
                              {(l.image_url || (l as any).payload?.image_url) && (
                                <PictureOutlined
                                  style={{ color: 'var(--sf-accent)', fontSize: 13 }}
                                  title="Memiliki lampiran gambar"
                                />
                              )}
                              {l.activity_relation === 'sent_by_me' && <span style={{ fontSize: 11, color: 'var(--sf-text-muted)' }}>Dikirim oleh Saya</span>}
                              {l.activity_relation === 'received_by_me' && <span style={{ fontSize: 11, color: 'var(--sf-text-muted)' }}>Diterima oleh Saya</span>}
                              {l.activity_relation === 'performed_by_me' && <span style={{ fontSize: 11, color: 'var(--sf-text-muted)' }}>Tindakan Saya</span>}
                            </div>
                            <div style={{ fontSize: 13, color: 'var(--sf-text-muted)', maxWidth: 460 }}>
                              {renderNotificationBody(l.body, l.event_type, l.dedup_key)}
                            </div>
                          </td>
                          <td style={{ padding: '12px 16px', whiteSpace: 'nowrap' }}>
                            <Badge variant={statusDisplay.variant}>{statusDisplay.label}</Badge>
                          </td>
                          <td style={{ padding: '12px 16px', whiteSpace: 'nowrap' }}>
                            {isAdmin && activeTab !== 'mine' ? (
                              l.delivery_counts_available
                                ? `${l.sent_count ?? 0} / ${l.recipients_count ?? 0}`
                                : 'Tidak dicatat'
                            ) : l.is_read ? (
                              <Badge variant="gray">Sudah Dibaca</Badge>
                            ) : (
                              <Badge variant="blue">Belum Dibaca</Badge>
                            )}
                          </td>
                          <td style={{ padding: '12px 16px', whiteSpace: 'nowrap' }}>
                            <button
                              type="button"
                              className="sf-btn-outline"
                              style={{ padding: '4px 10px', fontSize: 12 }}
                              onClick={(e) => {
                                e.stopPropagation()
                                handleOpenLogPreview(l)
                              }}
                            >
                              <EyeOutlined style={{ marginRight: 4 }} /> Detail
                            </button>
                          </td>
                          </tr>
                        )
                      })}
                    </tbody>
                  </table>

                  {logsTotal > logsPageSize && (
                    <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', padding: '12px 16px', borderTop: '1px solid var(--sf-border)' }}>
                      <div style={{ fontSize: 13, color: 'var(--sf-text-muted)' }}>
                        Menampilkan {((logsPage - 1) * logsPageSize) + 1} - {Math.min(logsPage * logsPageSize, logsTotal)} dari {logsTotal} data
                      </div>
                      <div style={{ display: 'flex', gap: 8 }}>
                        <button
                          type="button"
                          className="sf-btn-outline"
                          style={{ padding: '4px 12px', fontSize: 12 }}
                          disabled={logsPage <= 1}
                          onClick={() => setLogsPage((p) => Math.max(1, p - 1))}
                        >
                          Sebelumnya
                        </button>
                        <button
                          type="button"
                          className="sf-btn-outline"
                          style={{ padding: '4px 12px', fontSize: 12 }}
                          disabled={logsPage * logsPageSize >= logsTotal}
                          onClick={() => setLogsPage((p) => p + 1)}
                        >
                          Berikutnya
                        </button>
                      </div>
                    </div>
                  )}
                </div>
              )}
            </div>
          )}

      {/* MODAL: Tambah Template */}
      {showCreateModal && (
        <Modal open={showCreateModal} onClose={closeCreateModal}>
          <ModalHeader title="Tambah Template Notifikasi" onClose={closeCreateModal} />
          <form onSubmit={handleCreateSubmit}>
            <ModalBody>
              {formError && (
                <div style={{ padding: 10, background: 'rgba(242, 73, 92, 0.1)', color: 'var(--sf-danger)', borderRadius: 6, marginBottom: 14, fontSize: 13 }}>
                  {formError}
                </div>
              )}

              <div style={{ marginBottom: 14 }}>
                <label style={{ display: 'block', fontSize: 13, fontWeight: 600, marginBottom: 4 }}>
                  Jenis Event Notifikasi
                </label>
                <SystemEventSelect
                  id="create-template-event-select"
                  value={createForm.event_type}
                  options={customizableSystemTypes}
                  onChange={(ev) => {
                    const found = systemTypes.find((t) => t.event_type === ev)
                    setCreateForm((prev) => ({
                      ...prev,
                      event_type: ev,
                      title: found?.default_title || prev.title,
                      body: found?.default_body || prev.body,
                    }))
                  }}
                  ariaLabel="Jenis Event Notifikasi"
                />
              </div>

              <div style={{ marginBottom: 14 }}>
                <label style={{ display: 'block', fontSize: 13, fontWeight: 600, marginBottom: 4 }}>
                  Nama Template
                </label>
                <input
                  type="text"
                  value={createForm.name}
                  onChange={(e) => setCreateForm({ ...createForm, name: e.target.value })}
                  placeholder="Misal: Tagihan Bulanan Resmi"
                  style={{ width: '100%', padding: '8px 10px', borderRadius: 6, border: '1px solid var(--sf-border)', background: 'var(--sf-bg)', color: 'var(--sf-text)' }}
                />
              </div>

              <div style={{ marginBottom: 14 }}>
                <label style={{ display: 'block', fontSize: 13, fontWeight: 600, marginBottom: 4 }}>
                  Judul Notifikasi
                </label>
                <input
                  type="text"
                  value={createForm.title}
                  onChange={(e) => setCreateForm({ ...createForm, title: e.target.value })}
                  placeholder="Judul banner push notification"
                  style={{ width: '100%', padding: '8px 10px', borderRadius: 6, border: '1px solid var(--sf-border)', background: 'var(--sf-bg)', color: 'var(--sf-text)' }}
                />
              </div>

              <div style={{ marginBottom: 14 }}>
                <label style={{ display: 'block', fontSize: 13, fontWeight: 600, marginBottom: 4 }}>
                  Isi Pesan Notifikasi
                </label>
                <textarea
                  rows={3}
                  value={createForm.body}
                  onChange={(e) => setCreateForm({ ...createForm, body: e.target.value })}
                  placeholder="Isi pesan notifikasi"
                  style={{ width: '100%', padding: '8px 10px', borderRadius: 6, border: '1px solid var(--sf-border)', background: 'var(--sf-bg)', color: 'var(--sf-text)' }}
                />
              </div>

              {(createForm.event_type === 'waste_truck_arrival' || createForm.event_type === 'manual_push' || createForm.event_type === 'manual_push_rt_perangkat') ? (
                <div style={{ marginBottom: 14 }}>
                  <label style={{ display: 'block', fontSize: 13, fontWeight: 600, marginBottom: 4 }}>
                    Gambar Notifikasi (Opsional - JPEG, PNG, WebP)
                  </label>
                  <input
                    ref={createImageInputRef}
                    type="file"
                    accept="image/jpeg,image/png,image/webp"
                    onChange={(e) => handleFileUpload(e, 'create')}
                    disabled={uploadingImage}
                    hidden
                  />
                  <button
                    type="button"
                    className="sf-btn-outline"
                    onClick={() => createImageInputRef.current?.click()}
                    disabled={uploadingImage}
                    style={{ fontSize: 13 }}
                  >
                    {uploadingImage ? 'Mengunggah...' : 'Pilih gambar'}
                  </button>
                  {uploadingImage && <span style={{ fontSize: 12, color: 'var(--sf-text-muted)', marginLeft: 8 }}>Mengunggah...</span>}
                  {createForm.image_url && (
                    <div style={{ position: 'relative', display: 'inline-block', marginTop: 4 }}>
                      <NotificationImage
                        src={createForm.image_url}
                        alt="Preview Lampiran"
                        style={{ maxHeight: 90, borderRadius: 6, border: '1px solid var(--sf-border)' }}
                      />
                      <button
                        type="button"
                        onClick={() => setCreateForm((prev) => ({ ...prev, image_url: '' }))}
                        style={{
                          position: 'absolute',
                          top: -6,
                          right: -6,
                          background: 'var(--sf-danger)',
                          color: '#fff',
                          border: 'none',
                          borderRadius: '50%',
                          width: 20,
                          height: 20,
                          cursor: 'pointer',
                          fontSize: 10,
                          lineHeight: '20px',
                          textAlign: 'center',
                        }}
                        title="Hapus gambar"
                      >
                        ×
                      </button>
                    </div>
                  )}
                </div>
              ) : (
                <div style={{ fontSize: 12, color: 'var(--sf-text-muted)', marginBottom: 14, fontStyle: 'italic' }}>
                  * Notifikasi keuangan tidak mendukung penyertaan gambar.
                </div>
              )}

              {createAllowedVars.length > 0 && (
                <div style={{ background: 'rgba(0,0,0,0.03)', padding: 10, borderRadius: 6, marginBottom: 14 }}>
                  <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--sf-text-muted)', marginBottom: 4 }}>
                    Variabel Dinamis yang Diizinkan (klik untuk menyisipkan ke pesan):
                  </div>
                  <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6 }}>
                    {createAllowedVars.map((v) => (
                      <button
                        key={v}
                        type="button"
                        onClick={() => setCreateForm({ ...createForm, body: createForm.body + ` {{${v}}}` })}
                        style={{ background: 'var(--sf-tag-bg, #3884ff)', color: '#fff', border: 'none', borderRadius: 4, padding: '3px 8px', fontSize: 12, cursor: 'pointer' }}
                      >
                        {`{{${v}}}`}
                      </button>
                    ))}
                  </div>
                </div>
              )}
              {/* Reset button in Create Modal */}
              {createForm.event_type && (
                <div style={{ marginTop: 14, display: 'flex', gap: 8, justifyContent: 'flex-end' }}>
                  <button
                    type="button"
                    className="sf-btn-primary"
                    style={{ background: '#f59e0b', borderColor: '#f59e0b', fontSize: 12 }}
                    onClick={() => {
                      const found = systemTypes.find((t) => t.event_type === createForm.event_type)
                      if (found) {
                        setCreateForm({
                          event_type: createForm.event_type,
                          name: '',
                          title: found.default_title,
                          body: found.default_body,
                          image_url: '',
                        })
                      }
                    }}
                    disabled={formSubmitting}
                    title="Kembalikan template ke pengaturan default sistem"
                  >
                    <ReloadOutlined style={{ marginRight: 4 }} /> Atur Ulang
                  </button>
                </div>
              )}
            </ModalBody>
            <ModalFooter>
              <button
                type="button"
                className="sf-btn-primary"
                style={{ background: '#ef4444', borderColor: '#ef4444' }}
                onClick={closeCreateModal}
                disabled={formSubmitting}
              >
                Batal
              </button>
              <button
                type="submit"
                className="sf-btn-primary"
                disabled={formSubmitting}
              >
                {formSubmitting ? 'Menyimpan...' : 'Simpan'}
              </button>
            </ModalFooter>
          </form>
        </Modal>
      )}

      {/* MODAL: Edit Template */}
      {editingTemplate && (
        <Modal open={!!editingTemplate} onClose={closeEditModal}>
          <ModalHeader title={`Ubah Template: ${editingTemplate.name}`} onClose={closeEditModal} />
          <form onSubmit={handleEditSubmit}>
            <ModalBody>
              {formError && (
                <div style={{ padding: 10, background: 'rgba(242, 73, 92, 0.1)', color: 'var(--sf-danger)', borderRadius: 6, marginBottom: 14, fontSize: 13 }}>
                  {formError}
                </div>
              )}

              <div style={{ marginBottom: 14 }}>
                <label style={{ display: 'block', fontSize: 13, fontWeight: 600, marginBottom: 4 }}>
                  Nama Template
                </label>
                <input
                  type="text"
                  value={editForm.name}
                  onChange={(e) => setEditForm({ ...editForm, name: e.target.value })}
                  style={{ width: '100%', padding: '8px 10px', borderRadius: 6, border: '1px solid var(--sf-border)', background: 'var(--sf-bg)', color: 'var(--sf-text)' }}
                />
              </div>

              <div style={{ marginBottom: 14 }}>
                <label style={{ display: 'block', fontSize: 13, fontWeight: 600, marginBottom: 4 }}>
                  Judul Notifikasi
                </label>
                <input
                  type="text"
                  value={editForm.title}
                  onChange={(e) => setEditForm({ ...editForm, title: e.target.value })}
                  style={{ width: '100%', padding: '8px 10px', borderRadius: 6, border: '1px solid var(--sf-border)', background: 'var(--sf-bg)', color: 'var(--sf-text)' }}
                />
              </div>

              <div style={{ marginBottom: 14 }}>
                <label style={{ display: 'block', fontSize: 13, fontWeight: 600, marginBottom: 4 }}>
                  Isi Pesan Notifikasi
                </label>
                <textarea
                  rows={3}
                  value={editForm.body}
                  onChange={(e) => setEditForm({ ...editForm, body: e.target.value })}
                  style={{ width: '100%', padding: '8px 10px', borderRadius: 6, border: '1px solid var(--sf-border)', background: 'var(--sf-bg)', color: 'var(--sf-text)' }}
                />
              </div>

              {(editingTemplate.event_type === 'waste_truck_arrival' || editingTemplate.event_type === 'manual_push' || editingTemplate.event_type === 'manual_push_rt_perangkat') ? (
                <div style={{ marginBottom: 14 }}>
                  <label style={{ display: 'block', fontSize: 13, fontWeight: 600, marginBottom: 4 }}>
                    Gambar Notifikasi (Opsional - JPEG, PNG, WebP)
                  </label>
                  <input
                    ref={editImageInputRef}
                    type="file"
                    accept="image/jpeg,image/png,image/webp"
                    onChange={(e) => handleFileUpload(e, 'edit')}
                    disabled={uploadingImage}
                    hidden
                  />
                  <button
                    type="button"
                    className="sf-btn-outline"
                    onClick={() => editImageInputRef.current?.click()}
                    disabled={uploadingImage}
                    style={{ fontSize: 13 }}
                  >
                    {uploadingImage ? 'Mengunggah...' : 'Pilih gambar'}
                  </button>
                  {uploadingImage && <span style={{ fontSize: 12, color: 'var(--sf-text-muted)', marginLeft: 8 }}>Mengunggah...</span>}
                  {editForm.image_url && (
                    <div style={{ position: 'relative', display: 'inline-block', marginTop: 4 }}>
                      <NotificationImage
                        src={editForm.image_url}
                        alt="Preview Lampiran"
                        style={{ maxHeight: 90, borderRadius: 6, border: '1px solid var(--sf-border)' }}
                      />
                      <button
                        type="button"
                        onClick={() => setEditForm((prev) => ({ ...prev, image_url: '' }))}
                        style={{
                          position: 'absolute',
                          top: -6,
                          right: -6,
                          background: 'var(--sf-danger)',
                          color: '#fff',
                          border: 'none',
                          borderRadius: '50%',
                          width: 20,
                          height: 20,
                          cursor: 'pointer',
                          fontSize: 10,
                          lineHeight: '20px',
                          textAlign: 'center',
                        }}
                        title="Hapus gambar"
                      >
                        ×
                      </button>
                    </div>
                  )}
                </div>
              ) : (
                <div style={{ fontSize: 12, color: 'var(--sf-text-muted)', marginBottom: 14, fontStyle: 'italic' }}>
                  * Notifikasi keuangan tidak mendukung penyertaan gambar.
                </div>
              )}

              <div style={{ marginBottom: 14, display: 'flex', alignItems: 'center', gap: 8 }}>
                <input
                  type="checkbox"
                  id="editIsActive"
                  checked={editForm.is_active}
                  onChange={(e) => setEditForm({ ...editForm, is_active: e.target.checked })}
                />
                <label htmlFor="editIsActive" style={{ fontSize: 13, fontWeight: 600, cursor: 'pointer' }}>
                  Gunakan template ini sebagai template aktif
                </label>
              </div>

              {editAllowedVars.length > 0 && (
                <div style={{ background: 'rgba(0,0,0,0.03)', padding: 10, borderRadius: 6, marginBottom: 14 }}>
                  <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--sf-text-muted)', marginBottom: 4 }}>
                    Variabel Dinamis yang Diizinkan:
                  </div>
                  <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6 }}>
                    {editAllowedVars.map((v) => (
                      <button
                        key={v}
                        type="button"
                        onClick={() => setEditForm({ ...editForm, body: editForm.body + ` {{${v}}}` })}
                        style={{ background: 'var(--sf-tag-bg, #3884ff)', color: '#fff', border: 'none', borderRadius: 4, padding: '3px 8px', fontSize: 12, cursor: 'pointer' }}
                      >
                        {`{{${v}}}`}
                      </button>
                    ))}
                  </div>
                </div>
              )}
            </ModalBody>
            <ModalFooter>
              <button
                type="button"
                className="sf-btn-primary"
                style={{ background: '#ef4444', borderColor: '#ef4444' }}
                onClick={closeEditModal}
                disabled={formSubmitting}
              >
                Batal
              </button>
              {(editingTemplate.event_type === 'waste_truck_arrival' || editingTemplate.event_type === 'manual_push' || editingTemplate.event_type === 'manual_push_rt_perangkat') && isSuperAdmin && (
                <button
                  type="button"
                  className="sf-btn-outline"
                  onClick={() => handleTestPush(editingTemplate.event_type, editForm.title, editForm.body, editForm.image_url || undefined)}
                  disabled={testPushSubmitting || formSubmitting}
                  title="Kirim uji notifikasi ke perangkat Anda"
                >
                  <ExperimentOutlined /> {testPushSubmitting ? 'Menguji...' : 'Test Notifikasi'}
                </button>
              )}

              <button
                type="submit"
                className="sf-btn-primary"
                disabled={formSubmitting}
              >
                {formSubmitting ? 'Menyimpan...' : 'Simpan'}
              </button>
            </ModalFooter>
          </form>
        </Modal>
      )}

      {/* MODAL: Hapus Template */}
      {deletingTemplate && (
        <Modal open={!!deletingTemplate} onClose={() => setDeletingTemplate(null)}>
          <ModalHeader title="Hapus Template" onClose={() => setDeletingTemplate(null)} />
          <ModalBody>
            <div style={{ fontSize: 14, color: 'var(--sf-text)', marginBottom: 12 }}>
              Apakah Anda yakin ingin menghapus template <strong>"{deletingTemplate.name}"</strong>?
            </div>
            <div style={{ fontSize: 12, color: 'var(--sf-text-muted)' }}>
              Jika template dihapus, pengiriman notifikasi untuk event ini akan otomatis menggunakan pesan default bawaan sistem.
            </div>
          </ModalBody>
          <ModalFooter>
            <button
              type="button"
              className="sf-btn-outline"
              onClick={() => setDeletingTemplate(null)}
              disabled={formSubmitting}
            >
              Batal
            </button>
            <button
              type="button"
              className="sf-btn-primary"
              style={{ background: 'var(--sf-danger)', borderColor: 'var(--sf-danger)' }}
              onClick={handleDeleteSubmit}
              disabled={formSubmitting}
            >
              {formSubmitting ? 'Menghapus...' : 'Ya, Hapus'}
            </button>
          </ModalFooter>
        </Modal>
      )}

      {/* MODAL: Reset Template */}
      {resettingTemplate && (
        <Modal open={!!resettingTemplate} onClose={() => setResettingTemplate(null)}>
          <ModalHeader title="Reset Template" onClose={() => setResettingTemplate(null)} />
          <ModalBody>
            <div style={{ fontSize: 14, color: 'var(--sf-text)', marginBottom: 12 }}>
              Apakah Anda yakin ingin mereset template <strong>"{resettingTemplate.name}"</strong>?
            </div>
            <div style={{ fontSize: 13, color: 'var(--sf-text)', marginBottom: 10 }}>
              Template ini akan dikembalikan ke pengaturan default sistem:
            </div>
            <ul style={{ fontSize: 13, color: 'var(--sf-text-muted)', paddingLeft: 20, marginBottom: 12, lineHeight: 1.6 }}>
              <li>Judul dan isi pesan akan dikembalikan ke default</li>
              <li>Gambar notifikasi akan dihapus</li>
              <li>Variabel kustom akan dihapus</li>
            </ul>
            <div style={{ fontSize: 12, color: 'var(--sf-warning)', fontStyle: 'italic' }}>
              Nama template tetap dipertahankan. Perubahan ini tidak dapat dibatalkan.
            </div>
          </ModalBody>
          <ModalFooter>
            <button
              type="button"
              className="sf-btn-outline"
              onClick={() => setResettingTemplate(null)}
              disabled={formSubmitting}
            >
              Batal
            </button>
            <button
              type="button"
              className="sf-btn-primary"
              style={{ background: 'var(--sf-warning)', borderColor: 'var(--sf-warning)', color: '#000' }}
              onClick={handleResetSubmit}
              disabled={formSubmitting}
            >
              {formSubmitting ? 'Merestor...' : 'Ya, Reset'}
            </button>
          </ModalFooter>
        </Modal>
      )}

      {/* MODAL: Konfirmasi Kirim Notifikasi Siaran */}
      {confirmBroadcastItem && (
        <Modal open={!!confirmBroadcastItem} onClose={() => setConfirmBroadcastItem(null)}>
          <ModalHeader title="Konfirmasi Kirim Notifikasi Siaran" onClose={() => setConfirmBroadcastItem(null)} />
          <ModalBody>
            <div style={{ fontSize: 14, color: 'var(--sf-text)', marginBottom: 12 }}>
              {confirmBroadcastItem.event_type === 'manual_push_rt_perangkat' ? (
                <>Apakah Anda yakin ingin menyiarkan notifikasi ini ke <strong>perangkat RT</strong> aktif (Ketua, Wakil Ketua, Sekretaris, Bendahara, Keamanan, Sosial, Operasional, Kebersihan, Humas; tidak termasuk Petugas dan warga biasa)?</>
              ) : (
                <>Apakah Anda yakin ingin menyiarkan notifikasi ini ke <strong>SELURUH</strong> warga terdaftar di RT Anda?</>
              )}
            </div>
            <div style={{ background: 'var(--sf-card-bg)', border: '1px solid var(--sf-border)', borderRadius: 8, padding: 12, marginBottom: 12 }}>
              <div style={{ fontWeight: 600, fontSize: 14, marginBottom: 4 }}>{confirmBroadcastItem.title}</div>
              <div style={{ fontSize: 13, color: 'var(--sf-text-muted)' }}>
                {renderNotificationBody(confirmBroadcastItem.body, confirmBroadcastItem.event_type)}
              </div>
              {confirmBroadcastItem.image_url && (
                <div style={{ marginTop: 8 }}>
                  <NotificationImage
                    src={confirmBroadcastItem.image_url}
                    alt="Lampiran"
                    style={{ maxHeight: 120, borderRadius: 6, objectFit: 'cover' }}
                  />
                </div>
              )}
            </div>
            <div style={{ fontSize: 12, color: 'var(--sf-warning)' }}>
              {confirmBroadcastItem.event_type === 'manual_push_rt_perangkat'
                ? 'Peringatan: Pesan ini akan langsung dikirimkan ke perangkat aktif perangkat RT yang memenuhi kriteria tanpa dapat dibatalkan.'
                : 'Peringatan: Pesan ini akan langsung dikirimkan ke perangkat aktif warga tanpa dapat dibatalkan.'}
            </div>
          </ModalBody>
          <ModalFooter>
            <button
              type="button"
              className="sf-btn-outline"
              onClick={() => setConfirmBroadcastItem(null)}
              disabled={broadcastSubmitting}
            >
              Batal
            </button>
            <button
              type="button"
              className="sf-btn-primary"
              style={{ background: 'var(--sf-success)', borderColor: 'var(--sf-success)' }}
              onClick={handleBroadcastPush}
              disabled={broadcastSubmitting}
            >
              {broadcastSubmitting ? 'Mengirim...' : 'Ya, Kirim Sekarang'}
            </button>
          </ModalFooter>
        </Modal>
      )}

      {/* MODAL: Preview Banner Notification */}
      {previewItem && (
        <Modal open={!!previewItem} onClose={() => setPreviewItem(null)}>
          <ModalHeader title={`Preview Push Notification: ${previewItem.eventName}`} onClose={() => setPreviewItem(null)} />
          <ModalBody>
            <div style={{ textAlign: 'center', marginBottom: 16 }}>
              <div style={{ fontSize: 12, color: 'var(--sf-text-muted)', marginBottom: 16 }}>
                Simulasi tampilan banner push notification di layar perangkat Android warga:
              </div>

              {/* Realistic Android Notification Card */}
              <div
                style={{
                  maxWidth: 380,
                  margin: '0 auto',
                  background: '#1E293B',
                  color: '#F8FAFC',
                  borderRadius: 16,
                  padding: 14,
                  boxShadow: '0 8px 24px rgba(0,0,0,0.3)',
                  border: '1px solid rgba(255,255,255,0.1)',
                  textAlign: 'left',
                }}
              >
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: 8 }}>
                  <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                    <div style={{ width: 18, height: 18, borderRadius: 4, background: '#3884ff', display: 'flex', alignItems: 'center', justifyContent: 'center' }}>
                      <BellOutlined style={{ fontSize: 10, color: '#fff' }} />
                    </div>
                    <span style={{ fontSize: 11, fontWeight: 600, color: '#94A3B8', letterSpacing: 0.5 }}>
                      SOCIAL FINANCE URENA
                    </span>
                  </div>
                  <span style={{ fontSize: 11, color: '#64748B' }}>baru saja</span>
                </div>

                <div style={{ fontWeight: 700, fontSize: 14, color: '#FFFFFF', marginBottom: 4 }}>
                  {previewItem.title}
                </div>
                <div style={{ fontSize: 13, color: '#CBD5E1', lineHeight: 1.4 }}>
                  {renderNotificationBody(previewItem.body, previewItem.eventType, previewItem.dedupKey)}
                </div>
                {previewItem.imageUrl && (
                  <div style={{ marginTop: 10 }}>
                    <NotificationImage
                      src={previewItem.imageUrl}
                      alt="Banner Notifikasi"
                      style={{
                        width: '100%',
                        maxHeight: 180,
                        objectFit: 'cover',
                        borderRadius: 8,
                        cursor: 'pointer',
                      }}
                      onClick={() => {
                        if (previewItem.imageUrl) {
                          openFullImagePreview(previewItem.imageUrl)
                        }
                      }}
                    />
                  </div>
                )}
              </div>
            </div>
          </ModalBody>
          <ModalFooter>
            {previewItem.eventType === 'patrol_bundle_submitted' && (() => {
              const bundleId =
                previewItem.payload?.bundle_id ||
                (previewItem.dedupKey && previewItem.dedupKey.startsWith('patrol:')
                  ? previewItem.dedupKey.split(':')[1]
                  : null)
              return (
                <button
                  type="button"
                  className="sf-btn sf-btn-outline"
                  style={{ marginRight: 'auto' }}
                  onClick={async () => {
                    const targetUrl = bundleId ? `/patroli?bundleId=${bundleId}` : '/patroli'
                    try {
                      navigate(targetUrl)
                      if (previewItem.id) {
                        await handleMarkAsRead({ id: previewItem.id, is_read: false } as any)
                      }
                    } finally {
                      setPreviewItem(null)
                    }
                  }}
                >
                  Buka Detail Patroli
                </button>
              )
            })()}

            {(previewItem.eventType === 'paket_received' ||
              previewItem.eventType === 'paket_picked_up' ||
              (previewItem.title && previewItem.title.includes('Paket'))) && (() => {
              const reportId =
                previewItem.payload?.report_id ||
                previewItem.payload?.paket_id ||
                previewItem.payload?.package_id ||
                (previewItem.dedupKey && previewItem.dedupKey.includes(':')
                  ? previewItem.dedupKey.split(':')[1]
                  : null)
              return (
                <button
                  type="button"
                  className="sf-btn sf-btn-outline"
                  style={{ marginRight: 'auto' }}
                  onClick={() => {
                    // Open paket detail in modal instead of navigating to separate page
                    if (reportId) {
                      setPaketDetailReportId(reportId)
                      setShowPaketDetailModal(true)
                    }
                    setPreviewItem(null)
                  }}
                >
                  Buka Detail Paket
                </button>
              )
            })()}

            {/* Iuran notifications — deep link to bills/iuran */}
            {(previewItem.eventType === 'iuran_bill_created' ||
              previewItem.eventType === 'iuran_payment_submitted' ||
              previewItem.eventType === 'iuran_payment_reminder' ||
              previewItem.eventType === 'iuran_upcoming_due_3_months' ||
              previewItem.eventType === 'iuran_overdue_3_months' ||
              previewItem.eventType === 'payment_verified' ||
              previewItem.eventType === 'payment_rejected') && (() => {
              const billId =
                previewItem.payload?.bill_id ||
                previewItem.payload?.dues_bill_id ||
                (previewItem.dedupKey && previewItem.dedupKey.includes(':')
                  ? previewItem.dedupKey.split(':')[1]
                  : null)
              return (
                <button
                  type="button"
                  className="sf-btn sf-btn-outline"
                  style={{ marginRight: 'auto' }}
                  onClick={async () => {
                    const targetUrl = billId ? `/iuran?billId=${billId}` : '/iuran'
                    try {
                      navigate(targetUrl)
                      if (previewItem.id) {
                        await handleMarkAsRead({ id: previewItem.id, is_read: false } as any)
                      }
                    } finally {
                      setPreviewItem(null)
                    }
                  }}
                >
                  Buka Detail Tagihan
                </button>
              )
            })()}

            {/* Correction submission — navigate to security corrections with detail modal */}
            {previewItem.eventType === 'correction_submitted' && (() => {
              const correctionId = previewItem.payload?.correction_id
              return (
                <button
                  type="button"
                  className="sf-btn sf-btn-outline"
                  style={{ marginRight: 'auto' }}
                  onClick={async () => {
                    if (previewItem.id) {
                      await handleMarkAsRead({ id: previewItem.id, is_read: false } as any)
                    }
                    if (correctionId) {
                      setCorrectionDetailId(correctionId)
                      setShowCorrectionDetailModal(true)
                    }
                    setPreviewItem(null)
                  }}
                >
                  Buka Detail Koreksi
                </button>
              )
            })()}

            {/* Waste truck arrival — no separate detail page; show full preview with image */}
            {previewItem.eventType === 'waste_truck_arrival' && (() => {
              return (
                <button
                  type="button"
                  className="sf-btn sf-btn-outline"
                  style={{ marginRight: 'auto' }}
                  onClick={async () => {
                    // No separate detail page — keep preview open for full image viewer
                    if (previewItem.id) {
                      await handleMarkAsRead({ id: previewItem.id, is_read: false } as any)
                    }
                    setPreviewItem(null)
                    navigate('/home/notifikasi')
                  }}
                >
                  Kembali ke Notifikasi
                </button>
              )
            })()}

            <button
              type="button"
              className="sf-btn-primary"
              onClick={() => setPreviewItem(null)}
            >
              Tutup Preview
            </button>
          </ModalFooter>
        </Modal>
      )}

      {/* MODAL: Full Image Preview (for waste_truck_arrival and other notifications with images) */}
      {fullImagePreviewSrc && (
        <Modal open={!!fullImagePreviewSrc} onClose={closeFullImagePreview}>
          <ModalHeader title="Foto Notifikasi" onClose={closeFullImagePreview} />
          <ModalBody>
            <div style={{ textAlign: 'center' }}>
              <NotificationImage
                src={fullImagePreviewSrc}
                alt="Foto Notifikasi"
                style={{ maxWidth: '100%', maxHeight: '70vh', objectFit: 'contain' }}
              />
            </div>
          </ModalBody>
        </Modal>
      )}

      {/* MODAL: Tambah/Edit Jadwal */}
      {showScheduleModal && (
        <Modal open={showScheduleModal} onClose={closeScheduleModal}>
          <ModalHeader
            title={editingSchedule ? `Edit Jadwal: ${editingSchedule.name}` : 'Buat Jadwal Baru'}
            onClose={closeScheduleModal}
          />
          <form onSubmit={handleSaveSchedule}>
            <ModalBody>
              {scheduleFormError && (
                <div style={{ padding: 10, background: 'rgba(242, 73, 92, 0.1)', color: 'var(--sf-danger)', borderRadius: 6, marginBottom: 14, fontSize: 13 }}>
                  {scheduleFormError}
                </div>
              )}

              <div style={{ marginBottom: 14 }}>
                <label style={{ display: 'block', fontSize: 13, fontWeight: 600, marginBottom: 4 }}>
                  Nama Jadwal
                </label>
                <input
                  type="text"
                  value={scheduleForm.name}
                  onChange={(e) => setScheduleForm({ ...scheduleForm, name: e.target.value })}
                  placeholder="Misal: Pengingat Iuran Bulanan"
                  style={{ width: '100%', padding: '8px 10px', borderRadius: 6, border: '1px solid var(--sf-border)', background: 'var(--sf-bg)', color: 'var(--sf-text)' }}
                />
              </div>

              <div style={{ marginBottom: 14 }}>
                <label style={{ display: 'block', fontSize: 13, fontWeight: 600, marginBottom: 4 }}>
                  Jenis Notifikasi
                </label>
                <SystemEventSelect
                  id="create-schedule-event-select"
                  value={scheduleForm.event_type}
                  options={schedulableSystemTypes}
                  onChange={(ev) => {
                    const found = systemTypes.find((t) => t.event_type === ev)
                    setScheduleForm((prev) => ({
                      ...prev,
                      event_type: ev,
                      template_id: (found ? templates.find((t) => t.event_type === ev && t.is_active)?.id : '') || '',
                    }))
                  }}
                  ariaLabel="Jenis Notifikasi"
                />
              </div>

              <div style={{ marginBottom: 14 }}>
                <label style={{ display: 'block', fontSize: 13, fontWeight: 600, marginBottom: 4 }}>
                  Template Pesan
                </label>
                <select
                  value={scheduleForm.template_id}
                  onChange={(e) => setScheduleForm({ ...scheduleForm, template_id: e.target.value })}
                  style={{ width: '100%', padding: '8px 10px', borderRadius: 6, border: '1px solid var(--sf-border)', background: 'var(--sf-bg)', color: 'var(--sf-text)' }}
                >
                  {templates
                    .filter((t) => t.event_type === scheduleForm.event_type && t.is_active)
                    .map((t) => (
                      <option key={t.id} value={t.id}>
                        {t.name}
                      </option>
                    ))}
                  {templates.filter((t) => t.event_type === scheduleForm.event_type && t.is_active).length === 0 && (
                    <option value="" disabled>
                      Tidak ada template aktif untuk jenis notifikasi ini
                    </option>
                  )}
                </select>
              </div>

              {scheduleForm.event_type === 'activity_reminder' ? (
                <>
                  <div style={{ marginBottom: 14 }}>
                    <label style={{ display: 'block', fontSize: 13, fontWeight: 600, marginBottom: 4 }}>
                      Kegiatan yang Diingatkan
                    </label>
                    <select
                      value={scheduleForm.activity_id}
                      onChange={(e) => setScheduleForm({ ...scheduleForm, activity_id: e.target.value })}
                      style={{ width: '100%', padding: '8px 10px', borderRadius: 6, border: '1px solid var(--sf-border)', background: 'var(--sf-bg)', color: 'var(--sf-text)' }}
                    >
                      <option value="">{activities.length === 0 ? 'Tidak ada kegiatan terbit — buat kegiatan dahulu' : '-- Pilih kegiatan --'}</option>
                      {activities.map((a) => (
                        <option key={a.id} value={a.id}>
                          {a.title} — {new Date(a.starts_at).toLocaleString('id-ID', { dateStyle: 'medium', timeStyle: 'short' })}
                        </option>
                      ))}
                    </select>
                    <div style={{ fontSize: 11, color: 'var(--sf-text-muted)', marginTop: 4 }}>
                      Hanya kegiatan yang sudah diterbitkan (publikasi) yang dapat dipakai untuk pengingat.
                    </div>
                  </div>

                  <div style={{ marginBottom: 14 }}>
                    <label style={{ display: 'block', fontSize: 13, fontWeight: 600, marginBottom: 4 }}>
                      Waktu Pengiriman Pengingat
                    </label>
                    <input
                      type="datetime-local"
                      value={scheduleForm.execution_at}
                      onChange={(e) => setScheduleForm({ ...scheduleForm, execution_at: e.target.value })}
                      style={{ width: '100%', padding: '8px 10px', borderRadius: 6, border: '1px solid var(--sf-border)', background: 'var(--sf-bg)', color: 'var(--sf-text)' }}
                    />
                    <div style={{ fontSize: 11, color: 'var(--sf-text-muted)', marginTop: 4 }}>
                      Pengingat akan dikirim otomatis pada waktu ini — satu kali saja. Setelah kegiatan selesai atau dibatalkan, jadwal ini otomatis nonaktif.
                    </div>
                  </div>
                </>
              ) : null}

              {scheduleForm.event_type === 'activity_reminder' ? null : (
              <div style={{ marginBottom: 14 }}>
                <label style={{ display: 'block', fontSize: 13, fontWeight: 600, marginBottom: 4 }}>
                  Tanggal Pengiriman (1-31)
                </label>
                <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6 }}>
                  {[...Array(31)].map((_, i) => {
                    const day = i + 1
                    const selected = scheduleForm.send_days.includes(day)
                    return (
                      <button
                        key={day}
                        type="button"
                        onClick={() => {
                          const next = selected
                            ? scheduleForm.send_days.filter((d) => d !== day)
                            : [...scheduleForm.send_days, day]
                          setScheduleForm({ ...scheduleForm, send_days: next })
                        }}
                        style={{
                          padding: '6px 8px',
                          borderRadius: 6,
                          border: selected ? '1px solid var(--sf-accent)' : '1px solid var(--sf-border)',
                          background: selected ? 'var(--sf-accent)' : 'var(--sf-bg)',
                          color: selected ? '#fff' : 'var(--sf-text)',
                          fontSize: 12,
                          cursor: 'pointer',
                        }}
                      >
                        {day}
                      </button>
                    )
                  })}
                </div>
                {scheduleForm.send_days.length === 0 && (
                  <div style={{ fontSize: 11, color: 'var(--sf-danger)', marginTop: 4 }}>
                    Pilih minimal satu tanggal
                  </div>
                )}
              </div>
              )}

              {scheduleForm.event_type === 'activity_reminder' ? null : (
              <>
              <div style={{ marginBottom: 14, display: 'flex', gap: 8, alignItems: 'center' }}>
                <div style={{ flex: 1 }}>
                  <label style={{ display: 'block', fontSize: 13, fontWeight: 600, marginBottom: 4 }}>
                    Jam
                  </label>
                  <input
                    type="number"
                    min="0"
                    max="23"
                    value={scheduleForm.send_hour}
                    onChange={(e) => {
                      const v = Math.max(0, Math.min(23, parseInt(e.target.value) || 0))
                      setScheduleForm({ ...scheduleForm, send_hour: v })
                    }}
                    style={{ width: '100%', padding: '8px 10px', borderRadius: 6, border: '1px solid var(--sf-border)', background: 'var(--sf-bg)', color: 'var(--sf-text)' }}
                  />
                </div>
                <div style={{ flex: 1 }}>
                  <label style={{ display: 'block', fontSize: 13, fontWeight: 600, marginBottom: 4 }}>
                    Menit
                  </label>
                  <input
                    type="number"
                    min="0"
                    max="59"
                    value={scheduleForm.send_minute}
                    onChange={(e) => {
                      const v = Math.max(0, Math.min(59, parseInt(e.target.value) || 0))
                      setScheduleForm({ ...scheduleForm, send_minute: v })
                    }}
                    style={{ width: '100%', padding: '8px 10px', borderRadius: 6, border: '1px solid var(--sf-border)', background: 'var(--sf-bg)', color: 'var(--sf-text)' }}
                  />
                </div>
              </div>

              <div style={{ marginBottom: 14 }}>
                <label style={{ display: 'block', fontSize: 13, fontWeight: 600, marginBottom: 4 }}>
                  Timezone
                </label>
                <input
                  type="text"
                  value={scheduleForm.timezone}
                  onChange={(e) => setScheduleForm({ ...scheduleForm, timezone: e.target.value })}
                  placeholder="Asia/Jakarta"
                  style={{ width: '100%', padding: '8px 10px', borderRadius: 6, border: '1px solid var(--sf-border)', background: 'var(--sf-bg)', color: 'var(--sf-text)' }}
                />
              </div>
              </>
              )}

              <div style={{ marginBottom: 14, display: 'flex', alignItems: 'center', gap: 8 }}>
                <input
                  type="checkbox"
                  id="scheduleIsActive"
                  checked={editingSchedule ? editingSchedule.is_active : scheduleForm.is_active}
                  onChange={(e) => setScheduleForm({ ...scheduleForm, is_active: e.target.checked })}
                />
                <label htmlFor="scheduleIsActive" style={{ fontSize: 13, fontWeight: 600, cursor: 'pointer' }}>
                  Aktifkan jadwal ini
                </label>
              </div>
            </ModalBody>
            <ModalFooter>
              <button
                type="button"
                className="sf-btn-primary"
                style={{ background: '#ef4444', borderColor: '#ef4444' }}
                onClick={closeScheduleModal}
                disabled={scheduleFormSubmitting}
              >
                Batal
              </button>
              <button
                type="submit"
                className="sf-btn-primary"
                disabled={scheduleFormSubmitting}
              >
                {scheduleFormSubmitting ? 'Menyimpan...' : editingSchedule ? 'Simpan Perubahan' : 'Buat Jadwal'}
              </button>
            </ModalFooter>
          </form>
        </Modal>
      )}

      {/* MODAL: Paket Detail — opens from notification, shows full report */}
      <PaketDetailModal
        reportId={paketDetailReportId}
        open={showPaketDetailModal}
        onClose={() => {
          setShowPaketDetailModal(false)
          setPaketDetailReportId(null)
        }}
      />

      {/* MODAL: Correction Detail — opens from correction_submitted notification */}
      <CorrectionDetailModal
        open={showCorrectionDetailModal}
        correction={correctionDetailData}
        onClose={() => {
          setShowCorrectionDetailModal(false)
          setCorrectionDetailId(null)
          setCorrectionDetailData(null)
        }}
        onRefresh={() => {}}
        canDecide={canAccessNotificationAdmin(user) || isKetuaRTUser(user)}
        currentUserId={user?.id}
      />
      {createTemplateGuard.confirmModal}
      {editTemplateGuard.confirmModal}
      {scheduleGuard.confirmModal}
    </div>
  )
}
