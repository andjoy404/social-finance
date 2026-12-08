import '@testing-library/jest-dom/vitest'
import { afterEach } from 'vitest'

/**
 * Prevent AbortSignal.timeout from firing during tests.
 * jsdom doesn't natively support AbortSignal.timeout, so we polyfill it
 * with a long-lived signal that never aborts.
 *
 * We use Object.defineProperty (NOT vi.spyOn) so that tests calling
 * vi.restoreAllMocks() never restore the polyfill back to the real
 * implementation.
 */
const neverController = new AbortController()

if (typeof AbortSignal !== 'undefined' && typeof AbortSignal.timeout === 'function') {
  Object.defineProperty(AbortSignal, 'timeout', {
    value: () => neverController.signal as AbortSignal,
    writable: true,
    configurable: true,
    enumerable: false,
  })
}

/**
 * Vitest 5 + jsdom implements URL.createObjectURL via makeCompatBlob, which
 * reads Node's internal `_buffer` property and crashes on jsdom File/Blob
 * instances (`TypeError: Cannot read properties of undefined (reading '_buffer')`).
 * Provide a deterministic, spyable in-memory implementation for tests.
 */
if (typeof URL !== 'undefined') {
  let blobUrlSeq = 0
  Object.defineProperty(URL, 'createObjectURL', {
    value: () => `blob:vitest-mock-${++blobUrlSeq}`,
    writable: true,
    configurable: true,
    enumerable: false,
  })
  Object.defineProperty(URL, 'revokeObjectURL', {
    value: () => {},
    writable: true,
    configurable: true,
    enumerable: false,
  })
  afterEach(() => {
    blobUrlSeq = 0
  })
}
