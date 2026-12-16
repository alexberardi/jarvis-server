import { useEffect, useRef, useState } from 'react'
import { BarChart, LineChart } from 'echarts/charts'
import { GridComponent, LegendComponent, TooltipComponent } from 'echarts/components'
import * as echarts from 'echarts/core'
import { SVGRenderer } from 'echarts/renderers'
import { chartOption, type ChartData, type ChartTheme } from '@/lib/chartOption'
import { cn } from '@/lib/utils'

echarts.use([SVGRenderer, LineChart, BarChart, GridComponent, LegendComponent, TooltipComponent])

function readTheme(): ChartTheme {
  const css = getComputedStyle(document.documentElement)
  const v = (n: string) => css.getPropertyValue(n).trim()
  return {
    dark: document.documentElement.classList.contains('dark'),
    text: v('--color-text'), muted: v('--color-text-muted'), grid: v('--color-border'), surface: v('--color-surface'),
    fontFamily: getComputedStyle(document.body).fontFamily,
  }
}

/**
 * ChartView draws a chart tile with ECharts (docs/CHART-TILES.md C9), from the options the
 * phone uses too. Loaded only on boards that show a chart (PackageTile lazy-loads it). The
 * label is the chart's text summary; the drawing itself is hidden from screen readers.
 */
// A large tile draws a taller chart, as on the phone (240 vs 170).
export default function ChartView({ data, label, large = false }: { data: ChartData; label: string; large?: boolean }) {
  const el = useRef<HTMLDivElement>(null)
  const [theme, setTheme] = useState(readTheme)
  useEffect(() => {
    const mo = new MutationObserver(() => setTheme(readTheme()))
    mo.observe(document.documentElement, { attributes: true, attributeFilter: ['class'] })
    return () => mo.disconnect()
  }, [])
  const chart = useRef<echarts.ECharts | null>(null)
  const [width, setWidth] = useState<number>()
  // One chart per tile, made once; a poll's new data only updates it.
  useEffect(() => {
    if (!el.current) return
    const c = echarts.init(el.current, undefined, { renderer: 'svg' })
    chart.current = c
    setWidth(el.current.clientWidth)
    const ro = new ResizeObserver(() => {
      c.resize()
      setWidth(el.current?.clientWidth) // the legend's rows (legendRows)
    })
    ro.observe(el.current)
    return () => { ro.disconnect(); c.dispose(); chart.current = null }
  }, [])
  useEffect(() => {
    // Drawn once the width is known: a later legend height moves the plot mid-animation.
    if (width === undefined) return
    chart.current?.setOption(chartOption(data, { ...theme, width }), { notMerge: true })
  }, [data, theme, width])
  return (
    <div role="img" aria-label={label} className={cn('w-full flex-1', large ? 'min-h-60' : 'min-h-40')}>
      <div ref={el} aria-hidden className={cn('h-full w-full', large ? 'min-h-60' : 'min-h-40')} />
    </div>
  )
}
