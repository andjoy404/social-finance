// Shared pure utilities for Kegiatan & Pengumuman Deskripsi editor and renderer:
// 1. Unicode Bidirectional (UAX #9 first-strong-character) paragraph direction detection.
// 2. Auto unordered bullets (`- ` -> `• `) and ordered numbering (`1. ` -> `2. `, ...),
//    double-Enter list exit, Backspace on empty list item, and paste safety.

// Strong RTL ranges: Hebrew, Arabic, Syriac, Arabic Supplement, Thaana, NKo,
// Arabic Extended-A/B, Arabic Presentation Forms-A/B.
const STRONG_RTL_CHAR =
  /[\u0590-\u08FF\uFB1D-\uFDFF\uFE70-\uFEFF]/
// Strong LTR ranges: Latin, Greek, Cyrillic, etc.
const STRONG_LTR_CHAR =
  /[A-Za-z\u00C0-\u024F\u0370-\u052F\u1E00-\u1EFF]/

/**
 * Detects paragraph base direction using the first strong directional character
 * (skipping neutral/weak characters such as bullets, digits, punctuation, spaces).
 */
export function detectParagraphDirection(text: string): 'rtl' | 'ltr' {
  for (const ch of text) {
    if (STRONG_RTL_CHAR.test(ch)) return 'rtl'
    if (STRONG_LTR_CHAR.test(ch)) return 'ltr'
  }
  return 'ltr'
}

export interface EditorEditResult {
  value: string
  selectionStart: number
  selectionEnd: number
  handled: boolean
}

const BULLET_LINE_RE = /^([ \t]*)• (.*)$/
const EMPTY_BULLET_RE = /^([ \t]*)•[ \t]*$/
const NUMBERED_LINE_RE = /^([ \t]*)(\d+)\. (.*)$/
const EMPTY_NUMBERED_RE = /^([ \t]*)(\d+)\.[ \t]*$/
const DASH_SPACE_PREFIX_RE = /^([ \t]*)- $/

function getCurrentLineBounds(value: string, cursor: number): { lineStart: number; lineEnd: number } {
  const safeCursor = Math.max(0, Math.min(cursor, value.length))
  const prevNewline = value.lastIndexOf('\n', safeCursor - 1)
  const lineStart = prevNewline === -1 ? 0 : prevNewline + 1
  const nextNewline = value.indexOf('\n', safeCursor)
  const lineEnd = nextNewline === -1 ? value.length : nextNewline
  return { lineStart, lineEnd }
}

/**
 * Transforms `- ` typed at the start of a line into `• ` (unordered bullet).
 * Skips transformation on paste or multi-character insertions so pasted text
 * and newlines are never corrupted.
 */
export function applyAutoListOnInput(
  prevValue: string,
  nextValue: string,
  selectionStart: number,
  isPaste: boolean,
): EditorEditResult {
  if (isPaste) {
    return { value: nextValue, selectionStart, selectionEnd: selectionStart, handled: false }
  }
  // Only trigger when user typed a single space character (`-` followed by ` `).
  if (nextValue.length !== prevValue.length + 1) {
    return { value: nextValue, selectionStart, selectionEnd: selectionStart, handled: false }
  }
  if (selectionStart <= 0 || nextValue[selectionStart - 1] !== ' ') {
    return { value: nextValue, selectionStart, selectionEnd: selectionStart, handled: false }
  }

  const { lineStart } = getCurrentLineBounds(nextValue, selectionStart)
  const beforeCursorOnLine = nextValue.slice(lineStart, selectionStart)
  const match = DASH_SPACE_PREFIX_RE.exec(beforeCursorOnLine)
  if (!match) {
    return { value: nextValue, selectionStart, selectionEnd: selectionStart, handled: false }
  }

  const indent = match[1]
  const replacement = `${indent}• `
  const updated =
    nextValue.slice(0, lineStart) + replacement + nextValue.slice(selectionStart)
  const nextCursor = lineStart + replacement.length
  return {
    value: updated,
    selectionStart: nextCursor,
    selectionEnd: nextCursor,
    handled: true,
  }
}

/**
 * Handles `Enter` and `Backspace` for auto bullets & numbering:
 * - Enter on non-empty bullet (`• item`) -> continues with `\n• `.
 * - Enter on empty bullet (`• `) -> exits list by clearing the empty marker.
 * - Enter on non-empty numbered item (`1. item`) -> continues with `\n2. `.
 * - Enter on empty numbered item (`2. `) -> exits list by clearing the empty marker.
 * - Backspace on empty bullet or empty numbered prefix -> removes the entire prefix to exit list.
 */
