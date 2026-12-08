import { useEffect, useRef, useState } from 'react'
import L from 'leaflet'
import 'leaflet/dist/leaflet.css'
import { ExclamationCircleOutlined, LoadingOutlined } from '@ant-design/icons'

const DEFAULT_CENTER: [number, number] = [-6.2088, 106.8456]
const DEFAULT_ZOOM = 12
const SELECTED_ZOOM = 16

function createPinIcon(): L.DivIcon {
  return L.divIcon({
    className: 'sf-map-pin-icon',
    html: `<div style="width:28px;height:28px;display:flex;align-items:center;justify-content:center;transform:translate(-50%,-100%);">
      <svg width="28" height="28" viewBox="0 0 24 24" fill="none" xmlns="http://www.w3.org/2000/svg">
        <path d="M12 2C8.13 2 5 5.13 5 9c0 5.25 7 13 7 13s7-7.75 7-13c0-3.87-3.13-7-7-7z" fill="#7c3aed" stroke="#ffffff" stroke-width="1.8"/>
        <circle cx="12" cy="9" r="2.8" fill="#ffffff"/>
      </svg>
    </div>`,
    iconSize: [0, 0],
    iconAnchor: [0, 0],
  })
}

export interface VisualLocationMapPickerProps {
  latitude: number | null
  longitude: number | null
  onSelectPoint: (lat: number, lng: number) => void
  height?: number
  readOnly?: boolean
}

