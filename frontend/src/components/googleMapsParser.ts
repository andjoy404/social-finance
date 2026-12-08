export interface ParsedGoogleMapsCoordinates {
  ok: true
  latitude: number
  longitude: number
}

export interface ParsedGoogleMapsError {
  ok: false
  isShortUrl?: boolean
  error: string
}

export type GoogleMapsParseResult =
  | ParsedGoogleMapsCoordinates
  | ParsedGoogleMapsError

const GOOGLE_HOST_REGEX = /^(?:(?:www|maps|m)\.)?google\.[a-z]{2,3}(?:\.[a-z]{2})?$/i
const COORD_PAIR_REGEX =
  /^\s*(?:loc:)?(-?\d+(?:\.\d+)?)\s*,\s*(-?\d+(?:\.\d+)?)(?:\s|$|\(|\/)/
const PATH_AT_COORD_REGEX = /\/@(-?\d+(?:\.\d+)?),(-?\d+(?:\.\d+)?)(?:,|\/|$)/
const DATA_PIN_COORD_REGEX = /!3d(-?\d+(?:\.\d+)?)!4d(-?\d+(?:\.\d+)?)/

export function isValidLatLngRange(lat: number, lng: number): boolean {
  return (
    Number.isFinite(lat) &&
    Number.isFinite(lng) &&
    lat >= -90 &&
    lat <= 90 &&
    lng >= -180 &&
    lng <= 180
  )
}

export function parseCoordinateNumber(raw: string): number | null {
  const trimmed = raw.trim()
  if (!trimmed) return null
  if (!/^-?\d+(?:\.\d+)?$/.test(trimmed)) return null
  const num = Number(trimmed)
  if (!Number.isFinite(num)) return null
  return num
}

function validateExtractedPair(latStr: string, lngStr: string): GoogleMapsParseResult {
  const lat = Number(latStr)
  const lng = Number(lngStr)
  if (!Number.isFinite(lat) || !Number.isFinite(lng)) {
    return { ok: false, error: 'Koordinat pada link Google Maps tidak valid.' }
  }
  if (lat < -90 || lat > 90 || lng < -180 || lng > 180) {
    return {
      ok: false,
      error:
        'Koordinat di dalam link berada di luar rentang valid (Latitude -90..90, Longitude -180..180).',
    }
  }
  return { ok: true, latitude: lat, longitude: lng }
}

function safeDecode(value: string): string {
  try {
    return decodeURIComponent(value)
  } catch {
    return value
  }
}

function isShortGoogleMapsUrl(url: URL): boolean {
  const host = url.hostname.toLowerCase()
  if (host === 'maps.app.goo.gl') return true
  if (host === 'goo.gl' && url.pathname.toLowerCase().startsWith('/maps')) return true
  return false
}

function isRecognizedGoogleMapsUrl(url: URL): boolean {
  const host = url.hostname.toLowerCase()
  if (!GOOGLE_HOST_REGEX.test(host)) return false
  if (host.startsWith('maps.')) return true
  return url.pathname.toLowerCase().startsWith('/maps')
}

/**
 * Parses latitude and longitude from recognized Google Maps URLs.
 * Rejects non-Google domains, detects short URLs safely without network calls,
 * ignores zoom parameters, and validates coordinate ranges.
 */
export function parseGoogleMapsUrl(rawInput: string): GoogleMapsParseResult {
  const trimmed = rawInput.trim()
  if (!trimmed) {
    return { ok: false, error: 'Masukkan link Google Maps terlebih dahulu.' }
  }

  let parsed: URL
  try {
    parsed = new URL(trimmed)
  } catch {
    return {
      ok: false,
      error: 'Format URL tidak valid. Pastikan link diawali https://',
    }
  }

  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    return {
      ok: false,
      error: 'Format URL tidak valid. Gunakan link Google Maps http:// atau https://',
    }
  }

  if (isShortGoogleMapsUrl(parsed)) {
    return {
      ok: false,
      isShortUrl: true,
      error:
        'Link pendek Google Maps belum dapat dibaca langsung. Buka link di Google Maps, salin URL lengkapnya, atau masukkan Latitude & Longitude secara manual.',
    }
  }

  if (!isRecognizedGoogleMapsUrl(parsed)) {
    return {
      ok: false,
      error:
        'URL bukan link Google Maps yang dikenali. Gunakan link dari google.com/maps atau maps.google.com.',
    }
  }

  // 1. Check query parameters (q, query, destination, ll, center)
  const paramKeys = ['q', 'query', 'destination', 'll', 'center']
  for (const key of paramKeys) {
    const rawVal = parsed.searchParams.get(key)
    if (!rawVal) continue
    const candidates = [rawVal, safeDecode(rawVal)]
    for (const candidate of candidates) {
      const m = COORD_PAIR_REGEX.exec(candidate)
      if (m) {
        return validateExtractedPair(m[1], m[2])
      }
    }
  }

  // 2. Check place pin data (!3d<lat>!4d<lng>) in pathname/hash/full href
  const decodedPath = safeDecode(parsed.pathname)
  const dataPinMatch =
    DATA_PIN_COORD_REGEX.exec(decodedPath) ||
    DATA_PIN_COORD_REGEX.exec(safeDecode(parsed.hash))
  if (dataPinMatch) {
    return validateExtractedPair(dataPinMatch[1], dataPinMatch[2])
  }

  // 3. Check viewport coordinates (/@lat,lng,zoomz) — strictly ignores zoom
  const pathAtMatch =
    PATH_AT_COORD_REGEX.exec(decodedPath) ||
    PATH_AT_COORD_REGEX.exec(safeDecode(parsed.hash))
  if (pathAtMatch) {
    return validateExtractedPair(pathAtMatch[1], pathAtMatch[2])
  }

  return {
    ok: false,
    error:
      'Koordinat tidak ditemukan pada link Google Maps tersebut. Pastikan link memuat titik koordinat atau masukkan manual.',
  }
}
