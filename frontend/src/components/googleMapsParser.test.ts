import { describe, it, expect } from 'vitest'
import {
  isValidLatLngRange,
  parseCoordinateNumber,
  parseGoogleMapsUrl,
} from '@/components/googleMapsParser'

describe('googleMapsParser', () => {
  it('parses ?q=lat,lng on www.google.com and maps.google.com', () => {
    const r1 = parseGoogleMapsUrl('https://www.google.com/maps?q=-6.200000,106.816666')
    expect(r1).toEqual({ ok: true, latitude: -6.2, longitude: 106.816666 })

    const r2 = parseGoogleMapsUrl('https://maps.google.com/?q=-6.200000,106.816666')
    expect(r2).toEqual({ ok: true, latitude: -6.2, longitude: 106.816666 })
  })

  it('parses ?query=lat,lng and ?destination=lat,lng', () => {
    const r1 = parseGoogleMapsUrl('https://www.google.com/maps/search/?api=1&query=-6.200000,106.816666')
    expect(r1).toEqual({ ok: true, latitude: -6.2, longitude: 106.816666 })

    const r2 = parseGoogleMapsUrl('https://www.google.com/maps/dir/?api=1&destination=-6.175392,106.827153')
    expect(r2).toEqual({ ok: true, latitude: -6.175392, longitude: 106.827153 })
  })

  it('parses /maps/@lat,lng,zoom without reading zoom as coordinate', () => {
    const res = parseGoogleMapsUrl('https://www.google.com/maps/@-6.200000,106.816666,17z')
    expect(res).toEqual({ ok: true, latitude: -6.2, longitude: 106.816666 })
  })

  it('parses URL-encoded coordinates and long decimal precision', () => {
    const encoded = parseGoogleMapsUrl('https://www.google.com/maps?q=-6.208812345678%2C106.845678901234')
    expect(encoded).toEqual({
      ok: true,
      latitude: -6.208812345678,
      longitude: 106.845678901234,
    })
  })

  it('parses negative lat and negative lng coordinates', () => {
    const res = parseGoogleMapsUrl('https://www.google.com/maps/@-33.86882,-151.20929,15z')
    expect(res).toEqual({ ok: true, latitude: -33.86882, longitude: -151.20929 })
  })

  it('rejects out-of-range latitude and longitude', () => {
    const badLat = parseGoogleMapsUrl('https://www.google.com/maps?q=95.5,106.816666')
    expect(badLat.ok).toBe(false)

    const badLng = parseGoogleMapsUrl('https://www.google.com/maps?q=-6.2,185.123')
    expect(badLng.ok).toBe(false)
  })

  it('rejects non-Google Maps domains', () => {
    const res = parseGoogleMapsUrl('https://evil.example.com/maps?q=-6.2,106.8')
    expect(res.ok).toBe(false)
  })

  it('rejects Google Maps URLs without coordinates', () => {
    const res = parseGoogleMapsUrl('https://www.google.com/maps?q=Monas+Jakarta')
    expect(res.ok).toBe(false)
  })

  it('handles Google Maps short URLs safely with informative message', () => {
    const s1 = parseGoogleMapsUrl('https://maps.app.goo.gl/abc123XYZ')
    expect(s1.ok).toBe(false)
    if (!s1.ok) {
      expect(s1.isShortUrl).toBe(true)
      expect(s1.error).toMatch(/Link pendek Google Maps/i)
    }

    const s2 = parseGoogleMapsUrl('https://goo.gl/maps/xyz789')
    expect(s2.ok).toBe(false)
    if (!s2.ok) {
      expect(s2.isShortUrl).toBe(true)
    }
  })

  it('rejects malformed URLs and invalid numeric strings', () => {
    expect(parseGoogleMapsUrl('not-a-url').ok).toBe(false)
    expect(parseGoogleMapsUrl('   ').ok).toBe(false)
    expect(parseGoogleMapsUrl('javascript:alert(1)').ok).toBe(false)
    expect(parseCoordinateNumber('abc')).toBeNull()
    expect(parseCoordinateNumber('-6.')).toBeNull()
    expect(parseCoordinateNumber('-6.2088123456')).toBe(-6.2088123456)
    expect(isValidLatLngRange(-90, 180)).toBe(true)
    expect(isValidLatLngRange(-90.1, 0)).toBe(false)
  })
})
