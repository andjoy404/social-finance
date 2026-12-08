import { useState } from 'react'
import { describe, it, expect } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import {
  applyAutoListOnInput,
  applyAutoListOnKeyDown,
  detectParagraphDirection,
  parseDescriptionLines,
} from '@/components/descriptionEditorUtils'
import {
  CommunityDescriptionDisplay,
  ExpandableDescriptionField,
} from '@/components/CommunityFormExtras'

function ControlledDescriptionHarness({
  id = 'desc-editor',
  label = 'Deskripsi',
  initial = '',
}: {
  id?: string
  label?: string
  initial?: string
}) {
  const [value, setValue] = useState(initial)
  const [expanded, setExpanded] = useState(false)
  return (
    <div>
      <ExpandableDescriptionField
        id={id}
        label={label}
        value={value}
        onChange={setValue}
        expanded={expanded}
        onToggleExpand={() => setExpanded((v) => !v)}
      />
      <CommunityDescriptionDisplay text={value} />
    </div>
  )
}

describe('Description Editor — RTL/BiDi & Auto Bullets/Numbering', () => {
  it('1-4. detects LTR for Indonesian/English, RTL for Arabic, mixed paragraphs, and numbers/punctuation in RTL', () => {
    expect(detectParagraphDirection('Kerja bakti warga RT 02 pukul 07:00 WIB.')).toBe('ltr')
    expect(detectParagraphDirection('Community meeting at 19:30 WIB.')).toBe('ltr')
    expect(detectParagraphDirection('السلام عليكم ورحمة الله وبركاته')).toBe('rtl')
    // Numbers and punctuation before Arabic still resolve to RTL (UAX #9 skips weak/neutral)
    expect(detectParagraphDirection('1447 هـ - السلام عليكم (19:30)!')).toBe('rtl')
    expect(detectParagraphDirection('• بسم الله الرحمن الرحيم 2026!')).toBe('rtl')
    expect(detectParagraphDirection('1. صلاة التراويح الساعة 19:30')).toBe('rtl')
    // Mixed paragraph starting with Indonesian stays LTR
    expect(detectParagraphDirection('Pengajian rutin (بسم الله الرحمن الرحيم) pukul 20:00 WIB.')).toBe('ltr')
    // Mixed paragraph starting with Arabic stays RTL
    expect(detectParagraphDirection('مرحباً بكم di RT 002 Urena (2026)!')).toBe('rtl')
  })

  it('5. converts `- ` to bullet `• `, continues bullet on Enter, and preserves Arabic RTL inside bullets', () => {
    // Typing `- ` at line start -> `• `
    const converted = applyAutoListOnInput('-', '- ', 2, false)
    expect(converted.handled).toBe(true)
    expect(converted.value).toBe('• ')

    // Pressing Enter on non-empty bullet -> continues with `\n• `
    const enter1 = applyAutoListOnKeyDown('• Bawa sapu', 11, 11, 'Enter')
    expect(enter1.handled).toBe(true)
    expect(enter1.value).toBe('• Bawa sapu\n• ')

    // Arabic bullet item continues bullet on Enter and renders with dir="rtl"
    const arabicEnter = applyAutoListOnKeyDown('• قراءة القرآن', 14, 14, 'Enter')
    expect(arabicEnter.handled).toBe(true)
    expect(arabicEnter.value).toBe('• قراءة القرآن\n• ')

    const blocks = parseDescriptionLines('• Bawa sapu\n• قراءة القرآن 19:30')
    expect(blocks[0]).toEqual({ kind: 'bullet', text: 'Bawa sapu', dir: 'ltr' })
    expect(blocks[1]).toEqual({ kind: 'bullet', text: 'قراءة القرآن 19:30', dir: 'rtl' })
  })

  it('6. continues numbered lists automatically (`1. ` -> `2. ` -> `3. `) including Arabic items', () => {
    const enter1 = applyAutoListOnKeyDown('1. Pembukaan', 12, 12, 'Enter')
    expect(enter1.handled).toBe(true)
    expect(enter1.value).toBe('1. Pembukaan\n2. ')

    const withSecond = '1. Pembukaan\n2. تلاوة القرآن'
    const enter2 = applyAutoListOnKeyDown(withSecond, withSecond.length, withSecond.length, 'Enter')
    expect(enter2.handled).toBe(true)
    expect(enter2.value).toBe('1. Pembukaan\n2. تلاوة القرآن\n3. ')
  })

  it('7. exits bullet and numbered lists on second Enter (empty list item)', () => {
    const bulletExit = applyAutoListOnKeyDown('• Item 1\n• ', 11, 11, 'Enter')
    expect(bulletExit.handled).toBe(true)
    expect(bulletExit.value).toBe('• Item 1\n')
    expect(bulletExit.selectionStart).toBe(9)

    const numExit = applyAutoListOnKeyDown('1. Satu\n2. ', 11, 11, 'Enter')
    expect(numExit.handled).toBe(true)
    expect(numExit.value).toBe('1. Satu\n')
    expect(numExit.selectionStart).toBe(8)
  })

  it('8. exits bullet and numbered lists on Backspace when item is empty', () => {
    const bulletBs = applyAutoListOnKeyDown('• Item 1\n• ', 11, 11, 'Backspace')
    expect(bulletBs.handled).toBe(true)
    expect(bulletBs.value).toBe('• Item 1\n')

    const numBs = applyAutoListOnKeyDown('1. Satu\n2. ', 11, 11, 'Backspace')
    expect(numBs.handled).toBe(true)
    expect(numBs.value).toBe('1. Satu\n')

    // Normal text is NOT intercepted by Backspace or Enter
    expect(applyAutoListOnKeyDown('Halo warga', 10, 10, 'Backspace').handled).toBe(false)
    expect(applyAutoListOnKeyDown('Halo warga', 10, 10, 'Enter').handled).toBe(false)
  })

  it('9. preserves pasted text and newlines without triggering accidental auto-list', () => {
    const pasted = '- baris satu\n- baris dua\n1. angka satu'
    const res = applyAutoListOnInput('', pasted, pasted.length, true)
    expect(res.handled).toBe(false)
    expect(res.value).toBe(pasted)

    // Mid-line `- ` does not trigger bullet conversion
    const midLine = applyAutoListOnInput('Jam 07:00 -', 'Jam 07:00 - ', 12, false)
    expect(midLine.handled).toBe(false)
    expect(midLine.value).toBe('Jam 07:00 - ')
  })

  it('10. renders legacy plain-text descriptions and mixed RTL/LTR paragraphs with per-paragraph dir', () => {
    const legacyContent = [
      'Assalamualaikum wr. wb.',
      'السلام عليكم ورحمة الله وبركاته (1447 هـ)',
      '- Agenda pertama: kerja bakti',
      '- توزيع الصدقة الساعة 09:00',
      '1. Kumpul di pos keamanan',
      '2. الدعاء والاختتام',
    ].join('\n')

    render(<CommunityDescriptionDisplay text={legacyContent} />)
    const container = screen.getByTestId('community-description-display')
    const items = container.querySelectorAll('[data-description-kind]')
    expect(items).toHaveLength(6)
    expect(items[0].getAttribute('dir')).toBe('ltr')
    expect(items[1].getAttribute('dir')).toBe('rtl')
    expect(items[2].getAttribute('data-description-kind')).toBe('bullet')
    expect(items[2].getAttribute('dir')).toBe('ltr')
    expect(items[3].getAttribute('data-description-kind')).toBe('bullet')
    expect(items[3].getAttribute('dir')).toBe('rtl')
    expect(items[4].getAttribute('data-description-kind')).toBe('numbered')
    expect(items[4].getAttribute('dir')).toBe('ltr')
    expect(items[5].getAttribute('data-description-kind')).toBe('numbered')
    expect(items[5].getAttribute('dir')).toBe('rtl')
  })

  it('11. Kegiatan and Pengumuman share identical ExpandableDescriptionField behavior (dir=auto, plaintext bidi, auto-list)', () => {
    const { rerender } = render(
      <ControlledDescriptionHarness id="activity-description" label="Deskripsi" />,
    )

    const exerciseEditor = (id: string) => {
      const textarea = document.getElementById(id) as HTMLTextAreaElement
      expect(textarea).toBeTruthy()
      expect(textarea.getAttribute('dir')).toBe('auto')
      expect(textarea.style.unicodeBidi).toBe('plaintext')
      expect(textarea.style.textAlign).toBe('start')

      // Type `-` then `- `
      fireEvent.change(textarea, { target: { value: '-', selectionStart: 1 } })
      fireEvent.change(textarea, { target: { value: '- ', selectionStart: 2 } })
      expect(textarea.value).toBe('• ')

      // Type item text then press Enter
      fireEvent.change(textarea, { target: { value: '• بسم الله', selectionStart: 10 } })
      textarea.setSelectionRange(10, 10)
      fireEvent.keyDown(textarea, { key: 'Enter' })
      expect(textarea.value).toBe('• بسم الله\n• ')

      // Press Enter on empty bullet -> exit list
      textarea.setSelectionRange(textarea.value.length, textarea.value.length)
      fireEvent.keyDown(textarea, { key: 'Enter' })
      expect(textarea.value).toBe('• بسم الله\n')
    }

    exerciseEditor('activity-description')

    // Re-render for Pengumuman (`announcement-body`) and verify identical behavior
    rerender(
      <ControlledDescriptionHarness key="ann" id="announcement-body" label="Isi Pengumuman" />,
    )
    exerciseEditor('announcement-body')
  })
})
