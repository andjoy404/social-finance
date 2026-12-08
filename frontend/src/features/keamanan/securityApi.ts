import dayjs from 'dayjs'
import customParseFormat from 'dayjs/plugin/customParseFormat'
import { ApiError, authenticatedApiRequest, getSessionPair } from '@/app/api'
import { extractFilenameFromContentDisposition } from './gpsUtils'

dayjs.extend(customParseFormat)

const BASE = '/api/v1'

export interface SecurityDevice {
  id: string
  rt_id: string
  rt_name?: string
  rt_code?: string
  device_name: string
  location_label: string
  is_active: boolean
  is_paired: boolean
  activation_expires_at?: string | null
  activated_at?: string | null
  last_active_at?: string | null
  revoked_at?: string | null
  created_at: string
  updated_at: string
}

export interface DeviceProvisionResult {
  device: SecurityDevice
  pairing_token: string
  expires_at: string
}

export interface ShiftConfig {
  id: string
  rt_id: string
  name: string
  start_time: string
  end_time: string
  crosses_midnight: boolean
  lateness_tolerance_minutes: number
  check_in_window_before_minutes: number
  check_in_window_after_minutes: number
  absent_cutoff_minutes: number
  missing_checkout_cutoff_minutes: number
  version: number
  is_active: boolean
  created_at: string
  updated_at: string
}

export interface SecurityOfficer {
  user_id: string
  membership_id: string
  rt_id: string
  resident_id?: string
  full_name: string
  email: string
  phone?: string | null
  is_active: boolean
  avatar_path?: string | null
  avatar_thumb_path?: string | null
}

export interface SecuritySchedule {
  id: string
  assignment_id?: string
  assignment_start_date?: string
  assignment_end_date?: string
  rt_id: string
  user_id: string
  officer_name?: string
  membership_id: string
  shift_config_id: string
  shift_version: number
  shift_date?: string
  shift_name: string
  start_time: string
  end_time: string
  crosses_midnight: boolean
  lateness_tolerance_minutes: number
  scheduled_start_at?: string
  scheduled_end_at?: string
  notes?: string | null
  status: string
  is_active?: boolean
  attendance_status?: string
  attendance_status_label?: string
  checked_in_at?: string | null
  checked_out_at?: string | null
}

export interface ShiftSwap {
  id: string
  rt_id: string
  requester_user_id: string
  requester_name?: string
  target_user_id: string
  target_name?: string
  requester_schedule_id: string
  requester_shift_date?: string
  requester_shift_name?: string
  target_schedule_id: string
  target_shift_date?: string
  target_shift_name?: string
  reason: string
  status: string
  target_responded_at?: string | null
  target_note?: string | null
  ketua_decided_at?: string | null
  ketua_note?: string | null
  created_at: string
}

export interface AttendanceRecord {
  id: string
  rt_id: string
  schedule_id: string
  user_id: string
  officer_name?: string
  shift_config_id: string
  shift_version: number
  shift_date: string
  shift_name: string
  start_time: string
  end_time: string
  crosses_midnight: boolean
  status: string
  status_label: string
  arrival_status?: string | null
  late_minutes: number
  check_in_device_name?: string | null
  check_out_device_name?: string | null
  checked_in_at?: string | null
  checked_out_at?: string | null
  marked_absent_at?: string | null
  marked_missing_checkout_at?: string | null
  correction_locked: boolean
}

export interface AttendanceCorrection {
  id: string
  rt_id: string
  attendance_record_id: string
  schedule_id: string
  officer_user_id: string
  officer_name?: string
  requested_by: string
  requested_by_name?: string
  shift_date?: string
  shift_name?: string
  request_type: string
  original_status: string
  original_checked_in_at?: string | null
  original_checked_out_at?: string | null
  requested_status: string
  requested_checked_in_at?: string | null
  requested_checked_out_at?: string | null
  reason: string
  status: string
  decided_by?: string | null
  decided_by_name?: string | null
  decided_at?: string | null
  decision_note?: string | null
  final_status?: string | null
  final_checked_in_at?: string | null
  final_checked_out_at?: string | null
  created_at: string
}

export interface GuestBookEntry {
  id: string
  rt_id: string
  device_id: string
  device_name?: string
  guest_name: string
  phone?: string | null
  phone_masked?: string | null
  purpose: string
  destination_label: string
  vehicle_plate?: string | null
  notes?: string | null
  checked_in_at: string
  checked_out_at?: string | null
}

export interface SecurityDashboardSummary {
  server_time: string
  today_date: string
  total_officers: number
  active_shifts_count: number
  scheduled_today_count: number
  present_today_count: number
  late_today_count: number
  checked_out_today_count: number
  absent_today_count: number
  missing_checkout_count: number
  pending_swaps_count: number
  pending_corrections: number
  active_devices_count: number
  active_guests_count: number
  today_attendance: AttendanceRecord[]
}

export interface PaginatedResult<T> {
  data: T[]
  pagination: {
    page: number
    per_page: number
    total: number
    total_pages: number
  }
}

export interface ScheduleExcelRow {
  row_number: number
  schedule_id: string
  officer_name: string
  officer_user_id: string
  shift_name: string
  shift_config_id: string
  start_date: string
  end_date: string
  notes: string
  action: 'create' | 'update'
  is_valid: boolean
  errors: string[]
}

