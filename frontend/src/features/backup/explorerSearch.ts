import type { HistoricalExplorerObject } from './backupApi'
import { formatBytes } from './backupApi'

export const EXPLORER_SEARCH_PLACEHOLDER =
  'Cari nomor referensi, nama, tanggal, nominal, status, keterangan, atau data lainnya...'

const STATUS_ALIASES: Record<string, string> = {
  paid: 'lunas',
  unpaid: 'belum lunas',
  approved: 'disetujui',
  rejected: 'ditolak',
  pending: 'menunggu',
  cancelled: 'dibatalkan',
  income: 'kas masuk pemasukan',
  expense: 'kas keluar pengeluaran',
}

/**
 * Normalizes a universal search query: trims outer whitespace, collapses multiple spaces,
 * and converts to lowercase.
 */
export function normalizeSearchQuery(raw: string): string {
  return raw.trim().replace(/\s+/g, ' ').toLowerCase()
}

export function tokenizeSearchQuery(raw: string): string[] {
  const norm = normalizeSearchQuery(raw)
  return norm ? norm.split(' ') : []
}

function buildRecordHaystack(record: Record<string, unknown>): string {
  const parts: string[] = []
  for (const [key, val] of Object.entries(record)) {
    if (val === null || val === undefined) continue
    const str = typeof val === 'object' ? JSON.stringify(val) : String(val)
    const trimmed = str.trim()
    if (!trimmed) continue
    const lower = trimmed.toLowerCase()
    parts.push(lower)

    if (key === 'status' || key === 'type') {
      const alias = STATUS_ALIASES[lower]
      if (alias) parts.push(alias)
    }

    if (key === 'amount' || key === 'opening_balance' || key === 'previous_balance') {
      const num = Number(trimmed.replace(/[^0-9.-]/g, ''))
      if (!Number.isNaN(num)) {
        const rounded = Math.trunc(num)
        parts.push(String(rounded))
        parts.push(new Intl.NumberFormat('id-ID').format(rounded))
      }
    }
  }
  return parts.join(' ')
}

/**
 * Matches a historical snapshot record against a universal search query.
 * Case-insensitive, partial matching, multi-token AND across all snapshot fields.
 * Never mutates the original record.
 */
export function matchesExplorerRecord(record: Record<string, unknown>, query: string): boolean {
  const tokens = tokenizeSearchQuery(query)
  if (tokens.length === 0) return true
  const haystack = buildRecordHaystack(record)
  return tokens.every((tok) => haystack.includes(tok))
}

/**
 * Matches a historical explorer file object against a universal search query
 * across filename, path, MIME type, module, size, and SHA-256 metadata.
 */
export function matchesExplorerObject(obj: HistoricalExplorerObject, query: string): boolean {
  const tokens = tokenizeSearchQuery(query)
  if (tokens.length === 0) return true
  const filename = obj.original_key.split('/').pop() || ''
  const haystack = [
    obj.original_key,
    filename,
    obj.content_type,
    obj.module,
    String(obj.size_bytes),
    formatBytes(obj.size_bytes),
    obj.sha256,
    obj.explorer_key,
  ]
    .filter(Boolean)
    .join(' ')
    .toLowerCase()
  return tokens.every((tok) => haystack.includes(tok))
}

export function compareNumericValues(a: unknown, b: unknown): number {
  const na = Number(String(a ?? '').replace(/[^0-9.-]/g, ''))
  const nb = Number(String(b ?? '').replace(/[^0-9.-]/g, ''))
  return (Number.isNaN(na) ? 0 : na) - (Number.isNaN(nb) ? 0 : nb)
}

export function compareDateValues(a: unknown, b: unknown): number {
  const da = a ? Date.parse(String(a)) : 0
  const db = b ? Date.parse(String(b)) : 0
  return (Number.isNaN(da) ? 0 : da) - (Number.isNaN(db) ? 0 : db)
}

export function compareTextValues(a: unknown, b: unknown): number {
  return String(a ?? '').localeCompare(String(b ?? ''), 'id-ID', { sensitivity: 'base' })
}
