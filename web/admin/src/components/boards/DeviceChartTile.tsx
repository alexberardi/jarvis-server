import { lazy, Suspense, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Maximize2, TriangleAlert } from 'lucide-react'
import { CHART_RANGES, getTileData, type BoardTile, type ChartRange, type PackageTileData, type PackageTileEntry } from '@/api/boards'
import Button from '@/components/ui/Button'
import ChoiceGroup from '@/components/ui/ChoiceGroup'
import Dialog from '@/components/ui/Dialog'
import Table, { TBody, TD, TH, THead, TR } from '@/components/ui/Table'
import { chartSummary, formatValue, isChartData, timeLabel, type ChartData } from '@/lib/chartOption'
import { cn } from '@/lib/utils'

// ECharts loads only for boards that show a chart (docs/CHART-TILES.md C9).
const ChartView = lazy(() => import('./ChartView'))

const box = 'flex h-full min-h-24 w-full flex-col gap-2 rounded-card border border-border bg-surface p-3'

type DeviceChart = ChartData & Pick<PackageTileData, 'range' | 'collecting_since'>

/** A device chart's name: its title on the board, else its sensors'. */
function deviceChartTitle(tile: BoardTile, data?: Pick<ChartData, 'series'>): string {
  if (tile.title) return tile.title
  const labels = data?.series.map((s) => s.label) ?? []
  if (labels.length === 0) return 'Chart'
  return labels.length <= 2 ? labels.join(' and ') : `${labels[0]} and ${labels.length - 1} more`
}

const rangeLong = (r?: ChartRange) => CHART_RANGES.find((x) => x.value === r)?.long ?? ''
const hasReadings = (d: ChartData) => d.series.some((s) => s.points.some((p) => p[1] !== null))

/** "Collecting since 9:40 PM" (or a date before today) when recording began inside the range. */
function collecting(d: DeviceChart): string | null {
  const since = d.collecting_since
  const span = { '6h': 6, '24h': 24, '7d': 168, '30d': 720 }[d.range ?? '24h'] * 3_600_000
  if (!since || since <= Date.now() - span) return null
  const at = new Date(since)
  const today = at.toDateString() === new Date().toDateString()
  return `Collecting since ${today ? at.toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' }) : at.toLocaleDateString(undefined, { month: 'short', day: 'numeric' })}`
}

/** No reading yet: the chart starts empty and fills in (C2). */
function Empty() {
  return (
    <p className="flex flex-1 items-center text-small text-text-muted">
      Collecting readings. The first one arrives within 5 minutes.
    </p>
  )
}

interface Props {
  tile: BoardTile
  entry: PackageTileEntry | undefined
  hh: string
  boardId: string
  index: number
}

/**
 * DeviceChartTile is a device chart on a board (docs/CHART-TILES.md step 3): the sensors'
 * recorded readings over the tile's range, drawn by the same ChartView as package charts. Its
 * expand button opens the larger view, with range chips and the readings as a table.
 */
export default function DeviceChartTile({ tile, entry, hh, boardId, index }: Props) {
  const [open, setOpen] = useState(false)
  const data = entry?.data as DeviceChart | undefined
  const title = deviceChartTitle(tile, data && isChartData(data) ? data : undefined)
  if (!entry) return <div className={cn(box, 'motion-safe:animate-pulse')} role="status" aria-label={`${title}: loading`} />
  if (!data || !isChartData(data)) {
    return (
      <div className={box} role="group" aria-label={`${title}: needs a newer version of Jarvis`}>
        <TriangleAlert size={20} aria-hidden className="text-text-muted" />
        <span className="mt-auto truncate text-subheading">{title}</span>
        <span className="text-small text-text-muted">Update Jarvis to see this chart.</span>
      </div>
    )
  }
  const note = collecting(data)
  return (
    <div className={box} role="group" aria-label={title}>
      <div className="flex items-start gap-2">
        <span className="min-w-0 flex-1">
          <span className="block truncate text-subheading" title={title}>{title}</span>
          <span className="block text-caption text-text-muted">{rangeLong(data.range)}</span>
        </span>
        <Button variant="ghost" size="icon" aria-label={`Open ${title}`} onClick={() => setOpen(true)} className="-mt-1 -mr-1">
          <Maximize2 size={16} aria-hidden />
        </Button>
      </div>
      {hasReadings(data) ? (
        <Suspense fallback={<div className="min-h-40 flex-1" />}>
          <ChartView data={data} label={chartSummary(`${title}, ${rangeLong(data.range).toLowerCase()}`, data)} large={tile.size === 'large'} />
        </Suspense>
      ) : <Empty />}
      {note && hasReadings(data) && <p className="text-caption text-text-muted">{note}</p>}
      {open && <ChartDialog title={title} first={data} hh={hh} boardId={boardId} index={index} onClose={() => setOpen(false)} />}
    </div>
  )
}

