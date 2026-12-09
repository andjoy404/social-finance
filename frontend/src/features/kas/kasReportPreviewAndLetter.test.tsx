import { describe, it, expect } from 'vitest'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import {
  buildKasReport,
  buildTransactionDetailRows,
  KAS_WEB_PAPER_DIMENSIONS_MM,
  KAS_WEB_PAPER_FORMAT,
} from './kasReportModel'
import { generateKasReportPdf } from './kasReportExport'
import { FIXTURE } from './kasReportFixture'

describe('KAS RT/RW Web Preview & US Letter Regression', () => {
  it('uses US Letter (8.5 x 11 inches = 215.9 x 279.4 mm) as default PDF paper size', async () => {
    expect(KAS_WEB_PAPER_FORMAT).toBe('letter')
    expect(KAS_WEB_PAPER_DIMENSIONS_MM).toEqual({ width: 215.9, height: 279.4 })

    const model = buildKasReport({
      transactions: FIXTURE,
      openingBalance: '2000000.00',
      apiClosingBalance: '3200000.00',
      period: '2026-10',
      identity: { orgName: 'Cluster Urena', rtLabel: 'RT 02', rwLabel: 'RW 016' },
      generatedAt: new Date('2026-10-23T00:00:00Z'),
    })

    const doc = await generateKasReportPdf(model, FIXTURE)
    const widthMm = doc.internal.pageSize.getWidth()
    const heightMm = doc.internal.pageSize.getHeight()

    expect(widthMm).toBeCloseTo(215.9, 0)
    expect(heightMm).toBeCloseTo(279.4, 0)
  })

  it('preserves ALL posted transactions up to the last item in buildTransactionDetailRows', () => {
    const many = Array.from({ length: 50 }, (_, i) => ({
      ...FIXTURE[3],
      id: `tx-${i + 1}`,
      description: `Transaksi Pengeluaran #${i + 1}`,
      amount: `${10000 + (i + 1) * 1000}.00`,
    }))
    const combined = [FIXTURE[0], ...many]
    const rows = buildTransactionDetailRows(combined)

    // 1 accumulated Iuran Warga + 50 expense rows = 51 rows
    expect(rows).toHaveLength(51)
    expect(rows[0].uraian).toBe('Akumulasi Iuran Warga')
    expect(rows[50].uraian).toBe('Transaksi Pengeluaran #50')
    expect(rows[50].kreditCents).toBe((10000 + 50 * 1000) * 100)
  })

  it('configures US Letter @page for KAS RT & RW without altering MonitoringScreen A4', () => {
    const globalCss = readFileSync(resolve(__dirname, '../../styles/global.css'), 'utf8')
    const rwKasCss = readFileSync(resolve(__dirname, '../rw/RwKasReport.css'), 'utf8')
    const monitoringCss = readFileSync(resolve(__dirname, '../monitoring/MonitoringScreen.css'), 'utf8')

    expect(globalCss).toContain('width: 215.9mm')
    expect(globalCss).toContain('min-height: 279.4mm')
    expect(globalCss).toContain('@page kas-letter { size: letter portrait; margin: 12mm; }')
    expect(rwKasCss).toContain('size: letter portrait')
    expect(monitoringCss).toContain('size: A4 portrait')
  })
})