export interface ScheduleImportPreviewResponse {
  total_rows: number
  valid_rows: number
  rejected_rows: number
  empty_rows: number
  rows: ScheduleExcelRow[]
}

export interface ScheduleImportCommitRequest {
  rows: ScheduleExcelRow[]
}

export interface ScheduleImportCommitResponse {
  message: string
  created_count: number
  updated_count: number
  total_committed: number
}

async function parseOrThrow<T>(res: Response, fallbackMsg: string): Promise<T> {
  const text = await res.text()
  const parsed = text ? JSON.parse(text) : null
  if (!res.ok) {
    const err = parsed?.error
    throw new ApiError(err?.code ?? 'error', err?.message ?? fallbackMsg)
  }
  return parsed as T
}

function authHeaders(jsonBody = false): Record<string, string> {
  const tok = getSessionPair()?.accessToken ?? ''
  return {
    Authorization: `Bearer ${tok}`,
    ...(jsonBody ? { 'Content-Type': 'application/json' } : {}),
  }
}

export async function apiGetSecurityDashboard(): Promise<SecurityDashboardSummary> {
  const res = await authenticatedApiRequest(`${BASE}/security/dashboard`, {
    method: 'GET',
    headers: authHeaders(),
  })
  return parseOrThrow(res, 'Gagal memuat ringkasan keamanan')
}

export async function apiListSecurityOfficers(): Promise<SecurityOfficer[]> {
  const res = await authenticatedApiRequest(`${BASE}/security/officers`, {
    method: 'GET',
    headers: authHeaders(),
  })
  const d = await parseOrThrow<{ data: SecurityOfficer[] }>(res, 'Gagal memuat data petugas')
  return d.data ?? []
}

export async function apiListSecurityShifts(activeOnly = false): Promise<ShiftConfig[]> {
  const q = activeOnly ? '?active_only=true' : ''
  const res = await authenticatedApiRequest(`${BASE}/security/shifts${q}`, {
    method: 'GET',
    headers: authHeaders(),
  })
  const d = await parseOrThrow<{ data: ShiftConfig[] }>(res, 'Gagal memuat pengaturan shift')
  return d.data ?? []
}

/**
 * Normalizes any time representation (Dayjs-like object, native Date, or string like "HH:mm:ss" or "HH:mm")
 * into standard "HH:mm" string format using local time components.
 * Prevents timezone shifting caused by toISOString() or UTC conversion.
 */
export function formatTimeHHMM(val: unknown): string {
  if (!val) return ''

  // 1. Dayjs-like object with .format
  if (
    typeof val === 'object' &&
    val !== null &&
    'format' in val &&
    typeof (val as { format: unknown }).format === 'function'
  ) {
    const formatted = (val as { format: (fmt: string) => string }).format('HH:mm')
    if (formatted && formatted !== 'Invalid Date') {
      return formatted
    }
    const maybeObj = val as { $H?: number; $m?: number; hour?: () => number; minute?: () => number }
    if (typeof maybeObj.$H === 'number' && typeof maybeObj.$m === 'number') {
      return `${String(maybeObj.$H).padStart(2, '0')}:${String(maybeObj.$m).padStart(2, '0')}`
    }
    if (typeof maybeObj.hour === 'function' && typeof maybeObj.minute === 'function') {
      const h = maybeObj.hour()
      const m = maybeObj.minute()
      if (!isNaN(h) && !isNaN(m)) {
        return `${String(h).padStart(2, '0')}:${String(m).padStart(2, '0')}`
      }
    }
  }

  // 2. Native JS Date object (extract local hours and minutes)
  if (val instanceof Date) {
    if (isNaN(val.getTime())) return ''
    const hours = String(val.getHours()).padStart(2, '0')
    const minutes = String(val.getMinutes()).padStart(2, '0')
    return `${hours}:${minutes}`
  }

  // 3. String representation
  if (typeof val === 'string') {
    const trimmed = val.trim()
    // Match "HH:mm" or "HH:mm:ss"
    const match = trimmed.match(/^(\d{1,2}):(\d{2})(?::\d{2})?$/)
    if (match) {
      const h = match[1].padStart(2, '0')
      const m = match[2]
      return `${h}:${m}`
    }

    // Match ISO timestamp or datetime string (e.g. 2026-11-13T23:00:00.000Z)
    const d = new Date(trimmed)
    if (!isNaN(d.getTime())) {
      const hours = String(d.getHours()).padStart(2, '0')
      const minutes = String(d.getMinutes()).padStart(2, '0')
      return `${hours}:${minutes}`
    }
  }

  return ''
}

export interface SecurityShiftPayload {
  name: string
  start_time: string | unknown
  end_time: string | unknown
  crosses_midnight: boolean
  lateness_tolerance_minutes: number
  check_in_window_before_minutes: number
  check_in_window_after_minutes: number
  absent_cutoff_minutes: number
  missing_checkout_cutoff_minutes: number
  is_active?: boolean
}

export async function apiCreateSecurityShift(payload: SecurityShiftPayload): Promise<ShiftConfig> {
  const normalizedPayload = {
    ...payload,
    start_time: formatTimeHHMM(payload.start_time),
    end_time: formatTimeHHMM(payload.end_time),
  }
  const res = await authenticatedApiRequest(`${BASE}/security/shifts`, {
    method: 'POST',
    headers: authHeaders(true),
    body: JSON.stringify(normalizedPayload),
  })
  return parseOrThrow(res, 'Gagal membuat shift')
}

