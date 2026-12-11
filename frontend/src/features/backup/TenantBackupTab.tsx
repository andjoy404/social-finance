import { useCallback, useEffect, useRef, useState } from 'react'
import {
  Alert,
  Button,
  Card,
  Descriptions,
  Input,
  Modal,
  Select,
  Space,
  Table,
  Tag,
  Typography,
  message,
} from 'antd'
import { SF_BTN_CANCEL, cancelButtonProps, positiveButtonProps } from '@/components/buttonVariants'
import {
  DatabaseOutlined,
  DeleteOutlined,
  EyeOutlined,
  HistoryOutlined,
  ReloadOutlined,
  RollbackOutlined,
  SafetyCertificateOutlined,
} from '@ant-design/icons'
import { ApiError } from '@/app/api'
import {
  type TenantBackup,
  type TenantBackupRTOption,
  type TenantRestoreJournal,
  apiArchiveTenantBackup,
  apiCreateTenantBackup,
  apiDeleteTenantBackup,
  apiGetTenantBackupDetail,
  apiListTenantBackupRTs,
  apiListTenantBackups,
  apiListTenantRestoreJournals,
  apiRequestTenantRestore,
  apiRetryTenantRestore,
  apiVerifyTenantBackup,
  formatBytes,
} from './backupApi'

const { Text, Title } = Typography

interface TenantBackupTabProps {
  isSuperAdmin: boolean
  canDelete?: boolean
  onOpenExplorer?: (snapshotId?: string) => void
}

