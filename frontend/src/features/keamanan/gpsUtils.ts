/**
 * GPS geometry, client-side pre-check (mirroring backend OR + per-location
 * accuracy rule), and browser file download utilities for FE/Web Keamanan.
 *
 * IMPORTANT: Client-side checks are UX guidance only. The Go backend remains
 * the sole authoritative validator for attendance, RBAC, and RT isolation.
 */

export interface ActiveGpsPoint {
  id: string
  name: string
  latitude: number
  longitude: number
  radius_meters: number
  is_active: boolean
}

export interface GpsEvaluationResult {
  valid: boolean
  matchedLocation?: ActiveGpsPoint
  matchedDistanceMeters?: number
  nearestLocation?: ActiveGpsPoint
  nearestDistanceMeters?: number
  effectiveAccuracyLimit?: number
  reason?: 'invalid_coordinates' | 'no_active_location' | 'outside_radius' | 'poor_accuracy'
  message: string
}

const EARTH_RADIUS_METERS = 6371000

export function isValidCoordinate(lat: number, lon: number): boolean {
  return (
    Number.isFinite(lat) &&
    Number.isFinite(lon) &&
    lat >= -90 &&
    lat <= 90 &&
    lon >= -180 &&
    lon <= 180
  )
}

export function haversineMeters(
  lat1: number,
  lon1: number,
  lat2: number,
  lon2: number,
): number {
  const toRad = (deg: number) => (deg * Math.PI) / 180
  const dLat = toRad(lat2 - lat1)
  const dLon = toRad(lon2 - lon1)
  const a =
    Math.sin(dLat / 2) * Math.sin(dLat / 2) +
    Math.cos(toRad(lat1)) *
      Math.cos(toRad(lat2)) *
      Math.sin(dLon / 2) *
      Math.sin(dLon / 2)
  const c = 2 * Math.atan2(Math.sqrt(a), Math.sqrt(1 - a))
  return EARTH_RADIUS_METERS * c
}

/**
 * Mirrors backend validation:
 * EXISTS active location WHERE distance <= loc.radius_meters
 *   AND accuracy <= MAX(rtMaxAccuracyMeters, loc.radius_meters)
 */
export function evaluateGpsAgainstLocations(
  lat: number,
  lon: number,
  accuracyMeters: number,
  rtMaxAccuracyMeters: number,
  locations: ActiveGpsPoint[],
): GpsEvaluationResult {
  if (!isValidCoordinate(lat, lon) || !Number.isFinite(accuracyMeters) || accuracyMeters < 0) {
    return {
      valid: false,
      reason: 'invalid_coordinates',
      message: 'Koordinat atau akurasi GPS tidak valid.',
    }
  }

  const active = locations.filter((l) => l.is_active)
  if (active.length === 0) {
    return {
      valid: false,
      reason: 'no_active_location',
      message: 'Belum ada lokasi GPS aktif yang dikonfigurasi untuk RT ini.',
    }
  }

  let nearest: ActiveGpsPoint | undefined
  let nearestDist = Infinity
  let bestMatch: ActiveGpsPoint | undefined
  let bestMatchDist = Infinity
  let accFailedLoc: ActiveGpsPoint | undefined
  let accFailedDist = Infinity
  let accFailedLimit = rtMaxAccuracyMeters

  for (const loc of active) {
    const d = haversineMeters(lat, lon, loc.latitude, loc.longitude)
    if (d < nearestDist) {
      nearestDist = d
      nearest = loc
    }
    if (d <= loc.radius_meters) {
      const effectiveLimit = Math.max(rtMaxAccuracyMeters, loc.radius_meters)
      if (accuracyMeters <= effectiveLimit) {
        if (d < bestMatchDist) {
          bestMatchDist = d
          bestMatch = loc
        }
      } else if (d < accFailedDist) {
        accFailedDist = d
        accFailedLoc = loc
        accFailedLimit = effectiveLimit
      }
    }
  }

  if (bestMatch) {
    const effectiveLimit = Math.max(rtMaxAccuracyMeters, bestMatch.radius_meters)
    return {
      valid: true,
      matchedLocation: bestMatch,
      matchedDistanceMeters: bestMatchDist,
      nearestLocation: nearest,
      nearestDistanceMeters: nearestDist,
      effectiveAccuracyLimit: effectiveLimit,
      message: `Dalam radius ${bestMatch.name} (${bestMatchDist.toFixed(1)} m / ${bestMatch.radius_meters} m).`,
    }
  }

  if (accFailedLoc) {
    return {
      valid: false,
      nearestLocation: accFailedLoc,
      nearestDistanceMeters: accFailedDist,
      effectiveAccuracyLimit: accFailedLimit,
      reason: 'poor_accuracy',
      message: `Akurasi GPS terlalu rendah (${accuracyMeters.toFixed(1)} m, batas maksimal untuk ${accFailedLoc.name} adalah ${accFailedLimit} m).`,
    }
  }

  return {
    valid: false,
    nearestLocation: nearest,
    nearestDistanceMeters: nearestDist,
    effectiveAccuracyLimit: nearest ? Math.max(rtMaxAccuracyMeters, nearest.radius_meters) : rtMaxAccuracyMeters,
    reason: 'outside_radius',
    message: nearest
      ? `Di luar radius lokasi aktif. Terdekat: ${nearest.name} (${nearestDist.toFixed(1)} m / batas ${nearest.radius_meters} m).`
      : 'Lokasi Anda berada di luar radius pos jaga aktif.',
  }
}

