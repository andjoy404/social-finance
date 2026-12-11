import { useCallback, useEffect, useMemo, useState } from 'react'
import {
  Alert,
  Button,
  Card,
  Col,
  Descriptions,
  Empty,
  Input,
  Modal,
  Row,
  Select,
  Space,
  Statistic,
  Table,
  Tabs,
  Tag,
  Typography,
  message,
} from 'antd'
import type { ColumnsType } from 'antd/es/table'
import {
  ArrowDownOutlined,
  ArrowUpOutlined,
  DownloadOutlined,
  EyeOutlined,
  FileSearchOutlined,
  FolderOpenOutlined,
  ReloadOutlined,
  SafetyCertificateOutlined,
  SearchOutlined,
  WalletOutlined,
} from '@ant-design/icons'
import {
  EXPLORER_SEARCH_PLACEHOLDER,
  compareDateValues,
  compareNumericValues,
  compareTextValues,
  normalizeSearchQuery,
} from './explorerSearch'
import {
  type HistoricalExplorerObject,
  type HistoricalExplorerSnapshot,
  apiFetchExplorerObjectBlob,
  apiGetExplorerSnapshot,
  apiGetExplorerTableRecords,
  apiListExplorerObjects,
  apiListExplorerSnapshots,
  formatBytes,
} from './backupApi'

const { Text } = Typography

const MISSING_REFERENCE_LABEL = 'Tidak tersedia pada data historis'

interface BackupExplorerTabProps {
  isSuperAdmin: boolean
  initialSnapshotId?: string | null
}

function formatRupiah(amount?: unknown): string {
  if (amount === null || amount === undefined || amount === '') return '—'
  const raw = typeof amount === 'number' ? amount : Number(String(amount).replace(/[^0-9.-]/g, ''))
  if (Number.isNaN(raw)) return String(amount)
  return new Intl.NumberFormat('id-ID', {
    style: 'currency',
    currency: 'IDR',
    maximumFractionDigits: 0,
  }).format(raw)
}

function formatDate(iso?: unknown, dateOnly = false): string {
  if (iso === null || iso === undefined || iso === '') return '—'
  const str = String(iso)
  const d = new Date(str)
  if (Number.isNaN(d.getTime())) return str
  if (dateOnly) {
    return d.toLocaleDateString('id-ID', {
      day: '2-digit',
      month: 'short',
      year: 'numeric',
    })
  }
  return d.toLocaleString('id-ID', {
    day: '2-digit',
    month: 'short',
    year: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  })
}

function renderStatusBadge(val?: unknown) {
  if (val === null || val === undefined || val === '') return '—'
  const raw = String(val)
  const s = raw.toLowerCase()
  const labelMap: Record<string, { text: string; color: string }> = {
    posted: { text: 'Posted', color: 'green' },
    approved: { text: 'Disetujui', color: 'green' },
    paid: { text: 'Lunas', color: 'green' },
    completed: { text: 'Selesai', color: 'green' },
    ready: { text: 'Siap', color: 'green' },
    published: { text: 'Dipublikasi', color: 'green' },
    unpaid: { text: 'Belum Lunas', color: 'orange' },
    pending: { text: 'Menunggu', color: 'orange' },
    draft: { text: 'Draft', color: 'default' },
    cancelled: { text: 'Dibatalkan', color: 'red' },
    rejected: { text: 'Ditolak', color: 'red' },
    failed: { text: 'Gagal', color: 'red' },
    income: { text: 'KAS Masuk', color: 'green' },
    expense: { text: 'KAS Keluar', color: 'volcano' },
  }
  const mapped = labelMap[s]
  if (mapped) return <Tag color={mapped.color}>{mapped.text}</Tag>
  return <Tag>{raw}</Tag>
}

function renderReferenceCell(val?: unknown) {
  const str = val !== null && val !== undefined ? String(val).trim() : ''
  if (!str) {
    return <Text type="secondary" italic>{MISSING_REFERENCE_LABEL}</Text>
  }
  return <Text code>{str}</Text>
}

interface TableMeta {
  title: string
  description: string
}

const TABLE_METADATA: Record<string, TableMeta> = {
  kas_masuk: {
    title: 'KAS Masuk',
    description: 'Catatan transaksi pemasukan kas RT pada waktu snapshot (termasuk setoran iuran dan pemasukan lain).',
  },
  kas_keluar: {
    title: 'KAS Keluar',
    description: 'Catatan transaksi pengeluaran kas RT pada waktu snapshot.',
  },
  transactions: {
    title: 'Semua Transaksi KAS',
    description: 'Gabungan transaksi pemasukan dan pengeluaran buku besar kas RT pada waktu snapshot.',
  },
  payments: {
    title: 'Pembayaran Iuran',
    description: 'Catatan pembayaran iuran warga yang masuk beserta nomor referensi pembayaran (PAY-...) dan status verifikasi.',
  },
  bills: {
    title: 'Tagihan Iuran',
    description: 'Daftar tagihan iuran warga per periode (piutang/tagihan, bukan transaksi kas langsung).',
  },
  payment_allocations: {
    title: 'Alokasi Pembayaran',
    description: 'Pemetaan pembayaran warga ke masing-masing tagihan iuran.',
  },
  fund_locations: {
    title: 'Lokasi Dana',
    description: 'Daftar rekening bank, kas tunai, atau brankas penyimpanan dana RT pada waktu snapshot.',
  },
  financial_categories: {
    title: 'Kategori Keuangan',
    description: 'Master kategori pemasukan dan pengeluaran RT.',
  },
  dues: {
    title: 'Jenis Iuran',
    description: 'Daftar konfigurasi jenis iuran RT beserta nominalnya.',
  },
  period_opening_balances: {
    title: 'Saldo Awal Periode',
    description: 'Catatan saldo awal periode yang pernah ditetapkan pengurus.',
  },
  households: {
    title: 'Kepala Keluarga (KK)',
    description: 'Daftar kepala keluarga terdaftar pada waktu snapshot.',
  },
  residents: {
    title: 'Data Warga',
    description: 'Daftar warga terdaftar pada waktu snapshot (field sensitif seperti NIK disembunyikan).',
  },
  physical_houses: {
    title: 'Daftar Rumah',
    description: 'Daftar unit rumah fisik di lingkungan RT.',
  },
  activities: {
    title: 'Kegiatan',
    description: 'Daftar kegiatan lingkungan RT pada waktu snapshot.',
  },
  announcements: {
    title: 'Pengumuman',
    description: 'Daftar pengumuman RT pada waktu snapshot.',
  },
}

