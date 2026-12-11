import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import {
  Alert,
  Button,
  Card,
  Col,
  Descriptions,
  Dropdown,
  Empty,
  Input,
  InputNumber,
  Modal,
  Progress,
  Row,
  Select,
  Space,
  Spin,
  Switch,
  Table,
  Tag,
  Typography,
  message,
} from 'antd'
import {
  CloudDownloadOutlined,
  CloudServerOutlined,
  CloudUploadOutlined,
  DatabaseOutlined,
  DeleteOutlined,
  EyeOutlined,
  FolderOpenOutlined,
  HistoryOutlined,
  ReloadOutlined,
  SafetyCertificateOutlined,
  SettingOutlined,
  WarningOutlined,
} from '@ant-design/icons'
import { useAuth, isSuperAdminUser, hasPermission } from '@/app/AuthContext'
import { PageHeader } from '@/components/PageHeader'
import {
  type ArchiveJob,
  type ArchiveStorageSettings,
  type ArchiveTreeNode,
  type BackupActivityLog,
  type BackupOverview,
  type EligibleFilePreview,
  type FileArchive,
  type ImportSession,
  type ObjectIndexEntry,
  type RecoveryPlan,
  type RestoreSession,
  type RetentionConfig,
  type SystemBackup,
  type SystemBackupConfig,
  apiAbortImportSession,
  apiBrowseBackupObjects,
  apiCompleteImportSession,
  apiCreateRestoreSession,
  apiCreateSystemBackup,
  apiDeleteSystemBackup,
  apiDownloadSystemBackupBlob,
  apiFetchArchiveContentBlob,
  apiFetchRestoredItemBlob,
  apiGetArchiveDetail,
  apiGetArchiveStorageSettings,
  apiGetArchiveTree,
  apiGetBackupOverview,
  apiGetRestoreSession,
  apiGetRetentionConfig,
  apiGetSystemBackupConfig,
  apiGetSystemBackupDetail,
  apiInitImportSession,
  apiListArchiveJobs,
  apiListArchives,
  apiListBackupActivityLogs,
  apiListImportSessions,
  apiListRestoreSessions,
  apiListSystemBackups,
  apiPreviewEligibleFiles,
  apiResolveImportConflict,
  apiRevokeRestoreSession,
  apiRevokeRecoveryPreflight,
  apiRunRecoveryPreflight,
  apiTriggerArchiveJob,
  apiUpdateRetentionConfig,
  apiUpdateSystemBackupConfig,
  apiUploadImportChunk,
  apiVerifySystemBackup,
  formatBytes,
} from './backupApi'
import { TenantBackupTab } from './TenantBackupTab'
import { BackupExplorerTab } from './BackupExplorerTab'

const { Text, Paragraph } = Typography

type TabKey =
  | 'overview'
  | 'tenant-backup'
  | 'backup-explorer'
  | 'retention'
  | 'archive-storage'
  | 'file-archive'
  | 'system-backup'
  | 'activity-log'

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

function statusTag(status?: string | null) {
  const s = (status ?? '').toLowerCase()
  if (['completed', 'verified', 'ready', 'success', 'succeeded', 'ok'].includes(s)) {
    return <Tag color="green">{status}</Tag>
  }
  if (['running', 'queued', 'uploading', 'validating', 'generated'].includes(s)) {
    return <Tag color="blue">{status}</Tag>
  }
  if (['imported'].includes(s)) {
    return <Tag color="purple">{status}</Tag>
  }
  if (['warning', 'partial', 'partial_ready', 'partial_failed', 'conflict', 'pending'].includes(s)) {
    return <Tag color="orange">{status}</Tag>
  }
  if (['failed', 'corrupted', 'denied', 'full', 'mismatch', 'revoked', 'expired'].includes(s)) {
    return <Tag color="red">{status}</Tag>
  }
  return <Tag>{status || '—'}</Tag>
}

