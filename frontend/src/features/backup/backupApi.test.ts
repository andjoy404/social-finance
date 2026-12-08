import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError, clearSessionPair, persistSessionPair } from '@/app/api'
import { apiGetBackupOverview, apiRetryTenantRestore } from './backupApi'

describe('Backup API authentication & retry contracts', () => {
  afterEach(() => {
    clearSessionPair()
    vi.unstubAllGlobals()
  })

  it('sends the current access token on the initial request', async () => {
    persistSessionPair({ accessToken: 'backup-access-token', refreshToken: 'refresh-token' })
    const fetchMock = vi.fn().mockResolvedValue(new Response('{}', { status: 200 }))
    vi.stubGlobal('fetch', fetchMock)

    await apiGetBackupOverview()

    const init = fetchMock.mock.calls[0][1] as RequestInit
    expect((init.headers as Record<string, string>).Authorization).toBe('Bearer backup-access-token')
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })

  it('apiRetryTenantRestore sends NO acknowledgment body by default', async () => {
    persistSessionPair({ accessToken: 'tok-1', refreshToken: 'ref-1' })
    const fetchMock = vi.fn().mockResolvedValue(new Response('{"id":"j-1","status":"pending"}', { status: 202 }))
    vi.stubGlobal('fetch', fetchMock)

    await apiRetryTenantRestore('j-1')

    expect(fetchMock).toHaveBeenCalledTimes(1)
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit]
    expect(url).toContain('/tenants/restores/j-1/retry')
    expect(init.method).toBe('POST')
    expect(init.body).toBeUndefined()
  })

  it('apiRetryTenantRestore sends acknowledge_legacy_recovery=true only when explicitly requested', async () => {
    persistSessionPair({ accessToken: 'tok-1', refreshToken: 'ref-1' })
    const fetchMock = vi.fn().mockResolvedValue(new Response('{"id":"j-legacy","status":"pending"}', { status: 202 }))
    vi.stubGlobal('fetch', fetchMock)

    await apiRetryTenantRestore('j-legacy', { acknowledgeLegacyRecovery: true })

    expect(fetchMock).toHaveBeenCalledTimes(1)
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit]
    expect(url).toContain('/tenants/restores/j-legacy/retry')
    expect(init.method).toBe('POST')
    expect(init.body).toBe(JSON.stringify({ acknowledge_legacy_recovery: true }))
    expect((init.headers as Record<string, string>)['Content-Type']).toBe('application/json')
  })

  it('preserves HTTP status code on ApiError for 409 Conflict responses', async () => {
    persistSessionPair({ accessToken: 'tok-1', refreshToken: 'ref-1' })
    const fetchMock = vi.fn().mockResolvedValue(
      new Response(JSON.stringify({ error: { code: 'conflict', message: 'requires acknowledge_legacy_recovery=true' } }), {
        status: 409,
        headers: { 'Content-Type': 'application/json' },
      }),
    )
    vi.stubGlobal('fetch', fetchMock)

    await expect(apiRetryTenantRestore('j-legacy')).rejects.toSatisfy((err: unknown) => {
      return err instanceof ApiError && err.status === 409 && err.code === 'conflict'
    })
  })
})
