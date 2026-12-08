export interface ApiAuthResponse {
  access_token: string
  refresh_token: string
  token_type: string
  expires_in: number
  user: ApiUser
}

export interface ApiUser {
  id: string
  full_name: string
  email: string
  phone?: string | null
  system_role?: string
  role: string
  jabatan?: string | null
  effective_permissions?: string[]
  avatar_path?: string | null
  avatar_thumb_path?: string | null
  rt: { id: string; name: string } | null
  rt_id?: string
  rt_name?: string
  rt_rw?: number
  rt_rt?: string
  rw_id?: string
  rw_name?: string
  rw_number?: number
  rw_memberships?: Array<{
    rw_id: string
    rw_name: string
    rw_number?: number
    jabatan: string
    source?: string
    permissions?: string[]
  }>
}

export interface ApiRefreshResponse {
  access_token: string
  refresh_token: string
}

export interface ApiRW {
  id: string
  rw_number: number
  name: string
  address: string | null
  head_name: string | null
  is_active: boolean
  rt_count?: number
  active_rt_count?: number
  created_at: string
  updated_at: string
}

export interface ApiRWPaginated {
  data: ApiRW[]
  pagination: {
    page: number
    page_size: number
    total: number
    total_pages: number
  }
}

export interface ApiRT {
  id: string
  name: string
  rw_id?: string | null
  rw_name?: string | null
  rw: number
  rt: string
  address: string | null
  head_name: string | null
  is_active: boolean
  created_at: string
  updated_at: string
}

export interface ApiRTPaginated {
  data: ApiRT[]
  pagination: {
    page: number
    page_size: number
    total: number
    total_pages: number
  }
}

export interface ApiError {
  code: string
  message: string
  details?: unknown
}

export interface SessionPair {
  accessToken: string
  refreshToken: string
}

const BASE = '/api/v1'
const SESSION_KEY = 'social-finance-session'
const TIMEOUT_MS = 10_000

async function json<T>(res: Response): Promise<T | null> {
  const text = await res.text()
  if (!text) return null
  return JSON.parse(text) as T
}

export function persistSessionPair(pair: SessionPair): void {
  try {
    sessionStorage.setItem(SESSION_KEY, JSON.stringify(pair))
  } catch {
    /* storage full - silent */
  }
}

export function clearSessionPair(): void {
  sessionStorage.removeItem(SESSION_KEY)
}

export function getSessionPair(): SessionPair | null {
  try {
    const raw = sessionStorage.getItem(SESSION_KEY)
    if (!raw) return null
    const p = JSON.parse(raw)
    if (!p || typeof p.accessToken !== 'string' || typeof p.refreshToken !== 'string') {
      clearSessionPair()
      return null
    }
    return p as SessionPair
  } catch {
    clearSessionPair()
    return null
  }
}

let _getToken: () => string | undefined = () => undefined
let _getRefreshToken: () => string | undefined = () => undefined
let _setToken: (pair: SessionPair) => void = () => {}
let _clearToken: () => void = () => {}

export function setTokenManager(
  getToken: () => string | undefined,
  getRefreshToken: () => string | undefined,
  setToken: (pair: SessionPair) => void,
  clearToken: () => void,
): void {
  _getToken = getToken
  _getRefreshToken = getRefreshToken
  _setToken = setToken
  _clearToken = clearToken
}

let refreshPromise: Promise<void> | null = null