const FIELD_LABELS: Record<string, string> = {
  id: 'ID Data',
  reference_no: 'Nomor Referensi',
  payment_no: 'Nomor Referensi Pembayaran',
  payment_numbers: 'Referensi Pembayaran',
  type: 'Arah Transaksi',
  status: 'Status',
  amount: 'Nominal',
  category_name: 'Kategori',
  expense_category: 'Subkategori Pengeluaran',
  location_name: 'Lokasi Dana',
  description: 'Keterangan',
  notes: 'Catatan Warga',
  officer_notes: 'Catatan Petugas',
  occurred_at: 'Tanggal Transaksi',
  paid_at: 'Tanggal Bayar',
  actual_received_date: 'Tanggal Diterima',
  due_date: 'Jatuh Tempo',
  period: 'Periode',
  due_name: 'Jenis Iuran',
  payer_label: 'Pembayar / Rumah',
  household_label: 'Rumah / KK',
  payment_method: 'Metode Pembayaran',
  method: 'Metode Pembayaran',
  origin: 'Sumber Input',
  verified_by_name: 'Diverifikasi Oleh',
  actor_label: 'Pencatat / Verifikator',
  reverses_transaction_id: 'Membalik Transaksi ID',
  head_name: 'Nama Kepala Keluarga',
  full_name: 'Nama Lengkap',
  house_number: 'Nomor Rumah',
  name: 'Nama',
  title: 'Judul',
  category: 'Kategori',
  bank_name: 'Nama Bank',
  account_holder: 'Pemilik Rekening',
  is_active: 'Aktif',
  is_obligatory: 'Wajib',
  created_at: 'Tanggal Dibuat',
  updated_at: 'Terakhir Diperbarui',
}

function formatFieldLabel(key: string): string {
  if (FIELD_LABELS[key]) return FIELD_LABELS[key]
  return key
    .split('_')
    .map((part) => (part ? part[0].toUpperCase() + part.slice(1) : ''))
    .join(' ')
}

function formatFieldValue(key: string, val: unknown): React.ReactNode {
  if (key === 'reference_no' || key === 'payment_no') {
    return renderReferenceCell(val)
  }
  if (val === null || val === undefined || val === '') return '—'
  if (key === 'status' || key === 'type') return renderStatusBadge(val)
  if (key === 'amount' || key === 'opening_balance' || key === 'previous_balance') return formatRupiah(val)
  if (key.endsWith('_at')) return formatDate(val)
  if (key.endsWith('_date')) return formatDate(val, true)
  if (typeof val === 'boolean') return val ? <Tag color="green">Ya</Tag> : <Tag>Tidak</Tag>
  if (typeof val === 'object') return JSON.stringify(val)
  return String(val)
}