export function BackupPage() {
  const { user } = useAuth()
  const isSuperAdmin = isSuperAdminUser(user)
  const canRestoreArchive = isSuperAdmin || hasPermission(user, 'backup.archive.restore')

  const [activeTab, setActiveTab] = useState<TabKey>('overview')
  const [loading, setLoading] = useState(false)
  const [overview, setOverview] = useState<BackupOverview | null>(null)
  const [capacityModalOpen, setCapacityModalOpen] = useState(false)
  const capacityAlertShownRef = useRef(false)

  // Retention tab state
  const [retentionCfg, setRetentionCfg] = useState<RetentionConfig | null>(null)
  const [savingRetention, setSavingRetention] = useState(false)
  const [eligibleOpen, setEligibleOpen] = useState(false)
  const [eligibleItems, setEligibleItems] = useState<EligibleFilePreview[]>([])
  const [eligibleTotalBytes, setEligibleTotalBytes] = useState(0)
  const [archiveJobs, setArchiveJobs] = useState<ArchiveJob[]>([])

  // Archive Storage tab state
  const [archiveStorage, setArchiveStorage] = useState<ArchiveStorageSettings | null>(null)

  // File Archive Explorer state
  const [archiveTree, setArchiveTree] = useState<ArchiveTreeNode[]>([])
  const [selectedModule, setSelectedModule] = useState<string>('')
  const [selectedSubmenu, setSelectedSubmenu] = useState<string>('')
  const [archiveSearch, setArchiveSearch] = useState('')
  const [archivePage, setArchivePage] = useState(1)
  const [archiveTotal, setArchiveTotal] = useState(0)
  const [archives, setArchives] = useState<FileArchive[]>([])
  const [selectedArchiveIds, setSelectedArchiveIds] = useState<string[]>([])
  const [archiveDetail, setArchiveDetail] = useState<FileArchive | null>(null)
  const [restoreSessions, setRestoreSessions] = useState<RestoreSession[]>([])
  const [activeRestoreSession, setActiveRestoreSession] = useState<RestoreSession | null>(null)
  const [previewModal, setPreviewModal] = useState<{ title: string; url: string; mime: string } | null>(null)
  const [restoreReason, setRestoreReason] = useState('')
  const [restoreModalOpen, setRestoreModalOpen] = useState(false)

  // System Backup tab state
  const [sysCfg, setSysCfg] = useState<SystemBackupConfig | null>(null)
  const [savingSysCfg, setSavingSysCfg] = useState(false)
  const [backups, setBackups] = useState<SystemBackup[]>([])
  const [backupTotal, setBackupTotal] = useState(0)
  const [backupPage, setBackupPage] = useState(1)
  const [backupSourceFilter, setBackupSourceFilter] = useState<string>('')
  const [backupDetail, setBackupDetail] = useState<SystemBackup | null>(null)
  const [backupDetailOpen, setBackupDetailOpen] = useState(false)
  const [backupDetailLoading, setBackupDetailLoading] = useState(false)
  const [backupDetailError, setBackupDetailError] = useState<string | null>(null)
  const [backupDetailTargetId, setBackupDetailTargetId] = useState<string | null>(null)
  const [browseObjects, setBrowseObjects] = useState<ObjectIndexEntry[]>([])
  const [browseObjectsLoading, setBrowseObjectsLoading] = useState(false)
  const [browseObjectsError, setBrowseObjectsError] = useState<string | null>(null)
  const [browseSearch, setBrowseSearch] = useState('')
  const detailReqSeqRef = useRef(0)
  const [deleteTarget, setDeleteTarget] = useState<SystemBackup | null>(null)
  const [deleteConfirmCode, setDeleteConfirmCode] = useState('')
  const [recoveryPlan, setRecoveryPlan] = useState<RecoveryPlan | null>(null)
  const [recoveryTargetBackupID, setRecoveryTargetBackupID] = useState('')
  const [recoveryTargetModalOpen, setRecoveryTargetModalOpen] = useState(false)
  const [recoveryTargetDB, setRecoveryTargetDB] = useState('social_finance_recovery_drill')
  const [recoveryTargetActiveBucket, setRecoveryTargetActiveBucket] = useState('sf-recovery-active')
  const [recoveryTargetArchiveBucket, setRecoveryTargetArchiveBucket] = useState('sf-recovery-archive')

  // Import for Browsing state
  const [importModalOpen, setImportModalOpen] = useState(false)
  const [importProgress, setImportProgress] = useState(0)
  const [importSession, setImportSession] = useState<ImportSession | null>(null)
  const [importHistory, setImportHistory] = useState<ImportSession[]>([])
  const [uploadingImport, setUploadingImport] = useState(false)

  // Activity Log state
  const [logs, setLogs] = useState<BackupActivityLog[]>([])
  const [logTotal, setLogTotal] = useState(0)
  const [logPage, setLogPage] = useState(1)
  const [logCategory, setLogCategory] = useState('')
  const [logStatus, setLogStatus] = useState('')

  const tabs = useMemo(() => {
    const base: Array<{ key: TabKey; label: string }> = [
      { key: 'overview', label: 'Overview' },
      { key: 'tenant-backup', label: isSuperAdmin ? 'Tenant Backup (RT)' : 'Backup RT' },
      { key: 'backup-explorer', label: 'Backup Explorer' },
      { key: 'retention', label: 'Retention Settings' },
      { key: 'archive-storage', label: 'Archive Storage' },
      { key: 'file-archive', label: 'File Archive' },
    ]
    if (isSuperAdmin) {
      base.push({ key: 'system-backup', label: 'System Backup' })
    }
    base.push({ key: 'activity-log', label: 'Activity Log' })
    return base
  }, [isSuperAdmin])

  const loadOverview = useCallback(async () => {
    setLoading(true)
    try {
      const ov = await apiGetBackupOverview()
      setOverview(ov)
      if (
        isSuperAdmin &&
        ov.capacity_status &&
        (ov.capacity_status.status === 'warning' || ov.capacity_status.status === 'full') &&
        (!capacityAlertShownRef.current || ov.capacity_status.status === 'full')
      ) {
        capacityAlertShownRef.current = true
        setCapacityModalOpen(true)
      }
    } catch (err) {
      message.error(err instanceof Error ? err.message : 'Gagal memuat ringkasan Backup')
    } finally {
      setLoading(false)
    }
  }, [isSuperAdmin])

  const loadRetention = useCallback(async () => {
    setLoading(true)
    try {
      const cfg = await apiGetRetentionConfig()
      setRetentionCfg(cfg)
      if (isSuperAdmin) {
        const jobs = await apiListArchiveJobs(1, 10)
        setArchiveJobs(jobs.data ?? [])
      }
    } catch (err) {
      message.error(err instanceof Error ? err.message : 'Gagal memuat pengaturan retensi')
    } finally {
      setLoading(false)
    }
  }, [isSuperAdmin])

  const loadArchiveStorage = useCallback(async () => {
    setLoading(true)
    try {
      const st = await apiGetArchiveStorageSettings()
      setArchiveStorage(st)
    } catch (err) {
      message.error(err instanceof Error ? err.message : 'Gagal memuat status Archive Storage')
    } finally {
      setLoading(false)
    }
  }, [])

  const loadFileArchive = useCallback(async () => {
    setLoading(true)
    try {
      const [treeRes, listRes, restoresRes] = await Promise.all([
        apiGetArchiveTree(),
        apiListArchives({
          module: selectedModule || undefined,
          submenu: selectedSubmenu || undefined,
          q: archiveSearch || undefined,
          page: archivePage,
          per_page: 20,
        }),
        apiListRestoreSessions(1, 10),
      ])
      setArchiveTree(treeRes.data ?? [])
      setArchives(listRes.data ?? [])
      setArchiveTotal(listRes.pagination?.total ?? 0)
      setRestoreSessions(restoresRes.data ?? [])
    } catch (err) {
      message.error(err instanceof Error ? err.message : 'Gagal memuat File Archive')
    } finally {
      setLoading(false)
    }
  }, [selectedModule, selectedSubmenu, archiveSearch, archivePage])

  const loadSystemBackup = useCallback(async () => {
    if (!isSuperAdmin) return
    setLoading(true)
    try {
      const [cfgRes, listRes, impRes] = await Promise.all([
        apiGetSystemBackupConfig(),
        apiListSystemBackups({ source: backupSourceFilter || undefined, page: backupPage, per_page: 15 }),
        apiListImportSessions(1, 10),
      ])
      setSysCfg(cfgRes.config)
      setBackups(listRes.data ?? [])
      setBackupTotal(listRes.pagination?.total ?? 0)
      setImportHistory(impRes.data ?? [])
    } catch (err) {
      message.error(err instanceof Error ? err.message : 'Gagal memuat System Backup')
    } finally {
      setLoading(false)
    }
  }, [isSuperAdmin, backupSourceFilter, backupPage])

  const loadActivityLogs = useCallback(async () => {
    setLoading(true)
    try {
      const res = await apiListBackupActivityLogs({
        category: logCategory || undefined,
        status: logStatus || undefined,
        page: logPage,
        per_page: 20,
      })
      setLogs(res.data ?? [])
      setLogTotal(res.pagination?.total ?? 0)
    } catch (err) {
      message.error(err instanceof Error ? err.message : 'Gagal memuat Activity Log')
    } finally {
      setLoading(false)
    }
  }, [logCategory, logStatus, logPage])

  useEffect(() => {
    void loadOverview()
  }, [loadOverview])

  useEffect(() => {
    if (activeTab === 'retention') void loadRetention()
    if (activeTab === 'archive-storage') void loadArchiveStorage()
    if (activeTab === 'file-archive') void loadFileArchive()
    if (activeTab === 'system-backup') void loadSystemBackup()
    if (activeTab === 'activity-log') void loadActivityLogs()
  }, [activeTab, loadRetention, loadArchiveStorage, loadFileArchive, loadSystemBackup, loadActivityLogs])

  const handleSaveRetention = async () => {
    if (!retentionCfg || !isSuperAdmin) return
    setSavingRetention(true)
    try {
      const updated = await apiUpdateRetentionConfig(retentionCfg)
      setRetentionCfg(updated)
      message.success('Konfigurasi Retention berhasil disimpan ke PostgreSQL')
    } catch (err) {
      message.error(err instanceof Error ? err.message : 'Gagal menyimpan konfigurasi retensi')
    } finally {
      setSavingRetention(false)
    }
  }

  const handlePreviewEligible = async () => {
    try {
      const res = await apiPreviewEligibleFiles({ page: 1, per_page: 50 })
      setEligibleItems(res.data ?? [])
      setEligibleTotalBytes(res.estimated_bytes_freed ?? 0)
      setEligibleOpen(true)
    } catch (err) {
      message.error(err instanceof Error ? err.message : 'Gagal memuat kandidat file eligible')
    }
  }

  const handleTriggerArchive = async (dryRun: boolean) => {
    try {
      await apiTriggerArchiveJob({ dry_run: dryRun, run_sync: true }, `arch-${Date.now()}`)
      message.success(dryRun ? 'Dry-run Archive Job selesai' : 'Archive Job berhasil dijalankan')
      void loadRetention()
      void loadOverview()
    } catch (err) {
      message.error(err instanceof Error ? err.message : 'Gagal menjalankan Archive Job')
    }
  }

  const handleCreateRestore = async () => {
    if (selectedArchiveIds.length === 0) return
    try {
      const sess = await apiCreateRestoreSession(selectedArchiveIds, restoreReason, `restore-${Date.now()}`)
      message.success(`Restore Read-Only dibuat (${sess.restored_count}/${sess.total_requested} file siap diakses)`)
      setRestoreModalOpen(false)
      setRestoreReason('')
      setSelectedArchiveIds([])
      setActiveRestoreSession(sess)
      void loadFileArchive()
    } catch (err) {
      message.error(err instanceof Error ? err.message : 'Gagal membuat Restore Session')
    }
  }

  const handleOpenRestoredItem = async (sessionId: string, itemId: string, filename: string, mime: string, download: boolean) => {
    try {
      const blob = await apiFetchRestoredItemBlob(sessionId, itemId, download)
      const url = URL.createObjectURL(blob)
      if (download) {
        const a = document.createElement('a')
        a.href = url
        a.download = filename
        a.click()
        setTimeout(() => URL.revokeObjectURL(url), 5000)
      } else {
        setPreviewModal({ title: filename, url, mime })
      }
    } catch (err) {
      message.error(err instanceof Error ? err.message : 'Gagal membuka file arsip')
    }
  }

  const handleSaveSystemConfig = async () => {
    if (!sysCfg || !isSuperAdmin) return
    setSavingSysCfg(true)
    try {
      const res = await apiUpdateSystemBackupConfig({ ...sysCfg, auto_prune_enabled: false })
      setSysCfg(res.config)
      message.success('Pengaturan kapasitas System Backup berhasil disimpan')
      void loadOverview()
    } catch (err) {
      message.error(err instanceof Error ? err.message : 'Gagal menyimpan pengaturan System Backup')
    } finally {
      setSavingSysCfg(false)
    }
  }

  const handleCreateBackup = async () => {
    try {
      await apiCreateSystemBackup(`sysbkp-${Date.now()}`, false)
      message.success('System Backup masuk antrean backup-worker')
      void loadSystemBackup()
      void loadOverview()
    } catch (err) {
      message.error(err instanceof Error ? err.message : 'Pembuatan System Backup ditahan/gagal')
      void loadOverview()
    }
  }

  const handleVerifyBackup = async (id: string) => {
    try {
      const res = await apiVerifySystemBackup(id)
      message.success(`Verifikasi integritas selesai: ${res.integrity_status}`)
      void loadSystemBackup()
    } catch (err) {
      message.error(err instanceof Error ? err.message : 'Gagal memverifikasi integritas backup')
    }
  }

  const handleDownloadBackup = async (
    id: string,
    target: 'full' | 'postgres' | 'rustfs_active' | 'rustfs_archive' | 'manifest' | 'checksum',
  ) => {
    try {
      message.loading({ content: `Menyiapkan unduhan (${target})...`, key: 'bkp-dl' })
      const { blob, filename } = await apiDownloadSystemBackupBlob(id, target)
      const url = URL.createObjectURL(blob)
      const a = document.createElement('a')
      a.href = url
      a.download = filename
      a.click()
      setTimeout(() => URL.revokeObjectURL(url), 10000)
      message.success({ content: `Unduhan ${filename} dimulai`, key: 'bkp-dl' })
      void loadSystemBackup()
    } catch (err) {
      message.error({ content: err instanceof Error ? err.message : 'Unduhan gagal', key: 'bkp-dl' })
    }
  }

  const handleOpenArchiveDetail = async (fa: FileArchive) => {
    setArchiveDetail(fa)
    try {
      const full = await apiGetArchiveDetail(fa.id)
      setArchiveDetail(full)
    } catch {
      // keep table row metadata if detail enrichment fails
    }
  }

  const handleOpenArchiveContent = async (fa: FileArchive, download: boolean) => {
    try {
      const { blob, contentType } = await apiFetchArchiveContentBlob(fa.id, download)
      const url = URL.createObjectURL(blob)
      if (download) {
        const a = document.createElement('a')
        a.href = url
        a.download = fa.original_filename || 'archive-file'
        document.body.appendChild(a)
        a.click()
        a.remove()
        URL.revokeObjectURL(url)
      } else {
        setPreviewModal({
          title: fa.original_filename,
          url,
          mime: contentType || fa.mime_type,
        })
      }
    } catch (err) {
      message.error(err instanceof Error ? err.message : 'Gagal membuka konten arsip')
    }
  }

  const handleOpenBackupDetail = async (id: string) => {
    const reqSeq = ++detailReqSeqRef.current
    setBackupDetailOpen(true)
    setBackupDetailTargetId(id)
    setBackupDetailLoading(true)
    setBackupDetailError(null)
    setBackupDetail(null)
    setBrowseObjects([])
    setBrowseObjectsError(null)
    setBrowseSearch('')

    try {
      const det = await apiGetSystemBackupDetail(id)
      if (detailReqSeqRef.current !== reqSeq) return
      setBackupDetail(det)
    } catch (err) {
      if (detailReqSeqRef.current !== reqSeq) return
      const errMsg = err instanceof Error ? err.message : 'Gagal memuat detail backup'
      setBackupDetailError(errMsg)
      message.error(errMsg)
      setBackupDetailLoading(false)
      return
    } finally {
      if (detailReqSeqRef.current === reqSeq) {
        setBackupDetailLoading(false)
      }
    }

    // Fetch optional Tier-1 object index independently so backup-bucket IAM isolation
    // (sf-api has zero access to social-finance-backups) NEVER blocks opening Detail!
    setBrowseObjectsLoading(true)
    try {
      const objs = await apiBrowseBackupObjects(id, { page: 1, per_page: 25 })
      if (detailReqSeqRef.current !== reqSeq) return
      setBrowseObjects(objs.data ?? [])
    } catch (err) {
      if (detailReqSeqRef.current !== reqSeq) return
      setBrowseObjects([])
      setBrowseObjectsError(
        err instanceof Error
          ? err.message
          : 'Object index tidak tersedia (memerlukan akses baca bucket backup).',
      )
    } finally {
      if (detailReqSeqRef.current === reqSeq) {
        setBrowseObjectsLoading(false)
      }
    }
  }

  const handleCloseBackupDetail = () => {
    detailReqSeqRef.current += 1
    setBackupDetailOpen(false)
    setBackupDetailLoading(false)
    setBackupDetailError(null)
    setBackupDetail(null)
    setBackupDetailTargetId(null)
    setBrowseObjects([])
    setBrowseObjectsLoading(false)
    setBrowseObjectsError(null)
    setBrowseSearch('')
  }

  const handleUploadBackupFile = async (file: File) => {
    if (!file.name.toLowerCase().endsWith('.tar')) {
      message.error('Hanya file arsip backup (.sfbkp.tar) yang didukung')
      return
    }
    setUploadingImport(true)
    setImportProgress(0)
    setImportSession(null)
    try {
      const chunkSize = 5 * 1024 * 1024 // 5 MB (safe below Nginx 10 MB limit)
      let sess = await apiInitImportSession(file.name, file.size, chunkSize)
      setImportSession(sess)

      for (let part = 1; part <= sess.total_chunks; part++) {
        const start = (part - 1) * chunkSize
        const end = Math.min(start + chunkSize, file.size)
        const slice = file.slice(start, end)
        sess = await apiUploadImportChunk(sess.id, part, slice)
        setImportProgress(Math.round((part / sess.total_chunks) * 85))
      }

      const finalSess = await apiCompleteImportSession(sess.id)
      setImportSession(finalSess)
      setImportProgress(100)

      if (finalSess.status === 'imported') {
        message.success('Backup berhasil di-import untuk penelusuran (Read-Only Browsing)')
        void loadSystemBackup()
        void loadOverview()
      } else if (finalSess.status === 'conflict') {
        message.warning('Duplikasi Backup ID terdeteksi — pilih tindakan penanganan')
      } else {
        message.error(finalSess.error_message || 'Validasi backup gagal')
      }
    } catch (err) {
      message.error(err instanceof Error ? err.message : 'Gagal mengunggah backup')
    } finally {
      setUploadingImport(false)
    }
  }

  const handleResolveConflict = async (action: 'skip' | 'import_as_new_copy') => {
    if (!importSession) return
    try {
      const res = await apiResolveImportConflict(importSession.id, action)
      setImportSession(res)
      if (action === 'import_as_new_copy' && res.status === 'imported') {
        message.success('Backup di-import sebagai salinan baru tanpa menimpa backup lama')
      } else {
        message.info('Import dibatalkan; backup yang sudah ada tetap utuh')
      }
      void loadSystemBackup()
    } catch (err) {
      message.error(err instanceof Error ? err.message : 'Gagal menyelesaikan konflik import')
    }
  }

  const handleConfirmDeleteBackup = async () => {
    if (!deleteTarget) return
    try {
      await apiDeleteSystemBackup(deleteTarget.id, deleteConfirmCode)
      message.success('Salinan backup di server dihapus (salinan lokal pengguna tidak terpengaruh)')
      setDeleteTarget(null)
      setDeleteConfirmCode('')
      void loadSystemBackup()
      void loadOverview()
    } catch (err) {
      message.error(err instanceof Error ? err.message : 'Gagal menghapus backup')
    }
  }

  const handleRunPreflight = async (backupId: string) => {
    setRecoveryTargetBackupID(backupId)
    setRecoveryTargetModalOpen(true)
  }

  const handleSubmitRecoveryPreflight = async () => {
    try {
      const plan = await apiRunRecoveryPreflight(recoveryTargetBackupID, {
        target_db: recoveryTargetDB.trim(),
        target_active_bucket: recoveryTargetActiveBucket.trim(),
        target_archive_bucket: recoveryTargetArchiveBucket.trim(),
      })
      setRecoveryPlan(plan)
      setRecoveryTargetModalOpen(false)
    } catch (err) {
      message.error(err instanceof Error ? err.message : 'Gagal menjalankan Recovery Preflight')
    }
  }

  const handleRevokeRecoveryPreflight = async () => {
    if (!recoveryPlan) return
    try {
      await apiRevokeRecoveryPreflight(recoveryPlan.id)
      message.success('Otorisasi Recovery Preflight telah dicabut')
      setRecoveryPlan(null)
    } catch (err) {
      message.error(err instanceof Error ? err.message : 'Gagal mencabut Recovery Preflight')
    }
  }

  const cap = overview?.capacity_status

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <PageHeader
        title="Backup & Penyimpanan"
        subtitle="Manajemen File Archive Permanen, Retensi, Optimasi Gambar, System Backup & Import for Browsing"
        actions={
          <Button icon={<ReloadOutlined />} onClick={() => void loadOverview()}>
            Muat Ulang
          </Button>
        }
      />

      {/* Underline Tab Bar (consistent with Social Finance AndJoy design system) */}
      <div
        role="tablist"
        style={{
          display: 'flex',
          gap: 8,
          borderBottom: '1px solid var(--sf-border)',
          overflowX: 'auto',
          paddingBottom: 2,
        }}
      >
        {tabs.map((t) => {
          const active = activeTab === t.key
          return (
            <button
              key={t.key}
              role="tab"
              aria-selected={active}
              onClick={() => setActiveTab(t.key)}
              style={{
                background: 'transparent',
                border: 'none',
                borderBottom: active ? '2px solid var(--sf-accent)' : '2px solid transparent',
                color: active ? 'var(--sf-text)' : 'var(--sf-text-muted)',
                fontWeight: active ? 600 : 500,
                padding: '10px 14px',
                cursor: 'pointer',
                whiteSpace: 'nowrap',
                fontSize: 13,
              }}
            >
              {t.label}
            </button>
          )
        })}
      </div>

      <Spin spinning={loading}>
        {/* TAB: TENANT BACKUP (RT) */}
        {activeTab === 'tenant-backup' && (
          <TenantBackupTab
            isSuperAdmin={isSuperAdmin}
            onOpenExplorer={() => setActiveTab('backup-explorer')}
          />
        )}

        {/* TAB: BACKUP EXPLORER (READ-ONLY HISTORICAL BROWSER) */}
        {activeTab === 'backup-explorer' && <BackupExplorerTab isSuperAdmin={isSuperAdmin} />}

        {/* TAB 1: OVERVIEW */}
        {activeTab === 'overview' && overview && (
          <Space direction="vertical" size={16} style={{ width: '100%' }}>
            {overview.is_same_host_warning && (
              <Alert
                type="warning"
                showIcon
                icon={<WarningOutlined />}
                message="Peringatan Topologi Single-VPS (Same-Host Storage)"
                description={overview.same_host_warning_message}
              />
            )}

            {isSuperAdmin && cap && cap.status !== 'ok' && (
              <Alert
                type={cap.status === 'full' ? 'error' : 'warning'}
                showIcon
                message={
                  cap.status === 'full'
                    ? 'Kapasitas System Backup Penuh — Pembuatan Backup Baru Ditahan'
                    : 'Kapasitas System Backup Mendekati Batas'
                }
                description={cap.reasons.join(' ')}
                action={
                  <Button size="small" onClick={() => setActiveTab('system-backup')}>
                    Kelola System Backup
                  </Button>
                }
              />
            )}

            <Row gutter={[16, 16]}>
              <Col xs={24} sm={12} lg={6}>
                <Card size="small" title="Active Storage">
                  <div style={{ fontSize: 22, fontWeight: 700, fontFamily: 'var(--sf-font-mono)' }}>
                    {formatBytes(overview.active_storage_bytes)}
                  </div>
                  <Text type="secondary">{overview.active_files_count} file aktif</Text>
                </Card>
              </Col>
              <Col xs={24} sm={12} lg={6}>
                <Card size="small" title="Archive Storage (Permanen)">
                  <div style={{ fontSize: 22, fontWeight: 700, fontFamily: 'var(--sf-font-mono)' }}>
                    {formatBytes(overview.archive_storage_bytes)}
                  </div>
                  <Text type="secondary">{overview.archive_files_count} file arsip</Text>
                </Card>
              </Col>
              {isSuperAdmin && (
                <Col xs={24} sm={12} lg={6}>
                  <Card size="small" title="System Backup Storage">
                    <div style={{ fontSize: 22, fontWeight: 700, fontFamily: 'var(--sf-font-mono)' }}>
                      {formatBytes(overview.backup_storage_bytes)}
                    </div>
                    <Text type="secondary">
                      {overview.generated_backup_count ?? 0} generated · {overview.imported_backup_count ?? 0} imported
                    </Text>
                  </Card>
                </Col>
              )}
              <Col xs={24} sm={12} lg={6}>
                <Card size="small" title="Ruang Dibebaskan & Optimasi">
                  <div style={{ fontSize: 22, fontWeight: 700, fontFamily: 'var(--sf-font-mono)' }}>
                    {formatBytes(overview.bytes_freed_by_archive + overview.bytes_saved_by_optimization)}
                  </div>
                  <Text type="secondary">
                    Eligible arsip: {overview.eligible_for_archive_count} file ({formatBytes(overview.eligible_for_archive_bytes)})
                  </Text>
                </Card>
              </Col>
            </Row>

            {isSuperAdmin && cap && (
              <Card size="small" title="Indikator Kapasitas System Backup & Disk Server">
                <Row gutter={[16, 16]}>
                  <Col xs={24} md={8}>
                    <Text strong>System Backup Sets (Generated)</Text>
                    <div style={{ fontFamily: 'var(--sf-font-mono)', margin: '4px 0' }}>
                      {cap.sets_counted_toward_cap} / {cap.max_backup_sets ?? 'Unlimited'}
                    </div>
                    <Progress
                      percent={cap.max_backup_sets ? Math.min(100, cap.sets_percent) : 0}
                      status={cap.sets_percent >= 100 ? 'exception' : cap.sets_percent >= cap.warning_threshold_percent ? 'active' : 'normal'}
                    />
                  </Col>
                  <Col xs={24} md={8}>
                    <Text strong>Penyimpanan System Backup (GB)</Text>
                    <div style={{ fontFamily: 'var(--sf-font-mono)', margin: '4px 0' }}>
                      {formatBytes(cap.backup_storage_used_bytes)} / {cap.max_backup_storage_bytes ? formatBytes(cap.max_backup_storage_bytes) : 'Unlimited'}
                    </div>
                    <Progress
                      percent={cap.max_backup_storage_bytes ? Math.min(100, cap.storage_percent) : 0}
                      status={cap.storage_percent >= 100 ? 'exception' : cap.storage_percent >= cap.warning_threshold_percent ? 'active' : 'normal'}
                    />
                  </Col>
                  <Col xs={24} md={8}>
                    <Text strong>Sisa Disk Host VPS</Text>
                    <div style={{ fontFamily: 'var(--sf-font-mono)', margin: '4px 0' }}>
                      {formatBytes(cap.host_disk_free_bytes)} bebas / {formatBytes(cap.host_disk_total_bytes)}
                    </div>
                    <Progress
                      percent={Math.min(100, cap.host_disk_used_percent)}
                      status={cap.host_disk_free_bytes < cap.min_free_disk_bytes ? 'exception' : 'normal'}
                    />
                  </Col>
                </Row>
              </Card>
            )}

            <Row gutter={[16, 16]}>
              {isSuperAdmin && (
                <Col xs={24} md={12}>
                  <Card size="small" title="Latest Successful System Backup">
                    {overview.latest_successful_backup ? (
                      <Descriptions column={1} size="small">
                        <Descriptions.Item label="Backup ID">
                          <Text code>{overview.latest_successful_backup.backup_code}</Text>
                        </Descriptions.Item>
                        <Descriptions.Item label="Waktu">
                          {formatDateTime(overview.latest_successful_backup.original_backup_at)}
                        </Descriptions.Item>
                        <Descriptions.Item label="Integritas">
                          {statusTag(overview.latest_successful_backup.integrity_status)}
                        </Descriptions.Item>
                        <Descriptions.Item label="Total Ukuran">
                          {formatBytes(overview.latest_successful_backup.total_size_bytes)}
                        </Descriptions.Item>
                      </Descriptions>
                    ) : (
                      <Empty description="Belum ada System Backup berhasil" />
                    )}
                  </Card>
                </Col>
              )}
              <Col xs={24} md={isSuperAdmin ? 12 : 24}>
                <Card size="small" title="Latest Archive Job">
                  {overview.latest_archive_job ? (
                    <Descriptions column={1} size="small">
                      <Descriptions.Item label="Status">{statusTag(overview.latest_archive_job.status)}</Descriptions.Item>
                      <Descriptions.Item label="Hasil">
                        {overview.latest_archive_job.succeeded_count} berhasil · {overview.latest_archive_job.failed_count} gagal · {overview.latest_archive_job.skipped_count} dilewati
                      </Descriptions.Item>
                      <Descriptions.Item label="Waktu Selesai">
                        {formatDateTime(overview.latest_archive_job.finished_at)}
                      </Descriptions.Item>
                    </Descriptions>
                  ) : (
                    <Empty description="Belum ada Archive Job dijalankan" />
                  )}
                </Card>
              </Col>
            </Row>
          </Space>
        )}

        {/* TAB 2: RETENTION SETTINGS */}
        {activeTab === 'retention' && retentionCfg && (
          <Space direction="vertical" size={16} style={{ width: '100%' }}>
            <Card
              size="small"
              title="Kebijakan Retensi File Operasional (PostgreSQL)"
              extra={
                <Space>
                  <Button onClick={() => void handlePreviewEligible()}>Preview File Eligible</Button>
                  {isSuperAdmin && (
                    <>
                      <Button onClick={() => void handleTriggerArchive(true)}>Dry-Run Archive</Button>
                      <Button type="primary" onClick={() => void handleTriggerArchive(false)}>
                        Jalankan Archive Sekarang
                      </Button>
                    </>
                  )}
                </Space>
              }
            >
              {!isSuperAdmin && (
                <Alert
                  type="info"
                  showIcon
                  style={{ marginBottom: 16 }}
                  message="Mode Read-Only: Pengaturan retensi global hanya dapat diubah oleh SuperAdmin."
                />
              )}
              <Row gutter={[16, 16]}>
                <Col xs={24} sm={12} md={6}>
                  <Text strong>Retention Days</Text>
                  <div>
                    <InputNumber
                      min={1}
                      max={3650}
                      disabled={!isSuperAdmin}
                      value={retentionCfg.retention_days}
                      onChange={(v) => setRetentionCfg({ ...retentionCfg, retention_days: Number(v || 365) })}
                      style={{ width: '100%', marginTop: 4 }}
                    />
                  </div>
                </Col>
                <Col xs={24} sm={12} md={6}>
                  <Text strong>Interval Scheduler (Jam)</Text>
                  <div>
                    <InputNumber
                      min={1}
                      max={168}
                      disabled={!isSuperAdmin}
                      value={retentionCfg.scheduler_interval_hours}
                      onChange={(v) => setRetentionCfg({ ...retentionCfg, scheduler_interval_hours: Number(v || 24) })}
                      style={{ width: '100%', marginTop: 4 }}
                    />
                  </div>
                </Col>
                <Col xs={24} sm={12} md={6}>
                  <Text strong>Jadwal WIB (HH:MM)</Text>
                  <Input
                    disabled={!isSuperAdmin}
                    value={retentionCfg.schedule_time_wib}
                    onChange={(e) => setRetentionCfg({ ...retentionCfg, schedule_time_wib: e.target.value })}
                    style={{ marginTop: 4 }}
                  />
                </Col>
                <Col xs={24} sm={12} md={6}>
                  <Text strong>Batch Size</Text>
                  <div>
                    <InputNumber
                      min={1}
                      max={500}
                      disabled={!isSuperAdmin}
                      value={retentionCfg.batch_size}
                      onChange={(v) => setRetentionCfg({ ...retentionCfg, batch_size: Number(v || 100) })}
                      style={{ width: '100%', marginTop: 4 }}
                    />
                  </div>
                </Col>
              </Row>

              <Row gutter={[16, 12]} style={{ marginTop: 16 }}>
                <Col xs={24} sm={12} md={8}>
                  <Space>
                    <Switch
                      disabled={!isSuperAdmin}
                      checked={retentionCfg.scheduler_enabled}
                      onChange={(v) => setRetentionCfg({ ...retentionCfg, scheduler_enabled: v })}
                    />
                    <Text>Scheduler Retensi Aktif</Text>
                  </Space>
                </Col>
                <Col xs={24} sm={12} md={8}>
                  <Space>
                    <Tag color="green">Permanent Archive: Aktif (Tanpa Auto-Delete)</Tag>
                  </Space>
                </Col>
                <Col xs={24} sm={12} md={8}>
                  <Space>
                    <Switch
                      disabled={!isSuperAdmin}
                      checked={retentionCfg.image_optimization_enabled}
                      onChange={(v) => setRetentionCfg({ ...retentionCfg, image_optimization_enabled: v })}
                    />
                    <Text>Image Optimization Aktif</Text>
                  </Space>
                </Col>
              </Row>

              <Card size="small" type="inner" title="Exemption Rules (Lindungi File Entitas Aktif)" style={{ marginTop: 16 }}>
                <Row gutter={[16, 12]}>
                  {[
                    ['exempt_active_profiles', 'Lindungi Avatar Warga Aktif'],
                    ['exempt_active_templates', 'Lindungi Template Notifikasi & Banner Aktif'],
                    ['exempt_active_banners', 'Lindungi Banner Aktif & Pengumuman Permanen'],
                    ['exempt_active_activities', 'Lindungi Kegiatan Berjalan / Draft'],
                    ['exempt_pending_transactions', 'Lindungi Pembayaran PENDING & Draft KAS RW'],
                    ['exempt_active_packages', 'Lindungi Paket Belum Diambil (Dititipkan)'],
                  ].map(([field, label]) => (
                    <Col xs={24} sm={12} key={field}>
                      <Space>
                        <Switch
                          disabled={!isSuperAdmin}
                          checked={Boolean(retentionCfg[field as keyof RetentionConfig])}
                          onChange={(v) => setRetentionCfg({ ...retentionCfg, [field]: v })}
                        />
                        <Text>{label}</Text>
                      </Space>
                    </Col>
                  ))}
                </Row>
              </Card>

              {isSuperAdmin && (
                <div style={{ marginTop: 16 }}>
                  <Button type="primary" className="sf-btn-positive" loading={savingRetention} onClick={() => void handleSaveRetention()}>
                    Simpan Konfigurasi Retensi
                  </Button>
                </div>
              )}
            </Card>

            {isSuperAdmin && (
              <Card size="small" title="Riwayat Archive Jobs">
                <Table
                  size="small"
                  rowKey="id"
                  dataSource={archiveJobs}
                  pagination={false}
                  scroll={{ x: 700 }}
                  columns={[
                    { title: 'Waktu', dataIndex: 'created_at', render: formatDateTime },
                    { title: 'Pemicu', dataIndex: 'trigger_type', render: (v, r) => `${v}${r.dry_run ? ' (dry-run)' : ''}` },
                    { title: 'Status', dataIndex: 'status', render: statusTag },
                    { title: 'Kandidat', dataIndex: 'total_candidates' },
                    { title: 'Berhasil / Gagal / Lewat', render: (_, r) => `${r.succeeded_count} / ${r.failed_count} / ${r.skipped_count}` },
                    { title: 'Dibebaskan', dataIndex: 'bytes_freed', render: formatBytes },
                  ]}
                />
              </Card>
            )}
          </Space>
        )}

        {/* TAB 3: ARCHIVE STORAGE SETTINGS */}
        {activeTab === 'archive-storage' && archiveStorage && (
          <Space direction="vertical" size={16} style={{ width: '100%' }}>
            <Card size="small" title="Status Bucket & Kebijakan Archive Storage">
              <Descriptions bordered size="small" column={{ xs: 1, sm: 2 }}>
                <Descriptions.Item label="Kesehatan RustFS">
                  {archiveStorage.storage_healthy ? <Tag color="green">Healthy</Tag> : <Tag color="red">Unhealthy</Tag>}
                </Descriptions.Item>
                <Descriptions.Item label="Kebijakan Arsip">
                  <Tag color="green">Permanen · Auto-Delete Nonaktif</Tag>
                </Descriptions.Item>
                <Descriptions.Item label="Active Bucket">
                  <Text code>{archiveStorage.active_bucket}</Text>{' '}
                  {archiveStorage.active_bucket_exists ? <Tag color="green">Private</Tag> : <Tag color="red">Missing</Tag>}
                </Descriptions.Item>
                <Descriptions.Item label="Archive Bucket">
                  <Text code>{archiveStorage.archive_bucket}</Text>{' '}
                  {archiveStorage.archive_bucket_exists ? <Tag color="green">Private</Tag> : <Tag color="red">Missing</Tag>}
                </Descriptions.Item>
                <Descriptions.Item label="Total Item File Archive">
                  {archiveStorage.archive_total_files} file (terpisah dari System Backup Sets)
                </Descriptions.Item>
                <Descriptions.Item label="Total Kapasitas File Archive">
                  {formatBytes(archiveStorage.archive_total_bytes)}
                </Descriptions.Item>
              </Descriptions>
            </Card>

            <Card size="small" title="Profil Image Optimization Aktif">
              <Table
                size="small"
                rowKey="category"
                pagination={false}
                dataSource={archiveStorage.optimization_profiles}
                columns={[
                  { title: 'Kategori Media', dataIndex: 'category' },
                  { title: 'Maks Dimensi', dataIndex: 'max_dimension' },
                  { title: 'Thumbnail', dataIndex: 'thumbnail' },
                  { title: 'Format Output', dataIndex: 'format' },
                ]}
              />
            </Card>
          </Space>
        )}

        {/* TAB 4: FILE ARCHIVE EXPLORER & READ-ONLY RESTORE */}
        {activeTab === 'file-archive' && (
          <Space direction="vertical" size={16} style={{ width: '100%' }}>
            <Row gutter={[16, 16]}>
              <Col xs={24} lg={6}>
                <Card size="small" title={<Space><FolderOpenOutlined /><span>Modul & Submenu</span></Space>}>
                  <Space direction="vertical" style={{ width: '100%' }} size={4}>
                    <Button
                      block
                      type={!selectedModule ? 'primary' : 'text'}
                      style={{ textAlign: 'left' }}
                      onClick={() => {
                        setSelectedModule('')
                        setSelectedSubmenu('')
                        setArchivePage(1)
                      }}
                    >
                      Semua File Arsip
                    </Button>
                    {archiveTree.map((node) => {
                      const isSel = selectedModule === node.module_code && selectedSubmenu === (node.submenu_code ?? '')
                      return (
                        <Button
                          key={`${node.module_code}-${node.submenu_code}`}
                          block
                          type={isSel ? 'primary' : 'text'}
                          style={{ textAlign: 'left', display: 'flex', justifyContent: 'space-between' }}
                          onClick={() => {
                            setSelectedModule(node.module_code)
                            setSelectedSubmenu(node.submenu_code ?? '')
                            setArchivePage(1)
                          }}
                        >
                          <span>{node.module_label} / {node.submenu_label}</span>
                          <Tag>{node.file_count}</Tag>
                        </Button>
                      )
                    })}
                  </Space>
                </Card>
              </Col>

              <Col xs={24} lg={18}>
                <Card
                  size="small"
                  title="Backup Explorer — File Archive Permanen (Read-Only)"
                  extra={
                    <Space wrap>
                      <Input.Search
                        placeholder="Cari nama file / entitas..."
                        allowClear
                        value={archiveSearch}
                        onChange={(e) => setArchiveSearch(e.target.value)}
                        onSearch={() => {
                          setArchivePage(1)
                          void loadFileArchive()
                        }}
                        style={{ width: 220 }}
                      />
                      {canRestoreArchive && (
                        <Button
                          type="primary"
                          disabled={selectedArchiveIds.length === 0}
                          onClick={() => setRestoreModalOpen(true)}
                        >
                          Restore Read-Only ({selectedArchiveIds.length})
                        </Button>
                      )}
                    </Space>
                  }
                >
                  <Table
                    size="small"
                    rowKey="id"
                    dataSource={archives}
                    scroll={{ x: 800 }}
                    rowSelection={
                      canRestoreArchive
                        ? {
                            selectedRowKeys: selectedArchiveIds,
                            onChange: (keys) => setSelectedArchiveIds(keys.map(String)),
                          }
                        : undefined
                    }
                    pagination={{
                      current: archivePage,
                      pageSize: 20,
                      total: archiveTotal,
                      onChange: (p) => setArchivePage(p),
                    }}
                    columns={[
                      { title: 'File', dataIndex: 'original_filename', render: (v, r) => <div><Text strong>{v}</Text><div><Text type="secondary" style={{ fontSize: 12 }}>{r.entity_label || r.entity_type}</Text></div></div> },
                      { title: 'Modul / Submenu', render: (_, r) => <Tag>{r.module_code}/{r.submenu_code}</Tag> },
                      { title: 'RT Pemilik', render: (_, r) => r.rt_name ? <Tag color="blue">RT {r.rt_name}</Tag> : <Tag>{r.owner_scope}</Tag> },
                      { title: 'MIME / Ukuran', render: (_, r) => <div><Text style={{ fontSize: 12 }}>{r.mime_type}</Text><div><Text type="secondary" style={{ fontSize: 12 }}>{formatBytes(r.size_bytes)}</Text></div></div> },
                      { title: 'Checksum', dataIndex: 'verification_status', render: statusTag },
                      { title: 'Upload', dataIndex: 'uploaded_at', render: formatDateTime },
                      { title: 'Diarsipkan', dataIndex: 'archived_at', render: formatDateTime },
                      {
                        title: 'Aksi',
                        render: (_, r) => {
                          const canPreview = r.previewable ?? (r.mime_type?.startsWith('image/') || r.mime_type === 'application/pdf')
                          return (
                            <Space size={4}>
                              {canPreview && (
                                <Button size="small" type="primary" ghost icon={<EyeOutlined />} onClick={() => void handleOpenArchiveContent(r, false)}>
                                  Preview
                                </Button>
                              )}
                              <Button size="small" icon={<CloudDownloadOutlined />} onClick={() => void handleOpenArchiveContent(r, true)}>
                                Unduh
                              </Button>
                              <Button size="small" onClick={() => void handleOpenArchiveDetail(r)}>
                                Detail
                              </Button>
                            </Space>
                          )
                        },
                      },
                    ]}
                  />
                </Card>

                <Card size="small" title={<Space><HistoryOutlined /><span>Riwayat Restore Read-Only</span></Space>} style={{ marginTop: 16 }}>
                  <Table
                    size="small"
                    rowKey="id"
                    dataSource={restoreSessions}
                    pagination={false}
                    scroll={{ x: 700 }}
                    columns={[
                      { title: 'Waktu', dataIndex: 'created_at', render: formatDateTime },
                      { title: 'Status', dataIndex: 'status', render: statusTag },
                      { title: 'File Siap / Gagal', render: (_, r) => `${r.restored_count} / ${r.failed_count}` },
                      { title: 'Kedaluwarsa', dataIndex: 'expires_at', render: formatDateTime },
                      {
                        title: 'Aksi',
                        render: (_, r) => (
                          <Space>
                            <Button
                              size="small"
                              onClick={async () => {
                                const det = await apiGetRestoreSession(r.id)
                                setActiveRestoreSession(det)
                              }}
                            >
                              Buka Read-Only
                            </Button>
                            {(r.status === 'ready' || r.status === 'partial_ready') && (
                              <Button
                                size="small"
                                danger
                                onClick={async () => {
                                  await apiRevokeRestoreSession(r.id)
                                  message.success('Sesi restore dicabut')
                                  void loadFileArchive()
                                }}
                              >
                                Cabut
                              </Button>
                            )}
                          </Space>
                        ),
                      },
                    ]}
                  />
                </Card>
              </Col>
            </Row>
          </Space>
        )}

        {/* TAB 5: SYSTEM BACKUP (SUPERADMIN ONLY) */}
        {activeTab === 'system-backup' && isSuperAdmin && (
          <Space direction="vertical" size={16} style={{ width: '100%' }}>
            {sysCfg && (
              <Card size="small" title={<Space><SettingOutlined /><span>Pengaturan Kapasitas System Backup (Terpisah dari File Archive)</span></Space>}>
                <Row gutter={[16, 12]}>
                  <Col xs={24} sm={12} md={6}>
                    <Text strong>Maximum System Backup Sets</Text>
                    <Select
                      style={{ width: '100%', marginTop: 4 }}
                      value={sysCfg.max_backup_sets === null ? 'unlimited' : String(sysCfg.max_backup_sets)}
                      onChange={(val) =>
                        setSysCfg({ ...sysCfg, max_backup_sets: val === 'unlimited' ? null : Number(val) })
                      }
                      options={[
                        { value: '5', label: '5 backup sets' },
                        { value: '10', label: '10 backup sets' },
                        { value: '20', label: '20 backup sets' },
                        { value: '30', label: '30 backup sets' },
                        { value: '50', label: '50 backup sets' },
                        { value: 'unlimited', label: 'Unlimited' },
                      ]}
                    />
                  </Col>
                  <Col xs={24} sm={12} md={6}>
                    <Text strong>Custom Max Sets (kosong = Unlimited)</Text>
                    <div>
                      <InputNumber
                        min={1}
                        max={1000}
                        value={sysCfg.max_backup_sets ?? undefined}
                        onChange={(v) => setSysCfg({ ...sysCfg, max_backup_sets: v ? Number(v) : null })}
                        style={{ width: '100%', marginTop: 4 }}
                      />
                    </div>
                  </Col>
                  <Col xs={24} sm={12} md={4}>
                    <Text strong>Max Storage (GB)</Text>
                    <div>
                      <InputNumber
                        min={1}
                        max={500}
                        value={sysCfg.max_backup_storage_gb ?? undefined}
                        onChange={(v) => setSysCfg({ ...sysCfg, max_backup_storage_gb: v ? Number(v) : null })}
                        style={{ width: '100%', marginTop: 4 }}
                      />
                    </div>
                  </Col>
                  <Col xs={24} sm={12} md={4}>
                    <Text strong>Warning (%)</Text>
                    <div>
                      <InputNumber
                        min={50}
                        max={99}
                        value={sysCfg.warning_threshold_percent}
                        onChange={(v) => setSysCfg({ ...sysCfg, warning_threshold_percent: Number(v || 80) })}
                        style={{ width: '100%', marginTop: 4 }}
                      />
                    </div>
                  </Col>
                  <Col xs={24} sm={12} md={4}>
                    <Text strong>Min Free Disk (GB)</Text>
                    <div>
                      <InputNumber
                        min={1}
                        max={100}
                        value={sysCfg.min_free_disk_gb}
                        onChange={(v) => setSysCfg({ ...sysCfg, min_free_disk_gb: Number(v || 8) })}
                        style={{ width: '100%', marginTop: 4 }}
                      />
                    </div>
                  </Col>
                </Row>
                <Space wrap style={{ marginTop: 12 }}>
                  <Tag color="red">Auto Prune: Nonaktif (Tidak Pernah Hapus Backup Otomatis)</Tag>
                  <Tag color="purple">Backup Imported: Hanya Dihitung Terhadap Batas GB</Tag>
                  <Button type="primary" size="small" className="sf-btn-positive" loading={savingSysCfg} onClick={() => void handleSaveSystemConfig()}>
                    Simpan Batas Kapasitas
                  </Button>
                </Space>
              </Card>
            )}

            <Card
              size="small"
              title={<Space><DatabaseOutlined /><span>Katalog System Backup (PostgreSQL + RustFS Active + RustFS Archive)</span></Space>}
              extra={
                <Space wrap>
                  <Select
                    allowClear
                    placeholder="Semua Sumber"
                    style={{ width: 150 }}
                    value={backupSourceFilter || undefined}
                    onChange={(v) => {
                      setBackupSourceFilter(v ?? '')
                      setBackupPage(1)
                    }}
                    options={[
                      { value: 'generated', label: 'Generated' },
                      { value: 'imported', label: 'Imported' },
                    ]}
                  />
                  <Button icon={<CloudUploadOutlined />} onClick={() => { setImportSession(null); setImportProgress(0); setImportModalOpen(true) }}>
                    Upload / Import Backup
                  </Button>
                  <Button
                    type="primary"
                    icon={<CloudServerOutlined />}
                    disabled={cap?.can_create_backup === false}
                    onClick={() => void handleCreateBackup()}
                  >
                    Buat Backup Sekarang
                  </Button>
                </Space>
              }
            >
              <Table
                size="small"
                rowKey="id"
                dataSource={backups}
                scroll={{ x: 1100 }}
                pagination={{ current: backupPage, pageSize: 15, total: backupTotal, onChange: setBackupPage }}
                columns={[
                  {
                    title: 'Backup ID',
                    dataIndex: 'backup_code',
                    render: (v, r) => (
                      <div>
                        <Text code>{v}</Text>
                        <div style={{ marginTop: 2 }}>{statusTag(r.source)}</div>
                      </div>
                    ),
                  },
                  {
                    title: 'Tanggal Asli / Import',
                    render: (_, r) => (
                      <div>
                        <div>Asli: {formatDateTime(r.original_backup_at)}</div>
                        {r.imported_at && <Text type="secondary" style={{ fontSize: 12 }}>Import: {formatDateTime(r.imported_at)}</Text>}
                      </div>
                    ),
                  },
                  { title: 'DB', dataIndex: 'db_size_bytes', render: formatBytes },
                  { title: 'Active / Archive', render: (_, r) => `${formatBytes(r.active_storage_size_bytes)} / ${formatBytes(r.archive_storage_size_bytes)}` },
                  { title: 'Total', dataIndex: 'total_size_bytes', render: formatBytes },
                  { title: 'Versi / Schema', render: (_, r) => `${r.app_version} (v${r.db_schema_version})` },
                  { title: 'Status', dataIndex: 'status', render: statusTag },
                  { title: 'Integritas', dataIndex: 'integrity_status', render: statusTag },
                  {
                    title: 'Aksi',
                    render: (_, r) => (
                      <Space size={4}>
                        <Button
                          size="small"
                          icon={<EyeOutlined />}
                          onClick={(e) => {
                            e.stopPropagation()
                            void handleOpenBackupDetail(r.id)
                          }}
                        >
                          Detail
                        </Button>
                        <Button size="small" icon={<SafetyCertificateOutlined />} onClick={() => void handleVerifyBackup(r.id)}>
                          Verify
                        </Button>
                        <Dropdown
                          menu={{
                            items: [
                              { key: 'full', label: 'Full Backup Set (.sfbkp.tar)', onClick: () => void handleDownloadBackup(r.id, 'full') },
                              { key: 'postgres', label: 'PostgreSQL Dump', onClick: () => void handleDownloadBackup(r.id, 'postgres') },
                              { key: 'rustfs_active', label: 'RustFS Active Storage', onClick: () => void handleDownloadBackup(r.id, 'rustfs_active') },
                              { key: 'rustfs_archive', label: 'RustFS Archive Storage', onClick: () => void handleDownloadBackup(r.id, 'rustfs_archive') },
                              { key: 'manifest', label: 'Manifest (JSON)', onClick: () => void handleDownloadBackup(r.id, 'manifest') },
                              { key: 'checksum', label: 'Checksum (SHA-256)', onClick: () => void handleDownloadBackup(r.id, 'checksum') },
                            ],
                          }}
                        >
                          <Button size="small" icon={<CloudDownloadOutlined />}>Unduh</Button>
                        </Dropdown>
                        <Button size="small" danger icon={<DeleteOutlined />} onClick={() => { setDeleteTarget(r); setDeleteConfirmCode('') }} />
                      </Space>
                    ),
                  },
                ]}
              />
            </Card>

            {importHistory.length > 0 && (
              <Card size="small" title="Riwayat Upload / Import Backup Archive">
                <Table
                  size="small"
                  rowKey="id"
                  dataSource={importHistory}
                  pagination={false}
                  scroll={{ x: 750 }}
                  columns={[
                    { title: 'Waktu', dataIndex: 'created_at', render: formatDateTime },
                    { title: 'File', dataIndex: 'original_filename' },
                    { title: 'Ukuran', dataIndex: 'expected_size_bytes', render: formatBytes },
                    { title: 'Status', dataIndex: 'status', render: statusTag },
                    { title: 'Backup Terdeteksi', dataIndex: 'detected_backup_code', render: (v) => v ? <Text code>{v}</Text> : '—' },
                    { title: 'Catatan / Error', dataIndex: 'error_message', render: (v) => v || '—' },
                  ]}
                />
              </Card>
            )}
          </Space>
        )}

        {/* TAB 6: ACTIVITY LOG */}
        {activeTab === 'activity-log' && (
          <Card
            size="small"
            title="Backup & Archive Activity Log"
            extra={
              <Space wrap>
                <Select
                  allowClear
                  placeholder="Kategori"
                  style={{ width: 160 }}
                  value={logCategory || undefined}
                  onChange={(v) => { setLogCategory(v ?? ''); setLogPage(1) }}
                  options={[
                    { value: 'archive', label: 'Archive' },
                    { value: 'restore', label: 'Restore Read-Only' },
                    { value: 'system_backup', label: 'System Backup' },
                    { value: 'system_import', label: 'Import Backup' },
                    { value: 'system_recovery', label: 'System Recovery' },
                    { value: 'settings', label: 'Settings' },
                  ]}
                />
                <Select
                  allowClear
                  placeholder="Hasil"
                  style={{ width: 130 }}
                  value={logStatus || undefined}
                  onChange={(v) => { setLogStatus(v ?? ''); setLogPage(1) }}
                  options={[
                    { value: 'success', label: 'Success' },
                    { value: 'partial', label: 'Partial' },
                    { value: 'failed', label: 'Failed' },
                    { value: 'denied', label: 'Denied' },
                  ]}
                />
              </Space>
            }
          >
            <Table
              size="small"
              rowKey="id"
              dataSource={logs}
              scroll={{ x: 850 }}
              pagination={{ current: logPage, pageSize: 20, total: logTotal, onChange: setLogPage }}
              columns={[
                { title: 'Waktu', dataIndex: 'created_at', render: formatDateTime },
                { title: 'Kategori', dataIndex: 'category', render: (v) => <Tag>{v}</Tag> },
                { title: 'Aksi', dataIndex: 'action', render: (v) => <Text code>{v}</Text> },
                { title: 'Pengguna', render: (_, r) => `${r.actor_name || 'System'} (${r.actor_role || 'system'})` },
                { title: 'Hasil', dataIndex: 'status', render: statusTag },
                { title: 'Error / Detail', dataIndex: 'error_message', render: (v) => v || '—' },
              ]}
            />
          </Card>
        )}
      </Spin>

      {/* POPUP WARNING KAPASITAS SYSTEM BACKUP (SUPERADMIN) */}
      <Modal
        open={capacityModalOpen}
        onCancel={() => setCapacityModalOpen(false)}
        title={
          <Space>
            <WarningOutlined style={{ color: cap?.status === 'full' ? '#f2495c' : '#ff9830' }} />
            <span>
              {cap?.status === 'full'
                ? 'Kapasitas System Backup Penuh'
                : 'Peringatan Kapasitas System Backup'}
            </span>
          </Space>
        }
        footer={[
          <Button key="close" onClick={() => setCapacityModalOpen(false)}>Tutup</Button>,
          <Button
            key="manage"
            type="primary"
            onClick={() => {
              setCapacityModalOpen(false)
              setActiveTab('system-backup')
            }}
          >
            Kelola System Backup
          </Button>,
        ]}
      >
        {cap && (
          <Space direction="vertical" style={{ width: '100%' }}>
            <Alert
              type={cap.status === 'full' ? 'error' : 'warning'}
              showIcon
              message={cap.reasons.join(' ')}
              description="Backup lama TIDAK pernah dihapus otomatis. Jika batas penuh, pembuatan backup baru ditahan sampai Anda mengunduh backup lama ke komputer lokal lalu menghapus salinan server, atau menyesuaikan batas kapasitas."
            />
            <Descriptions bordered size="small" column={1}>
              <Descriptions.Item label="System Backup Sets">
                {cap.sets_counted_toward_cap} / {cap.max_backup_sets ?? 'Unlimited'} ({cap.sets_percent}%)
              </Descriptions.Item>
              <Descriptions.Item label="Storage Backup">
                {formatBytes(cap.backup_storage_used_bytes)} / {cap.max_backup_storage_bytes ? formatBytes(cap.max_backup_storage_bytes) : 'Unlimited'} ({cap.storage_percent}%)
              </Descriptions.Item>
              <Descriptions.Item label="Sisa Disk VPS">
                {formatBytes(cap.host_disk_free_bytes)} bebas (minimum {formatBytes(cap.min_free_disk_bytes)})
              </Descriptions.Item>
            </Descriptions>
          </Space>
        )}
      </Modal>

      {/* MODAL PREVIEW ELIGIBLE FILES */}
      <Modal open={eligibleOpen} onCancel={() => setEligibleOpen(false)} footer={null} width={860} title="Preview File Eligible untuk Diarsipkan">
        <Paragraph>
          Estimasi kapasitas aktif yang dapat dibebaskan: <Text strong>{formatBytes(eligibleTotalBytes)}</Text>
        </Paragraph>
        <Table
          size="small"
          rowKey="storage_object_id"
          dataSource={eligibleItems}
          pagination={false}
          scroll={{ x: 700 }}
          columns={[
            { title: 'File', dataIndex: 'original_filename' },
            { title: 'Modul', render: (_, r) => `${r.module_code}/${r.submenu_code}` },
            { title: 'Ukuran', dataIndex: 'size_bytes', render: formatBytes },
            { title: 'Umur (Hari)', dataIndex: 'age_days' },
            { title: 'Upload', dataIndex: 'uploaded_at', render: formatDateTime },
          ]}
        />
      </Modal>

      {/* MODAL DETAIL FILE ARCHIVE */}
      <Modal
        open={Boolean(archiveDetail)}
        onCancel={() => setArchiveDetail(null)}
        footer={
          archiveDetail
            ? [
                ...(archiveDetail.previewable || archiveDetail.mime_type?.startsWith('image/') || archiveDetail.mime_type === 'application/pdf'
                  ? [
                      <Button key="preview" type="primary" icon={<EyeOutlined />} onClick={() => void handleOpenArchiveContent(archiveDetail, false)}>
                        Preview Konten
                      </Button>,
                    ]
                  : []),
                <Button key="download" icon={<CloudDownloadOutlined />} onClick={() => void handleOpenArchiveContent(archiveDetail, true)}>
                  Unduh (Read-Only)
                </Button>,
                <Button key="close" className="sf-btn-cancel" onClick={() => setArchiveDetail(null)}>Tutup</Button>,
              ]
            : null
        }
        width={760}
        title="Detail Metadata File Archive"
      >
        {archiveDetail && (
          <Descriptions bordered size="small" column={1}>
            <Descriptions.Item label="Nama File">{archiveDetail.original_filename}</Descriptions.Item>
            <Descriptions.Item label="Modul / Submenu">{archiveDetail.module_code} / {archiveDetail.submenu_code} ({archiveDetail.category})</Descriptions.Item>
            <Descriptions.Item label="RT Pemilik">
              {archiveDetail.rt_name ? `RT ${archiveDetail.rt_name}` : archiveDetail.rt_id || archiveDetail.owner_scope}
            </Descriptions.Item>
            <Descriptions.Item label="Referensi Transaksi">
              {archiveDetail.transaction_ref?.found ? (
                <Space direction="vertical" size={2}>
                  <Text strong>
                    {archiveDetail.transaction_ref.entity_type} · {archiveDetail.transaction_ref.reference_no || archiveDetail.transaction_ref.entity_id}
                  </Text>
                  <Text type="secondary">
                    Nominal: Rp {archiveDetail.transaction_ref.amount} · Status: {archiveDetail.transaction_ref.status}
                    {archiveDetail.transaction_ref.description ? ` · ${archiveDetail.transaction_ref.description}` : ''}
                  </Text>
                </Space>
              ) : (
                <Text type="secondary">
                  {archiveDetail.entity_label || archiveDetail.entity_type} (Relasi transaksi tidak ditemukan)
                </Text>
              )}
            </Descriptions.Item>
            <Descriptions.Item label="Jenis File / Ukuran">{archiveDetail.mime_type} · {formatBytes(archiveDetail.size_bytes)}</Descriptions.Item>
            <Descriptions.Item label="Status Checksum">{statusTag(archiveDetail.verification_status)}</Descriptions.Item>
            <Descriptions.Item label="SHA-256"><Text code style={{ fontSize: 11 }}>{archiveDetail.sha256_checksum}</Text></Descriptions.Item>
            <Descriptions.Item label="Lokasi Arsip Internal"><Text code>{archiveDetail.archive_bucket}/{archiveDetail.archive_object_key}</Text></Descriptions.Item>
            <Descriptions.Item label="Ketersediaan Preview">
              {archiveDetail.previewable || archiveDetail.mime_type?.startsWith('image/') || archiveDetail.mime_type === 'application/pdf'
                ? <Tag color="green">Tersedia ({archiveDetail.mime_type})</Tag>
                : <Tag color="orange">Unduh Read-Only</Tag>}
            </Descriptions.Item>
            <Descriptions.Item label="Upload / Diarsipkan">{formatDateTime(archiveDetail.uploaded_at)} → {formatDateTime(archiveDetail.archived_at)}</Descriptions.Item>
          </Descriptions>
        )}
      </Modal>

      {/* MODAL CREATE READ-ONLY RESTORE */}
      <Modal
        open={restoreModalOpen}
        onCancel={() => setRestoreModalOpen(false)}
        onOk={() => void handleCreateRestore()}
        okText="Buat Sesi Restore Read-Only"
        okButtonProps={{ type: 'primary', className: 'sf-btn-positive' }}
        cancelButtonProps={{ className: 'sf-btn-cancel' }}
        title={`Restore Read-Only (${selectedArchiveIds.length} file)`}
      >
        <Alert
          type="info"
          showIcon
          style={{ marginBottom: 12 }}
          message="File tetap berada di Archive Bucket (mode Read-Only). Tidak menyalin kembali ke active storage dan tidak mengubah transaksi."
        />
        <Input.TextArea
          rows={3}
          placeholder="Alasan penelusuran arsip (opsional)..."
          value={restoreReason}
          onChange={(e) => setRestoreReason(e.target.value)}
        />
      </Modal>

      {/* MODAL ACTIVE RESTORE SESSION VIEWER (READ-ONLY) */}
      <Modal
        open={Boolean(activeRestoreSession)}
        onCancel={() => setActiveRestoreSession(null)}
        footer={null}
        width={820}
        title="Sesi Restore Arsip — Mode READ-ONLY"
      >
        {activeRestoreSession && (
          <Space direction="vertical" style={{ width: '100%' }}>
            <Alert type="info" showIcon message={`Mode: READ-ONLY · Kedaluwarsa: ${formatDateTime(activeRestoreSession.expires_at)}`} />
            <Table
              size="small"
              rowKey="id"
              dataSource={activeRestoreSession.items ?? []}
              pagination={false}
              columns={[
                { title: 'File', render: (_, it) => it.archive?.original_filename || it.requested_ref_id },
                { title: 'Status', dataIndex: 'status', render: statusTag },
                { title: 'Catatan', dataIndex: 'error_message', render: (v) => v || 'Siap dilihat/diunduh' },
                {
                  title: 'Aksi Read-Only',
                  render: (_, it) =>
                    it.status === 'ready' && it.archive ? (
                      <Space>
                        <Button size="small" icon={<EyeOutlined />} onClick={() => void handleOpenRestoredItem(activeRestoreSession.id, it.id, it.archive!.original_filename, it.archive!.mime_type, false)}>
                          Preview
                        </Button>
                        <Button size="small" icon={<CloudDownloadOutlined />} onClick={() => void handleOpenRestoredItem(activeRestoreSession.id, it.id, it.archive!.original_filename, it.archive!.mime_type, true)}>
                          Unduh
                        </Button>
                      </Space>
                    ) : null,
                },
              ]}
            />
          </Space>
        )}
      </Modal>

      {/* MODAL IMAGE PREVIEW (READ-ONLY) */}
      <Modal
        open={Boolean(previewModal)}
        onCancel={() => {
          if (previewModal) URL.revokeObjectURL(previewModal.url)
          setPreviewModal(null)
        }}
        footer={null}
        width={720}
        title={`Preview Read-Only: ${previewModal?.title ?? ''}`}
      >
        {previewModal && (
          <div style={{ textAlign: 'center' }}>
            {previewModal.mime === 'application/pdf' ? (
              <iframe
                src={previewModal.url}
                title={previewModal.title}
                style={{ width: '100%', height: '70vh', border: '1px solid #d9d9d9', borderRadius: 8 }}
              />
            ) : (
              <img
                src={previewModal.url}
                alt={previewModal.title}
                style={{
                  maxWidth: '100%',
                  maxHeight: '70vh',
                  objectFit: 'contain',
                  borderRadius: 8,
                  background: 'repeating-conic-gradient(#f0f0f0 0% 25%, transparent 0% 50%) 50% / 16px 16px',
                }}
              />
            )}
          </div>
        )}
      </Modal>

      {/* MODAL DETAIL SYSTEM BACKUP & IMPORT FOR BROWSING TIER 1 */}
      <Modal
        open={backupDetailOpen}
        onCancel={handleCloseBackupDetail}
        footer={null}
        width={920}
        title={`Detail System Backup${backupDetail?.backup_code ? `: ${backupDetail.backup_code}` : ''}`}
      >
        <Spin spinning={backupDetailLoading} tip="Memuat detail backup...">
          {backupDetailError && (
            <Alert
              type="error"
              showIcon
              message="Gagal memuat detail System Backup"
              description={backupDetailError}
              action={
                backupDetailTargetId ? (
                  <Button size="small" onClick={() => void handleOpenBackupDetail(backupDetailTargetId)}>
                    Coba Lagi
                  </Button>
                ) : undefined
              }
              style={{ marginBottom: 14 }}
            />
          )}

          {backupDetail && (
            <Space direction="vertical" size={14} style={{ width: '100%' }}>
              {backupDetail.error_message && (
                <Alert
                  type={backupDetail.status === 'corrupted' || backupDetail.status === 'failed' ? 'error' : 'warning'}
                  showIcon
                  message="Catatan Verifikasi / Error"
                  description={backupDetail.error_message}
                />
              )}

              <Descriptions bordered size="small" column={2}>
                <Descriptions.Item label="Backup ID">
                  <Text code>{backupDetail.backup_code}</Text>{' '}
                  <Text type="secondary" style={{ fontSize: 11 }}>({backupDetail.id})</Text>
                </Descriptions.Item>
                <Descriptions.Item label="Sumber">{statusTag(backupDetail.source)}</Descriptions.Item>
                <Descriptions.Item label="Status Backup">{statusTag(backupDetail.status)}</Descriptions.Item>
                <Descriptions.Item label="Integritas / HMAC">
                  {statusTag(backupDetail.integrity_status)} {statusTag(backupDetail.hmac_status)}
                </Descriptions.Item>
                <Descriptions.Item label="Waktu Pembuatan">
                  {backupDetail.original_backup_at ? formatDateTime(backupDetail.original_backup_at) : 'Tidak tersedia'}
                </Descriptions.Item>
                <Descriptions.Item label="Waktu Verifikasi">
                  {backupDetail.verified_at ? formatDateTime(backupDetail.verified_at) : 'Tidak tersedia'}
                </Descriptions.Item>
                <Descriptions.Item label="Tanggal Import">
                  {backupDetail.imported_at ? formatDateTime(backupDetail.imported_at) : 'Tidak tersedia'}
                </Descriptions.Item>
                <Descriptions.Item label="App / Schema Version">
                  {backupDetail.app_version || 'Tidak tersedia'} / v{backupDetail.db_schema_version}
                </Descriptions.Item>
                <Descriptions.Item label="Ukuran PostgreSQL">{formatBytes(backupDetail.db_size_bytes)}</Descriptions.Item>
                <Descriptions.Item label="Ukuran Active Storage">{formatBytes(backupDetail.active_storage_size_bytes)}</Descriptions.Item>
                <Descriptions.Item label="Ukuran Archive Storage">{formatBytes(backupDetail.archive_storage_size_bytes)}</Descriptions.Item>
                <Descriptions.Item label="Total Ukuran">
                  <strong>{formatBytes(backupDetail.total_size_bytes)}</strong>
                </Descriptions.Item>
                <Descriptions.Item label="Root SHA-256" span={2}>
                  {backupDetail.root_sha256 ? <Text code style={{ fontSize: 11 }}>{backupDetail.root_sha256}</Text> : 'Tidak tersedia'}
                </Descriptions.Item>
                <Descriptions.Item label="Manifest SHA-256" span={2}>
                  {backupDetail.manifest_sha256 ? <Text code style={{ fontSize: 11 }}>{backupDetail.manifest_sha256}</Text> : 'Tidak tersedia'}
                </Descriptions.Item>
                <Descriptions.Item label="Format Manifest">
                  {typeof backupDetail.manifest?.format_version === 'string'
                    ? `v${backupDetail.manifest.format_version}`
                    : 'Tidak tersedia'}
                </Descriptions.Item>
                <Descriptions.Item label="Jumlah Diunduh">{backupDetail.download_count} kali</Descriptions.Item>
              </Descriptions>

              {backupDetail.db_summary && (
                <Card size="small" title="DB Summary (Read-Only Snapshot — Tanpa Eksekusi SQL)">
                  <Space wrap>
                    {Object.entries(backupDetail.db_summary.table_counts ?? {}).map(([tbl, cnt]) => (
                      <Tag key={tbl}>{tbl}: <strong>{cnt}</strong></Tag>
                    ))}
                  </Space>
                </Card>
              )}

              <Card size="small" title="Komponen & Checksum SHA-256">
                <Table
                  size="small"
                  rowKey="id"
                  pagination={false}
                  dataSource={backupDetail.components ?? []}
                  columns={[
                    { title: 'Komponen', dataIndex: 'component_type' },
                    { title: 'Ukuran', dataIndex: 'size_bytes', render: formatBytes },
                    { title: 'Status', dataIndex: 'status', render: statusTag },
                    { title: 'SHA-256', dataIndex: 'sha256_checksum', render: (v) => <Text code style={{ fontSize: 11 }}>{v}</Text> },
                  ]}
                />
              </Card>

              <Card
                size="small"
                title="Object Index Browser (Tier 1 Import for Browsing)"
                extra={
                  <Input.Search
                    placeholder="Cari object key / nama file..."
                    size="small"
                    value={browseSearch}
                    onChange={(e) => setBrowseSearch(e.target.value)}
                    onSearch={async (val) => {
                      setBrowseObjectsLoading(true)
                      setBrowseObjectsError(null)
                      try {
                        const res = await apiBrowseBackupObjects(backupDetail.id, { q: val, page: 1, per_page: 25 })
                        setBrowseObjects(res.data ?? [])
                      } catch (err) {
                        setBrowseObjects([])
                        setBrowseObjectsError(
                          err instanceof Error ? err.message : 'Gagal mencari object index backup.',
                        )
                      } finally {
                        setBrowseObjectsLoading(false)
                      }
                    }}
                    style={{ width: 220 }}
                  />
                }
              >
                {browseObjectsError && (
                  <Alert
                    type="info"
                    showIcon
                    message="Object Index Browser tidak tersedia dari API"
                    description={browseObjectsError}
                    style={{ marginBottom: 10 }}
                  />
                )}
                <Table
                  size="small"
                  rowKey="object_key"
                  loading={browseObjectsLoading}
                  pagination={false}
                  dataSource={browseObjects}
                  scroll={{ x: 650 }}
                  columns={[
                    { title: 'Tier', dataIndex: 'tier', render: statusTag },
                    { title: 'Object Key', dataIndex: 'object_key', render: (v) => <Text code style={{ fontSize: 11 }}>{v}</Text> },
                    { title: 'Modul', render: (_, r) => r.module_code ? `${r.module_code}/${r.submenu_code}` : '—' },
                    { title: 'Ukuran', dataIndex: 'size_bytes', render: formatBytes },
                  ]}
                />
              </Card>

              <Card size="small" style={{ borderColor: '#f2495c' }} title={<Text type="danger">Zona Bahaya: System Recovery (Workflow Terpisah)</Text>}>
                <Paragraph type="secondary" style={{ marginBottom: 8 }}>
                  System Recovery terpisah total dari File Archive Restore & Import for Browsing. Hanya menjalankan Preflight & menghasilkan perintah CLI maintenance mode terverifikasi.
                </Paragraph>
                <Button danger onClick={() => void handleRunPreflight(backupDetail.id)}>
                  Jalankan Recovery Preflight
                </Button>
              </Card>
            </Space>
          )}
        </Spin>
      </Modal>

      {/* MODAL UPLOAD / IMPORT BACKUP FOR BROWSING */}
      <Modal
        open={importModalOpen}
        onCancel={() => {
          if (importSession && importSession.status === 'uploading') {
            void apiAbortImportSession(importSession.id)
          }
          setImportModalOpen(false)
        }}
        footer={null}
        width={680}
        title="Upload / Import Backup Archive (Import for Browsing Tier 1)"
      >
        <Space direction="vertical" style={{ width: '100%' }}>
          <Alert
            type="info"
            showIcon
            message="Import for Browsing TIDAK menjalankan SQL, TIDAK menimpa database produksi, dan TIDAK mengganti active storage."
          />
          <input
            type="file"
            accept=".tar"
            disabled={uploadingImport}
            onChange={(e) => {
              const f = e.target.files?.[0]
              if (f) void handleUploadBackupFile(f)
            }}
          />
          {uploadingImport && <Progress percent={importProgress} status="active" />}
          {importSession && importSession.status === 'conflict' && (
            <Alert
              type="warning"
              showIcon
              message={`Duplikasi Backup ID terdeteksi (${importSession.detected_backup_code})`}
              description={
                importSession.conflict_same_hash
                  ? 'Backup identik (checksum sama persis) sudah tersedia di server. Sistem tidak akan menimpa backup eksisting.'
                  : 'Backup dengan ID yang sama tetapi checksum berbeda sudah ada di server. Overwrite diblokir demi keamanan.'
              }
              action={
                <Space direction="vertical">
                  <Button size="small" className="sf-btn-cancel" onClick={() => void handleResolveConflict('skip')}>
                    Batalkan (Skip)
                  </Button>
                  <Button size="small" type="primary" className="sf-btn-positive" onClick={() => void handleResolveConflict('import_as_new_copy')}>
                    Import Sebagai Salinan Baru
                  </Button>
                </Space>
              }
            />
          )}
          {importSession && importSession.status === 'failed' && (
            <Alert
              type="error"
              showIcon
              message="Validasi Arsip Gagal"
              description={importSession.validation_errors.join(' · ') || importSession.error_message}
            />
          )}
        </Space>
      </Modal>

      {/* MODAL KONFIRMASI HAPUS BACKUP SERVER */}
      <Modal
        open={Boolean(deleteTarget)}
        onCancel={() => setDeleteTarget(null)}
        onOk={() => void handleConfirmDeleteBackup()}
        okButtonProps={{ danger: true, disabled: deleteConfirmCode.trim() !== deleteTarget?.backup_code }}
        cancelButtonProps={{ className: 'sf-btn-cancel' }}
        okText="Hapus Salinan di Server"
        title="Konfirmasi Hapus Backup dari Server"
      >
        {deleteTarget && (
          <Space direction="vertical" style={{ width: '100%' }}>
            {deleteTarget.download_count === 0 && (
              <Alert
                type="error"
                showIcon
                message="PERINGATAN: Backup ini BELUM PERNAH diunduh ke komputer lokal!"
              />
            )}
            <Alert
              type="info"
              showIcon
              message="Menghapus backup dari server TIDAK menghapus salinan yang sudah Anda unduh di komputer lokal. Anda dapat meng-upload ulang file tersebut kapan saja."
            />
            <Paragraph>
              Ketik kode backup <Text code>{deleteTarget.backup_code}</Text> untuk konfirmasi:
            </Paragraph>
            <Input value={deleteConfirmCode} onChange={(e) => setDeleteConfirmCode(e.target.value)} placeholder={deleteTarget.backup_code} />
          </Space>
        )}
      </Modal>

      <Modal
        open={recoveryTargetModalOpen}
        onCancel={() => setRecoveryTargetModalOpen(false)}
        onOk={() => void handleSubmitRecoveryPreflight()}
        okText="Jalankan Preflight"
        okButtonProps={{ type: 'primary', className: 'sf-btn-positive' }}
        cancelButtonProps={{ className: 'sf-btn-cancel' }}
        title="Target Recovery Terisolasi"
      >
        <Alert
          type="warning"
          showIcon
          message="Recovery hanya boleh diarahkan ke database dan bucket terisolasi yang sudah disiapkan. Target akan dikunci ke token ini."
          style={{ marginBottom: 16 }}
        />
        <Space direction="vertical" style={{ width: '100%' }}>
          <Input aria-label="Target database recovery" value={recoveryTargetDB} onChange={(e) => setRecoveryTargetDB(e.target.value)} />
          <Input aria-label="Target active bucket recovery" value={recoveryTargetActiveBucket} onChange={(e) => setRecoveryTargetActiveBucket(e.target.value)} />
          <Input aria-label="Target archive bucket recovery" value={recoveryTargetArchiveBucket} onChange={(e) => setRecoveryTargetArchiveBucket(e.target.value)} />
        </Space>
      </Modal>

      {/* MODAL RECOVERY PREFLIGHT RESULT */}
      <Modal open={Boolean(recoveryPlan)} onCancel={() => setRecoveryPlan(null)} footer={null} width={760} title="Hasil System Recovery Preflight">
        {recoveryPlan && (
          <Space direction="vertical" style={{ width: '100%' }}>
            <Alert
              type={recoveryPlan.preflight_report?.passed ? 'warning' : 'error'}
              showIcon
              message={recoveryPlan.preflight_report?.passed ? 'Preflight Lulus — Gunakan Maintenance Mode CLI' : 'Preflight Gagal — Recovery Tidak Diizinkan'}
            />
            <Table
              size="small"
              rowKey="name"
              pagination={false}
              dataSource={recoveryPlan.preflight_report?.checks ?? []}
              columns={[
                { title: 'Pemeriksaan', dataIndex: 'name' },
                { title: 'Hasil', dataIndex: 'passed', render: (v) => (v ? <Tag color="green">PASS</Tag> : <Tag color="red">FAIL</Tag>) },
                { title: 'Detail', dataIndex: 'detail' },
              ]}
            />
            {recoveryPlan.plan_token && (
              <Card size="small" title="Token konfirmasi — tampil sekali">
                <Text code copyable>{recoveryPlan.plan_token}</Text>
                <Paragraph type="secondary" style={{ marginTop: 8, marginBottom: 0 }}>
                  Masukkan token pada prompt CLI. Token tidak disimpan dalam database atau argumen shell.
                </Paragraph>
              </Card>
            )}
            {recoveryPlan.cli_command && (
              <Card size="small" title="Perintah CLI Maintenance Mode (Token berlaku 10 menit)">
                <Text code copyable>{recoveryPlan.cli_command}</Text>
              </Card>
            )}
            {recoveryPlan.status === 'preflight_passed' && (
              <Button danger onClick={() => void handleRevokeRecoveryPreflight()}>
                Cabut otorisasi preflight
              </Button>
            )}
          </Space>
        )}
      </Modal>
    </div>
  )
}