export async function apiUpdateSecurityShift(
  id: string,
  payload: SecurityShiftPayload,
): Promise<ShiftConfig> {
  const normalizedPayload = {
    ...payload,
    start_time: formatTimeHHMM(payload.start_time),
    end_time: formatTimeHHMM(payload.end_time),
  }
  const res = await authenticatedApiRequest(`${BASE}/security/shifts/${id}`, {
    method: 'PUT',
    headers: authHeaders(true),
    body: JSON.stringify(normalizedPayload),
  })
  return parseOrThrow(res, 'Gagal memperbarui shift')
}

export async function apiListSecuritySchedules(params: {
  date_from?: string
  date_to?: string
  user_id?: string
  shift_config_id?: string
  page?: number
  page_size?: number
} = {}): Promise<PaginatedResult<SecuritySchedule>> {
  const qs = new URLSearchParams()
  if (params.date_from) qs.set('date_from', params.date_from)
  if (params.date_to) qs.set('date_to', params.date_to)
  if (params.user_id) qs.set('user_id', params.user_id)
  if (params.shift_config_id) qs.set('shift_config_id', params.shift_config_id)
  qs.set('page', String(params.page ?? 1))
  qs.set('page_size', String(params.page_size ?? 50))
  const res = await authenticatedApiRequest(`${BASE}/security/schedules?${qs.toString()}`, {
    method: 'GET',
    headers: authHeaders(),
  })
  return parseOrThrow(res, 'Gagal memuat jadwal petugas')
}

export async function apiCreateSecuritySchedule(payload: {
  user_id: string
  shift_config_id: string
  start_date?: string
  end_date?: string
  is_active?: boolean
  notes?: string | null
}): Promise<SecuritySchedule> {
  const res = await authenticatedApiRequest(`${BASE}/security/schedules`, {
    method: 'POST',
    headers: authHeaders(true),
    body: JSON.stringify(payload),
  })
  return parseOrThrow(res, 'Gagal membuat jadwal')
}

export async function apiGetSecuritySchedule(id: string): Promise<SecuritySchedule[]> {
  const res = await authenticatedApiRequest(`${BASE}/security/schedules/${id}`, {
    method: 'GET',
    headers: authHeaders(),
  })
  const result = await parseOrThrow<{ data: SecuritySchedule[] }>(res, 'Gagal memuat detail jadwal')
  return result.data ?? []
}

export async function apiUpdateSecuritySchedule(id: string, payload: {
  user_id: string
  shift_config_id: string
  start_date?: string
  end_date?: string
  is_active?: boolean
  notes?: string | null
}): Promise<SecuritySchedule> {
  const res = await authenticatedApiRequest(`${BASE}/security/schedules/${id}`, {
    method: 'PUT',
    headers: authHeaders(true),
    body: JSON.stringify(payload),
  })
  return parseOrThrow(res, 'Gagal memperbarui jadwal')
}

export async function apiCancelSecuritySchedule(id: string): Promise<void> {
  const res = await authenticatedApiRequest(`${BASE}/security/schedules/${id}`, {
    method: 'DELETE',
    headers: authHeaders(),
  })
  if (!res.ok) {
    await parseOrThrow(res, 'Gagal membatalkan jadwal')
  }
}

export async function apiListSecuritySwaps(status?: string): Promise<ShiftSwap[]> {
  const qs = status ? `?status=${encodeURIComponent(status)}` : ''
  const res = await authenticatedApiRequest(`${BASE}/security/swaps${qs}`, {
    method: 'GET',
    headers: authHeaders(),
  })
  const d = await parseOrThrow<{ data: ShiftSwap[] }>(res, 'Gagal memuat pertukaran shift')
  return d.data ?? []
}

export async function apiDecideSecuritySwap(id: string, approve: boolean, note?: string): Promise<ShiftSwap> {
  const res = await authenticatedApiRequest(`${BASE}/security/swaps/${id}/decide`, {
    method: 'POST',
    headers: authHeaders(true),
    body: JSON.stringify({ approve, note: note || null }),
  })
  return parseOrThrow(res, 'Gagal memproses pertukaran shift')
}

export async function apiListSecurityAttendance(params: {
  date_from?: string
  date_to?: string
  user_id?: string
  shift_config_id?: string
  status?: string
  page?: number
  page_size?: number
} = {}): Promise<PaginatedResult<AttendanceRecord>> {
  const qs = new URLSearchParams()
  if (params.date_from) qs.set('date_from', params.date_from)
  if (params.date_to) qs.set('date_to', params.date_to)
  if (params.user_id) qs.set('user_id', params.user_id)
  if (params.shift_config_id) qs.set('shift_config_id', params.shift_config_id)
  if (params.status) qs.set('status', params.status)
  qs.set('page', String(params.page ?? 1))
  qs.set('page_size', String(params.page_size ?? 20))
  const res = await authenticatedApiRequest(`${BASE}/security/attendance?${qs.toString()}`, {
    method: 'GET',
    headers: authHeaders(),
  })
  return parseOrThrow(res, 'Gagal memuat data absensi')
}