export function BackupExplorerTab({ isSuperAdmin, initialSnapshotId }: BackupExplorerTabProps) {
  const [scopeFilter, setScopeFilter] = useState<string>('')
  const [snapshots, setSnapshots] = useState<HistoricalExplorerSnapshot[]>([])
  const [selectedSnapshotId, setSelectedSnapshotId] = useState<string>(initialSnapshotId || '')
  const [snapshot, setSnapshot] = useState<HistoricalExplorerSnapshot | null>(null)
  const [loadingList, setLoadingList] = useState(false)
  const [loadingDetail, setLoadingDetail] = useState(false)
  const [listError, setListError] = useState<string | null>(null)
  const [detailError, setDetailError] = useState<string | null>(null)

  // Module & table viewer state
  const [selectedModuleKey, setSelectedModuleKey] = useState<string>('')
  const [selectedTable, setSelectedTable] = useState<string>('')
  const [tableSearchInput, setTableSearchInput] = useState<string>('')
  const [tableSearchQuery, setTableSearchQuery] = useState<string>('')
  const [tableRows, setTableRows] = useState<Record<string, unknown>[]>([])
  const [tableTotal, setTableTotal] = useState(0)
  const [tablePage, setTablePage] = useState(1)
  const [loadingTable, setLoadingTable] = useState(false)
  const [tableError, setTableError] = useState<string | null>(null)
  const [detailRecord, setDetailRecord] = useState<Record<string, unknown> | null>(null)

  // File explorer state
  const [objectModule, setObjectModule] = useState<string>('all')
  const [objectSearchInput, setObjectSearchInput] = useState<string>('')
  const [objectQuery, setObjectQuery] = useState<string>('')
  const [objects, setObjects] = useState<HistoricalExplorerObject[]>([])
  const [objectsTotal, setObjectsTotal] = useState(0)
  const [objectsPage, setObjectsPage] = useState(1)
  const [loadingObjects, setLoadingObjects] = useState(false)

  // Preview modal state
  const [previewObj, setPreviewObj] = useState<HistoricalExplorerObject | null>(null)
  const [previewUrl, setPreviewUrl] = useState<string | null>(null)
  const [previewType, setPreviewType] = useState<string>('')
  const [loadingPreview, setLoadingPreview] = useState(false)

  const loadSnapshots = useCallback(async () => {
    setLoadingList(true)
    setListError(null)
    try {
      const res = await apiListExplorerSnapshots(isSuperAdmin ? scopeFilter || undefined : undefined)
      const list = res.data ?? []
      setSnapshots(list)
      if (!selectedSnapshotId && list.length > 0) {
        setSelectedSnapshotId(list[0].id)
      }
    } catch (err) {
      const msg = err instanceof Error ? err.message : 'Gagal memuat daftar snapshot Backup Explorer'
      setListError(msg)
      message.error(msg)
    } finally {
      setLoadingList(false)
    }
  }, [isSuperAdmin, scopeFilter, selectedSnapshotId])

  useEffect(() => {
    void loadSnapshots()
  }, [loadSnapshots])

  useEffect(() => {
    if (initialSnapshotId) {
      setSelectedSnapshotId(initialSnapshotId)
    }
  }, [initialSnapshotId])

  const loadSnapshotDetail = useCallback(async (id: string) => {
    if (!id) {
      setSnapshot(null)
      return
    }
    setLoadingDetail(true)
    setDetailError(null)
    try {
      const detail = await apiGetExplorerSnapshot(id)
      setSnapshot(detail)
      const firstMod = detail.modules?.[0]
      setSelectedModuleKey(firstMod?.key ?? '')
      setSelectedTable(firstMod?.tables?.[0]?.table ?? '')
      setTableSearchInput('')
      setTableSearchQuery('')
      setObjectSearchInput('')
      setObjectQuery('')
      setTablePage(1)
      setObjectsPage(1)
    } catch (err) {
      const msg = err instanceof Error ? err.message : 'Gagal memuat detail snapshot historis'
      setDetailError(msg)
      message.error(msg)
      setSnapshot(null)
    } finally {
      setLoadingDetail(false)
    }
  }, [])

  useEffect(() => {
    if (selectedSnapshotId) {
      void loadSnapshotDetail(selectedSnapshotId)
    }
  }, [selectedSnapshotId, loadSnapshotDetail])

  // Live search debounce for module records (150ms) — trims & collapses whitespace.
  useEffect(() => {
    const normalized = normalizeSearchQuery(tableSearchInput)
    if (normalized === tableSearchQuery) return
    const timer = window.setTimeout(() => {
      setTableSearchQuery(normalized)
      setTablePage(1)
    }, 150)
    return () => window.clearTimeout(timer)
  }, [tableSearchInput, tableSearchQuery])

  // Live search debounce for historical files (150ms) — trims & collapses whitespace.
  useEffect(() => {
    const normalized = normalizeSearchQuery(objectSearchInput)
    if (normalized === objectQuery) return
    const timer = window.setTimeout(() => {
      setObjectQuery(normalized)
      setObjectsPage(1)
    }, 150)
    return () => window.clearTimeout(timer)
  }, [objectSearchInput, objectQuery])

  useEffect(() => {
    if (!snapshot || !selectedTable) {
      setTableRows([])
      setTableTotal(0)
      return
    }
    let cancelled = false
    setLoadingTable(true)
    setTableError(null)
    apiGetExplorerTableRecords(snapshot.id, selectedTable, tablePage, 15, tableSearchQuery || undefined)
      .then((res) => {
        if (!cancelled) {
          setTableRows(res.data ?? [])
          setTableTotal(res.pagination?.total ?? 0)
        }
      })
      .catch((err) => {
        if (!cancelled) {
          setTableRows([])
          setTableTotal(0)
          setTableError(err instanceof Error ? err.message : 'Gagal memuat data tabel historis')
        }
      })
      .finally(() => {
        if (!cancelled) setLoadingTable(false)
      })
    return () => {
      cancelled = true
    }
  }, [snapshot, selectedTable, tablePage, tableSearchQuery])

  useEffect(() => {
    if (!snapshot) {
      setObjects([])
      setObjectsTotal(0)
      return
    }
    let cancelled = false
    setLoadingObjects(true)
    apiListExplorerObjects(snapshot.id, {
      module: objectModule === 'all' ? undefined : objectModule,
      q: objectQuery || undefined,
      page: objectsPage,
      per_page: 15,
    })
      .then((res) => {
        if (!cancelled) {
          setObjects(res.data ?? [])
          setObjectsTotal(res.pagination?.total ?? 0)
        }
      })
      .catch(() => {
        if (!cancelled) {
          setObjects([])
          setObjectsTotal(0)
        }
      })
      .finally(() => {
        if (!cancelled) setLoadingObjects(false)
      })
    return () => {
      cancelled = true
    }
  }, [snapshot, objectModule, objectQuery, objectsPage])

  const closePreview = () => {
    if (previewUrl) URL.revokeObjectURL(previewUrl)
    setPreviewUrl(null)
    setPreviewObj(null)
    setPreviewType('')
  }

  const handlePreviewObject = async (obj: HistoricalExplorerObject) => {
    if (!snapshot) return
    setPreviewObj(obj)
    setLoadingPreview(true)
    try {
      const { blob, contentType } = await apiFetchExplorerObjectBlob(snapshot.id, obj.id, false)
      const url = URL.createObjectURL(blob)
      setPreviewUrl(url)
      setPreviewType(contentType)
    } catch (err) {
      message.error(err instanceof Error ? err.message : 'Gagal membuka preview file historis')
      setPreviewObj(null)
    } finally {
      setLoadingPreview(false)
    }
  }

  const handleDownloadObject = async (obj: HistoricalExplorerObject) => {
    if (!snapshot) return
    try {
      const { blob } = await apiFetchExplorerObjectBlob(snapshot.id, obj.id, true)
      const url = URL.createObjectURL(blob)
      const a = document.createElement('a')
      a.href = url
      a.download = obj.original_key.split('/').pop() || 'historical-file'
      document.body.appendChild(a)
      a.click()
      a.remove()
      URL.revokeObjectURL(url)
    } catch (err) {
      message.error(err instanceof Error ? err.message : 'Gagal mengunduh file historis')
    }
  }

  const activeModule = useMemo(
    () => snapshot?.modules?.find((m) => m.key === selectedModuleKey) ?? snapshot?.modules?.[0] ?? null,
    [snapshot, selectedModuleKey],
  )

  const tableColumns = useMemo<ColumnsType<Record<string, unknown>>>(() => {
    const detailActionCol: ColumnsType<Record<string, unknown>>[number] = {
      title: 'Aksi',
      key: '__detail',
      width: 90,
      render: (_: unknown, row: Record<string, unknown>) => (
        <Button size="small" icon={<FileSearchOutlined />} onClick={() => setDetailRecord(row)}>
          Detail
        </Button>
      ),
    }

    if (selectedTable === 'kas_masuk' || selectedTable === 'kas_keluar') {
      return [
        {
          title: 'Nomor Referensi',
          dataIndex: 'reference_no',
          key: 'reference_no',
          sorter: (a, b) => compareTextValues(a.reference_no, b.reference_no),
          render: (val: unknown) => renderReferenceCell(val),
        },
        {
          title: 'Tanggal Transaksi',
          dataIndex: 'occurred_at',
          key: 'occurred_at',
          sorter: (a, b) => compareDateValues(a.occurred_at, b.occurred_at),
          render: (val: unknown) => formatDate(val),
        },
        {
          title: 'Kategori',
          dataIndex: 'category_name',
          key: 'category_name',
          sorter: (a, b) => compareTextValues(a.category_name, b.category_name),
          render: (val: unknown, row: Record<string, unknown>) =>
            String(val || row.expense_category || '—'),
        },
        {
          title: 'Nominal',
          dataIndex: 'amount',
          key: 'amount',
          align: 'right',
          sorter: (a, b) => compareNumericValues(a.amount, b.amount),
          render: (val: unknown) => <Text strong>{formatRupiah(val)}</Text>,
        },
        {
          title: 'Status',
          dataIndex: 'status',
          key: 'status',
          sorter: (a, b) => compareTextValues(a.status, b.status),
          render: (val: unknown) => renderStatusBadge(val),
        },
        {
          title: 'Keterangan',
          dataIndex: 'description',
          key: 'description',
          ellipsis: true,
          render: (val: unknown) => (val ? String(val) : '—'),
        },
        {
          title: 'Pencatat / Verifikator',
          dataIndex: 'actor_label',
          key: 'actor_label',
          render: (val: unknown) => (val ? String(val) : '—'),
        },
        detailActionCol,
      ]
    }

    if (selectedTable === 'payments') {
      return [
        {
          title: 'Nomor Referensi',
          dataIndex: 'payment_no',
          key: 'payment_no',
          sorter: (a, b) => compareTextValues(a.payment_no, b.payment_no),
          render: (val: unknown) => renderReferenceCell(val),
        },
        {
          title: 'Tanggal Bayar',
          dataIndex: 'paid_at',
          key: 'paid_at',
          sorter: (a, b) => compareDateValues(a.paid_at || a.created_at, b.paid_at || b.created_at),
          render: (val: unknown, row: Record<string, unknown>) =>
            formatDate(val || row.actual_received_date || row.created_at),
        },
        {
          title: 'Pembayar / Rumah',
          dataIndex: 'payer_label',
          key: 'payer_label',
          sorter: (a, b) => compareTextValues(a.payer_label, b.payer_label),
          render: (val: unknown) => (val ? String(val) : '—'),
        },
        {
          title: 'Jenis Iuran',
          dataIndex: 'due_name',
          key: 'due_name',
          render: (val: unknown, row: Record<string, unknown>) =>
            val ? `${String(val)}${row.period ? ` (${String(row.period)})` : ''}` : row.period ? String(row.period) : '—',
        },
        {
          title: 'Nominal',
          dataIndex: 'amount',
          key: 'amount',
          align: 'right',
          sorter: (a, b) => compareNumericValues(a.amount, b.amount),
          render: (val: unknown) => <Text strong>{formatRupiah(val)}</Text>,
        },
        {
          title: 'Status',
          dataIndex: 'status',
          key: 'status',
          sorter: (a, b) => compareTextValues(a.status, b.status),
          render: (val: unknown) => renderStatusBadge(val),
        },
        {
          title: 'Keterangan',
          dataIndex: 'notes',
          key: 'notes',
          ellipsis: true,
          render: (val: unknown, row: Record<string, unknown>) =>
            String(val || row.officer_notes || '—'),
        },
        detailActionCol,
      ]
    }

    if (selectedTable === 'bills') {
      return [
        {
          title: 'Periode',
          dataIndex: 'period',
          key: 'period',
          sorter: (a, b) => compareTextValues(a.period, b.period),
          render: (val: unknown) => (val ? <Tag color="blue">{String(val)}</Tag> : '—'),
        },
        {
          title: 'Jenis Iuran',
          dataIndex: 'due_name',
          key: 'due_name',
          sorter: (a, b) => compareTextValues(a.due_name, b.due_name),
          render: (val: unknown) => (val ? String(val) : '—'),
        },
        {
          title: 'Rumah / KK',
          dataIndex: 'household_label',
          key: 'household_label',
          sorter: (a, b) => compareTextValues(a.household_label, b.household_label),
          render: (val: unknown) => (val ? String(val) : '—'),
        },
        {
          title: 'Nominal Tagihan',
          dataIndex: 'amount',
          key: 'amount',
          align: 'right',
          sorter: (a, b) => compareNumericValues(a.amount, b.amount),
          render: (val: unknown) => <Text strong>{formatRupiah(val)}</Text>,
        },
        {
          title: 'Jatuh Tempo',
          dataIndex: 'due_date',
          key: 'due_date',
          sorter: (a, b) => compareDateValues(a.due_date, b.due_date),
          render: (val: unknown) => formatDate(val, true),
        },
        {
          title: 'Status Tagihan',
          dataIndex: 'status',
          key: 'status',
          sorter: (a, b) => compareTextValues(a.status, b.status),
          render: (val: unknown) => renderStatusBadge(val),
        },
        {
          title: 'Referensi Pembayaran',
          dataIndex: 'payment_numbers',
          key: 'payment_numbers',
          render: (val: unknown) =>
            val ? <Text code>{String(val)}</Text> : <Text type="secondary">Belum dibayar</Text>,
        },
        detailActionCol,
      ]
    }

    if (selectedTable === 'transactions') {
      return [
        {
          title: 'Nomor Referensi',
          dataIndex: 'reference_no',
          key: 'reference_no',
          render: (val: unknown) => renderReferenceCell(val),
        },
        {
          title: 'Arah',
          dataIndex: 'type',
          key: 'type',
          render: (val: unknown) => renderStatusBadge(val),
        },
        {
          title: 'Tanggal Transaksi',
          dataIndex: 'occurred_at',
          key: 'occurred_at',
          render: (val: unknown) => formatDate(val),
        },
        {
          title: 'Kategori',
          dataIndex: 'category_name',
          key: 'category_name',
          render: (val: unknown) => (val ? String(val) : '—'),
        },
        {
          title: 'Nominal',
          dataIndex: 'amount',
          key: 'amount',
          align: 'right',
          render: (val: unknown) => <Text strong>{formatRupiah(val)}</Text>,
        },
        {
          title: 'Status',
          dataIndex: 'status',
          key: 'status',
          render: (val: unknown) => renderStatusBadge(val),
        },
        {
          title: 'Keterangan',
          dataIndex: 'description',
          key: 'description',
          ellipsis: true,
          render: (val: unknown) => (val ? String(val) : '—'),
        },
        detailActionCol,
      ]
    }

    if (tableRows.length === 0) return []
    const preferredOrder = Object.keys(tableRows[0]).filter((k) => !k.endsWith('_id') && k !== 'rt_id')
    const keys = (preferredOrder.length > 0 ? preferredOrder : Object.keys(tableRows[0])).slice(0, 6)
    return [
      ...keys.map((key) => ({
        title: formatFieldLabel(key),
        dataIndex: key,
        key,
        ellipsis: true,
        render: (val: unknown) => formatFieldValue(key, val),
      })),
      detailActionCol,
    ]
  }, [selectedTable, tableRows])

  const fin = snapshot?.financial_summary
  const isBalanceVerifiable = fin?.balance_verifiable !== false
  const activeTableMeta = TABLE_METADATA[selectedTable] ?? {
    title: activeModule?.tables.find((t) => t.table === selectedTable)?.label || selectedTable,
    description: 'Data historis read-only yang diekstrak langsung dari snapshot backup.',
  }

  return (
    <Space direction="vertical" size="middle" style={{ width: '100%' }}>
      <Alert
        type="info"
        showIcon
        icon={<SafetyCertificateOutlined />}
        message="Backup Explorer — Mode Read-Only Terisolasi"
        description="Seluruh data, ringkasan keuangan, dan file yang ditampilkan di sini berasal 100% dari snapshot historis yang dipilih — bukan data operasional saat ini. Tidak ada operasi ubah, hapus, atau tulis ke data operasional aktif."
      />

      {listError && (
        <Alert
          type="error"
          showIcon
          message="Gagal memuat daftar snapshot Backup Explorer"
          description={listError}
        />
      )}

      <Card
        size="small"
        title={<><FolderOpenOutlined /> Pilih Snapshot Historis</>}
        extra={
          <Button icon={<ReloadOutlined />} size="small" onClick={() => void loadSnapshots()} loading={loadingList}>
            Refresh
          </Button>
        }
      >
        <Space wrap style={{ width: '100%' }}>
          {isSuperAdmin && (
            <Select
              style={{ width: 180 }}
              value={scopeFilter}
              onChange={(v) => setScopeFilter(v)}
              options={[
                { value: '', label: 'Semua Scope' },
                { value: 'rt', label: 'RT Backup' },
                { value: 'system', label: 'System Backup' },
              ]}
            />
          )}
          <Select
            style={{ minWidth: 260, flex: 1 }}
            placeholder="Pilih snapshot backup yang sudah diindeks..."
            value={selectedSnapshotId || undefined}
            onChange={(v) => setSelectedSnapshotId(v)}
            loading={loadingList}
            options={snapshots.map((s) => ({
              value: s.id,
              label: `${s.backup_code} • ${s.scope === 'rt' ? `RT ${s.rt_name || s.rt_id?.slice(0, 8)}` : 'System'} • ${formatDate(s.snapshot_at)}`,
            }))}
          />
        </Space>
      </Card>

      {detailError && (
        <Alert
          type="error"
          showIcon
          message="Gagal memuat detail snapshot historis"
          description={detailError}
        />
      )}

      {!snapshot ? (
        <Card size="small" loading={loadingDetail}>
          <Empty description="Belum ada snapshot historis yang siap dijelajahi. Jalankan 'Restore ke Explorer' pada tab Backup RT atau System Backup." />
        </Card>
      ) : (
        <>
          {/* A. Ringkasan Snapshot */}
          <Card size="small" title={`Ringkasan Snapshot — ${snapshot.backup_code}`} loading={loadingDetail}>
            <Descriptions bordered size="small" column={{ xs: 1, sm: 2, md: 4 }} style={{ marginBottom: 16 }}>
              <Descriptions.Item label="Backup ID">
                <Text code>{snapshot.backup_code}</Text>
              </Descriptions.Item>
              <Descriptions.Item label="Scope RT/RW">
                <Tag color={snapshot.scope === 'rt' ? 'geekblue' : 'purple'}>
                  {snapshot.scope === 'rt' ? `RT ${snapshot.rt_name || snapshot.rt_id}` : 'System Backup'}
                </Tag>
              </Descriptions.Item>
              <Descriptions.Item label="Waktu Snapshot">{formatDate(snapshot.snapshot_at)}</Descriptions.Item>
              <Descriptions.Item label="Status Indexing">
                {renderStatusBadge(snapshot.status)}
                {snapshot.is_archived && <Tag color="cyan">Diarsipkan</Tag>}
              </Descriptions.Item>
              <Descriptions.Item label="Jumlah Modul Historis">
                {snapshot.modules?.length ?? 0} modul
              </Descriptions.Item>
              <Descriptions.Item label="Jumlah File Historis">
                {snapshot.indexed_object_count} file
              </Descriptions.Item>
              <Descriptions.Item label="Total Ukuran File">
                {formatBytes(snapshot.indexed_bytes)}
              </Descriptions.Item>
              <Descriptions.Item label="Terakhir Diindeks">{formatDate(snapshot.last_indexed_at)}</Descriptions.Item>
            </Descriptions>

            {/* B. Ringkasan Keuangan */}
            {!isBalanceVerifiable ? (
              <Alert
                type="warning"
                showIcon
                message="Saldo Historis Belum Dapat Diverifikasi"
                description={
                  fin?.balance_verification_note ||
                  'Sumber snapshot ini tidak memuat rincian baris transaksi yang cukup untuk memverifikasi saldo historis.'
                }
              />
            ) : (
              <Space direction="vertical" size="small" style={{ width: '100%' }}>
                <Row gutter={[12, 12]}>
                  <Col xs={24} md={8}>
                    <Card size="small" style={{ borderLeft: '4px solid #1677ff' }}>
                      <Statistic
                        title={
                          <Space size={6}>
                            <WalletOutlined style={{ color: '#1677ff' }} />
                            <span>Saldo Historis</span>
                          </Space>
                        }
                        value={formatRupiah(fin?.balance_rupiah ?? 0)}
                        valueStyle={{ color: '#1677ff' }}
                      />
                      <Text type="secondary" style={{ fontSize: 12 }}>
                        Netto dari {fin?.posted_transaction_count ?? fin?.transaction_count ?? 0} transaksi posted
                      </Text>
                    </Card>
                  </Col>
                  <Col xs={24} sm={12} md={8}>
                    <Card size="small" style={{ borderLeft: '4px solid #52c41a' }}>
                      <Statistic
                        title={
                          <Space size={6}>
                            <ArrowDownOutlined style={{ color: '#52c41a' }} />
                            <span>Total Pemasukan</span>
                          </Space>
                        }
                        value={formatRupiah(fin?.total_income_rupiah ?? 0)}
                        valueStyle={{ color: '#389e0d' }}
                      />
                      <Text type="secondary" style={{ fontSize: 12 }}>
                        {fin?.income_transaction_count !== undefined
                          ? `${fin.income_transaction_count} transaksi kas masuk`
                          : 'Transaksi pemasukan pada snapshot'}
                      </Text>
                    </Card>
                  </Col>
                  <Col xs={24} sm={12} md={8}>
                    <Card size="small" style={{ borderLeft: '4px solid #fa541c' }}>
                      <Statistic
                        title={
                          <Space size={6}>
                            <ArrowUpOutlined style={{ color: '#fa541c' }} />
                            <span>Total Pengeluaran</span>
                          </Space>
                        }
                        value={formatRupiah(fin?.total_expense_rupiah ?? 0)}
                        valueStyle={{ color: '#d4380d' }}
                      />
                      <Text type="secondary" style={{ fontSize: 12 }}>
                        {fin?.expense_transaction_count !== undefined
                          ? `${fin.expense_transaction_count} transaksi kas keluar`
                          : 'Transaksi pengeluaran pada snapshot'}
                      </Text>
                    </Card>
                  </Col>
                </Row>
                <Text type="secondary" style={{ fontSize: 12 }}>
                  Catatan: Seluruh angka merupakan data pada waktu snapshot ({formatDate(snapshot.snapshot_at)}), bukan saldo operasional saat ini.
                  {fin?.balance_verification_note ? ` ${fin.balance_verification_note}` : ''}
                </Text>
              </Space>
            )}
          </Card>

          {/* C & D. Navigasi Modul & Data Modul Historis */}
          <Card size="small">
            <Tabs
              items={[
                {
                  key: 'modules',
                  label: `Data Modul Historis (${snapshot.modules?.length ?? 0})`,
                  children:
                    snapshot.modules && snapshot.modules.length > 0 ? (
                      <Space direction="vertical" size="middle" style={{ width: '100%' }}>
                        {/* Navigasi Kelompok Modul */}
                        <Space wrap>
                          {snapshot.modules.map((mod) => (
                            <Button
                              key={mod.key}
                              type={activeModule?.key === mod.key ? 'primary' : 'default'}
                              onClick={() => {
                                setSelectedModuleKey(mod.key)
                                setSelectedTable(mod.tables[0]?.table ?? '')
                                setTableSearchInput('')
                                setTableSearchQuery('')
                                setTablePage(1)
                              }}
                            >
                              {mod.label} ({mod.tables.length})
                            </Button>
                          ))}
                        </Space>

                        {/* Sub-navigasi Tabel dalam Modul */}
                        {activeModule && (
                          <Space wrap>
                            {activeModule.tables.map((t) => (
                              <Button
                                key={t.table}
                                size="small"
                                type={selectedTable === t.table ? 'primary' : 'default'}
                                ghost={selectedTable === t.table}
                                onClick={() => {
                                  setSelectedTable(t.table)
                                  setTableSearchInput('')
                                  setTableSearchQuery('')
                                  setTablePage(1)
                                }}
                              >
                                {t.label} ({t.record_count})
                              </Button>
                            ))}
                          </Space>
                        )}

                        {selectedTable && (
                          <Alert
                            type="info"
                            showIcon
                            message={activeTableMeta.title}
                            description={activeTableMeta.description}
                          />
                        )}

                        {/* Universal Search Bar untuk Modul Aktif */}
                        {selectedTable && (
                          <Space direction="vertical" size={4} style={{ width: '100%' }}>
                            <Input
                              aria-label="Pencarian universal modul historis"
                              prefix={<SearchOutlined />}
                              placeholder={EXPLORER_SEARCH_PLACEHOLDER}
                              allowClear
                              value={tableSearchInput}
                              onChange={(e) => {
                                const val = e.target.value
                                setTableSearchInput(val)
                                if (val === '') {
                                  setTableSearchQuery('')
                                  setTablePage(1)
                                }
                              }}
                            />
                            {tableSearchQuery && (
                              <Text type="secondary" style={{ fontSize: 12 }}>
                                Menampilkan <Text strong>{tableTotal}</Text> hasil pencarian untuk{' '}
                                <Text code>{tableSearchQuery}</Text> pada {activeTableMeta.title}
                              </Text>
                            )}
                          </Space>
                        )}

                        {tableError && (
                          <Alert type="error" showIcon message="Gagal memuat data modul" description={tableError} />
                        )}

                        <Table<Record<string, unknown>>
                          size="small"
                          rowKey={(r, idx) => String(r.id ?? idx)}
                          loading={loadingTable}
                          dataSource={tableRows}
                          columns={tableColumns}
                          locale={{
                            emptyText: tableSearchQuery ? (
                              <Empty
                                description={`Tidak ditemukan data yang cocok dengan "${tableSearchQuery}" pada ${activeTableMeta.title}.`}
                              >
                                <Button
                                  size="small"
                                  onClick={() => {
                                    setTableSearchInput('')
                                    setTableSearchQuery('')
                                    setTablePage(1)
                                  }}
                                >
                                  Hapus Pencarian
                                </Button>
                              </Empty>
                            ) : (
                              `Tidak ada data historis pada ${activeTableMeta.title}.`
                            ),
                          }}
                          scroll={{ x: 'max-content' }}
                          pagination={{
                            current: tablePage,
                            pageSize: 15,
                            total: tableTotal,
                            onChange: (p) => setTablePage(p),
                          }}
                        />
                      </Space>
                    ) : (
                      <Empty description="Snapshot ini tidak memiliki tabel modul terindeks." />
                    ),
                },
                {
                  key: 'files',
                  label: `File Historis (${snapshot.indexed_object_count})`,
                  children: (
                    <Space direction="vertical" size="middle" style={{ width: '100%' }}>
                      <Space direction="vertical" size={4} style={{ width: '100%' }}>
                        <Space wrap style={{ width: '100%' }}>
                          <Select
                            style={{ width: 170 }}
                            value={objectModule}
                            onChange={(v) => {
                              setObjectModule(v)
                              setObjectsPage(1)
                            }}
                            options={[
                              { value: 'all', label: 'Semua Modul' },
                              { value: 'keuangan', label: 'Keuangan' },
                              { value: 'warga', label: 'Warga' },
                              { value: 'operasional', label: 'Operasional' },
                              { value: 'komunikasi', label: 'Komunikasi' },
                              { value: 'other', label: 'Lainnya' },
                            ]}
                          />
                          <Input
                            aria-label="Pencarian universal file historis"
                            prefix={<SearchOutlined />}
                            placeholder={EXPLORER_SEARCH_PLACEHOLDER}
                            allowClear
                            style={{ minWidth: 280, flex: 1 }}
                            value={objectSearchInput}
                            onChange={(e) => {
                              const val = e.target.value
                              setObjectSearchInput(val)
                              if (val === '') {
                                setObjectQuery('')
                                setObjectsPage(1)
                              }
                            }}
                          />
                        </Space>
                        {objectQuery && (
                          <Text type="secondary" style={{ fontSize: 12 }}>
                            Menampilkan <Text strong>{objectsTotal}</Text> file historis untuk{' '}
                            <Text code>{objectQuery}</Text>
                          </Text>
                        )}
                      </Space>
                      <Table<HistoricalExplorerObject>
                        size="small"
                        rowKey="id"
                        loading={loadingObjects}
                        dataSource={objects}
                        scroll={{ x: 'max-content' }}
                        locale={{
                          emptyText: objectQuery ? (
                            <Empty description={`Tidak ditemukan file historis yang cocok dengan "${objectQuery}".`}>
                              <Button
                                size="small"
                                onClick={() => {
                                  setObjectSearchInput('')
                                  setObjectQuery('')
                                  setObjectsPage(1)
                                }}
                              >
                                Hapus Pencarian
                              </Button>
                            </Empty>
                          ) : (
                            'Tidak ada file historis pada filter yang dipilih.'
                          ),
                        }}
                        pagination={{
                          current: objectsPage,
                          pageSize: 15,
                          total: objectsTotal,
                          onChange: (p) => setObjectsPage(p),
                        }}
                        columns={[
                          {
                            title: 'Modul',
                            dataIndex: 'module',
                            sorter: (a, b) => compareTextValues(a.module, b.module),
                            render: (v: string) => <Tag>{v}</Tag>,
                          },
                          {
                            title: 'File Historis',
                            dataIndex: 'original_key',
                            sorter: (a, b) => compareTextValues(a.original_key, b.original_key),
                            render: (v: string) => <Text code>{v}</Text>,
                          },
                          { title: 'Tipe', dataIndex: 'content_type' },
                          {
                            title: 'Ukuran',
                            dataIndex: 'size_bytes',
                            sorter: (a, b) => a.size_bytes - b.size_bytes,
                            render: (v: number) => formatBytes(v),
                          },
                          {
                            title: 'Aksi (Read-Only)',
                            key: 'actions',
                            render: (_: unknown, row: HistoricalExplorerObject) => (
                              <Space size="small">
                                <Button size="small" icon={<EyeOutlined />} onClick={() => void handlePreviewObject(row)}>
                                  Preview
                                </Button>
                                <Button size="small" icon={<DownloadOutlined />} onClick={() => void handleDownloadObject(row)}>
                                  Download
                                </Button>
                              </Space>
                            ),
                          },
                        ]}
                      />
                    </Space>
                  ),
                },
              ]}
            />
          </Card>
        </>
      )}

      {/* E. Detail Record Modal (Label-Value, bukan JSON mentah) */}
      <Modal
        open={Boolean(detailRecord)}
        title={`Detail Data Historis — ${activeTableMeta.title}`}
        onCancel={() => setDetailRecord(null)}
        footer={[
          <Button key="close" className="sf-btn-cancel" onClick={() => setDetailRecord(null)}>
            Tutup
          </Button>,
        ]}
        width={680}
      >
        {detailRecord && (
          <Descriptions bordered size="small" column={1}>
            {Object.entries(detailRecord)
              .filter(([k]) => !['rt_id', 'category_id', 'location_id', 'due_id', 'household_occupancy_id'].includes(k))
              .map(([k, v]) => (
                <Descriptions.Item key={k} label={formatFieldLabel(k)}>
                  {formatFieldValue(k, v)}
                </Descriptions.Item>
              ))}
          </Descriptions>
        )}
      </Modal>

      <Modal
        open={Boolean(previewObj)}
        title={`Preview File Historis — ${previewObj?.original_key ?? ''}`}
        onCancel={closePreview}
        footer={[
          previewObj && (
            <Button key="dl" icon={<DownloadOutlined />} onClick={() => void handleDownloadObject(previewObj)}>
              Download
            </Button>
          ),
          <Button key="close" className="sf-btn-cancel" onClick={closePreview}>
            Tutup
          </Button>,
        ]}
        width={760}
      >
        {loadingPreview ? (
          <div style={{ padding: 32, textAlign: 'center' }}>Memuat preview dari penyimpanan historis...</div>
        ) : previewUrl && previewType.startsWith('image/') ? (
          <img src={previewUrl} alt={previewObj?.original_key} style={{ maxWidth: '100%', maxHeight: 520, display: 'block', margin: '0 auto' }} />
        ) : previewUrl && previewType === 'application/pdf' ? (
          <iframe src={previewUrl} title="PDF Preview" style={{ width: '100%', height: 520, border: 'none' }} />
        ) : (
          <Alert
            type="info"
            message="Preview inline tidak tersedia untuk tipe file ini."
            description="Gunakan tombol Download untuk mengunduh salinan historis secara read-only."
          />
        )}
      </Modal>
    </Space>
  )
}
