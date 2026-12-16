import { describe, expect, it } from 'vitest'
import { CHART_PALETTE, chartOption, chartSummary, isChartData, legendRows, type ChartData, type ChartTheme } from './chartOption'

const t0 = Date.UTC(2026, 11, 15, 12)
const H = 3_600_000
const theme = { dark: false, text: '#111', muted: '#555', grid: '#ddd', surface: '#fff' }
const line: ChartData = { kind: 'line', unit: '°F', series: [
  { label: 'Bedroom', points: [[t0, 66], [t0 + H, 67.25]] },
  { label: 'Outside', points: [[t0, null], [t0 + H, 41]] },
] }
// eslint-disable-next-line @typescript-eslint/no-explicit-any
const opt = (d: ChartData, t: ChartTheme = theme) => chartOption(d, t) as any

describe('chartOption', () => {
  it('draws a line over time with its gaps, a legend for 2 series, and the palette of the theme', () => {
    const o = opt(line)
    expect(o.xAxis.type).toBe('time')
    expect(o.series[1]).toMatchObject({ type: 'line', connectNulls: false, data: [[t0, null], [t0 + H, 41]] })
    expect(o.legend).toBeDefined()
    expect(o.grid.top).toBe(28) // one legend row above the plot
    expect(o.color).toEqual(CHART_PALETTE.light)
    expect(opt(line, { ...theme, dark: true }).color).toEqual(CHART_PALETTE.dark)
    expect(opt({ ...line, series: [line.series[0]] }).legend).toBeUndefined()
    expect(o.tooltip.valueFormatter(41)).toBe('41 °F')
    expect(o.tooltip.valueFormatter(null)).toBe('No reading')
  })

  it('starts the plot below a legend that wraps', () => {
    const three = ['Bedroom temperature', 'Outside temperature', 'Thermostat']
    expect(legendRows(three, 700)).toBe(1)
    expect(legendRows(three, 300)).toBe(2)
    expect(legendRows(['A very long sensor name indeed', 'Another long sensor name', 'Third'], 200)).toBe(3)
    const d: ChartData = { ...line, series: three.map((label) => ({ label, points: [[t0, 1]] })) }
    expect(opt(d, { ...theme, width: 300 }).grid.top).toBe(48)
    expect(opt(d, { ...theme, width: 700 }).grid.top).toBe(28)
  })

  it('puts bars on one category per bucket, from 0, every bucket labelled', () => {
    const d: ChartData = { kind: 'bar', unit: 'kWh', series: [{ label: 'Power', points: [[t0 + 24 * H, 21.5], [t0, 18.2]] }] }
    const o = opt(d)
    expect(o.xAxis.type).toBe('category')
    expect(o.xAxis.data).toEqual([t0, t0 + 24 * H])
    expect(o.series[0].data).toEqual([18.2, 21.5])
    expect(o.yAxis.scale).toBe(false)
  })

  it('summarises each series for screen readers', () => {
    expect(chartSummary('Temperature', line)).toBe('Temperature. Bedroom: 66 to 67.3 °F, last 67.3 °F. Outside: 41 to 41 °F, last 41 °F')
    expect(chartSummary('T', { kind: 'line', unit: '', series: [{ label: 'X', points: [[t0, null]] }] })).toBe('T. X: no readings')
  })

  it('knows only the kinds it draws', () => {
    expect(isChartData(line)).toBe(true)
    expect(isChartData({ ...line, kind: 'pie' })).toBe(false)
    expect(isChartData({ kind: 'line', unit: '', series: [] })).toBe(false)
  })
})
