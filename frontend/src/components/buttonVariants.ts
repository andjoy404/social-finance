import type { ButtonProps } from 'antd'

/**
 * Semantic button class names backed by CSS design tokens in `styles/tokens.css`
 * and `styles/global.css`:
 *
 * - Positive / Confirm (Green): Simpan, OK, Ya, Setuju, Konfirmasi, Terapkan,
 *   Kirim, Buat, Tambahkan, Perbarui, Selesai, Lanjutkan (confirmation).
 * - Cancel / Dismiss (Red): Batal, Tutup, Tidak, Cancel, Batalkan, Urungkan,
 *   Keluar dari dialog tanpa menyimpan.
 * - Destructive (Separate): Hapus, Delete, Tolak, Cabut, Reversal.
 */
export const SF_BTN_POSITIVE = 'sf-btn-positive'
export const SF_BTN_CANCEL = 'sf-btn-cancel'
export const SF_BTN_DESTRUCTIVE = 'sf-btn-danger'

function mergeClassName(base: string, extra?: string): string {
  return extra ? `${base} ${extra}`.trim() : base
}

/** Ant Design ButtonProps for semantic Positive / Confirm actions (Green). */
export function positiveButtonProps(extra?: ButtonProps): ButtonProps {
  return {
    type: 'primary',
    ...extra,
    className: mergeClassName(SF_BTN_POSITIVE, extra?.className),
  }
}

/** Ant Design ButtonProps for semantic Cancel / Dismiss actions (Red). */
export function cancelButtonProps(extra?: ButtonProps): ButtonProps {
  return {
    ...extra,
    className: mergeClassName(SF_BTN_CANCEL, extra?.className),
  }
}

/** Ant Design ButtonProps for semantic Destructive actions (Separate red danger). */
export function destructiveButtonProps(extra?: ButtonProps): ButtonProps {
  return {
    type: 'primary',
    danger: true,
    ...extra,
    className: mergeClassName(extra?.className ?? '', undefined),
  }
}