export async function apiExportSecurityAttendanceCSV(params: {
  date_from?: string
  date_to?: string
  user_id?: string
  shift_config_id?: string
  status?: string
} = {}): Promise<Blob> {
  const qs = new URLSearchParams()
  if (params.date_from) qs.set('date_from', params.date_from)
  if (params.date_to) qs.set('date_to', params.date_to)
  if (params.user_id) qs.set('user_id', params.user_id)
  if (params.shift_config_id) qs.set('shift_config_id', params.shift_config_id)
  if (params.status) qs.set('status', params.status)
  const res = await authenticatedApiRequest(`${BASE}/security/attendance/export?${qs.toString()}`, {
    method: 'GET',
    headers: authHeaders(),
  })
  if (!res.ok) {
    await parseOrThrow(res, 'Gagal mengekspor laporan absensi')
  }
  return res.blob()
}

export async function apiListSecurityCorrections(status?: string): Promise<AttendanceCorrection[]> {
  const qs = status ? `?status=${encodeURIComponent(status)}` : ''
  const res = await authenticatedApiRequest(`${BASE}/security/corrections${qs}`, {
    method: 'GET',
    headers: authHeaders(),
  })
  const d = await parseOrThrow<{ data: AttendanceCorrection[] }>(res, 'Gagal memuat koreksi absensi')
  return d.data ?? []
}

export async function apiCreateSecurityCorrection(payload: {
  attendance_record_id: string
  request_type: 'status_change' | 'time_adjustment' | 'manual_check_in' | 'manual_check_out'
  requested_status: string
  requested_checked_in_at?: string
  requested_checked_out_at?: string
  reason: string
}): Promise<AttendanceCorrection> {
  const res = await authenticatedApiRequest(`${BASE}/security/corrections`, {
    method: 'POST',
    headers: authHeaders(true),
    body: JSON.stringify(payload),
  })
  return parseOrThrow(res, 'Gagal membuat pengajuan koreksi')
}

export async function apiGetSecurityCorrectionById(id: string): Promise<AttendanceCorrection> {
  const res = await authenticatedApiRequest(`${BASE}/security/corrections`, {
    method: 'GET',
  })
  const body = await res.json()
  const list: AttendanceCorrection[] = (body as any).data || []
  const found = list.find((c: AttendanceCorrection) => c.id === id)
  if (!found) {
    throw new Error('Koreksi tidak ditemukan')
  }
  return found
}

export async function apiDecideSecurityCorrection(id: string, approve: boolean, note?: string): Promise<AttendanceCorrection> {
  const res = await authenticatedApiRequest(`${BASE}/security/corrections/${id}/decide`, {
    method: 'POST',
    headers: authHeaders(true),
    body: JSON.stringify({ approve, note: note || null }),
  })
  return parseOrThrow(res, 'Gagal memutuskan koreksi absensi')
}

export async function apiListSecurityDevices(): Promise<SecurityDevice[]> {
  const res = await authenticatedApiRequest(`${BASE}/security/devices`, {
    method: 'GET',
    headers: authHeaders(),
  })
  const d = await parseOrThrow<{ data: SecurityDevice[] }>(res, 'Gagal memuat perangkat pos')
  return d.data ?? []
}

export async function apiCreateSecurityDevice(payload: {
  device_name: string
  location_label: string
}): Promise<DeviceProvisionResult> {
  const res = await authenticatedApiRequest(`${BASE}/security/devices`, {
    method: 'POST',
    headers: authHeaders(true),
    body: JSON.stringify(payload),
  })
  return parseOrThrow(res, 'Gagal mendaftarkan perangkat pos')
}

export async function apiRotateDevicePairing(id: string): Promise<DeviceProvisionResult> {
  const res = await authenticatedApiRequest(`${BASE}/security/devices/${id}/rotate-pairing`, {
    method: 'POST',
    headers: authHeaders(),
  })
  return parseOrThrow(res, 'Gagal membuat ulang token pairing')
}

export async function apiRevokeSecurityDevice(id: string): Promise<SecurityDevice> {
  const res = await authenticatedApiRequest(`${BASE}/security/devices/${id}/revoke`, {
    method: 'POST',
    headers: authHeaders(),
  })
  return parseOrThrow(res, 'Gagal mencabut akses perangkat')
}

export async function apiListSecurityGuestBooks(params: {
  status?: string
  date_from?: string
  date_to?: string
  search?: string
  page?: number
  page_size?: number
} = {}): Promise<PaginatedResult<GuestBookEntry>> {
  const qs = new URLSearchParams()
  if (params.status) qs.set('status', params.status)
  if (params.date_from) qs.set('date_from', params.date_from)
  if (params.date_to) qs.set('date_to', params.date_to)
  if (params.search) qs.set('search', params.search)
  qs.set('page', String(params.page ?? 1))
  qs.set('page_size', String(params.page_size ?? 20))
  const res = await authenticatedApiRequest(`${BASE}/security/guest-books?${qs.toString()}`, {
    method: 'GET',
    headers: authHeaders(),
  })
  return parseOrThrow(res, 'Gagal memuat buku tamu')
}