export function applyAutoListOnKeyDown(
  value: string,
  selectionStart: number,
  selectionEnd: number,
  key: string,
): EditorEditResult {
  if (key !== 'Enter' && key !== 'Backspace') {
    return { value, selectionStart, selectionEnd, handled: false }
  }

  const { lineStart, lineEnd } = getCurrentLineBounds(value, selectionStart)
  const fullLine = value.slice(lineStart, lineEnd)

  if (key === 'Backspace') {
    // Only intercept collapsed cursor sitting at the end of an empty list marker.
    if (selectionStart !== selectionEnd || selectionStart !== lineEnd) {
      return { value, selectionStart, selectionEnd, handled: false }
    }
    if (EMPTY_BULLET_RE.test(fullLine) || EMPTY_NUMBERED_RE.test(fullLine)) {
      const updated = value.slice(0, lineStart) + value.slice(lineEnd)
      return {
        value: updated,
        selectionStart: lineStart,
        selectionEnd: lineStart,
        handled: true,
      }
    }
    return { value, selectionStart, selectionEnd, handled: false }
  }

  // key === 'Enter'
  // 1. Empty bullet or empty numbered item -> exit list (clear marker on this line).
  if (
    selectionStart === selectionEnd &&
    (EMPTY_BULLET_RE.test(fullLine) || EMPTY_NUMBERED_RE.test(fullLine))
  ) {
    const updated = value.slice(0, lineStart) + value.slice(lineEnd)
    return {
      value: updated,
      selectionStart: lineStart,
      selectionEnd: lineStart,
      handled: true,
    }
  }

  // 2. Non-empty bullet line -> insert `\n<indent>• ` at cursor.
  const bulletMatch = BULLET_LINE_RE.exec(fullLine)
  if (bulletMatch) {
    const indent = bulletMatch[1]
    const prefixLen = indent.length + 2 // `• `
    if (selectionStart < lineStart + prefixLen) {
      return { value, selectionStart, selectionEnd, handled: false }
    }
    const insertion = `\n${indent}• `
    const updated = value.slice(0, selectionStart) + insertion + value.slice(selectionEnd)
    const nextCursor = selectionStart + insertion.length
    return {
      value: updated,
      selectionStart: nextCursor,
      selectionEnd: nextCursor,
      handled: true,
    }
  }

  // 3. Non-empty numbered line -> insert `\n<indent><n+1>. ` at cursor.
  const numMatch = NUMBERED_LINE_RE.exec(fullLine)
  if (numMatch) {
    const indent = numMatch[1]
    const num = Number.parseInt(numMatch[2], 10)
    const prefixLen = indent.length + numMatch[2].length + 2 // `<n>. `
    if (!Number.isFinite(num) || selectionStart < lineStart + prefixLen) {
      return { value, selectionStart, selectionEnd, handled: false }
    }
    const insertion = `\n${indent}${num + 1}. `
    const updated = value.slice(0, selectionStart) + insertion + value.slice(selectionEnd)
    const nextCursor = selectionStart + insertion.length
    return {
      value: updated,
      selectionStart: nextCursor,
      selectionEnd: nextCursor,
      handled: true,
    }
  }

  return { value, selectionStart, selectionEnd, handled: false }
}

export type DescriptionLineBlock =
  | { kind: 'empty' }
  | { kind: 'bullet'; text: string; dir: 'rtl' | 'ltr' }
  | { kind: 'numbered'; marker: string; text: string; dir: 'rtl' | 'ltr' }
  | { kind: 'paragraph'; text: string; dir: 'rtl' | 'ltr' }

/**
 * Parses a plain-text description into display blocks while preserving
 * 100% compatibility with legacy plain-text content (including `- ` bullets,
 * `• ` bullets, `1. ` numbered lines, and mixed Arabic/Latin paragraphs).
 */
export function parseDescriptionLines(raw: string): DescriptionLineBlock[] {
  const normalized = raw.replace(/\r\n/g, '\n')
  return normalized.split('\n').map((line): DescriptionLineBlock => {
    if (line.trim().length === 0) {
      return { kind: 'empty' }
    }
    const bulletMatch = /^[ \t]*(?:•|-)[ \t]+(.+)$/.exec(line)
    if (bulletMatch) {
      const content = bulletMatch[1]
      return { kind: 'bullet', text: content, dir: detectParagraphDirection(content) }
    }
    const numMatch = /^[ \t]*(\d+\.)[ \t]+(.+)$/.exec(line)
    if (numMatch) {
      const marker = numMatch[1]
      const content = numMatch[2]
      return { kind: 'numbered', marker, text: content, dir: detectParagraphDirection(content) }
    }
    return { kind: 'paragraph', text: line, dir: detectParagraphDirection(line) }
  })
}
