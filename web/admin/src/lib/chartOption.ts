/**
 * A chart tile's data → ECharts options (docs/CHART-TILES.md C9). The web and the phone draw
 * charts from this one function, so they look and behave the same; it is plain TypeScript with
 * no React or DOM. jarvis-node-mobile keeps the same file at src/charts/chartOption.ts.
 * shortcut: copied between the two repos, with the same tests; move it to a shared package if
 * it starts to drift.
 */
export type ChartKind = 'line' | 'bar'
export const CHART_KINDS: readonly string[] = ['line', 'bar']

export interface ChartSeries {
  label: string
  /** [epoch ms, value]; null is a gap, drawn as a break (C3). */
  points: [number, number | null][]
}

export interface ChartData {
  kind: ChartKind
  unit: string
  series: ChartSeries[]
}

/** The few colours a chart takes from each app's theme. */
export interface ChartTheme {
  dark: boolean
  text: string
  muted: string
  grid: string
  surface: string
  fontFamily?: string
  /** The chart's width in px, once known: the legend's rows (legendRows) depend on it. */
  width?: number
}

/** One palette for both apps (C7), readable on light and dark surfaces. */
export const CHART_PALETTE = {
  light: ['#7E57C2', '#00897B', '#E65100', '#C2185B'],
  dark: ['#B39DDB', '#4DB6AC', '#FFB74D', '#F48FB1'],
}

const HOUR = 3_600_000

export function formatValue(v: number): string {
  return Math.abs(v) >= 100 ? v.toFixed(0) : String(Math.round(v * 10) / 10)
}

/** The spacing of a chart's points: an hour, a day, or finer. */
function step(d: ChartData): number {
  const ts = d.series.flatMap((s) => s.points.map((p) => p[0])).sort((a, b) => a - b)
  let min = Infinity
  for (let i = 1; i < ts.length; i++) if (ts[i] > ts[i - 1]) min = Math.min(min, ts[i] - ts[i - 1])
  return min === Infinity ? HOUR : min
}

/** A point's time as people read it, in the viewer's time zone: "Mon 3:00 PM", "Mon, Dec 15". */
export function timeLabel(ms: number, stepMs: number, short = false): string {
  const d = new Date(ms)
  if (stepMs >= 20 * HOUR) {
    return short
      ? d.toLocaleDateString(undefined, { weekday: 'short' })
      : d.toLocaleDateString(undefined, { weekday: 'short', month: 'short', day: 'numeric' })
  }
  const time = d.toLocaleTimeString(undefined, { hour: 'numeric', minute: stepMs >= HOUR ? undefined : '2-digit' })
  return short ? time : `${d.toLocaleDateString(undefined, { weekday: 'short' })} ${time}`
}

/** "Bedroom, last 24 hours: 63 to 69.5 °F, now 66.8 °F": the chart's accessible label (Q9). */
export function chartSummary(title: string, d: ChartData): string {
  const unit = d.unit ? ` ${d.unit}` : ''
  return `${title}. ` + d.series
    .map((s) => {
      const vals = s.points.map((p) => p[1]).filter((v): v is number => v !== null)
      if (!vals.length) return `${s.label}: no readings`
      return `${s.label}: ${formatValue(Math.min(...vals))} to ${formatValue(Math.max(...vals))}${unit}, last ${formatValue(vals[vals.length - 1])}${unit}`
    })
    .join('. ')
}

export function isChartData(x: unknown): x is ChartData {
  const d = x as ChartData
  return !!d && CHART_KINDS.includes(d.kind) && Array.isArray(d.series) && d.series.length > 0 &&
    d.series.every((s) => Array.isArray(s?.points))
}

/**
 * How many rows a legend of these labels wraps to at this width (12px text, a 10px swatch, 10px
 * gaps). Estimated, so the plot can start below the legend: ECharts reserves no room for one, and
 * a paging legend draws no items in the phone's SVG renderer.
 */
export function legendRows(labels: string[], width = 300): number {
  let rows = 1
  let x = 0
  for (const l of labels) {
    const w = 10 + 5 + l.length * 6.8 + 10
    if (x > 0 && x + w > width) {
      rows++
      x = 0
    }
    x += w
  }
  return rows
}

export function chartOption(d: ChartData, t: ChartTheme): Record<string, unknown> {
  const many = d.series.length > 1
  const st = step(d)
  const unit = d.unit ? ` ${d.unit}` : ''
  const axisLabel = { color: t.muted, fontSize: 11, fontFamily: t.fontFamily, hideOverlap: true }
  const bar = d.kind === 'bar'
  // Bars sit on a category axis, one per bucket, so every bucket gets its label.
  const times = bar ? [...new Set(d.series.flatMap((s) => s.points.map((p) => p[0])))].sort((a, b) => a - b) : []
  return {
    animationDuration: 250,
    textStyle: { fontFamily: t.fontFamily, color: t.text },
    color: t.dark ? CHART_PALETTE.dark : CHART_PALETTE.light,
    // The plot starts below every row of the legend (3 or 4 sensors wrap on a narrow tile).
    grid: { left: 4, right: 8, top: many ? 8 + 20 * legendRows(d.series.map((s) => s.label), t.width) : 10, bottom: 4, containLabel: true },
    legend: many
      ? { top: 0, left: 0, right: 0, icon: 'roundRect', itemWidth: 10, itemHeight: 10, itemGap: 10, textStyle: { color: t.text, fontSize: 12 } }
      : undefined,
    tooltip: {
      trigger: 'axis',
      confine: true,
      backgroundColor: t.surface,
      borderColor: t.grid,
      textStyle: { color: t.text, fontSize: 12 },
      axisPointer: { type: bar ? 'shadow' : 'line' },
      valueFormatter: (v: number | null) => (v == null ? 'No reading' : `${formatValue(v)}${unit}`),
    },
    xAxis: bar
      ? {
          type: 'category',
          data: times,
          axisLine: { lineStyle: { color: t.grid } },
          axisTick: { show: false },
          axisLabel: { ...axisLabel, formatter: (v: string) => timeLabel(Number(v), st, true) },
          axisPointer: { label: { formatter: (p: { value: string }) => timeLabel(Number(p.value), st) } },
        }
      : {
          type: 'time',
          axisLine: { lineStyle: { color: t.grid } },
          axisTick: { show: false },
          splitLine: { show: false },
          axisLabel,
          axisPointer: { label: { formatter: (p: { value: number }) => timeLabel(p.value, st) } },
        },
    yAxis: {
      type: 'value',
      scale: !bar, // a temperature line needn't start at 0; bars must
      splitNumber: 3,
      splitLine: { lineStyle: { color: t.grid, type: 'dashed' } },
      axisLabel: { ...axisLabel, formatter: (v: number) => `${formatValue(v)}${d.unit.length <= 2 ? d.unit : ''}` },
    },
    series: d.series.map((s) =>
      bar
        ? {
            name: s.label,
            type: 'bar',
            data: times.map((t) => s.points.find((p) => p[0] === t)?.[1] ?? null),
            barMaxWidth: 18,
            itemStyle: { borderRadius: [3, 3, 0, 0] },
          }
        : { name: s.label, type: 'line', data: s.points, showSymbol: false, connectNulls: false, lineStyle: { width: 2 } },
    ),
  }
}