export function buildExportPeriodSlug(dateFrom?: string, dateTo?: string): string {
  const from = (dateFrom ?? '').trim()
  const to = (dateTo ?? '').trim()
  if (from && to) {
    return from === to ? from : `${from}_sd_${to}`
  }
  if (from) return `mulai-${from}`
  if (to) return `sampai-${to}`
  return 'semua-periode'
}

export function extractFilenameFromContentDisposition(
  headerValue: string | null,
  fallback: string,
): string {
  if (!headerValue) return fallback
  const utf8Match = /filename\*\s*=\s*UTF-8''([^;\r\n]+)/i.exec(headerValue)
  if (utf8Match && utf8Match[1]) {
    try {
      const decoded = decodeURIComponent(utf8Match[1].trim()).replace(/[/\\]/g, '_')
      if (decoded && !decoded.includes('..')) return decoded
    } catch {
      // fall through to standard filename=
    }
  }
  const match = /filename="?([^";\r\n]+)"?/i.exec(headerValue)
  if (!match || !match[1]) return fallback
  const cleaned = match[1].trim().replace(/[/\\]/g, '_')
  if (!cleaned || cleaned.includes('..')) return fallback
  return cleaned
}

export function triggerBrowserBlobDownload(blob: Blob, filename: string): void {
  const url = URL.createObjectURL(blob)
  try {
    const a = document.createElement('a')
    a.href = url
    a.download = filename
    a.style.display = 'none'
    document.body.appendChild(a)
    a.click()
    document.body.removeChild(a)
  } finally {
    setTimeout(() => URL.revokeObjectURL(url), 1000)
  }
}

export function friendlyExportErrorMessage(
  errOrStatus: unknown,
  serverMessageOrFallback?: string,
): string {
  let status = 0
  let message = serverMessageOrFallback
  if (typeof errOrStatus === 'number') {
    status = errOrStatus
  } else if (errOrStatus && typeof errOrStatus === 'object') {
    if ('status' in errOrStatus && typeof (errOrStatus as { status?: unknown }).status === 'number') {
      status = (errOrStatus as { status: number }).status
    }
    if (errOrStatus instanceof Error && errOrStatus.message) {
      message = errOrStatus.message
    }
  }
  switch (status) {
    case 400:
      return message || 'Filter atau parameter laporan tidak valid.'
    case 401:
      return 'Sesi Anda telah berakhir. Silakan login kembali.'
    case 403:
      return message || 'Anda tidak memiliki izin untuk mengekspor laporan ini.'
    case 500:
      return 'Server gagal membuat file laporan. Silakan coba lagi.'
    default:
      return message || 'Gagal mengunduh laporan. Silakan coba lagi.'
  }
}
