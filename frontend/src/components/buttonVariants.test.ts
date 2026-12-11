import fs from 'node:fs'
import path from 'node:path'
import { describe, expect, it } from 'vitest'
import {
  SF_BTN_CANCEL,
  SF_BTN_DESTRUCTIVE,
  SF_BTN_POSITIVE,
  cancelButtonProps,
  destructiveButtonProps,
  positiveButtonProps,
} from './buttonVariants'

const tokensCss = fs.readFileSync(
  path.resolve(__dirname, '../styles/tokens.css'),
  'utf8',
)
const globalCss = fs.readFileSync(
  path.resolve(__dirname, '../styles/global.css'),
  'utf8',
)

describe('Frontend Button Color Standardization (Semantic Tokens & Variants)', () => {
  it('defines green positive, red cancel, and separate destructive design tokens in tokens.css', () => {
    // Positive / Confirm — Green
    expect(tokensCss).toContain('--sf-btn-positive-bg: #16a34a;')
    expect(tokensCss).toContain('--sf-btn-positive-bg-hover: #15803d;')
    expect(tokensCss).toContain('--sf-btn-positive-bg-active: #166534;')
    expect(tokensCss).toContain('--sf-btn-positive-text: #ffffff;')
    expect(tokensCss).toContain('--sf-btn-positive-focus:')

    // Cancel / Dismiss — Red
    expect(tokensCss).toContain('--sf-btn-cancel-bg: #dc2626;')
    expect(tokensCss).toContain('--sf-btn-cancel-bg-hover: #b91c1c;')
    expect(tokensCss).toContain('--sf-btn-cancel-bg-active: #991b1b;')
    expect(tokensCss).toContain('--sf-btn-cancel-text: #ffffff;')
    expect(tokensCss).toContain('--sf-btn-cancel-focus:')

    // Warning / Special Action — Orange
    expect(tokensCss).toContain('--sf-btn-warning-bg: #ea580c;')
    expect(tokensCss).toContain('--sf-btn-warning-bg-hover: #c2410c;')
    expect(tokensCss).toContain('--sf-btn-warning-bg-active: #9a3412;')
    expect(tokensCss).toContain('--sf-btn-warning-text: #ffffff;')
    expect(tokensCss).toContain('--sf-btn-warning-focus:')

    // Destructive — Separate token
    expect(tokensCss).toContain('--sf-btn-destructive-bg: var(--sf-danger);')
    expect(tokensCss).toContain('--sf-btn-destructive-bg-hover:')
    expect(tokensCss).toContain('--sf-btn-destructive-bg-active:')
  })

  it('defines full interactive states (normal, hover, active, focus-visible, disabled) in global.css', () => {
    for (const selector of [
      '.sf-btn-positive',
      '.ant-btn.sf-btn-positive',
      '.sf-btn-positive:hover:not(:disabled)',
      '.sf-btn-positive:active:not(:disabled)',
      '.sf-btn-positive:focus-visible',
      '.sf-btn-positive:disabled',
      '.sf-btn-cancel',
      '.ant-btn.sf-btn-cancel',
      '.sf-btn-cancel:hover:not(:disabled)',
      '.sf-btn-cancel:active:not(:disabled)',
      '.sf-btn-cancel:focus-visible',
      '.sf-btn-cancel:disabled',
      '.sf-btn-danger:hover:not(:disabled)',
      '.sf-btn-danger:active:not(:disabled)',
      '.sf-btn-danger:focus-visible',
      '.sf-btn-danger:disabled',
    ]) {
      expect(globalCss).toContain(selector)
    }

    // Ensure correction modal AntD default overrides do not clobber semantic buttons
    expect(globalCss).toContain(
      '.sf-correction-detail-modal .ant-btn-default:not(.sf-btn-cancel):not(.sf-btn-positive)',
    )
  })

  it('provides consistent Ant Design ButtonProps helpers and keeps destructive separate from positive', () => {
    const pos = positiveButtonProps({ loading: true, className: 'extra-cls' })
    expect(pos.type).toBe('primary')
    expect(pos.loading).toBe(true)
    expect(pos.className).toBe(`${SF_BTN_POSITIVE} extra-cls`)
    expect(pos.danger).toBeUndefined()

    const cancel = cancelButtonProps({ disabled: true })
    expect(cancel.disabled).toBe(true)
    expect(cancel.className).toBe(SF_BTN_CANCEL)
    expect(cancel.className).not.toContain(SF_BTN_POSITIVE)

    const destructive = destructiveButtonProps({ loading: true })
    expect(destructive.danger).toBe(true)
    expect(destructive.type).toBe('primary')
    expect(destructive.className ?? '').not.toContain(SF_BTN_POSITIVE)
    expect(SF_BTN_DESTRUCTIVE).toBe('sf-btn-danger')
  })

  it('enforces semantic classes across standardized modals without turning destructive actions green', () => {
    const readSrc = (rel: string) =>
      fs.readFileSync(path.resolve(__dirname, '..', rel), 'utf8')

    // Activity & Announcement modals: Batal -> cancel, Submit -> positive
    const activityModal = readSrc('features/kegiatan/ActivityModal.tsx')
    expect(activityModal).toContain('className="sf-btn sf-btn-cancel"')
    expect(activityModal).toContain('className="sf-btn sf-btn-positive"')

    const announcementModal = readSrc('features/pengumuman/AnnouncementModal.tsx')
    expect(announcementModal).toContain('className="sf-btn sf-btn-cancel"')
    expect(announcementModal).toContain('className="sf-btn sf-btn-positive"')

    // NotificationScreen: Batal -> cancel, Simpan / Ya, Kirim Sekarang -> positive, Ya, Hapus -> danger
    const notif = readSrc('features/notification/NotificationScreen.tsx')
    expect(notif).toContain('className="sf-btn-cancel"')
    expect(notif).toContain('className="sf-btn-positive"')
    expect(notif).toContain('className="sf-btn-danger"')

    // TenantBackupTab: Delete keeps danger: true + cancelButtonProps, Restore uses positiveButtonProps
    const tenantBackup = readSrc('features/backup/TenantBackupTab.tsx')
    expect(tenantBackup).toContain('okButtonProps={{ danger: true, loading: deleting }}')
    expect(tenantBackup).toContain('cancelButtonProps={cancelButtonProps({ disabled: deleting })}')
    expect(tenantBackup).toContain('okButtonProps={positiveButtonProps({ loading: restoring })}')

    // UI refinements: Patrol inputs, Kegiatan/Pengumuman Simpan, KAS semantic buttons, Warga Reset Password & Ubah
    const patrol = readSrc('features/keamanan/PatrolPage.tsx')
    expect(patrol).toContain('className="sf-form-input"')
    expect(activityModal).not.toContain('Simpan Perubahan')
    expect(announcementModal).not.toContain('Simpan Perubahan')

    const kasIncome = readSrc('features/kas/KasIncome.tsx')
    expect(kasIncome).toContain('className="sf-btn sf-btn-cancel"')
    expect(kasIncome).toContain('className="sf-btn sf-btn-positive"')
    const kasExpense = readSrc('features/kas/KasExpense.tsx')
    expect(kasExpense).toContain('className="sf-btn sf-btn-cancel"')
    expect(kasExpense).toContain('className="sf-btn sf-btn-positive"')

    const residentDetail = readSrc('features/warga/ResidentDetail.tsx')
    expect(residentDetail).toContain('className="sf-btn-warning"')
    expect(residentDetail).toContain("style={{ marginRight: 'auto' }}")

    const specialForm = readSrc('features/warga/SpecialResidentForm.tsx')
    expect(specialForm).not.toContain('Ubah Petugas\n')
  })
})
