import { describe, it, expect, vi } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import {
  BannerStyleEditor,
  computeDynamicMaxScale,
  computePanBounds,
  resolveBannerImageTransform,
} from './BannerStyleEditor'
import type { BannerStyleConfig } from '@/app/api'

describe('BannerStyleEditor — Unified Image Transform (Pan Direction, 1.0x Min, Dynamic Max)', () => {
  it('normalizes legacy sub-1.0 scale to 1.0 and renders center-anchored contain + translate + scale CSS', () => {
    const onChange = vi.fn()
    const legacySaved: BannerStyleConfig = {
      version: 1,
      background_type: 'image',
      image: {
        url: 'data:image/png;base64,iVBORw0KGgo=',
        zoom: 0.6,
        focal_point: { x: 0.5, y: 0.5 },
        transform: { scale: 0.6, position_x: 50, position_y: 50 },
      },
      overlay_opacity: 0.35,
      show_detail: true,
    }

    expect(resolveBannerImageTransform(legacySaved).scale).toBe(1.0)

    const savedZoomed: BannerStyleConfig = {
      ...legacySaved,
      image: {
        url: 'data:image/png;base64,iVBORw0KGgo=',
        zoom: 3.0,
        focal_point: { x: 0.75, y: 0.25 },
        transform: { scale: 3.0, position_x: 75, position_y: 25 },
      },
    }

    render(<BannerStyleEditor value={savedZoomed} onChange={onChange} />)

    const preview = screen.getByAltText('Preview') as HTMLImageElement
    expect(preview.style.objectFit).toBe('contain')
    expect(preview.style.objectPosition).toBe('center center')
    // normX = +0.5, normY = -0.5, halfExcess = (3-1)/2 = 1.0 => translate(50%, -50%) scale(3)
    expect(preview.style.transform).toBe('translate(50%, -50%) scale(3)')
    expect(preview.style.transformOrigin).toBe('center center')
  })

  it('enforces 1.0x minimum, removes 0.5x preset, provides 5.0x preset, supports direct drag direction, and resets to 1.0x', () => {
    const onChange = vi.fn()
    const initial: BannerStyleConfig = {
      version: 1,
      background_type: 'image',
      image: {
        url: 'data:image/png;base64,iVBORw0KGgo=',
        zoom: 1.0,
        focal_point: { x: 0.5, y: 0.5 },
        transform: { scale: 1.0, position_x: 50, position_y: 50 },
      },
      overlay_opacity: 0.35,
      show_detail: true,
    }

    render(<BannerStyleEditor value={initial} onChange={onChange} />)

    const zoomOutBtn = screen.getByLabelText('Zoom Out') as HTMLButtonElement
    const slider = screen.getByLabelText('Zoom Slider') as HTMLInputElement

    expect(slider.min).toBe('1')
    expect(slider.max).toBe('5')
    expect(zoomOutBtn.disabled).toBe(true)
    expect(screen.queryByText('0.5x')).toBeNull()
    expect(screen.getByText('5.0x')).toBeTruthy()

    // Click 5.0x preset
    fireEvent.click(screen.getByText('5.0x'))
    expect(onChange).toHaveBeenLastCalledWith(
      expect.objectContaining({
        image: expect.objectContaining({
          zoom: 5,
          transform: { scale: 5, position_x: 50, position_y: 50 },
        }),
      }),
    )

    // Direct drag: pointer right (+dx) -> position_x INCREASES; pointer down (+dy) -> position_y INCREASES
    const viewport = screen.getByTestId('banner-transform-viewport')
    fireEvent.pointerDown(viewport, { clientX: 100, clientY: 100, pointerId: 1 })
    fireEvent.pointerMove(viewport, { clientX: 164, clientY: 136, pointerId: 1 })
    fireEvent.pointerUp(viewport, { pointerId: 1 })
    const afterDragRightDown =
      onChange.mock.calls[onChange.mock.calls.length - 1]?.[0]?.image?.transform
    expect(afterDragRightDown.position_x).toBeGreaterThan(50)
    expect(afterDragRightDown.position_y).toBeGreaterThan(50)

    // Drag left (-dx) & up (-dy) -> position_x & position_y DECREASE
    fireEvent.pointerDown(viewport, { clientX: 200, clientY: 200, pointerId: 2 })
    fireEvent.pointerMove(viewport, { clientX: 100, clientY: 100, pointerId: 2 })
    fireEvent.pointerUp(viewport, { pointerId: 2 })
    const afterDragLeftUp =
      onChange.mock.calls[onChange.mock.calls.length - 1]?.[0]?.image?.transform
    expect(afterDragLeftUp.position_x).toBeLessThan(afterDragRightDown.position_x)
    expect(afterDragLeftUp.position_y).toBeLessThan(afterDragRightDown.position_y)

    // Reset restores defaults (1.0, 50, 50) without deleting image URL
    fireEvent.click(screen.getByText('Reset Posisi & Zoom'))
    expect(onChange).toHaveBeenLastCalledWith(
      expect.objectContaining({
        background_type: 'image',
        image: expect.objectContaining({
          url: 'data:image/png;base64,iVBORw0KGgo=',
          zoom: 1,
          transform: { scale: 1, position_x: 50, position_y: 50 },
        }),
      }),
    )
  })

  it('computes dynamic max zoom to fill viewport width for portrait, square, landscape, and ultra-tall images', () => {
    // Landscape 16:9 -> 5.0x base max
    expect(computeDynamicMaxScale(640, 360)).toBe(5.0)
    // Square 1:1 -> widthFill = 1.78 -> 5.0x base max
    expect(computeDynamicMaxScale(480, 480)).toBe(5.0)
    // Portrait 9:16 -> widthFill = 3.16 -> 5.0x base max (covers 158% of width)
    expect(computeDynamicMaxScale(360, 640)).toBe(5.0)
    // Ultra-tall Android screenshot 9:28 (360x1120) -> widthFill = 5.53 -> dynamic max 7.0x > 5.0x!
    expect(computeDynamicMaxScale(360, 1120)).toBeGreaterThan(5.53)
    expect(computeDynamicMaxScale(360, 1120)).toBe(7.0)

    // Pan bounds prevent horizontal whitespace on portrait 9:16 at 3.16x
    const portraitAtFill = computePanBounds(3.16, 360, 640)
    expect(portraitAtFill.minX).toBeCloseTo(50, 0)
    expect(portraitAtFill.maxX).toBeCloseTo(50, 0)
    expect(portraitAtFill.minY).toBe(0)
    expect(portraitAtFill.maxY).toBe(100)
  })
})