export async function apiLogin(identifier: string, password: string): Promise<ApiAuthResponse> {
  const trimmed = identifier.trim()
  const payload: Record<string, string> = trimmed.includes('@')
    ? { email: trimmed, password }
    : { phone: trimmed, password }

  const res = await fetch(BASE + '/auth/login', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiAuthResponse>(res)
  if (!res.ok || !data) {
    const body = await json<ApiError>(res).catch(() => null)
    throw new ApiError(body?.code ?? 'unexpected', body?.message ?? 'Login failed')
  }
  return data
}

export interface ApiResetPasswordWithCodeBody {
  identifier: string
  code: string
  new_password: string
  confirm_password: string
}

export async function apiResetPasswordWithCode(body: ApiResetPasswordWithCodeBody): Promise<{ status: string; message: string }> {
  const res = await fetch(BASE + '/auth/reset-password-with-code', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const raw = await res.text()
  let parsed: any = null
  try {
    parsed = raw ? JSON.parse(raw) : null
  } catch {
    /* ignore */
  }

  if (!res.ok || !parsed) {
    const errObj = parsed?.error || parsed
    throw new ApiError(errObj?.code ?? 'unexpected', errObj?.message ?? 'Gagal mengatur ulang kata sandi')
  }
  return parsed
}

export interface ApiGenerateResetCodeResponse {
  code: string
  expires_at: string
  resident_id: string
  resident_name: string
  identifier: string
}

export async function apiGenerateResidentResetCode(token: string, residentId: string): Promise<ApiGenerateResetCodeResponse> {
  const res = await fetch(BASE + `/residents/${residentId}/reset-password-code`, {
    method: 'POST',
    headers: {
      Authorization: `Bearer ${token}`,
      'Content-Type': 'application/json',
    },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const raw = await res.text()
  let parsed: any = null
  try {
    parsed = raw ? JSON.parse(raw) : null
  } catch {
    /* ignore */
  }

  if (!res.ok || !parsed) {
    const errObj = parsed?.error || parsed
    throw new ApiError(errObj?.code ?? 'unexpected', errObj?.message ?? 'Gagal membuat kode reset kata sandi')
  }
  return parsed
}

export interface ApiUpdateProfileBody {
  full_name: string
  phone?: string
  email?: string
}

export async function apiUpdateProfile(accessToken: string, body: ApiUpdateProfileBody): Promise<ApiUser> {
  const res = await fetch(BASE + '/auth/profile', {
    method: 'PUT',
    headers: {
      Authorization: `Bearer ${accessToken}`,
      'Content-Type': 'application/json',
    },
    body: JSON.stringify(body),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiUser>(res)
  if (!res.ok || !data) {
    const errBody = await json<ApiError>(res).catch(() => null)
    throw new ApiError(errBody?.code ?? 'unexpected', errBody?.message ?? 'Gagal memperbarui profil')
  }
  return data
}

export interface ApiChangePasswordBody {
  current_password: string
  new_password: string
}

export async function apiChangePassword(accessToken: string, body: ApiChangePasswordBody): Promise<void> {
  const res = await fetch(BASE + '/auth/password', {
    method: 'PUT',
    headers: {
      Authorization: `Bearer ${accessToken}`,
      'Content-Type': 'application/json',
    },
    body: JSON.stringify(body),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  if (!res.ok) {
    const errBody = await json<ApiError>(res).catch(() => null)
    throw new ApiError(errBody?.code ?? 'unexpected', errBody?.message ?? 'Gagal mengubah kata sandi')
  }
}

export async function apiLogout(accessToken: string, refreshToken?: string): Promise<void> {
  const hasRefresh = typeof refreshToken === 'string' && refreshToken.trim().length > 0
  const res = await fetch(BASE + '/auth/logout', {
    method: 'POST',
    headers: {
      Authorization: `Bearer ${accessToken}`,
      ...(hasRefresh ? { 'Content-Type': 'application/json' } : {}),
    },
    ...(hasRefresh ? { body: JSON.stringify({ refresh_token: refreshToken!.trim() }) } : {}),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  if (!res.ok && res.status !== 204) {
    const body = await json<ApiError>(res).catch(() => null)
    throw new ApiError(body?.code ?? 'unexpected', body?.message ?? 'Logout failed')
  }
}

export async function apiRefresh(refreshToken: string): Promise<SessionPair> {
  if (!refreshToken || refreshToken.length === 0) {
    throw new ApiError('no_refresh_token', 'No refresh token')
  }
  const res = await fetch(BASE + '/auth/refresh', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ refresh_token: refreshToken }),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const body = await json<ApiRefreshResponse>(res).catch(() => null)
  if (!res.ok || !body) {
    const errBody = await json<ApiError>(res).catch(() => null)
    if (errBody) throw new ApiError(errBody.code, errBody.message)
    throw new ApiError('unexpected', 'Refresh response malformed')
  }
  return { accessToken: body.access_token, refreshToken: body.refresh_token }
}

async function performRefresh(): Promise<void> {
  const currentRt = _getRefreshToken()
  if (!currentRt || currentRt.length === 0) {
    _clearToken()
    return
  }
  try {
    const pair = await apiRefresh(currentRt)
    _setToken(pair)
  } catch (err) {
    _clearToken()
    throw err
  }
}

export async function authenticatedApiRequest(
  url: string,
  opts: RequestInit,
): Promise<Response> {
  const method = (opts.method || 'GET').toUpperCase()
  const isGet = method === 'GET'
  const activeRT = typeof sessionStorage !== 'undefined' ? sessionStorage.getItem('sf_active_rt_id') : null
  const headers: Record<string, string> = {
    ...(opts.headers as Record<string, string> || {}),
    ...(isGet ? { 'Cache-Control': 'no-store', Pragma: 'no-cache', Expires: '0' } : {}),
    ...(activeRT && !(opts.headers as Record<string, string>)?.['X-RT-ID'] ? { 'X-RT-ID': activeRT } : {}),
  }
  const fetchOpts: RequestInit = {
    ...opts,
    ...(isGet ? { cache: 'no-store' } : {}),
    headers,
  }
  let currentRes = await fetch(url, fetchOpts)
  let attempts = 0

  while (currentRes.status === 401 && attempts < 1) {
    attempts++

    await json<ApiError>(currentRes).catch(() => null)

    if (!refreshPromise) {
      refreshPromise = performRefresh()
    }

    try {
      await refreshPromise
    } catch {
      throw new ApiError('auth_expired', 'Session expired')
    } finally {
      refreshPromise = null
    }

    const token = _getToken()
    if (!token) {
      throw new ApiError('auth_expired', 'Session expired')
    }
    const retryHeaders: Record<string, string> = {
      ...headers,
    }
    retryHeaders['Authorization'] = `Bearer ${token}`
    const retryOpts: RequestInit = { ...fetchOpts, headers: retryHeaders as HeadersInit }
    currentRes = await fetch(url, retryOpts)
  }

  if (!currentRes.ok) {
    const raw = await currentRes.text()
    let body: unknown = null
    try { body = JSON.parse(raw) } catch { /* ignore */ }
    // Support both nested { error: { code, message } } and top-level { code, message } formats
    const nested = body && typeof body === 'object' ? (body as { error?: { code?: string; message?: string } }).error : undefined
    const apiErr = nested ?? (body && typeof body === 'object' ? body as { code?: string; message?: string } : null)
    if (currentRes.status >= 400 && apiErr?.code) {
      throw new ApiError(apiErr.code, apiErr.message ?? 'Unexpected response', undefined, currentRes.status)
    }
    throw new ApiError('unexpected', 'Unexpected response', undefined, currentRes.status)
  }

  return currentRes
}

export async function apiMe(token: string): Promise<ApiUser> {
  const res = await authenticatedApiRequest(BASE + '/auth/me', {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiUser>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function apiListRTs(
  token: string,
  params: { page?: number; page_size?: number; is_active?: boolean; search?: string; rw_id?: string },
): Promise<ApiRTPaginated> {
  const q = new URLSearchParams()
  if (params.page != null) q.set('page', String(params.page))
  if (params.page_size != null) q.set('page_size', String(params.page_size))
  if (params.search != null) q.set('search', params.search)
  if (params.rw_id != null && params.rw_id !== '') q.set('rw_id', params.rw_id)
  if (!('is_active' in params)) q.set('is_active', 'all')
  else if (params.is_active) q.set('is_active', 'true')
  else q.set('is_active', 'false')
  const res = await authenticatedApiRequest(BASE + '/rts?' + q.toString(), {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiRTPaginated>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export interface ApiCreateRWBody {
  rw_number: number | string
  name?: string
  address?: string | null
  head_name?: string | null
}

export interface ApiUpdateRWBody {
  rw_number?: number | string
  name?: string
  address?: string | null
  head_name?: string | null
  is_active?: boolean
}

export async function apiListRWs(
  token: string,
  params?: { page?: number; page_size?: number; is_active?: boolean; search?: string },
): Promise<ApiRWPaginated> {
  const q = new URLSearchParams()
  if (params?.page != null) q.set('page', String(params.page))
  if (params?.page_size != null) q.set('page_size', String(params.page_size))
  if (params?.search != null) q.set('search', params.search)
  if (!params || !('is_active' in params) || params.is_active === undefined) q.set('is_active', 'all')
  else if (params.is_active) q.set('is_active', 'true')
  else q.set('is_active', 'false')
  const res = await authenticatedApiRequest(BASE + '/rws?' + q.toString(), {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiRWPaginated>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function apiGetRW(token: string, id: string): Promise<ApiRW> {
  const res = await authenticatedApiRequest(BASE + '/rws/' + id, {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiRW>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function apiCreateRW(token: string, body: ApiCreateRWBody): Promise<ApiRW> {
  const res = await authenticatedApiRequest(BASE + '/rws', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
    body: JSON.stringify(body),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiRW>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function apiUpdateRW(token: string, id: string, body: ApiUpdateRWBody): Promise<ApiRW> {
  const res = await authenticatedApiRequest(BASE + '/rws/' + id, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
    body: JSON.stringify(body),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiRW>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function apiDeactivateRW(token: string, id: string): Promise<void> {
  const res = await authenticatedApiRequest(BASE + '/rws/' + id + '/deactivate', {
    method: 'PATCH',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  if (res.status !== 204 && !res.ok) {
    const body = await json<ApiError>(res).catch(() => null)
    if (body?.code) throw new ApiError(body.code, body.message)
    throw new ApiError('unexpected', 'Unexpected response')
  }
}

export interface ApiRTMembership {
  membership_id: string
  user_id: string
  full_name: string
  email?: string | null
  phone?: string | null
  role: string
  jabatan?: string | null
  is_active: boolean
}

export async function apiListRTMemberships(token: string, rtId: string): Promise<ApiRTMembership[]> {
  const res = await authenticatedApiRequest(BASE + `/rts/${encodeURIComponent(rtId)}/memberships`, { method: 'GET', headers: { Authorization: `Bearer ${token}` } })
  const body = await json<{ data: ApiRTMembership[] }>(res)
  if (!body || !Array.isArray(body.data)) throw new ApiError('unexpected', 'Response data missing')
  return body.data
}

export async function apiSetRTJabatan(token: string, rtId: string, userId: string, jabatan: string): Promise<ApiRTMembership> {
  const res = await authenticatedApiRequest(BASE + `/rts/${encodeURIComponent(rtId)}/memberships/${encodeURIComponent(userId)}/jabatan`, {
    method: 'PUT', headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` }, body: JSON.stringify({ jabatan }),
  })
  const body = await json<ApiRTMembership>(res)
  if (!body) throw new ApiError('unexpected', 'Response data missing')
  return body
}

export async function apiRemoveRTJabatan(token: string, rtId: string, userId: string): Promise<void> {
  await authenticatedApiRequest(BASE + `/rts/${encodeURIComponent(rtId)}/memberships/${encodeURIComponent(userId)}/jabatan`, {
    method: 'DELETE', headers: { Authorization: `Bearer ${token}` },
  })
}

export interface ApiRWMembership {
  membership_id: string
  user_id: string
  full_name: string
  email?: string | null
  phone?: string | null
  role: string
  jabatan?: string | null
  rt_id?: string | null
  rt_name?: string | null
  is_active: boolean
}

export async function apiListRWMemberships(token: string, rwId: string): Promise<ApiRWMembership[]> {
  const res = await authenticatedApiRequest(BASE + `/rws/${encodeURIComponent(rwId)}/memberships`, { method: 'GET', headers: { Authorization: `Bearer ${token}` } })
  const body = await json<{ data: ApiRWMembership[] }>(res)
  if (!body || !Array.isArray(body.data)) throw new ApiError('unexpected', 'Response data missing')
  return body.data
}

export async function apiSetRWJabatan(token: string, rwId: string, userId: string, rtId: string, jabatan: string): Promise<ApiRWMembership> {
  const res = await authenticatedApiRequest(BASE + `/rws/${encodeURIComponent(rwId)}/memberships/${encodeURIComponent(userId)}/jabatan`, {
    method: 'PUT', headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` }, body: JSON.stringify({ jabatan, rt_id: rtId }),
  })
  const body = await json<ApiRWMembership>(res)
  if (!body) throw new ApiError('unexpected', 'Response data missing')
  return body
}

export async function apiRemoveRWJabatan(token: string, rwId: string, userId: string): Promise<void> {
  await authenticatedApiRequest(BASE + `/rws/${encodeURIComponent(rwId)}/memberships/${encodeURIComponent(userId)}/jabatan`, {
    method: 'DELETE', headers: { Authorization: `Bearer ${token}` },
  })
}

export async function apiGetRT(token: string, id: string): Promise<ApiRT> {
  const res = await authenticatedApiRequest(BASE + '/rts/' + id, {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiRT>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export interface ApiCreateRTBody {
  name: string
  rw_id?: string | null
  rw: number
  rt: string
  address?: string | null
  head_name?: string | null
}

export interface ApiUpdateRTBody {
  name?: string
  rw_id?: string | null
  rw?: number
  rt?: string
  address?: string | null
  head_name?: string | null
  is_active?: boolean
}

export async function apiCreateRT(token: string, body: ApiCreateRTBody): Promise<ApiRT | void> {
  const res = await authenticatedApiRequest(BASE + '/rts', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
    body: JSON.stringify(body),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  if (res.status === 204) return
  const data = await json<ApiRT>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function apiUpdateRT(token: string, id: string, body: ApiUpdateRTBody): Promise<ApiRT> {
  const res = await authenticatedApiRequest(BASE + '/rts/' + id, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
    body: JSON.stringify(body),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiRT>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function apiDeactivateRT(token: string, id: string): Promise<void> {
  const res = await authenticatedApiRequest(BASE + '/rts/' + id + '/deactivate', {
    method: 'PATCH',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  if (res.status !== 204 && !res.ok) {
    const body = await json<ApiError>(res).catch(() => null)
    if (body?.code) throw new ApiError(body.code, body.message)
    throw new ApiError('unexpected', 'Unexpected response')
  }
}

export async function apiReactivateRT(token: string, id: string): Promise<ApiRT> {
  return apiUpdateRT(token, id, { is_active: true })
}

export class ApiError extends Error {
  code: string
  details?: unknown
  status?: number

  constructor(code: string, message: string, details?: unknown, status?: number) {
    super(message)
    this.name = 'ApiError'
    this.code = code
    this.details = details
    this.status = status
  }
}

// ── Household ────────────────────────────────────────────────────────────────

export interface ApiHousehold {
  id: string
  rt_id: string
  house_number: string | null
  head_name: string
  nik?: string | null
  phone: string | null
  email?: string | null
  address: string | null
  occupancy_status: 'OWNER' | 'TENANT' | null
  is_active: boolean
  head_resident?: ApiResident | null
  start_date?: string | null
  end_date?: string | null
  move_in_date?: string | null
  move_out_date?: string | null
  created_at: string
  updated_at: string
}

export interface ApiPaginated<T> {
  data: T[]
  pagination: {
    page: number
    page_size: number
    total: number
    total_pages: number
  }
}

export interface ApiCreateHouseholdBody {
  house_number: string
  head_name: string
  nik: string
  phone: string
  email: string
  occupancy_status: 'OWNER' | 'TENANT'
  address?: string | null
  start_date?: string
  end_date?: string
  move_in_date?: string
  move_out_date?: string | null
  rt_id?: string
  is_active?: boolean
  password?: string
}

export interface ApiUpdateHouseholdBody {
  house_number?: string
  head_name?: string
  nik?: string
  phone?: string
  email?: string
  address?: string | null
  occupancy_status?: 'OWNER' | 'TENANT'
  start_date?: string
  end_date?: string | null
  move_in_date?: string
  move_out_date?: string | null
  is_active?: boolean
  password?: string
}

export interface ApiMoveHouseholdBody {
  house_number: string
  start_date: string
  address?: string | null
  occupancy_status?: 'OWNER' | 'TENANT'
}

export interface ApiListHouseholdsParams {
  page?: number
  page_size?: number
  is_active?: boolean
  search?: string
}

export async function listHouseholds(token: string, params: ApiListHouseholdsParams): Promise<ApiPaginated<ApiHousehold>> {
  const q = new URLSearchParams()
  if (params.page != null) q.set('page', String(params.page))
  if (params.page_size != null) q.set('page_size', String(params.page_size))
  if (params.is_active != null) q.set('is_active', String(params.is_active))
  if (params.search != null) q.set('search', params.search)
  const res = await authenticatedApiRequest(BASE + '/households?' + q.toString(), {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiPaginated<ApiHousehold>>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function getHousehold(token: string, id: string): Promise<ApiHousehold> {
  const res = await authenticatedApiRequest(BASE + '/households/' + id, {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiHousehold>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function createHousehold(token: string, body: ApiCreateHouseholdBody): Promise<ApiHousehold | void> {
  const res = await authenticatedApiRequest(BASE + '/households', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
    body: JSON.stringify(body),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  if (res.status === 204) return
  const data = await json<ApiHousehold>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function updateHousehold(token: string, id: string, body: ApiUpdateHouseholdBody): Promise<ApiHousehold> {
  const res = await authenticatedApiRequest(BASE + '/households/' + id, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
    body: JSON.stringify(body),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiHousehold>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  notifyIuranDataUpdated()
  return data
}

export async function deactivateHousehold(token: string, id: string): Promise<void> {
  const res = await authenticatedApiRequest(BASE + '/households/' + id, {
    method: 'DELETE',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  if (res.status !== 204 && !res.ok) {
    const body = await json<ApiError>(res).catch(() => null)
    if (body?.code) throw new ApiError(body.code, body.message)
    throw new ApiError('unexpected', 'Unexpected response')
  }
}

export async function moveHousehold(token: string, id: string, body: ApiMoveHouseholdBody): Promise<ApiHousehold> {
  const res = await authenticatedApiRequest(BASE + '/households/' + id + '/move', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
    body: JSON.stringify(body),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiHousehold>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

// ── Resident ─────────────────────────────────────────────────────────────────

export interface ApiResident {
  id: string
  rt_id: string
  household_id: string | null
  full_name: string
  nik?: string | null
  phone: string | null
  email?: string | null
  is_active: boolean
  created_at: string
  updated_at: string
  rt_number?: string | null
  rw?: number | null
  rt_name?: string | null
  start_date?: string | null
  end_date?: string | null
  jabatan?: string | null
  occupancy_status?: 'OWNER' | 'TENANT' | null
  house_number?: string | null
  avatar_path?: string | null
  avatar_thumb_path?: string | null
}

export interface ApiCreateResidentBody {
  household_id?: string
  rt_id?: string
  full_name: string
  nik: string
  phone?: string | null
  email?: string | null
  start_date?: string
  end_date?: string
  password?: string
}

export interface ApiUpdateResidentBody {
  full_name?: string
  nik?: string
  phone?: string | null
  email?: string | null
  start_date?: string
  end_date?: string | null
  is_active?: boolean
  password?: string
}

export interface ApiMoveResidentBody {
  destination_household_id: string
  start_date: string
}

export interface ApiListResidentsParams {
  page?: number
  page_size?: number
  is_active?: boolean
  search?: string
  household_id?: string
  rt_id?: string
  signal?: AbortSignal
}

// Upload (or replace) a resident's profile photo.
// Requires the resident.profile_photo.manage permission (ketua only for now).
export async function apiUploadResidentPhoto(
  token: string,
  residentId: string,
  file: File,
): Promise<{ status: string; avatar_path: string; avatar_thumb_path?: string; key: string }> {
  const formData = new FormData()
  formData.append('file', file)
  const res = await authenticatedApiRequest(BASE + `/residents/${residentId}/photo`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${token}` },
    body: formData,
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(30_000) } : {}),
  })
  const data = await json<{ status: string; avatar_path: string; avatar_thumb_path?: string; key: string }>(res)
  if (!res.ok || !data) throw new ApiError('unexpected', 'Failed to upload resident photo')
  apiInvalidateCommunityImageSignCache()
  return data
}

// Clear a resident's profile photo. Requires the resident.profile_photo.manage permission.
export async function apiDeleteResidentPhoto(
  token: string,
  residentId: string,
): Promise<{ status: string }> {
  const res = await authenticatedApiRequest(BASE + `/residents/${residentId}/photo`, {
    method: 'DELETE',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(10_000) } : {}),
  })
  const data = await json<{ status: string }>(res)
  if (!res.ok || !data) throw new ApiError('unexpected', 'Failed to delete resident photo')
  apiInvalidateCommunityImageSignCache()
  return data
}

export async function listResidents(token: string, params: ApiListResidentsParams): Promise<ApiPaginated<ApiResident>> {
  const q = new URLSearchParams()
  if (params.page != null) q.set('page', String(params.page))
  if (params.page_size != null) q.set('page_size', String(params.page_size))
  if (params.is_active != null) q.set('is_active', String(params.is_active))
  if (params.search != null) q.set('search', params.search)
  if (params.household_id != null) q.set('household_id', params.household_id)
  if (params.rt_id != null) q.set('rt_id', params.rt_id)
  const res = await authenticatedApiRequest(BASE + '/residents?' + q.toString(), {
    method: 'GET',
    headers: {
      Authorization: `Bearer ${token}`,
      ...(params.rt_id ? { 'X-RT-ID': params.rt_id } : {}),
    },
    signal: params.signal ?? (typeof AbortSignal !== 'undefined' ? AbortSignal.timeout(TIMEOUT_MS) : undefined),
  })
  const data = await json<ApiPaginated<ApiResident>>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function getResident(token: string, id: string, rtId?: string): Promise<ApiResident> {
  const q = rtId ? `?rt_id=${encodeURIComponent(rtId)}` : ''
  const res = await authenticatedApiRequest(BASE + '/residents/' + id + q, {
    method: 'GET',
    headers: {
      Authorization: `Bearer ${token}`,
      ...(rtId ? { 'X-RT-ID': rtId } : {}),
    },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiResident>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function createResident(token: string, body: ApiCreateResidentBody): Promise<ApiResident | void> {
  const res = await authenticatedApiRequest(BASE + '/residents', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${token}`,
      ...(body.rt_id ? { 'X-RT-ID': body.rt_id } : {}),
    },
    body: JSON.stringify(body),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  if (res.status === 204) return
  const data = await json<ApiResident>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function updateResident(token: string, id: string, body: ApiUpdateResidentBody): Promise<ApiResident> {
  const res = await authenticatedApiRequest(BASE + '/residents/' + id, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
    body: JSON.stringify(body),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiResident>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function deactivateResident(token: string, id: string): Promise<void> {
  const res = await authenticatedApiRequest(BASE + '/residents/' + id, {
    method: 'DELETE',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  if (res.status !== 204 && !res.ok) {
    const body = await json<ApiError>(res).catch(() => null)
    if (body?.code) throw new ApiError(body.code, body.message)
    throw new ApiError('unexpected', 'Unexpected response')
  }
}

export async function moveResident(token: string, id: string, body: ApiMoveResidentBody): Promise<ApiResident> {
  const res = await authenticatedApiRequest(BASE + '/residents/' + id + '/move', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
    body: JSON.stringify(body),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiResident>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

// ── Special Resident (Petugas Khusus) ────────────────────────────────────────

export interface ApiSpecialResidentCreateBody {
  rt_id: string
  jabatan: 'keamanan' | 'operasional' | 'kebersihan' | 'anggota_rw'
  full_name: string
  nik: string
  phone: string
  email: string
  password?: string
  is_active?: boolean
}

export interface ApiSpecialResidentUpdateBody {
  full_name?: string
  nik?: string
  phone?: string
  email?: string
  jabatan?: 'keamanan' | 'operasional' | 'kebersihan' | 'anggota_rw'
  is_active?: boolean
  password?: string
}

export async function createSpecialResident(
  token: string,
  body: ApiSpecialResidentCreateBody,
): Promise<ApiResident | void> {
  const res = await authenticatedApiRequest(BASE + '/residents/special', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${token}`,
      ...(body.rt_id ? { 'X-RT-ID': body.rt_id } : {}),
    },
    body: JSON.stringify(body),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  if (res.status === 204) return
  const data = await json<ApiResident>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function updateSpecialResident(
  token: string,
  id: string,
  body: ApiSpecialResidentUpdateBody,
): Promise<ApiResident> {
  const res = await authenticatedApiRequest(BASE + '/residents/special/' + id, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
    body: JSON.stringify(body),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiResident>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

// ── Finance (Dues) ────────────────────────────────────────────────────────

export interface ApiDue {
  id: string
  rt_id: string
  rt_code?: string
  name: string
  amount: string
  period_type: 'monthly' | 'yearly' | 'one_time'
  payment_rule?: 'full' | 'partial'
  is_voluntary?: boolean
  due_type?: 'regular' | 'voluntary' | 'multi_month'
  year?: number | null
  is_active: boolean
  valid_until?: string | null
  periods?: string[]
  created_at: string
  updated_at: string
}

export interface ApiCreateDueBody {
  name: string
  amount: string
  period_type: 'monthly' | 'yearly' | 'one_time'
  payment_rule?: 'full' | 'partial'
  is_voluntary?: boolean
  due_type?: 'regular' | 'voluntary' | 'multi_month'
  year?: number
  due_date?: string
  valid_until?: string
}

export async function apiListDues(
  token: string,
  params?: { is_active?: boolean },
): Promise<ApiDue[]> {
  const q = new URLSearchParams()
  if (params?.is_active != null) q.set('is_active', String(params.is_active))
  const res = await authenticatedApiRequest(BASE + '/dues?' + q.toString(), {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiDue[]>(res)
  if (!Array.isArray(data)) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function apiCreateDue(
  token: string,
  body: ApiCreateDueBody,
  idempotencyKey?: string,
): Promise<ApiDue> {
  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
    Authorization: `Bearer ${token}`,
  }
  if (idempotencyKey) {
    headers['Idempotency-Key'] = idempotencyKey
  }
  const res = await authenticatedApiRequest(BASE + '/dues', {
    method: 'POST',
    headers,
    body: JSON.stringify(body),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiDue>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export interface ApiUpdateDueBody {
  name?: string
  amount?: string
  period_type?: 'monthly' | 'yearly' | 'one_time'
  payment_rule?: 'full' | 'partial'
  is_voluntary?: boolean
  is_active?: boolean
  valid_until?: string
}

export async function apiUpdateDue(
  token: string,
  id: string,
  body: ApiUpdateDueBody,
): Promise<ApiDue> {
  const res = await authenticatedApiRequest(BASE + `/dues/${id}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
    body: JSON.stringify(body),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiDue>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function apiDeactivateDue(
  token: string,
  id: string,
): Promise<void> {
  const res = await authenticatedApiRequest(BASE + `/dues/${id}/deactivate`, {
    method: 'DELETE',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  if (!res.ok && res.status !== 204) {
    const bodyErr = await json<ApiError>(res).catch(() => null)
    throw new ApiError(bodyErr?.code ?? 'unexpected', bodyErr?.message ?? 'Gagal menonaktifkan iuran.')
  }
}

export interface DueMonthSummary {
  period: string
  month: number
  year: number
  total_bills: number
  active_bills: number
  paid_bills: number
  unpaid_bills: number
  is_active: boolean
  can_deactivate: boolean
}

export async function apiGetDueMonths(
  token: string,
  dueId: string,
): Promise<DueMonthSummary[]> {
  const res = await authenticatedApiRequest(BASE + `/dues/${dueId}/months`, {
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const jsonResp = await json<{ data: DueMonthSummary[] }>(res)
  return jsonResp?.data ?? []
}

export async function apiUpdateDuePeriodStatus(
  token: string,
  dueId: string,
  period: string,
  isActive: boolean,
): Promise<DueMonthSummary[]> {
  const res = await authenticatedApiRequest(BASE + `/dues/${dueId}/periods/${period}/status`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
    body: JSON.stringify({ is_active: isActive }),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const jsonResp = await json<{ data: DueMonthSummary[] }>(res)
  return jsonResp?.data ?? []
}

export const IURAN_DATA_UPDATED_EVENT = 'sf:iuran-updated'

export function notifyIuranDataUpdated(): void {
  if (typeof window !== 'undefined') {
    window.dispatchEvent(new CustomEvent(IURAN_DATA_UPDATED_EVENT))
  }
}

export interface ApiOverdueWarningSummary {
  has_overdue_3_months: boolean
  total_outstanding: number
  overdue_bill_count: number
}

export async function apiGetOverdueWarningSummary(
  token: string,
): Promise<ApiOverdueWarningSummary> {
  const res = await authenticatedApiRequest(BASE + '/bills/overdue-summary', {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<Record<string, unknown>>(res)
  if (!res.ok || !data || typeof data !== 'object') {
    const bodyErr = data && typeof data === 'object' && 'error' in data
      ? (data as { error?: ApiError }).error
      : undefined
    if (res.status >= 400 && bodyErr?.code) {
      throw new ApiError(bodyErr.code, bodyErr.message)
    }
    throw new ApiError('unexpected', 'Failed to fetch overdue summary')
  }
  const rawTotal = data.total_outstanding
  let totalOutstanding = 0
  if (typeof rawTotal === 'number' && Number.isFinite(rawTotal)) {
    totalOutstanding = Math.max(0, Math.trunc(rawTotal))
  } else if (typeof rawTotal === 'string') {
    const parsed = Math.trunc(Number(rawTotal))
    if (Number.isFinite(parsed) && parsed > 0) {
      totalOutstanding = parsed
    }
  }
  const rawCount = data.overdue_bill_count
  const billCount = typeof rawCount === 'number' && Number.isFinite(rawCount)
    ? Math.max(0, Math.trunc(rawCount))
    : 0
  return {
    has_overdue_3_months: Boolean(data.has_overdue_3_months) && billCount > 0 && totalOutstanding > 0,
    total_outstanding: totalOutstanding,
    overdue_bill_count: billCount,
  }
}

export async function apiUpdateBillStatus(
  token: string,
  billId: string,
  isActive: boolean,
): Promise<ApiBill> {
  const res = await authenticatedApiRequest(BASE + `/bills/${billId}/status`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
    body: JSON.stringify({ is_active: isActive }),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiBill>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  notifyIuranDataUpdated()
  return data
}

export interface ApiGenerateBillsBody {
  due_id: string
  period?: string
  due_date?: string
}

export interface ApiGenerateBillsResponse {
  generated_count: number
  bills: ApiBill[]
}

export async function apiGenerateBills(
  token: string,
  body: ApiGenerateBillsBody,
  idempotencyKey: string,
): Promise<ApiGenerateBillsResponse> {
  const res = await authenticatedApiRequest(BASE + '/bills/generate', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${token}`,
      'Idempotency-Key': idempotencyKey,
    },
    body: JSON.stringify(body),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiGenerateBillsResponse>(res)
  if (!res.ok || !data) {
    const bodyErr = await json<ApiError>(res).catch(() => null)
    throw new ApiError(bodyErr?.code ?? 'unexpected', bodyErr?.message ?? 'Gagal membuat tagihan.')
  }
  if (!Array.isArray(data.bills) || data.generated_count !== data.bills.length) {
    throw new ApiError('malformed_response', 'Respons pembuatan tagihan tidak valid.')
  }
  notifyIuranDataUpdated()
  return data
}


export interface ApiBill {
  id: string
  rt_id: string
  rt_code?: string | null
  household_occupancy_id: string
  due_id: string
  amount: string
  period: string
  due_date: string
  status: 'unpaid' | 'partial' | 'paid' | 'cancelled'
  is_active?: boolean
  created_at: string
  updated_at: string
  due_name?: string | null
  due_is_active?: boolean | null
  due_type?: 'regular' | 'voluntary' | 'multi_month' | null
  due_year?: number | null
  house_number?: string | null
  head_name?: string | null
  move_in_date?: string | null
  move_out_date?: string | null
  is_voluntary?: boolean
  is_obligatory?: boolean
  paid_amount?: string | null
  pending_amount?: string | null
}

export interface ApiPayment {
  id: string
  rt_id: string
  bill_id?: string | null
  due_id?: string | null
  submitted_by?: string | null
  submitter_name?: string | null
  amount: string
  method: 'CASH' | 'TRANSFER'
  origin: 'SELF_SUBMITTED' | 'STAFF_RECORDED'
  status: 'PENDING' | 'APPROVED' | 'REJECTED'
  proof_path?: string | null
  proof_original_name?: string | null
  proof_mime_type?: string | null
  proof_size_bytes?: number | null
  proof_uploaded_at?: string | null
  proof_uploaded_by?: string | null
  paid_at: string
  verified_by?: string | null
  verified_at?: string | null
  rejection_reason?: string | null
  notes?: string | null
  officer_notes?: string | null
  verified_by_name?: string | null
  payment_no?: string | null
  actual_received_date?: string | null
  location_id?: string | null
  location_name?: string | null
  created_at: string
  updated_at: string
}

export interface ApiCreatePaymentBody {
  bill_id?: string | null
  due_id?: string | null
  amount: string
  method: 'CASH' | 'TRANSFER'
  proof_path?: string | null
  notes?: string | null
  file?: File
}

export async function apiListBills(
  token: string,
  params?: {
    page?: number
    page_size?: number
    household_occupancy_id?: string
    due_id?: string
    status?: string
    period?: string
    search?: string
    due_name?: string
    my_bills?: boolean
    payment_status?: string
    is_active?: boolean
    // Backend-supported ordering: 'unpaid_first' → unpaid/partial oldest-first,
    // then paid newest-first (see docs/api.md).
    order?: string
  },
): Promise<ApiPaginated<ApiBill>> {
  const q = new URLSearchParams()
  if (params?.page != null) q.set('page', String(params.page))
  if (params?.page_size != null) q.set('page_size', String(params.page_size))
  if (params?.household_occupancy_id) q.set('household_occupancy_id', params.household_occupancy_id)
  if (params?.due_id) q.set('due_id', params.due_id)
  if (params?.status) q.set('status', params.status)
  if (params?.payment_status) q.set('payment_status', params.payment_status)
  if (params?.period) q.set('period', params.period)
  if (params?.search) q.set('search', params.search)
  if (params?.due_name) q.set('due_name', params.due_name)
  if (params?.my_bills) q.set('my_bills', 'true')
  if (params?.is_active != null) q.set('is_active', String(params.is_active))
  if (params?.order) q.set('order', params.order)
  const res = await authenticatedApiRequest(BASE + '/bills?' + q.toString(), {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiPaginated<ApiBill>>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function apiGetBill(token: string, id: string): Promise<ApiBill> {
  const res = await authenticatedApiRequest(BASE + '/bills/' + id, {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiBill>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function apiListPayments(
  token: string,
  params?: {
    page?: number
    page_size?: number
    bill_id?: string
    due_id?: string
    status?: string
    submitted_by?: string
  },
): Promise<ApiPaginated<ApiPayment>> {
  const q = new URLSearchParams()
  if (params?.page != null) q.set('page', String(params.page))
  if (params?.page_size != null) q.set('page_size', String(params.page_size))
  if (params?.bill_id) q.set('bill_id', params.bill_id)
  if (params?.due_id) q.set('due_id', params.due_id)
  if (params?.status) q.set('status', params.status)
  if (params?.submitted_by) q.set('submitted_by', params.submitted_by)
  const res = await authenticatedApiRequest(BASE + '/payments?' + q.toString(), {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiPaginated<ApiPayment>>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function apiGetPayment(token: string, id: string): Promise<ApiPayment> {
  const res = await authenticatedApiRequest(BASE + '/payments/' + id, {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiPayment>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function apiCreatePayment(
  token: string,
  body: ApiCreatePaymentBody,
  idempotencyKey: string = crypto.randomUUID(),
): Promise<ApiPayment> {
  if (Boolean(body.bill_id) === Boolean(body.due_id)) {
    throw new ApiError('validation_error', 'Pilih tepat satu target tagihan atau iuran sukarela.')
  }
  let res: Response
  if (body.file) {
    const formData = new FormData()
    if (body.bill_id) formData.append('bill_id', body.bill_id)
    if (body.due_id) formData.append('due_id', body.due_id)
    formData.append('amount', body.amount)
    formData.append('method', body.method)
    if (body.notes) formData.append('notes', body.notes)
    formData.append('file', body.file)

    res = await authenticatedApiRequest(BASE + '/payments', {
      method: 'POST',
      headers: {
        Authorization: `Bearer ${token}`,
        'Idempotency-Key': idempotencyKey,
      },
      body: formData,
      ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
    })
  } else {
    res = await authenticatedApiRequest(BASE + '/payments', {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${token}`,
        'Idempotency-Key': idempotencyKey,
      },
      body: JSON.stringify({
        bill_id: body.bill_id,
        due_id: body.due_id,
        amount: body.amount,
        method: body.method,
        notes: body.notes,
        proof_path: body.proof_path,
      }),
      ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
    })
  }

  const data = await json<unknown>(res)
  if (!res.ok || !data || typeof data !== 'object' || !('id' in data)) {
    const bodyErr = data && typeof data === 'object' && 'error' in data
      ? (data as { error?: ApiError }).error
      : undefined
    if (res.status >= 400 && bodyErr?.code) {
      throw new ApiError(bodyErr.code, bodyErr.message)
    }
    throw new ApiError('unexpected', 'Unexpected response')
  }
  notifyIuranDataUpdated()
  return data as ApiPayment
}

export interface ApiPaymentAllocation {
  id: string
  payment_id: string
  bill_id: string
  amount: string
  created_at?: string
}

export interface ApiMultiPeriodPaymentResult {
  payment: ApiPayment
  allocations: ApiPaymentAllocation[]
}

export interface ApiCreateMultiPeriodPaymentBody {
  bill_ids: string[]
  allocations: { bill_id: string; amount: string }[]
  amount?: string
  method: 'CASH' | 'TRANSFER'
  notes?: string
  proof_path?: string
  file?: File
}

export async function apiCreateMultiPeriodPayment(
  token: string,
  body: ApiCreateMultiPeriodPaymentBody,
  idempotencyKey: string = crypto.randomUUID(),
): Promise<ApiMultiPeriodPaymentResult> {
  if (!body.bill_ids || body.bill_ids.length === 0) {
    throw new ApiError('validation_error', 'Pilih minimal satu tagihan untuk pembayaran multi-bulan.')
  }
  if (body.bill_ids.length > 12) {
    throw new ApiError('validation_error', 'Maksimal 12 tagihan dalam satu transaksi pembayaran.')
  }
  let res: Response
  if (body.file) {
    const formData = new FormData()
    formData.append('bill_ids', JSON.stringify(body.bill_ids))
    formData.append('allocations', JSON.stringify(body.allocations))
    if (body.amount) formData.append('amount', body.amount)
    formData.append('method', body.method)
    if (body.notes) formData.append('notes', body.notes)
    formData.append('file', body.file)

    res = await authenticatedApiRequest(BASE + '/payments/multi-period', {
      method: 'POST',
      headers: {
        Authorization: `Bearer ${token}`,
        'Idempotency-Key': idempotencyKey,
      },
      body: formData,
      ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
    })
  } else {
    res = await authenticatedApiRequest(BASE + '/payments/multi-period', {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${token}`,
        'Idempotency-Key': idempotencyKey,
      },
      body: JSON.stringify({
        bill_ids: body.bill_ids,
        allocations: body.allocations,
        amount: body.amount,
        method: body.method,
        notes: body.notes,
        proof_path: body.proof_path,
      }),
      ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
    })
  }

  const data = await json<unknown>(res)
  if (!res.ok || !data || typeof data !== 'object' || !('payment' in data)) {
    const bodyErr = data && typeof data === 'object' && 'error' in data
      ? (data as { error?: ApiError }).error
      : undefined
    if (res.status >= 400 && bodyErr?.code) {
      throw new ApiError(bodyErr.code, bodyErr.message)
    }
    throw new ApiError('unexpected', 'Unexpected response')
  }
  notifyIuranDataUpdated()
  return data as ApiMultiPeriodPaymentResult
}

export async function apiUploadPaymentProof(
  token: string,
  paymentId: string,
  file: File,
): Promise<ApiPayment> {
  const formData = new FormData()
  formData.append('file', file)

  const res = await authenticatedApiRequest(BASE + `/payments/${paymentId}/proof`, {
    method: 'POST',
    headers: {
      Authorization: `Bearer ${token}`,
    },
    body: formData,
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })

  const data = await json<ApiPayment>(res)
  if (!res.ok || !data) {
    const bodyErr = await json<ApiError>(res).catch(() => null)
    if (res.status >= 400 && bodyErr?.code) {
      throw new ApiError(bodyErr.code, bodyErr.message)
    }
    throw new ApiError('unexpected', 'Unexpected response')
  }
  return data
}

export async function apiGetPaymentProofBlob(
  token: string,
  paymentId: string,
): Promise<{ blob: Blob; contentType: string }> {
  const res = await authenticatedApiRequest(BASE + `/payments/${paymentId}/proof`, {
    method: 'GET',
    headers: {
      Authorization: `Bearer ${token}`,
    },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })

  if (!res.ok) {
    const bodyErr = await json<ApiError>(res).catch(() => null)
    if (res.status >= 400 && bodyErr?.code) {
      throw new ApiError(bodyErr.code, bodyErr.message)
    }
    throw new ApiError('unexpected', 'Failed to fetch payment proof')
  }

  const blob = await res.blob()
  const contentType = res.headers.get('content-type') || 'image/jpeg'
  return { blob, contentType }
}

export async function apiVerifyPayment(
  token: string,
  paymentId: string,
  action: 'approve' | 'reject',
  options?: { rejectionReason?: string; officerNotes?: string; locationId?: string; actualReceivedDate?: string },
): Promise<ApiPayment> {
  const res = await authenticatedApiRequest(BASE + '/payments/' + paymentId + '/verify', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${token}`,
    },
    body: JSON.stringify({
      action,
      ...(options?.actualReceivedDate ? { actual_received_date: options.actualReceivedDate } : {}),
      ...(options?.rejectionReason ? { rejection_reason: options.rejectionReason } : {}),
      ...(options?.officerNotes ? { officer_notes: options.officerNotes } : {}),
      ...(options?.locationId ? { location_id: options.locationId } : {}),
    }),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiPayment>(res)
  if (!res.ok || !data) {
    const body = await json<ApiError>(res).catch(() => null)
    if (res.status >= 400 && body?.code) {
      throw new ApiError(body.code, body.message)
    }
    throw new ApiError('unexpected', 'Unexpected response')
  }
  notifyIuranDataUpdated()
  return data
}

export async function apiReversePayment(
  token: string,
  paymentId: string,
  reason: string,
): Promise<{ status: string; message: string; transaction: ApiTransaction }> {
  const res = await authenticatedApiRequest(BASE + `/payments/${paymentId}/reverse`, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${token}`,
    },
    body: JSON.stringify({ reason }),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<{ status: string; message: string; transaction: ApiTransaction }>(res)
  if (!res.ok || !data) {
    const body = await json<ApiError>(res).catch(() => null)
    if (res.status >= 400 && body?.code) {
      throw new ApiError(body.code, body.message)
    }
    throw new ApiError('unexpected', 'Unexpected response')
  }
  notifyIuranDataUpdated()
  return data
}

export async function apiRegisterDevice(
  token: string,
  fcmToken: string,
  platform: 'web' | 'android' | 'ios' = 'web',
  deviceId?: string,
): Promise<void> {
  const res = await authenticatedApiRequest(BASE + '/notifications/devices', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${token}`,
    },
    body: JSON.stringify({
      fcm_token: fcmToken,
      platform,
      ...(deviceId ? { device_id: deviceId } : {}),
    }),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  if (!res.ok) {
    const body = await json<ApiError>(res).catch(() => null)
    if (res.status >= 400 && body?.code) {
      throw new ApiError(body.code, body.message)
    }
    throw new ApiError('unexpected', 'Failed to register device')
  }
}

export async function apiUnregisterDevice(token: string, fcmToken: string): Promise<void> {
  const res = await authenticatedApiRequest(BASE + '/notifications/devices', {
    method: 'DELETE',
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${token}`,
    },
    body: JSON.stringify({ fcm_token: fcmToken }),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  if (!res.ok) {
    const body = await json<ApiError>(res).catch(() => null)
    if (res.status >= 400 && body?.code) {
      throw new ApiError(body.code, body.message)
    }
    throw new ApiError('unexpected', 'Failed to unregister device')
  }
}

export async function apiTriggerWasteTruckArrival(
  token: string,
  message?: string,
  imageUrl?: string,
): Promise<{ status: string; message: string }> {
  const res = await authenticatedApiRequest(BASE + '/notifications/waste-truck', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${token}`,
    },
    body: JSON.stringify({
      ...(message ? { message } : {}),
      ...(imageUrl ? { image_url: imageUrl } : {}),
    }),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<{ status: string; message: string }>(res)
  if (!res.ok || !data) {
    const body = await json<ApiError>(res).catch(() => null)
    if (res.status >= 400 && body?.code) {
      throw new ApiError(body.code, body.message)
    }
    throw new ApiError('unexpected', 'Failed to trigger waste truck arrival notification')
  }
  return data
}

// --- Notification Management API ---

export type NotificationTriggerCategory = 'by_system' | 'terjadwal' | 'manual_trigger'

export interface ApiSystemNotificationType {
  event_type: string
  name: string
  trigger: string
  channel: string
  recipients_rule: string
  default_title: string
  default_body: string
  allowed_variables: string[]
  is_configurable: boolean
  supports_image?: boolean
  supports_test?: boolean
  trigger_category?: NotificationTriggerCategory
}

export interface ApiNotificationTemplate {
  id: string
  rt_id: string
  name: string
  event_type: string
  channel: string
  title: string
  body: string
  image_url?: string | null
  is_active: boolean
  variables: string[]
  created_at: string
  updated_at: string
}

export interface ApiCreateNotificationTemplateInput {
  name: string
  event_type: string
  title: string
  body: string
  channel?: string
  image_url?: string | null
}

export interface ApiUpdateNotificationTemplateInput {
  name?: string
  title?: string
  body?: string
  image_url?: string | null
  is_active?: boolean
}

export interface ApiNotificationLog {
  id: string
  rt_id?: string
  rw_id?: string | null
  source?: 'rt' | 'rw'
  user_id?: string | null
  event_type: string
  dedup_key: string
  title: string
  body: string
  image_url?: string | null
  status: string
  created_at: string
  is_read?: boolean
  read_at?: string | null
  history_category?: 'system' | 'mine'
  activity_relation?: 'system' | 'sent_by_me' | 'received_by_me' | 'performed_by_me'
  recipients_count?: number
  sent_count?: number
  failed_count?: number
  delivery_counts_available?: boolean
}

export async function apiGetNotificationSystemTypes(token: string): Promise<ApiSystemNotificationType[]> {
  const res = await authenticatedApiRequest(BASE + '/notifications/system-types', {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const body = await json<{ data: ApiSystemNotificationType[] }>(res)
  if (!res.ok || !body) {
    const err = await json<ApiError>(res).catch(() => null)
    throw new ApiError(err?.code ?? 'unexpected', err?.message ?? 'Failed to load system notification types')
  }
  return body.data ?? []
}

export async function apiGetNotificationTemplates(
  token: string,
  eventType?: string,
  isActive?: boolean,
): Promise<ApiNotificationTemplate[]> {
  const params = new URLSearchParams()
  if (eventType) params.set('event_type', eventType)
  if (isActive !== undefined) params.set('is_active', String(isActive))
  const qs = params.toString() ? `?${params.toString()}` : ''

  const res = await authenticatedApiRequest(BASE + `/notifications/templates${qs}`, {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const body = await json<{ data: ApiNotificationTemplate[] }>(res)
  if (!res.ok || !body) {
    const err = await json<ApiError>(res).catch(() => null)
    throw new ApiError(err?.code ?? 'unexpected', err?.message ?? 'Failed to load notification templates')
  }
  return body.data ?? []
}

export async function apiCreateNotificationTemplate(
  token: string,
  input: ApiCreateNotificationTemplateInput,
): Promise<ApiNotificationTemplate> {
  const res = await authenticatedApiRequest(BASE + '/notifications/templates', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${token}`,
    },
    body: JSON.stringify(input),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const body = await json<ApiNotificationTemplate>(res)
  if (!res.ok || !body) {
    const err = await json<ApiError>(res).catch(() => null)
    throw new ApiError(err?.code ?? 'unexpected', err?.message ?? 'Failed to create notification template')
  }
  return body
}

export async function apiGetNotificationTemplate(token: string, id: string): Promise<ApiNotificationTemplate> {
  const res = await authenticatedApiRequest(BASE + `/notifications/templates/${id}`, {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const body = await json<ApiNotificationTemplate>(res)
  if (!res.ok || !body) {
    const err = await json<ApiError>(res).catch(() => null)
    throw new ApiError(err?.code ?? 'unexpected', err?.message ?? 'Failed to get notification template')
  }
  return body
}

export async function apiUpdateNotificationTemplate(
  token: string,
  id: string,
  input: ApiUpdateNotificationTemplateInput,
): Promise<ApiNotificationTemplate> {
  const res = await authenticatedApiRequest(BASE + `/notifications/templates/${id}`, {
    method: 'PUT',
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${token}`,
    },
    body: JSON.stringify(input),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const body = await json<ApiNotificationTemplate>(res)
  if (!res.ok || !body) {
    const err = await json<ApiError>(res).catch(() => null)
    throw new ApiError(err?.code ?? 'unexpected', err?.message ?? 'Failed to update notification template')
  }
  return body
}

export async function apiToggleNotificationTemplateActive(
  token: string,
  id: string,
): Promise<ApiNotificationTemplate> {
  const res = await authenticatedApiRequest(BASE + `/notifications/templates/${id}/toggle-active`, {
    method: 'PATCH',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const body = await json<ApiNotificationTemplate>(res)
  if (!res.ok || !body) {
    const err = await json<ApiError>(res).catch(() => null)
    throw new ApiError(err?.code ?? 'unexpected', err?.message ?? 'Failed to toggle notification template status')
  }
  return body
}

export async function apiDeleteNotificationTemplate(token: string, id: string): Promise<void> {
  const res = await authenticatedApiRequest(BASE + `/notifications/templates/${id}`, {
    method: 'DELETE',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  if (!res.ok && res.status !== 204) {
    const err = await json<ApiError>(res).catch(() => null)
    throw new ApiError(err?.code ?? 'unexpected', err?.message ?? 'Failed to delete notification template')
  }
}

export async function apiResetNotificationTemplate(
  token: string,
  id: string,
): Promise<{
  id: string
  name: string
  title: string
  body: string
  allowed_variables: string[]
  image_url: string | null
  message: string
}> {
  const res = await authenticatedApiRequest(BASE + `/notifications/templates/${id}/reset`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
    body: JSON.stringify({ keep_name: true }),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  if (!res.ok) {
    const err = await json<ApiError>(res).catch(() => null)
    throw new ApiError(err?.code ?? 'unexpected', err?.message ?? 'Failed to reset template')
  }
  const body = await json<{ data: {
    id: string
    name: string
    title: string
    body: string
    allowed_variables: string[]
    image_url: string | null
    message: string
  } }>(res)
  if (!body) throw new Error('Invalid API response')
  return body.data
}

export async function apiGetNotificationLogs(
  token: string,
  page = 1,
  pageSize = 20,
  eventType?: string,
  status?: string,
): Promise<{ data: ApiNotificationLog[]; pagination: { page: number; page_size: number; total: number; total_pages: number } }> {
  const params = new URLSearchParams()
  params.set('page', String(page))
  params.set('page_size', String(pageSize))
  if (eventType) params.set('event_type', eventType)
  if (status && status !== 'all') params.set('status', status)

  const res = await authenticatedApiRequest(BASE + `/notifications/logs?${params.toString()}`, {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const body = await json<{ data: ApiNotificationLog[]; pagination: { page: number; page_size: number; total: number; total_pages: number } }>(res)
  if (!res.ok || !body) {
    const err = await json<ApiError>(res).catch(() => null)
    throw new ApiError(err?.code ?? 'unexpected', err?.message ?? 'Failed to load notification logs')
  }
  return body
}

export async function apiGetNotificationManagementHistory(
  token: string,
  category: 'system' | 'mine',
  page = 1,
  pageSize = 20,
): Promise<{ data: ApiNotificationLog[]; pagination: { page: number; page_size: number; total: number; total_pages: number } }> {
  const params = new URLSearchParams({
    category,
    page: String(page),
    page_size: String(pageSize),
  })
  const res = await authenticatedApiRequest(BASE + `/notifications/management-history?${params.toString()}`, {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const body = await json<{ data: ApiNotificationLog[]; pagination: { page: number; page_size: number; total: number; total_pages: number } }>(res)
  if (!res.ok || !body) {
    const err = await json<ApiError>(res).catch(() => null)
    throw new ApiError(err?.code ?? 'unexpected', err?.message ?? 'Failed to load management notification history')
  }
  return body
}

export async function apiMarkNotificationAsRead(token: string, id: string): Promise<void> {
  const res = await authenticatedApiRequest(BASE + `/notifications/logs/${id}/read`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  if (!res.ok) {
    const err = await json<ApiError>(res).catch(() => null)
    throw new ApiError(err?.code ?? 'unexpected', err?.message ?? 'Failed to mark notification as read')
  }
}

export async function apiMarkAllNotificationsAsRead(token: string): Promise<{ marked: number }> {
  const res = await authenticatedApiRequest(BASE + '/notifications/logs/read-all', {
    method: 'POST',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const body = await json<{ marked: number }>(res)
  if (!res.ok || !body) {
    const err = await json<ApiError>(res).catch(() => null)
    throw new ApiError(err?.code ?? 'unexpected', err?.message ?? 'Failed to mark all notifications as read')
  }
  return body
}

export async function apiGetNotificationUnreadCount(token: string): Promise<{ unread_count: number }> {
  const res = await authenticatedApiRequest(BASE + '/notifications/unread-count', {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const body = await json<{ unread_count: number }>(res)
  if (!res.ok || !body) {
    const err = await json<ApiError>(res).catch(() => null)
    throw new ApiError(err?.code ?? 'unexpected', err?.message ?? 'Failed to load unread notification count')
  }
  return body
}

export async function apiUploadNotificationImage(
  token: string,
  eventType: string,
  file: File,
): Promise<{ status: string; image_url: string; key: string }> {
  const formData = new FormData()
  formData.append('event_type', eventType)
  formData.append('file', file)

  const res = await authenticatedApiRequest(BASE + '/notifications/upload-image', {
    method: 'POST',
    headers: {
      Authorization: `Bearer ${token}`,
    },
    body: formData,
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS * 2) } : {}),
  })
  if (!res.ok) {
    const err = await json<ApiError>(res).catch(() => null)
    throw new ApiError(err?.code ?? 'unexpected', err?.message ?? 'Gagal mengunggah gambar notifikasi')
  }
  const body = await json<{ status: string; image_url: string; key: string }>(res)
  if (!body) {
    throw new ApiError('unexpected', 'Gagal mengunggah gambar notifikasi')
  }
  return body
}

export function resolveNotificationImageUrl(imageUrl: string): string {
  const trimmed = imageUrl.trim()
  if (!trimmed) {
    throw new ApiError('validation_error', 'URL gambar notifikasi tidak valid')
  }
  if (/^(javascript|data|vbscript):/i.test(trimmed)) {
    throw new ApiError('validation_error', 'Skema URL gambar notifikasi tidak didukung')
  }
  // Collapse accidental duplicate /api/v1/api/v1 prefixes (both relative and absolute).
  const normalized = trimmed.replace(/(\/api\/v1)(?:\/api\/v1)+(?=\/|$)/g, '$1')
  if (normalized.startsWith(`${BASE}/`) || normalized === BASE) {
    return normalized
  }
  if (normalized.startsWith('/notifications/images/')) {
    return `${BASE}${normalized}`
  }
  if (normalized.startsWith('notifications/')) {
    return `${BASE}/notifications/images/${normalized}`
  }
  if (normalized.startsWith('http://') || normalized.startsWith('https://')) {
    return normalized
  }
  if (normalized.startsWith('/')) {
    return normalized
  }
  return `${BASE}/notifications/images/${normalized}`
}

export async function apiGetNotificationImageBlob(
  imageUrl: string,
  signal?: AbortSignal,
): Promise<Blob> {
  const token = getSessionPair()?.accessToken
  if (!token) throw new ApiError('auth_expired', 'Session expired', undefined, 401)
  const resolvedUrl = resolveNotificationImageUrl(imageUrl)

  let effectiveSignal: AbortSignal | undefined
  if (typeof AbortSignal !== 'undefined') {
    const hasTimeout = typeof AbortSignal.timeout === 'function'
    const hasAny = typeof AbortSignal.any === 'function'
    if (signal && hasTimeout && hasAny) {
      effectiveSignal = AbortSignal.any([signal, AbortSignal.timeout(TIMEOUT_MS * 2)])
    } else if (signal) {
      effectiveSignal = signal
    } else if (hasTimeout) {
      effectiveSignal = AbortSignal.timeout(TIMEOUT_MS * 2)
    }
  } else {
    effectiveSignal = signal
  }

  const res = await authenticatedApiRequest(resolvedUrl, {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(effectiveSignal ? { signal: effectiveSignal } : {}),
  })
  return res.blob()
}

export async function apiUploadWasteTruckImage(
  token: string,
  eventType: 'waste_truck_arrival',
  file: File,
): Promise<{ status: string; image_url: string; key: string }> {
  const formData = new FormData()
  formData.append('event_type', eventType)
  formData.append('file', file)

  const res = await authenticatedApiRequest(BASE + '/notifications/waste-truck/upload-image', {
    method: 'POST',
    headers: { Authorization: `Bearer ${token}` },
    body: formData,
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS * 2) } : {}),
  })
  const body = await json<{ status: string; image_url: string; key: string }>(res)
  if (!res.ok || !body) {
    const err = await json<ApiError>(res).catch(() => null)
    throw new ApiError(err?.code ?? 'unexpected', err?.message ?? 'Gagal mengunggah foto truk sampah')
  }
  return body
}

export interface ApiWasteTruckTemplate {
  id: string
  event_type: 'waste_truck_arrival'
  name: string
  title: string
  body: string
  image_url?: string | null
}

export async function apiGetWasteTruckTemplate(
  token: string,
): Promise<ApiWasteTruckTemplate> {
  const res = await authenticatedApiRequest(BASE + '/notifications/waste-truck/template', {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const response = await json<{ data: ApiWasteTruckTemplate }>(res)
  if (!res.ok || !response?.data) {
    const err = await json<ApiError>(res).catch(() => null)
    throw new ApiError(err?.code ?? 'unexpected', err?.message ?? 'Gagal memuat template truk sampah')
  }
  return response.data
}

export interface ApiWasteTruckDispatch {
  id: string
  event_type: 'waste_truck_arrival'
  title: string
  body: string
  image_url?: string | null
  status: string
  failure_reason?: string | null
  created_at: string
}

export interface ApiWasteTruckDispatchHistory {
  data: ApiWasteTruckDispatch[]
  pagination: {
    page: number
    per_page: number
    total: number
    total_pages: number
  }
}

export async function apiGetWasteTruckHistory(
  token: string,
  page = 1,
  perPage = 20,
): Promise<ApiWasteTruckDispatchHistory> {
  const query = new URLSearchParams({
    page: String(page),
    per_page: String(perPage),
  })
  const res = await authenticatedApiRequest(
    BASE + '/notifications/waste-truck/history?' + query.toString(),
    {
      method: 'GET',
      headers: { Authorization: `Bearer ${token}` },
      ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
    },
  )
  const response = await json<ApiWasteTruckDispatchHistory>(res)
  if (!res.ok || !response || !Array.isArray(response.data)) {
    const err = await json<ApiError>(res).catch(() => null)
    throw new ApiError(err?.code ?? 'unexpected', err?.message ?? 'Gagal memuat riwayat pengiriman')
  }
  return response
}

export async function apiTriggerManualPush(
  token: string,
  input: { title: string; body: string; image_url?: string; deep_link?: string },
): Promise<{ status: string; message: string }> {
  const res = await authenticatedApiRequest(BASE + '/notifications/manual', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${token}`,
    },
    body: JSON.stringify(input),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const body = await json<{ status: string; message: string }>(res)
  if (!res.ok || !body) {
    const err = await json<ApiError>(res).catch(() => null)
    throw new ApiError(err?.code ?? 'unexpected', err?.message ?? 'Gagal mengirim notifikasi manual')
  }
  return body
}

export async function apiTriggerManualPushRTPerangkat(
  token: string,
  input: { title: string; body: string; image_url?: string; deep_link?: string },
): Promise<{ status: string; message: string }> {
  const res = await authenticatedApiRequest(BASE + '/notifications/manual/rt-perangkat', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${token}`,
    },
    body: JSON.stringify(input),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const body = await json<{ status: string; message: string }>(res)
  if (!res.ok || !body) {
    const err = await json<ApiError>(res).catch(() => null)
    throw new ApiError(err?.code ?? 'unexpected', err?.message ?? 'Gagal mengirim notifikasi perangkat RT')
  }
  return body
}

export async function apiTestPush(
  token: string,
  input: { event_type: string; title: string; body: string; image_url?: string },
): Promise<{ status: string; message: string; dispatched_count: number }> {
  const res = await authenticatedApiRequest(BASE + '/notifications/test-push', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${token}`,
    },
    body: JSON.stringify(input),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const body = await json<{ status: string; message: string; dispatched_count: number }>(res)
  if (!res.ok || !body) {
    const err = await json<ApiError>(res).catch(() => null)
    throw new ApiError(err?.code ?? 'unexpected', err?.message ?? 'Gagal mengirim uji notifikasi')
  }
  return body
}

// --- KAS / Transaction API ---

export interface ApiFinancialCategory {
  id: string
  rt_id: string
  name: string
  type: 'income' | 'expense'
  is_active: boolean
  created_at: string
  updated_at: string
}

export async function apiListCategories(token: string, isActive?: boolean): Promise<ApiFinancialCategory[]> {
  const q = new URLSearchParams()
  if (isActive != null) q.set('is_active', String(isActive))
  const res = await authenticatedApiRequest(BASE + '/categories' + (q.toString() ? '?' + q.toString() : ''), {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiFinancialCategory[]>(res)
  if (!Array.isArray(data)) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export interface ApiTransaction {
  id: string
  rt_id: string
  category_id: string
  amount: string
  type: 'income' | 'expense'
  status: 'draft' | 'posted' | 'cancelled'
  reverses_transaction_id?: string | null
  payment_id?: string | null
  created_by?: string | null
  officer_name?: string | null
  due_name?: string | null
  citizen_name?: string | null
  description: string
  occurred_at: string
  created_at: string
  updated_at: string
  category_name?: string | null
  payment_no?: string | null
  reference_no?: string | null
  payment_method?: 'CASH' | 'TRANSFER' | string | null
  house_number?: string | null
  location_id?: string | null
  location_name?: string | null
  expense_category?: string | null
}

export interface ApiTransactionPaginated {
  data: ApiTransaction[]
  pagination: {
    page: number
    per_page: number
    total: number
    total_pages: number
  }
}

export interface ApiBalanceSummary {
  total_income: string
  total_expense: string
  net_balance: string
  transaction_count: number
}

export interface ApiPeriodBalanceSummary {
  opening_balance: string
  total_income: string
  total_expense: string
  net_movement: string
  closing_balance: string
  transaction_count: number
}

export interface ApiCreateTransactionInput {
  category_id?: string
  amount: string
  type: 'income' | 'expense'
  description: string
  occurred_at?: string
  payment_method?: 'CASH' | 'TRANSFER'
  location_id?: string
  expense_category?: string
}

export async function apiListTransactions(
  token: string,
  params?: {
    page?: number
    page_size?: number
    category_id?: string
    type?: string
    status?: string
    period?: string
    start_date?: string
    end_date?: string
    search?: string
  },
): Promise<ApiTransactionPaginated> {
  const q = new URLSearchParams()
  if (params?.page != null) q.set('page', String(params.page))
  if (params?.page_size != null) q.set('page_size', String(params.page_size))
  if (params?.category_id) q.set('category_id', params.category_id)
  if (params?.type) q.set('type', params.type)
  if (params?.status) q.set('status', params.status)
  if (params?.period) q.set('period', params.period)
  if (params?.start_date) q.set('start_date', params.start_date)
  if (params?.end_date) q.set('end_date', params.end_date)
  if (params?.search) q.set('search', params.search)
  const res = await authenticatedApiRequest(BASE + '/transactions' + (q.toString() ? '?' + q.toString() : ''), {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiTransactionPaginated>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function apiGetTransaction(token: string, id: string): Promise<ApiTransaction> {
  const res = await authenticatedApiRequest(BASE + '/transactions/' + id, {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiTransaction>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function apiCreateTransaction(
  token: string,
  body: ApiCreateTransactionInput,
): Promise<ApiTransaction> {
  const res = await authenticatedApiRequest(BASE + '/transactions', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${token}`,
      'Idempotency-Key': `kas-${Date.now()}-${Math.random().toString(36).slice(2, 9)}`,
    },
    body: JSON.stringify(body),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiTransaction>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function apiGetBalance(
  token: string,
  params?: {
    period?: string
    start_date?: string
    end_date?: string
  },
): Promise<ApiBalanceSummary & Partial<ApiPeriodBalanceSummary>> {
  const q = new URLSearchParams()
  if (params?.period) q.set('period', params.period)
  if (params?.start_date) q.set('start_date', params.start_date)
  if (params?.end_date) q.set('end_date', params.end_date)
  const res = await authenticatedApiRequest(BASE + '/reports/balance' + (q.toString() ? '?' + q.toString() : ''), {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiBalanceSummary & Partial<ApiPeriodBalanceSummary>>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function apiUpdateTransaction(
  token: string,
  id: string,
  body: Partial<ApiCreateTransactionInput>,
): Promise<ApiTransaction> {
  const res = await authenticatedApiRequest(BASE + `/transactions/${encodeURIComponent(id)}`, {
    method: 'PUT',
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${token}`,
    },
    body: JSON.stringify(body),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiTransaction>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function apiUpdateOpeningBalance(
  token: string,
  period: string,
  openingBalance: string,
  reason?: string,
): Promise<{ rt_id: string; period: string; opening_balance: string; source: string }> {
  const res = await authenticatedApiRequest(BASE + `/reports/balance/opening/${encodeURIComponent(period)}`, {
    method: 'PUT',
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${token}`,
    },
    body: JSON.stringify({ opening_balance: openingBalance, reason: reason ?? 'Koreksi saldo awal' }),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<{ rt_id: string; period: string; opening_balance: string; source: string }>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export interface ApiDashboardDuesProgress {
  paid_households: number
  total_households: number
  percentage: number
}

export interface ApiDashboardChartPoint {
  month: string
  period: string
  income: number
  expense: number
}

export interface ApiDashboardPaymentMethodBreakdown {
  cash_amount: string
  transfer_amount: string
  cash_count: number
  transfer_count: number
}

export interface ApiDashboardSummary {
  balance: string
  monthly_income: string
  monthly_expense: string
  net_movement: string
  dues_progress: ApiDashboardDuesProgress
  payment_method_breakdown?: ApiDashboardPaymentMethodBreakdown
  chart: ApiDashboardChartPoint[]
  recent_transactions: ApiTransaction[]
}

export async function apiGetDashboardSummary(token: string, period?: string): Promise<ApiDashboardSummary> {
  const url = period ? `${BASE}/dashboard/summary?period=${encodeURIComponent(period)}` : `${BASE}/dashboard/summary`
  const res = await authenticatedApiRequest(url, {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiDashboardSummary>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

// ── Warga Import / Template API ──────────────────────────────────────────────

export interface ApiWargaImportRowError {
  row: number
  field: string
  code: string
  message: string
}

export interface ApiWargaImportRowData {
  row_number: number
  house_number: string
  head_name: string
  occupancy_status: string
  address: string
  resident_name: string
  nik: string
  phone: string
  email: string
}

export interface ApiWargaImportPreviewResponse {
  total_rows: number
  valid_rows: number
  invalid_rows: number
  errors: ApiWargaImportRowError[]
  preview_data: ApiWargaImportRowData[]
}

// Obligation warnings returned by the XLSX import commit: when Tanggal Mulai
// is moved backwards (or an occupancy's obligation window grows), the backend
// reports the actual months that became wajib (Belum Bayar) after full
// transactional billing sync. Never estimated by the frontend.
export interface ApiWargaImportObligationWarning {
  household_occupancy_id: string
  house_number?: string
  resident_names: string[]
  activated_periods: string[] // "YYYY-MM"
  activated_bill_count: number
  total_activated_amount: string // NUMERIC(15,2) as string, e.g. "700000.00"
}

export interface ApiWargaImportCommitResponse {
  status: string
  imported_households: number
  imported_residents: number
  obligation_warnings?: ApiWargaImportObligationWarning[]
}

export async function apiDownloadWargaTemplate(token: string): Promise<Blob> {
  const res = await authenticatedApiRequest(BASE + '/warga/template', {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  if (!res.ok) {
    const raw = await res.text().catch(() => '')
    let errCode = 'unexpected'
    let errMsg = 'Gagal mengunduh template warga'
    if (raw) {
      try {
        const body = JSON.parse(raw)
        errCode = body?.error?.code || body?.code || errCode
        errMsg = body?.error?.message || body?.message || errMsg
      } catch {
        /* non-json */
      }
    }
    throw new ApiError(errCode, errMsg)
  }
  return res.blob()
}

export async function apiDownloadWargaExport(token: string, rtId?: string): Promise<Blob> {
  const url = BASE + '/warga/export/xlsx' + (rtId ? `?rt_id=${encodeURIComponent(rtId)}` : '')
  const res = await authenticatedApiRequest(url, {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  if (!res.ok) {
    const raw = await res.text().catch(() => '')
    let errCode = 'unexpected'
    let errMsg = 'Gagal mengunduh export warga'
    if (raw) {
      try {
        const body = JSON.parse(raw)
        errCode = body?.error?.code || body?.code || errCode
        errMsg = body?.error?.message || body?.message || errMsg
      } catch {
        /* non-json */
      }
    }
    throw new ApiError(errCode, errMsg)
  }
  return res.blob()
}

export async function apiPreviewWargaImportXLSX(
  token: string,
  file: File,
  rtId?: string,
): Promise<ApiWargaImportPreviewResponse> {
  const formData = new FormData()
  formData.append('file', file)

  const url = BASE + '/warga/import/preview/xlsx' + (rtId ? `?rt_id=${encodeURIComponent(rtId)}` : '')
  const res = await authenticatedApiRequest(url, {
    method: 'POST',
    headers: { Authorization: `Bearer ${token}` },
    body: formData,
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })

  const raw = await res.text()
  let body: any = null
  if (raw) {
    try {
      body = JSON.parse(raw)
    } catch {
      /* non-json */
    }
  }

  if (!res.ok) {
    const errCode = body?.error?.code || body?.code || 'unexpected'
    const errMsg = body?.error?.message || body?.message || 'Gagal memproses pratinjau import warga'
    const details = body?.error?.details || body?.details
    throw new ApiError(errCode, errMsg, details)
  }

  return body as ApiWargaImportPreviewResponse
}

export async function apiCommitWargaImportXLSX(
  token: string,
  file: File,
  rtId?: string,
): Promise<ApiWargaImportCommitResponse> {
  const formData = new FormData()
  formData.append('file', file)

  const url = BASE + '/warga/import/commit/xlsx' + (rtId ? `?rt_id=${encodeURIComponent(rtId)}` : '')
  const res = await authenticatedApiRequest(url, {
    method: 'POST',
    headers: { Authorization: `Bearer ${token}` },
    body: formData,
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })

  const raw = await res.text()
  let body: any = null
  if (raw) {
    try {
      body = JSON.parse(raw)
    } catch {
      /* non-json */
    }
  }

  if (!res.ok) {
    const errCode = body?.error?.code || body?.code || 'unexpected'
    const errMsg = body?.error?.message || body?.message || 'Gagal menyimpan data import warga'
    const details = body?.error?.details || body?.details
    throw new ApiError(errCode, errMsg, details)
  }

  // Refresh every iuran/peringatan surface (same mechanism as menu Warga edits).
  notifyIuranDataUpdated()
  return body as ApiWargaImportCommitResponse
}

// ─────────────────────────────────────────────────────────────
// Fund Locations & Transfers (Lokasi Dana: Rekening, Brankas, COH)
// ─────────────────────────────────────────────────────────────

export type FundLocationCategory = 'rekening' | 'brankas' | 'coh'

export interface FundLocation {
  id: string
  rt_id: string
  name: string
  category: FundLocationCategory
  bank_name?: string | null
  account_number?: string | null
  account_holder?: string | null
  is_active: boolean
  current_balance: string
  created_at: string
  updated_at: string
}

export interface CreateFundLocationInput {
  name: string
  category: FundLocationCategory
  bank_name?: string
  account_number?: string
  account_holder?: string
}

export interface UpdateFundLocationInput {
  name?: string
  bank_name?: string
  account_number?: string
  account_holder?: string
}

export interface LocationBalanceChange {
  id: string
  rt_id: string
  location_id: string
  transaction_id?: string | null
  transfer_id?: string | null
  change_type: string
  amount_delta: string
  notes?: string | null
  created_by?: string | null
  created_at: string
}

export interface FundTransfer {
  id: string
  rt_id: string
  from_location_id: string
  to_location_id: string
  amount: string
  transfer_date: string
  notes?: string | null
  created_by?: string | null
  reverses_transfer_id?: string | null
  created_at: string
  from_location_name?: string | null
  to_location_name?: string | null
}

export interface CreateFundTransferInput {
  from_location_id: string
  to_location_id: string
  amount: string
  transfer_date?: string
  notes?: string
}

export interface ReconciliationReport {
  kas_balance: string
  total_allocated_balance: string
  unallocated_balance: string
  discrepancy: string
  status: 'MATCH' | 'MATCH_WITH_NOTES' | 'DISCREPANCY_ANOMALY'
  status_label: string
  locations_summary: Array<{
    category: string
    total_balance: string
    locations_count: number
  }>
  anomalies_detected: string[]
}

function unpackFundLocation(resData: any): FundLocation {
  if (!resData) throw new ApiError('unexpected', 'Response data missing')
  let payload = resData.data !== undefined ? resData.data : resData
  if (Array.isArray(payload)) {
    if (payload.length !== 1) throw new ApiError('unexpected', 'Response data missing')
    payload = payload[0]
  }
  if (!payload || typeof payload !== 'object' || !payload.id || typeof payload.id !== 'string') {
    throw new ApiError('unexpected', 'Response data missing')
  }
  return payload as FundLocation
}

function unpackFundLocationList(resData: any): FundLocation[] {
  if (!resData) throw new ApiError('unexpected', 'Response data missing')
  const payload = resData.data !== undefined ? resData.data : resData
  if (!Array.isArray(payload)) throw new ApiError('unexpected', 'Response data missing')
  return payload as FundLocation[]
}

function unpackFundTransfer(resData: any): FundTransfer {
  if (!resData) throw new ApiError('unexpected', 'Response data missing')
  let payload = resData.data !== undefined ? resData.data : resData
  if (Array.isArray(payload)) {
    if (payload.length !== 1) throw new ApiError('unexpected', 'Response data missing')
    payload = payload[0]
  }
  if (!payload || typeof payload !== 'object' || !payload.id || typeof payload.id !== 'string') {
    throw new ApiError('unexpected', 'Response data missing')
  }
  return payload as FundTransfer
}

function unpackReconciliation(resData: any): ReconciliationReport {
  if (!resData) throw new ApiError('unexpected', 'Response data missing')
  const payload = resData.data !== undefined ? resData.data : resData
  if (!payload || typeof payload !== 'object' || payload.kas_balance === undefined) {
    throw new ApiError('unexpected', 'Response data missing')
  }
  return payload as ReconciliationReport
}

export async function apiListFundLocations(
  token: string,
  params?: { category?: string; is_active?: boolean },
): Promise<FundLocation[]> {
  const q = new URLSearchParams()
  if (params?.category) q.set('category', params.category)
  if (params?.is_active != null) q.set('is_active', String(params.is_active))
  const res = await authenticatedApiRequest(BASE + '/fund-locations' + (q.toString() ? '?' + q.toString() : ''), {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const resData = await json<any>(res)
  return unpackFundLocationList(resData)
}

export async function apiCreateFundLocation(
  token: string,
  body: CreateFundLocationInput,
): Promise<FundLocation> {
  const res = await authenticatedApiRequest(BASE + '/fund-locations', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${token}`,
    },
    body: JSON.stringify(body),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const resData = await json<any>(res)
  return unpackFundLocation(resData)
}

export async function apiGetFundLocation(token: string, id: string): Promise<FundLocation> {
  const res = await authenticatedApiRequest(BASE + `/fund-locations/${encodeURIComponent(id)}`, {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const resData = await json<any>(res)
  return unpackFundLocation(resData)
}

export async function apiUpdateFundLocation(
  token: string,
  id: string,
  body: UpdateFundLocationInput,
): Promise<FundLocation> {
  const res = await authenticatedApiRequest(BASE + `/fund-locations/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${token}`,
    },
    body: JSON.stringify(body),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const resData = await json<any>(res)
  return unpackFundLocation(resData)
}

export async function apiDeactivateFundLocation(token: string, id: string): Promise<FundLocation> {
  const res = await authenticatedApiRequest(BASE + `/fund-locations/${encodeURIComponent(id)}`, {
    method: 'DELETE',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const resData = await json<any>(res)
  return unpackFundLocation(resData)
}

export async function apiGetFundLocationHistory(
  token: string,
  id: string,
  params?: { page?: number; page_size?: number },
): Promise<{ data: LocationBalanceChange[]; pagination: any }> {
  const q = new URLSearchParams()
  if (params?.page != null) q.set('page', String(params.page))
  if (params?.page_size != null) q.set('page_size', String(params.page_size))
  const res = await authenticatedApiRequest(BASE + `/fund-locations/${encodeURIComponent(id)}/history` + (q.toString() ? '?' + q.toString() : ''), {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const resData = await json<any>(res)
  if (!resData) throw new ApiError('unexpected', 'Response data missing')
  const items = resData.data !== undefined ? resData.data : (Array.isArray(resData) ? resData : [])
  const pagination = resData.pagination !== undefined ? resData.pagination : {}
  return { data: Array.isArray(items) ? items : [], pagination }
}

export async function apiSetOpeningBalance(
  token: string,
  id: string,
  body: { amount: string; notes?: string },
): Promise<FundLocation> {
  const res = await authenticatedApiRequest(BASE + `/fund-locations/${encodeURIComponent(id)}/opening-balance`, {
    method: 'PUT',
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${token}`,
    },
    body: JSON.stringify(body),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const resData = await json<any>(res)
  return unpackFundLocation(resData)
}

export async function apiListFundTransfers(
  token: string,
  params?: { page?: number; page_size?: number },
): Promise<{ data: FundTransfer[]; pagination: any }> {
  const q = new URLSearchParams()
  if (params?.page != null) q.set('page', String(params.page))
  if (params?.page_size != null) q.set('page_size', String(params.page_size))
  const res = await authenticatedApiRequest(BASE + '/fund-transfers' + (q.toString() ? '?' + q.toString() : ''), {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const resData = await json<any>(res)
  if (!resData) throw new ApiError('unexpected', 'Response data missing')
  const items = resData.data !== undefined ? resData.data : (Array.isArray(resData) ? resData : [])
  const pagination = resData.pagination !== undefined ? resData.pagination : {}
  return { data: Array.isArray(items) ? items : [], pagination }
}

export async function apiCreateFundTransfer(
  token: string,
  body: CreateFundTransferInput,
): Promise<FundTransfer> {
  const res = await authenticatedApiRequest(BASE + '/fund-transfers', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${token}`,
      'Idempotency-Key': `transfer-${Date.now()}-${Math.random().toString(36).slice(2, 9)}`,
    },
    body: JSON.stringify(body),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const resData = await json<any>(res)
  return unpackFundTransfer(resData)
}

export async function apiReverseFundTransfer(
  token: string,
  id: string,
  body: { reason: string },
): Promise<FundTransfer> {
  const res = await authenticatedApiRequest(BASE + `/fund-transfers/${encodeURIComponent(id)}/reverse`, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${token}`,
    },
    body: JSON.stringify(body),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const resData = await json<any>(res)
  return unpackFundTransfer(resData)
}

export async function apiGetFundLocationReconciliation(token: string): Promise<ReconciliationReport> {
  const res = await authenticatedApiRequest(BASE + '/reports/fund-locations/reconciliation', {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const resData = await json<any>(res)
  return unpackReconciliation(resData)
}

// ── Notification Schedules ──────────────────────────────────────────────

export interface ApiScheduleExecutionSummary {
  total_recipients: number
  sent_count: number
  failed_count: number
  no_device_count: number
  failure_reason?: string
}

export interface ApiNotificationSchedule {
  id: string
  rt_id: string
  event_type: string
  template_id: string
  name: string
  is_active: boolean
  send_days: number[]
  send_hour: number
  send_minute: number
  timezone: string
  activity_id?: string | null
  execution_at?: string | null
  last_executed_at?: string | null
  last_executed_status?: string | null
  last_executed_error?: string | null
  last_executed_summary?: ApiScheduleExecutionSummary | null
  created_at: string
  updated_at: string
}

export interface ApiCreateNotificationScheduleBody {
  event_type: string
  template_id: string
  name: string
  send_days: number[]
  send_hour: number
  send_minute: number
  timezone?: string
  activity_id?: string | null
  execution_at?: string | null
}

export interface ApiUpdateNotificationScheduleBody {
  name?: string
  is_active?: boolean
  send_days?: number[]
  send_hour?: number
  send_minute?: number
  timezone?: string
  activity_id?: string | null
  execution_at?: string | null
}

export interface ApiPaginatedSchedules {
  data: ApiNotificationSchedule[]
  pagination: {
    page: number
    page_size: number
    total: number
    total_pages: number
  }
}

export async function apiGetNotificationSchedules(
  token: string,
  params?: { page?: number; page_size?: number; event_type?: string; is_active?: boolean },
): Promise<ApiPaginatedSchedules> {
  const q = new URLSearchParams()
  if (params?.page != null) q.set('page', String(params.page))
  if (params?.page_size != null) q.set('page_size', String(params.page_size))
  if (params?.event_type) q.set('event_type', params.event_type)
  if (params?.is_active != null) q.set('is_active', String(params.is_active))
  const res = await authenticatedApiRequest(BASE + '/notifications/schedules?' + q.toString(), {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiPaginatedSchedules>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function apiGetNotificationSchedule(token: string, id: string): Promise<ApiNotificationSchedule> {
  const res = await authenticatedApiRequest(BASE + '/notifications/schedules/' + encodeURIComponent(id), {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiNotificationSchedule>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function apiCreateNotificationSchedule(
  token: string,
  body: ApiCreateNotificationScheduleBody,
): Promise<ApiNotificationSchedule> {
  const res = await authenticatedApiRequest(BASE + '/notifications/schedules', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
    body: JSON.stringify(body),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<{ data: ApiNotificationSchedule }>(res)
  if (!data || !data.data) throw new ApiError('unexpected', 'Response data missing')
  return data.data
}

export async function apiUpdateNotificationSchedule(
  token: string,
  id: string,
  body: ApiUpdateNotificationScheduleBody,
): Promise<ApiNotificationSchedule> {
  const res = await authenticatedApiRequest(BASE + '/notifications/schedules/' + encodeURIComponent(id), {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
    body: JSON.stringify(body),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<{ data: ApiNotificationSchedule }>(res)
  if (!data || !data.data) throw new ApiError('unexpected', 'Response data missing')
  return data.data
}

export async function apiToggleNotificationScheduleActive(
  token: string,
  id: string,
): Promise<ApiNotificationSchedule> {
  const res = await authenticatedApiRequest(BASE + '/notifications/schedules/' + encodeURIComponent(id) + '/toggle-active', {
    method: 'PATCH',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<{ data: ApiNotificationSchedule }>(res)
  if (!data || !data.data) throw new ApiError('unexpected', 'Response data missing')
  return data.data
}

export async function apiDeleteNotificationSchedule(token: string, id: string): Promise<void> {
  const res = await authenticatedApiRequest(BASE + '/notifications/schedules/' + encodeURIComponent(id), {
    method: 'DELETE',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  if (res.status !== 204 && !res.ok) {
    const bodyErr = await json<ApiError>(res).catch(() => null)
    throw new ApiError(bodyErr?.code ?? 'unexpected', bodyErr?.message ?? 'Gagal menghapus jadwal notifikasi.')
  }
}

// --- Notification Scheduler History (aggregated per execution) ---

export interface ApiSchedulerHistoryEntry {
  schedule_id: string
  schedule_name: string
  event_type: string
  exec_date: string
  total_recipients: number
  sent_count: number
  failed_count: number
  execution_time?: string | null
  config_hash?: string | null
}

export interface ApiSchedulerHistoryResponse {
  data: ApiSchedulerHistoryEntry[]
  pagination: {
    page: number
    page_size: number
    total: number
    total_pages: number
  }
}

export interface ApiSchedulerRecipientDetail {
  user_id: string
  status: string
  title: string
  created_at: string
}

export async function apiGetNotificationSchedulerHistory(
  token: string,
  params?: { page?: number; page_size?: number },
): Promise<ApiSchedulerHistoryResponse> {
  const q = new URLSearchParams()
  if (params?.page != null) q.set('page', String(params.page))
  if (params?.page_size != null) q.set('page_size', String(params.page_size))
  const res = await authenticatedApiRequest(BASE + '/notifications/schedules/history?' + q.toString(), {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<ApiSchedulerHistoryResponse>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function apiGetNotificationSchedulerRecipientDetail(
  token: string,
  scheduleId: string,
  execDate: string,
  configHash?: string,
): Promise<ApiSchedulerRecipientDetail[]> {
  const q = new URLSearchParams({ exec_date: execDate })
  if (configHash) q.set('config_hash', configHash)
  const res = await authenticatedApiRequest(
    BASE + '/notifications/schedules/' + encodeURIComponent(scheduleId) + '/recipients?' + q.toString(),
    {
      method: 'GET',
      headers: { Authorization: `Bearer ${token}` },
      ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
    },
  )
  const data = await json<{ data: ApiSchedulerRecipientDetail[] }>(res)
  if (!data || !Array.isArray(data.data)) throw new ApiError('unexpected', 'Response data missing')
  return data.data
}


export async function apiGetMonitoringHouseholds(
  token: string,
  rtId: string,
): Promise<ApiMonitoringListResponse> {
  const res = await authenticatedApiRequest(BASE + '/rw/' + encodeURIComponent(rtId) + '/monitoring', {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const response = await json<{
    data?: ApiMonitoringHousehold[]
    households?: ApiMonitoringHousehold[]
    total?: number
    eval_date?: string
  }>(res)
  return normalizeMonitoringResponse(response)
}

export async function apiCreateMonitoringNote(
  token: string,
  rtId: string,
  householdOccupancyId: string,
  note: string,
): Promise<ApiMonitoringNoteResponse> {
  const res = await authenticatedApiRequest(BASE + '/rw/' + encodeURIComponent(rtId) + '/monitoring/notes/' + encodeURIComponent(householdOccupancyId), {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
    body: JSON.stringify({ note }),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<{ data: ApiMonitoringNoteResponse }>(res)
  if (!data || !data.data) throw new ApiError('unexpected', 'Response data missing')
  return data.data
}

export async function apiGetMonitoringNotes(
  token: string,
  rtId: string,
  householdOccupancyId: string,
): Promise<ApiMonitoringNoteResponse[]> {
  const res = await authenticatedApiRequest(BASE + '/rw/' + encodeURIComponent(rtId) + '/monitoring/notes/' + encodeURIComponent(householdOccupancyId), {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<{ data: ApiMonitoringNoteResponse[] }>(res)
  if (!data || !Array.isArray(data.data)) throw new ApiError('unexpected', 'Response data missing')
  return data.data
}

export async function apiUpdateMonitoringNote(
  token: string,
  rtId: string,
  householdOccupancyId: string,
  note: string,
): Promise<ApiMonitoringNoteResponse> {
  const res = await authenticatedApiRequest(BASE + '/rw/' + encodeURIComponent(rtId) + '/monitoring/notes/' + encodeURIComponent(householdOccupancyId), {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
    body: JSON.stringify({ note }),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<{ data: ApiMonitoringNoteResponse }>(res)
  if (!data || !data.data) throw new ApiError('unexpected', 'Response data missing')
  return data.data
}

export async function apiExportMonitoringExcel(
  token: string,
  rtId: string,
): Promise<Blob> {
  const res = await authenticatedApiRequest(BASE + '/rw/' + encodeURIComponent(rtId) + '/monitoring/export/excel', {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS * 2) } : {}),
  })
  if (!res.ok) {
    const err = await json<ApiError>(res).catch(() => null)
    throw new ApiError(err?.code ?? 'unexpected', err?.message ?? 'Failed to export monitoring Excel')
  }
  return res.blob()
}

export async function apiExportMonitoringPDF(
  token: string,
  rtId: string,
): Promise<Blob> {
  const res = await authenticatedApiRequest(BASE + '/rw/' + encodeURIComponent(rtId) + '/monitoring/export/pdf', {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS * 2) } : {}),
  })
  if (!res.ok) {
    const err = await json<ApiError>(res).catch(() => null)
    throw new ApiError(err?.code ?? 'unexpected', err?.message ?? 'Failed to export monitoring PDF')
  }
  return res.blob()
}

// ── Monitoring Types ---
export interface ApiMonitoringHousehold {
  household_occupancy_id: string
  house_number: string
  note?: string | null
  note_created_at?: string | null
  note_created_by?: string | null
  note_updated_at?: string | null
}

export interface ApiMonitoringListResponse {
  households: ApiMonitoringHousehold[]
  total: number
  eval_date?: string
}

export function normalizeMonitoringResponse(response: {
  data?: ApiMonitoringHousehold[]
  households?: ApiMonitoringHousehold[]
  total?: number
  eval_date?: string
} | null): ApiMonitoringListResponse {
  const households = response?.data ?? response?.households
  if (!Array.isArray(households)) throw new ApiError('unexpected', 'Monitoring list missing from response')
  return {
    households,
    total: typeof response?.total === 'number' ? response.total : households.length,
    eval_date: response?.eval_date,
  }
}

export interface ApiMonitoringNoteRequest {
  note: string
}

export interface ApiMonitoringNoteResponse {
  household_occupancy_id: string
  house_number: string
  note: string
  created_by?: string | null
  updated_by?: string | null
  created_at?: string | null
  updated_at?: string | null
}

// =============================================================================
// COMMUNITY MODULE (Beranda, Kegiatan, Pengumuman, Banner)
// =============================================================================

export interface CropRect {
  x: number
  y: number
  width: number
  height: number
}

export interface FocalPoint {
  x: number
  y: number
}

export interface ImageTransform {
  scale: number
  position_x: number
  position_y: number
}

export interface ImageConfig {
  url?: string | null
  crop?: CropRect | null
  focal_point?: FocalPoint | null
  zoom?: number
  transform?: ImageTransform | null
}

export interface GradientConfig {
  from: string
  to: string
  angle?: number
  glow?: boolean
}

export interface BannerStyleConfig {
  version?: number
  background_type: 'color' | 'image'
  background_color?: string
  gradient?: GradientConfig | null
  image?: ImageConfig | null
  overlay_opacity?: number
  show_detail?: boolean
}

export interface CommunityAdditionalLink {
  title: string
  url: string
}

export interface CommunityOrganizerContact {
  name: string
  type: 'phone' | 'email'
  value: string
}

export interface CommunityActivity {
  id: string
  rt_id: string
  title: string
  description?: string | null
  poster_url?: string | null
  starts_at: string
  ends_at?: string | null
  publish_starts_at?: string | null
  publish_ends_at?: string | null
  location?: string | null
  location_latitude?: number | null
  location_longitude?: number | null
  location_address?: string | null
  additional_links?: CommunityAdditionalLink[]
  organizer?: string | null
  organizer_contacts?: CommunityOrganizerContact[]
  status: 'upcoming' | 'ongoing' | 'completed' | 'cancelled'
  publication_status: 'draft' | 'published'
  show_on_banner: boolean
  style_config?: BannerStyleConfig | null
  archived_at?: string | null
  created_by?: string | null
  updated_by?: string | null
  created_at: string
  updated_at: string
}

export interface CommunityAnnouncement {
  id: string
  rt_id: string
  title: string
  body: string
  image_url?: string | null
  deep_link?: string | null
  location_latitude?: number | null
  location_longitude?: number | null
  location_address?: string | null
  additional_links?: CommunityAdditionalLink[]
  organizer_contacts?: CommunityOrganizerContact[]
  template_id?: string | null
  scheduled_start?: string | null
  scheduled_end?: string | null
  publish_starts_at?: string | null
  publish_ends_at?: string | null
  priority: number
  display_order: number
  status: 'draft' | 'scheduled' | 'active' | 'expired' | 'archived'
  is_permanent?: boolean
  style_config?: BannerStyleConfig | null
  published_at?: string | null
  created_by?: string | null
  updated_by?: string | null
  created_at: string
  updated_at: string
}

export interface BannerTemplate {
  id: string
  rt_id?: string | null
  name: string
  category: string
  title_template: string
  body_template: string
  image_url?: string | null
  default_priority: number
  is_system: boolean
  is_active: boolean
}

export interface CommunityBanner {
  id: string
  rt_id: string
  source_type: 'announcement' | 'activity' | 'iuran_reminder' | 'custom'
  source_id?: string | null
  template_id?: string | null
  title: string
  body?: string | null
  image_url?: string | null
  deep_link?: string | null
  start_at?: string | null
  end_at?: string | null
  priority: number
  display_order: number
  is_pinned: boolean
  is_active: boolean
  style_config?: BannerStyleConfig | null
  created_at: string
  updated_at: string
}

export interface OrgMember {
  user_id: string
  membership_id: string
  full_name: string
  jabatan: string
  house_number?: string | null
  phone?: string | null
  avatar_url?: string | null
}

export interface OrgNode {
  position: string
  position_label: string
  level: number
  parent_position?: string
  members: OrgMember[]
}

export interface OrganizationStructure {
  rt_id: string
  rt_name: string
  rt_number: string
  rw_number: string
  nodes: OrgNode[]
}

export interface SecurityOfficer {
  user_id: string
  membership_id?: string
  rt_id?: string
  resident_id?: string
  full_name: string
  shift_name: string
  shift_start: string
  shift_end: string
  status: string
  phone_number?: string | null
  email?: string | null
  is_active?: boolean
  avatar_path?: string | null
  avatar_thumb_path?: string | null
}

export interface SecurityOnDutyInfo {
  is_available: boolean
  message: string
  officers: SecurityOfficer[]
}

export interface HomeDashboardData {
  greeting: string
  user_full_name: string
  user_role: string
  user_jabatan: string
  rt_name: string
  rt_number: string
  rw_number: string
  banners: CommunityBanner[]
  upcoming_activities: CommunityActivity[]
  organization: OrganizationStructure
  security_on_duty: SecurityOnDutyInfo
}

export async function apiGetHomeDashboard(token: string): Promise<HomeDashboardData> {
  const res = await authenticatedApiRequest(BASE + '/home/dashboard', {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<HomeDashboardData>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export type CommunityPagination = { page: number; per_page: number; total: number; total_pages: number }

export async function apiListActivities(
  token: string,
  params?: { status?: string; publication_status?: string; page?: number; page_size?: number }
): Promise<{ data: CommunityActivity[]; pagination: CommunityPagination }> {
  const q = new URLSearchParams()
  if (params?.status) q.set('status', params.status)
  if (params?.publication_status) q.set('publication_status', params.publication_status)
  if (params?.page) q.set('page', String(params.page))
  if (params?.page_size) q.set('page_size', String(params.page_size))
  const qs = q.toString() ? `?${q.toString()}` : ''

  const res = await authenticatedApiRequest(BASE + '/activities' + qs, {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<{ data: CommunityActivity[]; pagination: CommunityPagination }>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function apiGetActivity(token: string, id: string): Promise<CommunityActivity> {
  const res = await authenticatedApiRequest(BASE + `/activities/${id}`, {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<CommunityActivity>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function apiCreateActivity(token: string, payload: any): Promise<CommunityActivity> {
  const res = await authenticatedApiRequest(BASE + '/activities', {
    method: 'POST',
    headers: {
      Authorization: `Bearer ${token}`,
      'Content-Type': 'application/json',
    },
    body: JSON.stringify(payload),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<CommunityActivity>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function apiUpdateActivity(token: string, id: string, payload: any): Promise<CommunityActivity> {
  const res = await authenticatedApiRequest(BASE + `/activities/${id}`, {
    method: 'PUT',
    headers: {
      Authorization: `Bearer ${token}`,
      'Content-Type': 'application/json',
    },
    body: JSON.stringify(payload),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<CommunityActivity>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function apiPublishActivity(token: string, id: string): Promise<void> {
  await authenticatedApiRequest(BASE + `/activities/${id}/publish`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
}

export async function apiCancelActivity(token: string, id: string): Promise<void> {
  await authenticatedApiRequest(BASE + `/activities/${id}/cancel`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
}

export async function apiDeleteActivity(token: string, id: string): Promise<void> {
  await authenticatedApiRequest(BASE + `/activities/${id}`, {
    method: 'DELETE',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
}

export async function apiArchiveActivity(token: string, id: string): Promise<void> {
  await authenticatedApiRequest(BASE + `/activities/${id}/archive`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
}

export async function apiUnarchiveActivity(token: string, id: string): Promise<void> {
  await authenticatedApiRequest(BASE + `/activities/${id}/unarchive`, {
    method: 'PATCH',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
}

export async function apiListAnnouncements(
  token: string,
  params?: { status?: string; page?: number; page_size?: number }
): Promise<{ data: CommunityAnnouncement[]; pagination: CommunityPagination }> {
  const q = new URLSearchParams()
  if (params?.status) q.set('status', params.status)
  if (params?.page) q.set('page', String(params.page))
  if (params?.page_size) q.set('page_size', String(params.page_size))
  const qs = q.toString() ? `?${q.toString()}` : ''

  const res = await authenticatedApiRequest(BASE + '/announcements' + qs, {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<{ data: CommunityAnnouncement[]; pagination: CommunityPagination }>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function apiGetAnnouncement(token: string, id: string): Promise<CommunityAnnouncement> {
  const res = await authenticatedApiRequest(BASE + `/announcements/${id}`, {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<CommunityAnnouncement>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function apiCreateAnnouncement(token: string, payload: any): Promise<CommunityAnnouncement> {
  const res = await authenticatedApiRequest(BASE + '/announcements', {
    method: 'POST',
    headers: {
      Authorization: `Bearer ${token}`,
      'Content-Type': 'application/json',
    },
    body: JSON.stringify(payload),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<CommunityAnnouncement>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function apiUpdateAnnouncement(token: string, id: string, payload: any): Promise<CommunityAnnouncement> {
  const res = await authenticatedApiRequest(BASE + `/announcements/${id}`, {
    method: 'PUT',
    headers: {
      Authorization: `Bearer ${token}`,
      'Content-Type': 'application/json',
    },
    body: JSON.stringify(payload),
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<CommunityAnnouncement>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function apiPublishAnnouncement(token: string, id: string): Promise<void> {
  await authenticatedApiRequest(BASE + `/announcements/${id}/publish`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
}

export async function apiArchiveAnnouncement(token: string, id: string): Promise<void> {
  await authenticatedApiRequest(BASE + `/announcements/${id}/archive`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
}

export async function apiDeleteAnnouncement(token: string, id: string): Promise<void> {
  await authenticatedApiRequest(BASE + `/announcements/${id}`, {
    method: 'DELETE',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
}

export async function apiListBannerTemplates(token: string): Promise<BannerTemplate[]> {
  const res = await authenticatedApiRequest(BASE + '/banner-templates', {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<{ data: BannerTemplate[] }>(res)
  return data?.data || []
}

export async function apiListBanners(token: string): Promise<CommunityBanner[]> {
  const res = await authenticatedApiRequest(BASE + '/banners', {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<{ data: CommunityBanner[] }>(res)
  return data?.data || []
}

// Extract the storage key form (community/<rt>/<category>/<file>) from a
// stored image reference, which may be the full API path or the raw key.
export function communityImageKey(ref: string): string {
  const marker = '/api/v1/community/images/'
  const idx = ref.indexOf(marker)
  const raw = idx >= 0 ? ref.slice(idx + marker.length) : ref
  return raw.replace(/^\/+/, '')
}

// Fetch a community image with a Bearer token (content managers viewing
// draft/archived content). Images the caller may not see return an error.
export async function apiGetCommunityImageBlob(
  token: string,
  ref: string,
): Promise<{ blob: Blob; contentType: string }> {
  const key = communityImageKey(ref)
  const res = await authenticatedApiRequest(BASE + '/community/images/' + key, {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  if (!res.ok) {
    const bodyErr = await json<ApiError>(res).catch(() => null)
    throw new ApiError(bodyErr?.code || 'unexpected', bodyErr?.message || 'Failed to fetch image')
  }
  const blob = await res.blob()
  const contentType = res.headers.get('content-type') || 'image/jpeg'
  return { blob, contentType }
}

const communityImageSignCache = new Map<string, { url: string; expires_at: number }>()
const inFlightCommunityImageSigns = new Map<string, Promise<{ url: string; expires_at: number }>>()

export function apiInvalidateCommunityImageSignCache(key?: string): void {
  if (key) {
    const k = communityImageKey(key)
    communityImageSignCache.delete(k)
    inFlightCommunityImageSigns.delete(k)
  } else {
    communityImageSignCache.clear()
    inFlightCommunityImageSigns.clear()
  }
}

// Request a short-lived signed URL for a community image. The backend only
// issues a signature after the caller passes the same content authorization
// as the Bearer mode of the image endpoint. Used for <img> rendering.
// Responses are cached in-memory and deduplicated in-flight to prevent redundant signing requests.
export async function apiSignCommunityImage(token: string, key: string): Promise<{ url: string; expires_at: number }> {
  const normKey = communityImageKey(key)
  const cached = communityImageSignCache.get(normKey)
  if (cached && Date.now() < cached.expires_at * 1000 - 30_000) {
    return cached
  }
  const inFlight = inFlightCommunityImageSigns.get(normKey)
  if (inFlight) {
    return inFlight
  }

  const signPromise = (async () => {
    try {
      const res = await authenticatedApiRequest(BASE + '/community/images/sign', {
        method: 'POST',
        headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
        body: JSON.stringify({ key: normKey }),
        ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
      })
      const data = await json<{ url: string; expires_at: number }>(res)
      if (!res.ok || !data) throw new ApiError('unexpected', 'Failed to authorize image')
      communityImageSignCache.set(normKey, data)
      return data
    } finally {
      inFlightCommunityImageSigns.delete(normKey)
    }
  })()

  inFlightCommunityImageSigns.set(normKey, signPromise)
  return signPromise
}

export async function apiGetOrganizationStructure(token: string): Promise<OrganizationStructure> {
  const res = await authenticatedApiRequest(BASE + '/organization-structure', {
    method: 'GET',
    headers: { Authorization: `Bearer ${token}` },
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<OrganizationStructure>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}

export async function apiUploadCommunityImage(
  token: string,
  file: File,
  category?: string
): Promise<{ status: string; image_url: string; key: string }> {
  const formData = new FormData()
  formData.append('file', file)
  if (category) {
    formData.append('category', category)
  }

  const res = await authenticatedApiRequest(BASE + '/community/upload', {
    method: 'POST',
    headers: { Authorization: `Bearer ${token}` },
    body: formData,
    ...(typeof AbortSignal !== 'undefined' ? { signal: AbortSignal.timeout(TIMEOUT_MS) } : {}),
  })
  const data = await json<{ status: string; image_url: string; key: string }>(res)
  if (!data) throw new ApiError('unexpected', 'Response data missing')
  return data
}