export async function apiExportSecuritySchedulesXLSX(params: {
  date_from?: string
  date_to?: string
  user_id?: string
  shift_config_id?: string
} = {}): Promise<Blob> {
  const qs = new URLSearchParams()
  if (params.date_from) qs.set('date_from', params.date_from)
  if (params.date_to) qs.set('date_to', params.date_to)
  if (params.user_id) qs.set('user_id', params.user_id)
  if (params.shift_config_id) qs.set('shift_config_id', params.shift_config_id)
  const res = await authenticatedApiRequest(`${BASE}/security/schedules/export?${qs.toString()}`, {
    method: 'GET',
    headers: authHeaders(),
  })
  if (!res.ok) {
    await parseOrThrow(res, 'Gagal mengekspor jadwal petugas')
  }
  return res.blob()
}

export async function apiPreviewSecuritySchedulesXLSX(file: File): Promise<ScheduleImportPreviewResponse> {
  const formData = new FormData()
  formData.append('file', file)
  const headers = authHeaders()
  delete (headers as Record<string, string>)['Content-Type']
  const res = await authenticatedApiRequest(`${BASE}/security/schedules/import/preview`, {
    method: 'POST',
    headers,
    body: formData,
  })
  return parseOrThrow(res, 'Gagal memproses pratinjau file jadwal')
}

export async function apiCommitSecuritySchedulesXLSX(rows: ScheduleExcelRow[]): Promise<ScheduleImportCommitResponse> {
  const res = await authenticatedApiRequest(`${BASE}/security/schedules/import/commit`, {
    method: 'POST',
    headers: authHeaders(true),
    body: JSON.stringify({ rows }),
  })
  return parseOrThrow(res, 'Gagal menyimpan jadwal yang diimpor')
}

// ── Patrol & Paket Interfaces & APIs ─────────────────────────────────────────

export interface PatrolTemplate {
  id: string
  rt_id: string
  name: string
  location_label: string
  is_active: boolean
  created_by?: string | null
  created_at: string
  updated_at: string
}

export interface PatrolPhoto {
  id: string
  patrol_bundle_id: string
  patrol_template_id: string
  template_name?: string
  location_label?: string
  image_key: string
  image_url: string
  captured_at: string
  created_at: string
}

export interface PatrolBundle {
  id: string
  rt_id: string
  created_by: string
  created_by_name?: string
  current_duty_officer_id?: string | null
  duty_officer_name?: string
  submitted_at: string
  notes?: string | null
  photos?: PatrolPhoto[]
  photo_count: number
  created_at: string
  updated_at: string
}

export interface PaketPhoto {
  id: string
  paket_item_id: string
  paket_report_id: string
  image_key: string
  image_url: string
  photo_type: string // 'paket' or 'bukti_pengambilan'
  captured_at: string
  created_at: string
}

export interface PaketItem {
  id: string
  paket_report_id: string
  description?: string | null
  status: 'dititipkan' | 'sudah_diambil' | 'dibatalkan'
  status_changed_at?: string | null
  status_changed_by?: string | null
  changed_by_name?: string
  handed_over_at?: string | null
  handed_over_by?: string | null
  handed_over_by_name?: string | null
  photos?: PaketPhoto[]
  created_at: string
  updated_at: string
}

export interface PaketReport {
  id: string
  rt_id: string
  receiver_warga_id: string
  receiver_name?: string
  receiver_house_number?: string
  created_by: string
  created_by_name?: string
  handed_over_at?: string | null
  handed_over_by?: string | null
  handed_over_by_name?: string | null
  total_items?: number
  handed_over_items_count?: number
  pending_items_count?: number
  items?: PaketItem[]
  overall_status: 'dititipkan' | 'sudah_diambil' | 'dibatalkan'
  created_at: string
  updated_at: string
}

export interface MaskedWargaSearchResult {
  id: string
  full_name: string
  house_number: string
}

export async function apiListPatrolTemplates(): Promise<PatrolTemplate[]> {
  const res = await authenticatedApiRequest(`${BASE}/security/patrol/templates`, {
    method: 'GET',
    headers: authHeaders(),
  })
  const json = await parseOrThrow<{ data?: PatrolTemplate[] } | PatrolTemplate[]>(res, 'Gagal memuat template patroli')
  if (Array.isArray(json)) return json
  return json?.data ?? []
}

export async function apiCreatePatrolTemplate(input: { name: string; location_label: string }): Promise<PatrolTemplate> {
  const res = await authenticatedApiRequest(`${BASE}/security/patrol/templates`, {
    method: 'POST',
    headers: authHeaders(true),
    body: JSON.stringify(input),
  })
  return parseOrThrow(res, 'Gagal membuat template patroli')
}

export async function apiUpdatePatrolTemplate(
  id: string,
  input: { name: string; location_label: string; is_active?: boolean },
): Promise<PatrolTemplate> {
  const res = await authenticatedApiRequest(`${BASE}/security/patrol/templates/${encodeURIComponent(id)}`, {
    method: 'PUT',
    headers: authHeaders(true),
    body: JSON.stringify(input),
  })
  return parseOrThrow(res, 'Gagal mengubah template patroli')
}

export async function apiDeletePatrolTemplate(id: string): Promise<void> {
  const res = await authenticatedApiRequest(`${BASE}/security/patrol/templates/${encodeURIComponent(id)}`, {
    method: 'DELETE',
    headers: authHeaders(),
  })
  if (!res.ok) {
    await parseOrThrow(res, 'Gagal menghapus template patroli')
  }
}