export function VisualLocationMapPicker({
  latitude,
  longitude,
  onSelectPoint,
  height = 240,
  readOnly = false,
}: VisualLocationMapPickerProps) {
  const containerRef = useRef<HTMLDivElement | null>(null)
  const mapRef = useRef<L.Map | null>(null)
  const markerRef = useRef<L.Marker | null>(null)
  const lastCenteredRef = useRef<{ lat: number; lng: number } | null>(null)
  const onSelectRef = useRef(onSelectPoint)
  onSelectRef.current = onSelectPoint

  const [tilesLoading, setTilesLoading] = useState(true)
  const [tileError, setTileError] = useState(false)

  const hasPoint =
    latitude != null &&
    longitude != null &&
    Number.isFinite(latitude) &&
    Number.isFinite(longitude) &&
    latitude >= -90 &&
    latitude <= 90 &&
    longitude >= -180 &&
    longitude <= 180

  // Initialize Leaflet map once
  useEffect(() => {
    const el = containerRef.current
    if (!el || mapRef.current) return

    const initialCenter: [number, number] = hasPoint
      ? [latitude!, longitude!]
      : DEFAULT_CENTER
    const initialZoom = hasPoint ? SELECTED_ZOOM : DEFAULT_ZOOM

    const map = L.map(el, {
      center: initialCenter,
      zoom: initialZoom,
      zoomControl: true,
      attributionControl: true,
    })

    const tileLayer = L.tileLayer('https://tile.openstreetmap.org/{z}/{x}/{y}.png', {
      maxZoom: 19,
      attribution: '&copy; OpenStreetMap contributors',
    })

    tileLayer.on('loading', () => {
      setTilesLoading(true)
    })
    tileLayer.on('load', () => {
      setTilesLoading(false)
      setTileError(false)
    })
    tileLayer.on('tileerror', () => {
      setTilesLoading(false)
      setTileError(true)
    })
    tileLayer.addTo(map)

    if (!readOnly) {
      map.on('click', (e: L.LeafletMouseEvent) => {
        const lat = Number(e.latlng.lat.toFixed(6))
        const lng = Number(e.latlng.lng.toFixed(6))
        if (
          Number.isFinite(lat) &&
          Number.isFinite(lng) &&
          lat >= -90 &&
          lat <= 90 &&
          lng >= -180 &&
          lng <= 180
        ) {
          onSelectRef.current(lat, lng)
        }
      })
    }

    mapRef.current = map

    // Ensure proper layout inside animated/scrolled modals
    const resizeTimer = window.setTimeout(() => {
      map.invalidateSize()
    }, 120)

    return () => {
      window.clearTimeout(resizeTimer)
      if (markerRef.current) {
        markerRef.current.remove()
        markerRef.current = null
      }
      map.remove()
      mapRef.current = null
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  // Sync marker & camera when coordinates change (manual tap, drag, edit prefill, Current Location, or clear)
  useEffect(() => {
    const map = mapRef.current
    if (!map) return

    if (!hasPoint) {
      lastCenteredRef.current = null
      if (markerRef.current) {
        markerRef.current.remove()
        markerRef.current = null
      }
      return
    }

    const targetLatLng: [number, number] = [latitude!, longitude!]
    if (!markerRef.current) {
      const marker = L.marker(targetLatLng, {
        draggable: !readOnly,
        icon: createPinIcon(),
      })
      if (!readOnly) {
        marker.on('dragend', () => {
          const pos = marker.getLatLng()
          const lat = Number(pos.lat.toFixed(6))
          const lng = Number(pos.lng.toFixed(6))
          if (
            Number.isFinite(lat) &&
            Number.isFinite(lng) &&
            lat >= -90 &&
            lat <= 90 &&
            lng >= -180 &&
            lng <= 180
          ) {
            onSelectRef.current(lat, lng)
          }
        })
      }
      marker.addTo(map)
      markerRef.current = marker
    } else {
      markerRef.current.setLatLng(targetLatLng)
    }

    const prev = lastCenteredRef.current
    if (!prev || prev.lat !== latitude! || prev.lng !== longitude!) {
      lastCenteredRef.current = { lat: latitude!, lng: longitude! }
      const nextZoom = Math.max(map.getZoom(), SELECTED_ZOOM)
      map.setView(targetLatLng, nextZoom, { animate: true })
    }
  }, [hasPoint, latitude, longitude])

  return (
    <div
      data-testid="visual-map-picker"
      data-has-marker={hasPoint ? 'true' : 'false'}
      data-marker-lat={hasPoint ? latitude!.toFixed(6) : ''}
      data-marker-lng={hasPoint ? longitude!.toFixed(6) : ''}
      style={{
        display: 'flex',
        flexDirection: 'column',
        gap: 6,
        width: '100%',
        maxWidth: '100%',
      }}
    >
      {!readOnly && (
        <div
          style={{
            fontSize: 12,
            color: 'var(--sf-text-muted)',
            display: 'flex',
            justifyContent: 'space-between',
            alignItems: 'center',
            gap: 8,
            flexWrap: 'wrap',
          }}
        >
          <span>
            {hasPoint
              ? 'Ketuk titik lain di peta atau seret pin untuk memindahkan lokasi.'
              : 'Belum ada titik terpilih. Ketuk peta untuk menentukan lokasi secara manual atau tekan Ambil Lokasi Saat Ini.'}
          </span>
          {tilesLoading && (
            <span style={{ display: 'inline-flex', alignItems: 'center', gap: 4 }}>
              <LoadingOutlined /> Memuat peta...
            </span>
          )}
        </div>
      )}

      <div
        style={{
          position: 'relative',
          width: '100%',
          height,
          borderRadius: 8,
          overflow: 'hidden',
          border: '1px solid var(--sf-border)',
          background: 'var(--sf-surface)',
          isolation: 'isolate',
        }}
      >
        <div
          ref={containerRef}
          aria-label="Peta pemilihan titik lokasi"
          style={{ width: '100%', height: '100%', zIndex: 0 }}
        />
      </div>

      {tileError && (
        <div
          role="status"
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: 6,
            fontSize: 11,
            color: 'var(--sf-text-muted)',
          }}
        >
          <ExclamationCircleOutlined />
          <span>
            Sebagian tampilan peta gagal dimuat. Anda tetap dapat mengetuk peta atau menggunakan tombol Ambil Lokasi Saat Ini.
          </span>
        </div>
      )}
    </div>
  )
}