/** The larger view (C6): range chips that never change the saved board, and the readings as a table (Q9). */
function ChartDialog({ title, first, hh, boardId, index, onClose }: {
  title: string; first: DeviceChart; hh: string; boardId: string; index: number; onClose: () => void
}) {
  const [range, setRange] = useState<ChartRange>(first.range ?? '24h')
  const q = useQuery({
    queryKey: ['boards', hh, boardId, 'chart', index, range],
    queryFn: ({ signal }) => getTileData(hh, boardId, signal, { index, range }),
    enabled: range !== first.range,
    retry: false,
  })
  const fetched = q.data?.[0]?.data as DeviceChart | undefined
  const data = range === first.range ? first : fetched && isChartData(fetched) ? fetched : undefined
  return (
    <Dialog open onClose={onClose} title={title} className="md:max-w-3xl">
      <div className="flex flex-col gap-4">
        <ChoiceGroup legend="Range" value={range} onChange={setRange} options={CHART_RANGES.map((r) => ({ value: r.value, label: r.label }))} />
        {q.isError && range !== first.range ? (
          <p className="text-small text-danger">Couldn’t load this range. Close the chart and try again.</p>
        ) : !data ? (
          <div className="min-h-60 rounded-control bg-surface-alt motion-safe:animate-pulse" role="status" aria-label="Loading" />
        ) : hasReadings(data) ? (
          <>
            <Suspense fallback={<div className="min-h-60" />}>
              <ChartView data={data} label={chartSummary(`${title}, ${rangeLong(range).toLowerCase()}`, data)} large />
            </Suspense>
            {collecting(data) && <p className="text-caption text-text-muted">{collecting(data)}</p>}
            <Readings data={data} />
          </>
        ) : <Empty />}
      </div>
    </Dialog>
  )
}

/** Every reading in the range, newest first, one column per sensor. */
function Readings({ data }: { data: ChartData }) {
  const times = [...new Set(data.series.flatMap((s) => s.points.map((p) => p[0])))].sort((a, b) => b - a)
  const step = times.length > 1 ? times[0] - times[1] : 3_600_000
  const unit = data.unit ? ` ${data.unit}` : ''
  return (
    <details className="group">
      <summary className="cursor-pointer text-small font-medium text-primary">Readings</summary>
      <div className="mt-2 max-h-72 overflow-y-auto">
        <Table caption="Readings, newest first">
          <THead>
            <TR>
              <TH>Time</TH>
              {data.series.map((s) => <TH key={s.label} className="text-right">{s.label}</TH>)}
            </TR>
          </THead>
          <TBody>
            {times.map((t) => (
              <TR key={t}>
                <TD className="whitespace-nowrap">{timeLabel(t, step)}</TD>
                {data.series.map((s) => {
                  const v = s.points.find((p) => p[0] === t)?.[1]
                  return <TD key={s.label} className="text-right tabular-nums">{v == null ? <span className="text-text-muted">No reading</span> : `${formatValue(v)}${unit}`}</TD>
                })}
              </TR>
            ))}
          </TBody>
        </Table>
      </div>
    </details>
  )
}