export async function apiListPatrolBundles(params: { page?: number; per_page?: number } = {}): Promise<PaginatedResult<PatrolBundle>> {
  const qs = new URLSearchParams()
  qs.set('page', String(params.page ?? 1))
  qs.set('per_page', String(params.per_page ?? 20))
  const res = await authenticatedApiRequest(`${BASE}/security/patrol/bundles?${qs.toString()}`, {
    method: 'GET',
    headers: authHeaders(),
  })
  return parseOrThrow(res, 'Gagal memuat riwayat patroli')
}

export async function apiGetPatrolBundle(id: string): Promise<PatrolBundle> {
  const res = await authenticatedApiRequest(`${BASE}/security/patrol/bundles/${encodeURIComponent(id)}`, {
    method: 'GET',
    headers: authHeaders(),
  })
  return parseOrThrow(res, 'Gagal memuat detail patroli')
}

export async function apiUploadPatrolPhoto(file: File): Promise<{ image_key: string }> {
  const formData = new FormData()
  formData.append('photo', file)
  const headers = authHeaders()
  delete (headers as Record<string, string>)['Content-Type']
  const res = await authenticatedApiRequest(`${BASE}/security/patrol/photos`, {
    method: 'POST',
    headers,
    body: formData,
  })
  return parseOrThrow(res, 'Gagal mengunggah foto patroli')
}

export async function apiCreatePatrolBundle(input: {
  notes?: string
  photos: { patrol_template_id: string; image_key: string; captured_at: string }[]
}): Promise<PatrolBundle> {
  const res = await authenticatedApiRequest(`${BASE}/security/patrol/bundles`, {
    method: 'POST',
    headers: authHeaders(true),
    body: JSON.stringify(input),
  })
  return parseOrThrow(res, 'Gagal mengirim laporan patroli')
}

export async function apiGetPatrolPhotoBlob(photoId: string): Promise<Blob> {
  const res = await authenticatedApiRequest(`${BASE}/security/patrol/photos/${encodeURIComponent(photoId)}`, {
    method: 'GET',
    headers: authHeaders(),
  })
  if (!res.ok) {
    await parseOrThrow(res, 'Gagal memuat foto patroli')
  }
  return res.blob()
}

export async function apiListPaketReports(params: { page?: number; per_page?: number } = {}): Promise<PaginatedResult<PaketReport>> {
  const qs = new URLSearchParams()
  qs.set('page', String(params.page ?? 1))
  qs.set('per_page', String(params.per_page ?? 20))
  const res = await authenticatedApiRequest(`${BASE}/security/paket/reports?${qs.toString()}`, {
    method: 'GET',
    headers: authHeaders(),
  })
  return parseOrThrow(res, 'Gagal memuat daftar paket')
}

export async function apiGetPaketReport(id: string): Promise<PaketReport> {
  const res = await authenticatedApiRequest(`${BASE}/security/paket/reports/${encodeURIComponent(id)}`, {
    method: 'GET',
    headers: authHeaders(),
  })
  return parseOrThrow(res, 'Gagal memuat detail paket')
}

export async function apiUploadPaketPhoto(file: File): Promise<{ image_key: string }> {
  const formData = new FormData()
  formData.append('photo', file)
  const headers = authHeaders()
  delete (headers as Record<string, string>)['Content-Type']
  const res = await authenticatedApiRequest(`${BASE}/security/paket/photos`, {
    method: 'POST',
    headers,
    body: formData,
  })
  return parseOrThrow(res, 'Gagal mengunggah foto paket')
}

export async function apiCreatePaketReport(input: {
  receiver_warga_id: string
  items: { description?: string; image_keys: string[] }[]
}): Promise<PaketReport> {
  const res = await authenticatedApiRequest(`${BASE}/security/paket/reports`, {
    method: 'POST',
    headers: authHeaders(true),
    body: JSON.stringify(input),
  })
  return parseOrThrow(res, 'Gagal mencatat penerimaan paket')
}

export async function apiUpdatePaketItemStatus(
  reportId: string,
  itemId: string,
  input: { status: string; proof_image_key?: string },
): Promise<PaketReport> {
  const res = await authenticatedApiRequest(
    `${BASE}/security/paket/reports/${encodeURIComponent(reportId)}/items/${encodeURIComponent(itemId)}/status`,
    {
      method: 'PATCH',
      headers: authHeaders(true),
      body: JSON.stringify(input),
    },
  )
  return parseOrThrow(res, 'Gagal memperbarui status paket')
}

export async function apiGetPaketPhotoBlob(photoId: string): Promise<Blob> {
  const res = await authenticatedApiRequest(`${BASE}/security/paket/photos/${encodeURIComponent(photoId)}`, {
    method: 'GET',
    headers: authHeaders(),
  })
  if (!res.ok) {
    await parseOrThrow(res, 'Gagal memuat foto paket')
  }
  return res.blob()
}

export async function apiSearchWargaMasked(q = '', limit = 20): Promise<{ data: MaskedWargaSearchResult[] }> {
  const qs = new URLSearchParams()
  if (q) qs.set('q', q)
  qs.set('limit', String(limit))
  const res = await authenticatedApiRequest(`${BASE}/security/warga/search?${qs.toString()}`, {
    method: 'GET',
    headers: authHeaders(),
  })
  return parseOrThrow(res, 'Gagal mencari warga')
}