function formatDate(iso?: string | null): string {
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

function renderStatusTag(status?: string | null) {
  const s = (status ?? '').toLowerCase()
  if (['completed', 'verified', 'restored', 'ready'].includes(s)) return <Tag color="green">{status}</Tag>
  if (['running', 'restoring', 'staging', 'indexing', 'db_committing', 'objects_restoring', 'verifying', 'validating'].includes(s)) {
    return <Tag color="blue">{status}</Tag>
  }
  if (['pending', 'queued', 'deleting'].includes(s)) return <Tag color="orange">{status}</Tag>
  if (['failed', 'corrupted', 'needs_recovery', 'rolled_back', 'cancelled'].includes(s)) return <Tag color="red">{status}</Tag>
  return <Tag>{status || '—'}</Tag>
}

export function TenantBackupTab({ isSuperAdmin, canDelete = true, onOpenExplorer }: TenantBackupTabProps) {
  const [rts, setRts] = useState<TenantBackupRTOption[]>([])
  const [selectedCreateRT, setSelectedCreateRT] = useState<string>('')
  const [filterRT, setFilterRT] = useState<string>('')
  const [filterStatus, setFilterStatus] = useState<string>('')
  const [filterDateFrom, setFilterDateFrom] = useState<string>('')

  const [backups, setBackups] = useState<TenantBackup[]>([])
  const [journals, setJournals] = useState<TenantRestoreJournal[]>([])
  const [loading, setLoading] = useState(false)
  const [loadError, setLoadError] = useState<string | null>(null)
  const [creating, setCreating] = useState(false)
  const [verifyingId, setVerifyingId] = useState<string | null>(null)
  const [archivingId, setArchivingId] = useState<string | null>(null)
  const [retryingJournalId, setRetryingJournalId] = useState<string | null>(null)

  const [detailBackup, setDetailBackup] = useState<TenantBackup | null>(null)
  const [restoreTarget, setRestoreTarget] = useState<TenantBackup | null>(null)
  const [restoring, setRestoring] = useState(false)
  const [deleteTarget, setDeleteTarget] = useState<TenantBackup | null>(null)
  const [deleting, setDeleting] = useState(false)
  const deletingRef = useRef(false)
  const [legacyRetryTarget, setLegacyRetryTarget] = useState<TenantRestoreJournal | null>(null)

  const loadRTs = useCallback(async () => {
    try {
      const res = await apiListTenantBackupRTs()
      setRts(res.data ?? [])
    } catch {
      // handled gracefully
    }
  }, [])

  const loadData = useCallback(async () => {
    setLoading(true)
    setLoadError(null)
    try {
      const [bRes, jRes] = await Promise.all([
        apiListTenantBackups({
          rt_id: isSuperAdmin ? filterRT || undefined : undefined,
          status: filterStatus || undefined,
          date_from: filterDateFrom ? new Date(filterDateFrom).toISOString() : undefined,
          page: 1,
          per_page: 50,
        }),
        apiListTenantRestoreJournals({
          rt_id: isSuperAdmin ? filterRT || undefined : undefined,
          page: 1,
          per_page: 20,
        }),
      ])
      setBackups(bRes.data ?? [])
      setJournals(jRes.data ?? [])
    } catch (err) {
      const msg = err instanceof Error ? err.message : 'Gagal memuat riwayat backup RT'
      setLoadError(msg)
      message.error(msg)
    } finally {
      setLoading(false)
    }
  }, [isSuperAdmin, filterRT, filterStatus, filterDateFrom])

  useEffect(() => {
    void loadRTs()
  }, [loadRTs])

  useEffect(() => {
    void loadData()
  }, [loadData])

  const activeRTLabel = !isSuperAdmin && rts.length > 0 ? `RT ${rts[0].name}` : ''

  const handleCreateBackup = async () => {
    if (isSuperAdmin && !selectedCreateRT) {
      message.warning('Pilih RT target terlebih dahulu sebelum membuat backup RT.')
      return
    }
    setCreating(true)
    try {
      const created = await apiCreateTenantBackup(isSuperAdmin ? { rt_id: selectedCreateRT } : {})
      message.success(`Backup RT ${created.backup_code} berhasil dijadwalkan.`)
      await loadData()
    } catch (err) {
      message.error(err instanceof Error ? err.message : 'Gagal membuat backup RT')
    } finally {
      setCreating(false)
    }
  }

  const handleOpenDetail = async (id: string) => {
    try {
      const detail = await apiGetTenantBackupDetail(id)
      setDetailBackup(detail)
    } catch (err) {
      message.error(err instanceof Error ? err.message : 'Gagal memuat detail backup RT')
    }
  }

  const handleVerify = async (id: string) => {
    setVerifyingId(id)
    try {
      await apiVerifyTenantBackup(id)
      message.success('Verifikasi integritas backup RT selesai / didelegasikan ke backup-worker.')
      await loadData()
    } catch (err) {
      message.error(err instanceof Error ? err.message : 'Verifikasi integritas gagal')
    } finally {
      setVerifyingId(null)
    }
  }

  const handleArchive = async (id: string) => {
    setArchivingId(id)
    try {
      await apiArchiveTenantBackup(id)
      message.success('Salinan backup historis berhasil diarsipkan secara non-destruktif.')
      await loadData()
    } catch (err) {
      message.error(err instanceof Error ? err.message : 'Gagal mengarsipkan backup RT')
    } finally {
      setArchivingId(null)
    }
  }

  const handleConfirmDelete = async () => {
    if (!deleteTarget || deleting || deletingRef.current) return
    deletingRef.current = true
    setDeleting(true)
    try {
      const res = await apiDeleteTenantBackup(deleteTarget.id)
      const label = deleteTarget.backup_code || deleteTarget.id
      setDeleteTarget(null)
      if (res.status === 'deleting') {
        message.info(res.message || `Penghapusan backup RT ${label} sedang diproses di antrean backup-worker.`)
      } else {
        message.success(res.message || `Backup RT ${label} berhasil dihapus.`)
      }
      await loadData()
    } catch (err) {
      message.error(err instanceof Error ? err.message : 'Gagal menghapus backup RT')
    } finally {
      deletingRef.current = false
      setDeleting(false)
    }
  }

  const handleConfirmRestore = async () => {
    if (!restoreTarget) return
    setRestoring(true)
    try {
      const j = await apiRequestTenantRestore(restoreTarget.id, {
        rt_id: restoreTarget.rt_id,
        confirm: true,
      })
      message.success(`Restore RT ${restoreTarget.rt_name || restoreTarget.rt_id} dijadwalkan (Journal ${j.id.slice(0, 8)}).`)
      setRestoreTarget(null)
      await loadData()
    } catch (err) {
      message.error(err instanceof Error ? err.message : 'Gagal memulai restore RT')
    } finally {
      setRestoring(false)
    }
  }

  const formatRetryError = (err: unknown): string => {
    if (err instanceof ApiError) {
      if (err.status === 409) {
        return `Konflik (409): ${err.message || 'Konfirmasi legacy recovery diperlukan atau proses restore lain sedang aktif.'}`
      }
      if (err.status === 403) {
        return 'Akses ditolak (403): Anda tidak memiliki izin untuk mengulang journal restore RT ini.'
      }
      if (err.status === 404) {
        return 'Data tidak ditemukan (404): Journal restore tidak ditemukan.'
      }
      if (err.status !== undefined && err.status >= 500) {
        return `Kesalahan server (${err.status}): Gagal menjadwalkan indeks historis ke backup-worker.`
      }
      return err.message
    }
    return err instanceof Error ? err.message : 'Gagal menjadwalkan indeks historis'
  }

  const executeRetryJournal = async (journalId: string, acknowledgeLegacyRecovery: boolean) => {
    setRetryingJournalId(journalId)
    try {
      const queued = acknowledgeLegacyRecovery
        ? await apiRetryTenantRestore(journalId, { acknowledgeLegacyRecovery: true })
        : await apiRetryTenantRestore(journalId)
      setLegacyRetryTarget(null)
      message.success(
        `Pekerjaan indeks historis masuk antrean backup-worker (Journal ${queued.id.slice(0, 8)} — status: ${queued.status}).`,
      )
      await loadData()
    } catch (err) {
      message.error(formatRetryError(err))
    } finally {
      setRetryingJournalId(null)
    }
  }

  const handleRetryClick = (row: TenantRestoreJournal) => {
    if (row.status === 'needs_recovery') {
      setLegacyRetryTarget(row)
      return
    }
    void executeRetryJournal(row.id, false)
  }

  return (
    <Space direction="vertical" size="middle" style={{ width: '100%' }}>
      <Card>
        <Space direction="vertical" size="small" style={{ width: '100%' }}>
          <Space style={{ width: '100%', justifyContent: 'space-between', flexWrap: 'wrap' }}>
            <div>
              <Title level={4} style={{ margin: 0 }}>
                <DatabaseOutlined /> {isSuperAdmin ? 'Tenant Backup & Restore (Per RT)' : 'Backup RT'}
              </Title>
              {!isSuperAdmin && activeRTLabel && (
                <Text type="secondary">
                  Identitas RT Aktif: <Tag color="blue">{activeRTLabel}</Tag>
                </Text>
              )}
            </div>

            <Space wrap>
              {isSuperAdmin && (
                <Select
                  placeholder="Pilih RT Target"
                  style={{ minWidth: 180 }}
                  value={selectedCreateRT || undefined}
                  onChange={(v) => setSelectedCreateRT(v)}
                  options={rts.map((rt) => ({ value: rt.id, label: `RT ${rt.name}` }))}
                  aria-label="Pilih RT Target"
                />
              )}
              <Button
                type="primary"
                icon={<DatabaseOutlined />}
                loading={creating}
                disabled={isSuperAdmin && !selectedCreateRT}
                onClick={() => void handleCreateBackup()}
              >
                {isSuperAdmin ? 'Buat Backup RT' : 'Buat Backup Sekarang'}
              </Button>
              <Button icon={<ReloadOutlined />} onClick={() => void loadData()} loading={loading}>
                Muat Ulang
              </Button>
            </Space>
          </Space>

          {isSuperAdmin && (
            <Space wrap style={{ marginTop: 8 }}>
              <Select
                allowClear
                placeholder="Filter RT"
                style={{ minWidth: 160 }}
                value={filterRT || undefined}
                onChange={(v) => setFilterRT(v ?? '')}
                options={rts.map((rt) => ({ value: rt.id, label: `RT ${rt.name}` }))}
              />
              <Select
                allowClear
                placeholder="Filter Status"
                style={{ minWidth: 150 }}
                value={filterStatus || undefined}
                onChange={(v) => setFilterStatus(v ?? '')}
                options={[
                  { value: 'pending', label: 'pending' },
                  { value: 'running', label: 'running' },
                  { value: 'completed', label: 'completed' },
                  { value: 'restored', label: 'restored' },
                  { value: 'failed', label: 'failed' },
                  { value: 'corrupted', label: 'corrupted' },
                ]}
              />
              <Input
                type="date"
                aria-label="Filter Tanggal Mulai"
                value={filterDateFrom}
                onChange={(e) => setFilterDateFrom(e.target.value)}
                style={{ width: 170 }}
              />
            </Space>
          )}
        </Space>
      </Card>

      {loadError && (
        <Alert
          type="error"
          showIcon
          message="Gagal memuat data Backup RT"
          description={loadError}
          action={
            <Button size="small" onClick={() => void loadData()}>
              Coba Lagi
            </Button>
          }
        />
      )}

      <Card title="Riwayat Backup RT" size="small">
        <Table<TenantBackup>
          rowKey="id"
          loading={loading}
          dataSource={backups}
          locale={{ emptyText: 'Belum ada riwayat backup RT.' }}
          size="small"
          scroll={{ x: 820 }}
          pagination={{ pageSize: 10 }}
          columns={[
            ...(isSuperAdmin
              ? [
                  {
                    title: 'RT',
                    dataIndex: 'rt_name',
                    render: (_: unknown, row: TenantBackup) => <Tag color="geekblue">RT {row.rt_name || row.rt_id.slice(0, 8)}</Tag>,
                  },
                ]
              : []),
            { title: 'Backup ID / Kode', dataIndex: 'backup_code', render: (v: string) => <Text code>{v}</Text> },
            { title: 'Tanggal & Waktu', dataIndex: 'created_at', render: (v: string) => formatDate(v) },
            { title: 'Ukuran', dataIndex: 'total_size_bytes', render: (v: number) => formatBytes(v) },
            { title: 'Status', dataIndex: 'status', render: (v: string) => renderStatusTag(v) },
            { title: 'Integritas', dataIndex: 'integrity_status', render: (v: string) => renderStatusTag(v) },
            {
              title: 'Aksi',
              key: 'actions',
              render: (_: unknown, row: TenantBackup) => (
                <Space size="small" wrap>
                  <Button size="small" icon={<EyeOutlined />} onClick={() => void handleOpenDetail(row.id)}>
                    Detail
                  </Button>
                  <Button
                    size="small"
                    icon={<SafetyCertificateOutlined />}
                    loading={verifyingId === row.id}
                    disabled={!['completed', 'corrupted', 'restored'].includes(row.status)}
                    onClick={() => void handleVerify(row.id)}
                  >
                    Verifikasi
                  </Button>
                  <Button
                    size="small"
                    loading={archivingId === row.id}
                    disabled={!['completed', 'restored'].includes(row.status) || row.integrity_status !== 'verified'}
                    onClick={() => void handleArchive(row.id)}
                  >
                    Arsipkan
                  </Button>
                  <Button
                    size="small"
                    type="primary"
                    ghost
                    icon={<RollbackOutlined />}
                    disabled={!['completed', 'restored'].includes(row.status) || row.integrity_status !== 'verified'}
                    onClick={() => setRestoreTarget(row)}
                  >
                    Restore ke Explorer
                  </Button>
                  {canDelete && (
                    <Button
                      size="small"
                      danger
                      icon={<DeleteOutlined />}
                      disabled={['pending', 'running', 'restoring', 'deleting'].includes(row.status) || row.retention_hold}
                      onClick={() => setDeleteTarget(row)}
                    >
                      Hapus
                    </Button>
                  )}
                </Space>
              ),
            },
          ]}
        />
      </Card>

      <Card title={<><HistoryOutlined /> Riwayat Restore RT</>} size="small">
        <Table<TenantRestoreJournal>
          rowKey="id"
          loading={loading}
          dataSource={journals}
          size="small"
          pagination={{ pageSize: 10 }}
          columns={[
            ...(isSuperAdmin
              ? [
                  {
                    title: 'RT',
                    dataIndex: 'rt_name',
                    render: (_: unknown, row: TenantRestoreJournal) => <Tag color="geekblue">RT {row.rt_name || row.rt_id.slice(0, 8)}</Tag>,
                  },
                ]
              : []),
            { title: 'Backup', dataIndex: 'backup_code', render: (v: string) => <Text code>{v}</Text> },
            { title: 'Fase', dataIndex: 'phase', render: (v: string) => renderStatusTag(v) },
            { title: 'Status', dataIndex: 'status', render: (v: string) => renderStatusTag(v) },
            { title: 'Objek Terindeks', dataIndex: 'objects_restored' },
            { title: 'Waktu', dataIndex: 'created_at', render: (v: string) => formatDate(v) },
            {
              title: 'Catatan / Status',
              dataIndex: 'error_message',
              render: (v: string | null | undefined, row: TenantRestoreJournal) => {
                if (row.status === 'needs_recovery') {
                  return (
                    <Text type="warning">
                      Mekanisme restore lama (non-Explorer). Klik Retry untuk mengindeks snapshot ke Backup Explorer tanpa mengubah data aktif.
                    </Text>
                  )
                }
                return v || (row.status === 'completed' ? 'Snapshot tersedia di Backup Explorer (Read-Only)' : '—')
              },
            },
            {
              title: 'Aksi',
              key: 'recovery',
              render: (_: unknown, row: TenantRestoreJournal) =>
                ['needs_recovery', 'failed', 'rolled_back'].includes(row.status) ? (
                  <Button
                    size="small"
                    type="primary"
                    ghost
                    loading={retryingJournalId === row.id}
                    onClick={() => handleRetryClick(row)}
                  >
                    Retry ke Explorer
                  </Button>
                ) : row.status === 'completed' && onOpenExplorer ? (
                  <Button size="small" type="link" onClick={() => onOpenExplorer()}>
                    Buka Explorer
                  </Button>
                ) : (
                  '—'
                ),
            },
          ]}
        />
      </Card>

      {/* Detail Modal */}
      <Modal
        open={Boolean(detailBackup)}
        title={`Detail Backup RT — ${detailBackup?.backup_code ?? ''}`}
        onCancel={() => setDetailBackup(null)}
        footer={[<Button key="close" className={SF_BTN_CANCEL} onClick={() => setDetailBackup(null)}>Tutup</Button>]}
        width={680}
      >
        {detailBackup && (
          <Descriptions bordered size="small" column={2}>
            <Descriptions.Item label="Backup ID">{detailBackup.id}</Descriptions.Item>
            <Descriptions.Item label="Target RT">RT {detailBackup.rt_name || detailBackup.rt_id}</Descriptions.Item>
            <Descriptions.Item label="Status">{renderStatusTag(detailBackup.status)}</Descriptions.Item>
            <Descriptions.Item label="Integritas">{renderStatusTag(detailBackup.integrity_status)}</Descriptions.Item>
            <Descriptions.Item label="HMAC">{renderStatusTag(detailBackup.hmac_status)}</Descriptions.Item>
            <Descriptions.Item label="Versi Skema">v{detailBackup.db_schema_version} (Format {detailBackup.format_version})</Descriptions.Item>
            <Descriptions.Item label="Ukuran DB">{formatBytes(detailBackup.db_size_bytes)}</Descriptions.Item>
            <Descriptions.Item label="Ukuran Objek">{formatBytes(detailBackup.objects_size_bytes)} ({detailBackup.object_count} objek)</Descriptions.Item>
            <Descriptions.Item label="Total Ukuran">{formatBytes(detailBackup.total_size_bytes)}</Descriptions.Item>
            <Descriptions.Item label="Objek Shared">{detailBackup.shared_object_count}</Descriptions.Item>
            {detailBackup.error_message && (
              <Descriptions.Item label="Error" span={2}>
                <Text type="danger">{detailBackup.error_message}</Text>
              </Descriptions.Item>
            )}
          </Descriptions>
        )}
      </Modal>

      {/* Delete Tenant Backup Confirmation Modal */}
      <Modal
        open={Boolean(deleteTarget)}
        title={<><DeleteOutlined style={{ color: '#ff4d4f' }} /> Hapus Backup RT</>}
        okText="Hapus"
        okButtonProps={{ danger: true, loading: deleting }}
        cancelText="Batal"
        cancelButtonProps={cancelButtonProps({ disabled: deleting })}
        onOk={() => void handleConfirmDelete()}
        onCancel={() => {
          if (!deleting) setDeleteTarget(null)
        }}
      >
        {deleteTarget && (
          <Space direction="vertical" size="middle" style={{ width: '100%' }}>
            <Alert
              type="warning"
              showIcon
              message="Backup tidak lagi tersedia untuk recovery setelah dihapus"
              description="Penghapusan ini hanya menghapus artifact backup milik Backup ID tersebut pada bucket backup. Data operasional aktif, file Active Bucket, dan Archive Bucket tidak akan terpengaruh."
            />
            <Descriptions bordered size="small" column={1}>
              <Descriptions.Item label="Backup Kode">
                <Text code>{deleteTarget.backup_code}</Text>
              </Descriptions.Item>
              <Descriptions.Item label="Backup ID">
                <Text code>{deleteTarget.id}</Text>
              </Descriptions.Item>
              <Descriptions.Item label="Target RT">
                RT {deleteTarget.rt_name || deleteTarget.rt_id}
              </Descriptions.Item>
              <Descriptions.Item label="Ukuran">
                {formatBytes(deleteTarget.total_size_bytes)}
              </Descriptions.Item>
            </Descriptions>
          </Space>
        )}
      </Modal>

      {/* Explicit Non-Destructive Historical Restore Confirmation Modal */}
      <Modal
        open={Boolean(restoreTarget)}
        title={<><SafetyCertificateOutlined style={{ color: '#52c41a' }} /> Buka Snapshot di Backup Explorer</>}
        okText="Indeks & Buka di Explorer"
        okButtonProps={positiveButtonProps({ loading: restoring })}
        cancelText="Batal"
        cancelButtonProps={cancelButtonProps()}
        onOk={() => void handleConfirmRestore()}
        onCancel={() => !restoring && setRestoreTarget(null)}
      >
        {restoreTarget && (
          <Space direction="vertical" size="middle" style={{ width: '100%' }}>
            <Alert
              type="info"
              showIcon
              message="Restore Non-Destruktif (Read-Only Historical Snapshot)"
              description="Operasi ini TIDAK mengubah database operasional, saldo KAS, transaksi, iuran, maupun file aktif. Sistem hanya memvalidasi manifest & checksum lalu mendaftarkan snapshot historis ini ke Backup Explorer agar dapat dijelajahi secara read-only."
            />
            <Descriptions bordered size="small" column={1}>
              <Descriptions.Item label="Target RT">RT {restoreTarget.rt_name || restoreTarget.rt_id}</Descriptions.Item>
              <Descriptions.Item label="Backup ID">{restoreTarget.backup_code}</Descriptions.Item>
              <Descriptions.Item label="Tanggal Snapshot">{formatDate(restoreTarget.created_at)}</Descriptions.Item>
              <Descriptions.Item label="Ukuran">{formatBytes(restoreTarget.total_size_bytes)}</Descriptions.Item>
              <Descriptions.Item label="Integritas">{renderStatusTag(restoreTarget.integrity_status)}</Descriptions.Item>
            </Descriptions>
          </Space>
        )}
      </Modal>

      {/* Explicit Confirmation Modal for Legacy needs_recovery Journal Retry */}
      <Modal
        open={Boolean(legacyRetryTarget)}
        title={<><SafetyCertificateOutlined style={{ color: '#faad14' }} /> Konfirmasi Indeks Historis — Journal Restore Lama</>}
        okText="Lanjutkan Indeks Historis"
        okButtonProps={positiveButtonProps({
          loading: Boolean(legacyRetryTarget && retryingJournalId === legacyRetryTarget.id),
        })}
        cancelText="Batal"
        cancelButtonProps={cancelButtonProps()}
        onOk={() => {
          if (legacyRetryTarget) {
            void executeRetryJournal(legacyRetryTarget.id, true)
          }
        }}
        onCancel={() => {
          if (!retryingJournalId) {
            setLegacyRetryTarget(null)
          }
        }}
        width={620}
      >
        {legacyRetryTarget && (
          <Space direction="vertical" size="middle" style={{ width: '100%' }}>
            <Alert
              type="warning"
              showIcon
              message="Peringatan Audit Forensik (Journal Restore Lama)"
              description="Journal ini berasal dari mekanisme Restore lama (needs_recovery). Jika audit forensik atas insiden restore lama belum selesai dilakukan, jangan lanjutkan terlebih dahulu sebelum audit selesai."
            />
            <Alert
              type="info"
              showIcon
              message="Jaminan Non-Destruktif Jalur Historical Explorer"
              description={
                <ul style={{ margin: '4px 0 0', paddingLeft: 18 }}>
                  <li>Retry sekarang hanya akan mengindeks snapshot historis ke Backup Explorer (Read-Only).</li>
                  <li>Data transaksi, saldo, pembayaran, tagihan, warga, dan data operasional aktif tidak akan ditimpa atau ditambahkan.</li>
                  <li>File pada Active Bucket tidak akan diubah atau dihapus.</li>
                  <li>Proses akan dijalankan secara asinkron oleh backup worker melalui jalur Historical Restore.</li>
                </ul>
              }
            />
            <Descriptions bordered size="small" column={1}>
              <Descriptions.Item label="Journal ID">
                <Text code>{legacyRetryTarget.id}</Text>
              </Descriptions.Item>
              <Descriptions.Item label="Backup">
                <Text code>{legacyRetryTarget.backup_code || legacyRetryTarget.tenant_backup_id}</Text>
              </Descriptions.Item>
              <Descriptions.Item label="Status / Fase Saat Ini">
                {renderStatusTag(legacyRetryTarget.status)} {renderStatusTag(legacyRetryTarget.phase)}
              </Descriptions.Item>
            </Descriptions>
          </Space>
        )}
      </Modal>
    </Space>
  )
}