export async function apiMarkSecurityReadReceipt(
  domain: 'patrol' | 'paket' | 'correction',
  itemIds?: string[],
): Promise<void> {
  const res = await authenticatedApiRequest(`${BASE}/security/read-receipts`, {
    method: 'POST',
    headers: authHeaders(true),
    body: JSON.stringify({ domain, item_ids: itemIds }),
  })
  if (!res.ok) {
    await parseOrThrow(res, 'Gagal menandai telah dibaca')
  }
}

// ── Export Report (Buku Tamu & Paket — XLSX / PDF) ───────────────────────────

export interface DownloadedReportFile {
  blob: Blob
  filename: string
}

async function fetchReportBlob(
  url: string,
  fallbackFilename: string,
  expectedFormat: 'pdf' | 'xlsx',
): Promise<DownloadedReportFile> {
  const res = await authenticatedApiRequest(url, {
    method: 'GET',
    headers: authHeaders(),
  })
  if (!res.ok) {
    let serverMsg: string | undefined
    let serverCode = 'export_error'
    try {
      const json = (await res.json()) as { error?: { code?: string; message?: string } }
      serverMsg = json?.error?.message
      if (json?.error?.code) serverCode = json.error.code
    } catch {
      // Non-JSON error body
    }
    const friendly =
      res.status === 400
        ? serverMsg || 'Filter atau parameter laporan tidak valid.'
        : res.status === 401
          ? 'Sesi Anda telah berakhir. Silakan login kembali.'
          : res.status === 403
            ? serverMsg || 'Anda tidak memiliki izin untuk mengekspor laporan ini.'
            : res.status >= 500
              ? 'Server gagal membuat file laporan. Silakan coba lagi.'
              : serverMsg || 'Gagal mengunduh laporan.'
    throw new ApiError(serverCode, friendly, undefined, res.status)
  }
  const contentType = (res.headers.get('Content-Type') || '').toLowerCase()
  const expectedMime =
    expectedFormat === 'pdf'
      ? 'application/pdf'
      : 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet'
  if (contentType && !contentType.includes(expectedMime) && !contentType.includes('application/octet-stream')) {
    throw new ApiError(
      'invalid_export_mime',
      `Format file laporan tidak sesuai (diterima ${contentType}).`,
      undefined,
      500,
    )
  }
  const filename = extractFilenameFromContentDisposition(
    res.headers.get('Content-Disposition'),
    fallbackFilename,
  )
  const blob = await res.blob()
  return { blob, filename }
}

export async function apiExportGuestBooks(
  format: 'xlsx' | 'pdf',
  params: {
    status?: string
    search?: string
    date_from?: string
    date_to?: string
  } = {},
): Promise<DownloadedReportFile> {
  const qs = new URLSearchParams()
  if (params.status) qs.set('status', params.status)
  if (params.search?.trim()) qs.set('search', params.search.trim())
  if (params.date_from) qs.set('date_from', params.date_from)
  if (params.date_to) qs.set('date_to', params.date_to)
  const query = qs.toString() ? `?${qs.toString()}` : ''
  const slug =
    params.date_from && params.date_to
      ? params.date_from === params.date_to
        ? params.date_from
        : `${params.date_from}_sd_${params.date_to}`
      : 'semua-periode'
  return fetchReportBlob(
    `${BASE}/security/guest-books/export/${format}${query}`,
    `Laporan-Buku-Tamu-${slug}.${format}`,
    format,
  )
}

export async function apiExportPaketReports(
  format: 'xlsx' | 'pdf',
  params: {
    status?: string
    search?: string
    date_from?: string
    date_to?: string
  } = {},
): Promise<DownloadedReportFile> {
  const qs = new URLSearchParams()
  if (params.status && params.status !== 'all') qs.set('status', params.status)
  if (params.search?.trim()) qs.set('search', params.search.trim())
  if (params.date_from) qs.set('date_from', params.date_from)
  if (params.date_to) qs.set('date_to', params.date_to)
  const query = qs.toString() ? `?${qs.toString()}` : ''
  const slug =
    params.date_from && params.date_to
      ? params.date_from === params.date_to
        ? params.date_from
        : `${params.date_from}_sd_${params.date_to}`
      : 'semua-periode'
  return fetchReportBlob(
    `${BASE}/security/paket/reports/export/${format}${query}`,
    `Laporan-Paket-${slug}.${format}`,
    format,
  )
}

// ── Guest Book Access & Attendance GPS Settings / Check-In / Check-Out ───────

export interface GuestBookAccessStatus {
  active_method: 'qr_code' | 'gps'
  can_access: boolean
  can_write: boolean
  is_on_duty: boolean
  access_mode: 'manager' | 'gps_officer' | 'denied'
  reason?: string
  message?: string
  active_session_id?: string | null
}

export interface AttendanceMethodConfig {
  rt_id: string
  active_method: 'qr_code' | 'gps'
  max_gps_accuracy_meters: number
  updated_at?: string
}

export interface SecurityGpsLocation {
  id: string
  rt_id: string
  name: string
  latitude: number
  longitude: number
  radius_meters: number
  is_active: boolean
  created_at?: string
  updated_at?: string
}

export interface AttendanceOccurrence {
  schedule_id: string
  shift_config_id: string
  shift_date: string
  date_label: string
  date_label_id: string
  shift_name: string
  start_time: string
  end_time: string
  crosses_midnight: boolean
  status: string
  status_label: string
  checked_in_at?: string | null
  checked_out_at?: string | null
  can_check_in: boolean
  can_check_out: boolean
  attendance_id?: string | null
}

export interface OfficerAttendanceOverview {
  server_time: string
  timezone: string
  current_schedule?: SecuritySchedule | null
  current_record?: AttendanceRecord | null
  upcoming_shifts?: SecuritySchedule[]
  recent_history?: AttendanceRecord[]
  occurrences?: AttendanceOccurrence[]
}

export interface GpsAttendancePayload {
  action: 'check_in' | 'check_out' | 'auto'
  latitude: number
  longitude: number
  accuracy_meters: number
  captured_at: string
  shift_config_id?: string
  is_mock_location?: boolean
}

export interface GpsAttendanceResult {
  success: boolean
  attendance_method: string
  action: 'check_in' | 'check_out'
  distance_meters: number
  location_id: string
  location_name: string
  attendance_status: string
  record: AttendanceRecord
  server_time: string
  message: string
}

export async function apiGetGuestBookAccess(): Promise<GuestBookAccessStatus> {
  const res = await authenticatedApiRequest(`${BASE}/security/guest-books/access`, {
    method: 'GET',
    headers: authHeaders(),
  })
  return parseOrThrow(res, 'Gagal memeriksa akses Buku Tamu')
}

export async function apiGetAttendanceSettings(): Promise<AttendanceMethodConfig> {
  const res = await authenticatedApiRequest(`${BASE}/security/settings`, {
    method: 'GET',
    headers: authHeaders(),
  })
  return parseOrThrow(res, 'Gagal memuat pengaturan metode absensi')
}

export async function apiSwitchAttendanceMethod(
  active_method: 'qr_code' | 'gps',
): Promise<AttendanceMethodConfig> {
  const res = await authenticatedApiRequest(`${BASE}/security/settings/method`, {
    method: 'PATCH',
    headers: authHeaders(true),
    body: JSON.stringify({ active_method }),
  })
  return parseOrThrow(res, 'Gagal mengubah metode absensi')
}

export async function apiUpdateGpsAccuracy(
  max_gps_accuracy_meters: number,
): Promise<AttendanceMethodConfig> {
  const res = await authenticatedApiRequest(`${BASE}/security/settings/gps-accuracy`, {
    method: 'PATCH',
    headers: authHeaders(true),
    body: JSON.stringify({ max_gps_accuracy_meters }),
  })
  return parseOrThrow(res, 'Gagal mengubah batas akurasi GPS')
}

export async function apiListGpsLocations(activeOnly = false): Promise<SecurityGpsLocation[]> {
  const query = activeOnly ? '?active_only=true' : ''
  const res = await authenticatedApiRequest(`${BASE}/security/gps-locations${query}`, {
    method: 'GET',
    headers: authHeaders(),
  })
  const data = await parseOrThrow<{ data?: SecurityGpsLocation[] } | SecurityGpsLocation[]>(
    res,
    'Gagal memuat daftar lokasi GPS',
  )
  return Array.isArray(data) ? data : (data.data ?? [])
}

export async function apiCreateGpsLocation(input: {
  name: string
  latitude: number
  longitude: number
  radius_meters: number
}): Promise<SecurityGpsLocation> {
  const res = await authenticatedApiRequest(`${BASE}/security/gps-locations`, {
    method: 'POST',
    headers: authHeaders(true),
    body: JSON.stringify(input),
  })
  return parseOrThrow(res, 'Gagal menambahkan lokasi GPS')
}

export async function apiUpdateGpsLocation(
  id: string,
  input: {
    name?: string
    latitude?: number
    longitude?: number
    radius_meters?: number
    is_active?: boolean
  },
): Promise<SecurityGpsLocation> {
  const res = await authenticatedApiRequest(
    `${BASE}/security/gps-locations/${encodeURIComponent(id)}`,
    {
      method: 'PATCH',
      headers: authHeaders(true),
      body: JSON.stringify(input),
    },
  )
  return parseOrThrow(res, 'Gagal memperbarui lokasi GPS')
}

export async function apiDeleteGpsLocation(id: string): Promise<void> {
  const res = await authenticatedApiRequest(
    `${BASE}/security/gps-locations/${encodeURIComponent(id)}`,
    {
      method: 'DELETE',
      headers: authHeaders(),
    },
  )
  if (!res.ok) {
    await parseOrThrow(res, 'Gagal menghapus lokasi GPS')
  }
}

export async function apiGetMyAttendanceOverview(): Promise<OfficerAttendanceOverview> {
  const res = await authenticatedApiRequest(`${BASE}/security/attendance/me`, {
    method: 'GET',
    headers: authHeaders(),
  })
  return parseOrThrow(res, 'Gagal memuat ringkasan absensi')
}

export async function apiSubmitGpsAttendance(
  payload: GpsAttendancePayload,
  idempotencyKey?: string,
): Promise<GpsAttendanceResult> {
  const headers: Record<string, string> = {
    ...(authHeaders(true) as Record<string, string>),
  }
  if (idempotencyKey) {
    headers['Idempotency-Key'] = idempotencyKey
  }
  const res = await authenticatedApiRequest(`${BASE}/security/attendance/gps`, {
    method: 'POST',
    headers,
    body: JSON.stringify(payload),
  })
  return parseOrThrow(res, 'Gagal mengirim absensi GPS')
}
