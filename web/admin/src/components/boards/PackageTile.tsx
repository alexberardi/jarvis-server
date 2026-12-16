import { createElement, lazy, Suspense, useEffect, useState } from 'react'
import { toast } from 'sonner'
import { CloudOff, TriangleAlert } from 'lucide-react'
import type { BoardTile, PackageTileData, PackageTileEntry, TileButton } from '@/api/boards'
import { sendCallback } from '@/api/callbacks'
import { awaitCallback } from '@/lib/awaitCallback'
import { Button, Dialog } from '@/components/ui'
import { errorMessage } from '@/lib/errors'
import { commandLabel, countdownText, packageIcon } from '@/lib/packageTiles'
import { chartSummary, isChartData } from '@/lib/chartOption'
import { formatServerTime } from '@/lib/time'
import { cn } from '@/lib/utils'

/**
 * PackageTile is a package's board tile (docs/PACKAGE-TILES.md): its data in one of the four
 * shapes core owns (value, list, status, chart, or a notice in their place), up to two buttons that run
 * the command's callbacks like a notification's (and up to two on each list row, B3), and the loading, offline, not installed and error
 * states (P5, P8). The data comes from the board's one tile-data query (BoardPage).
 */

// ECharts loads only for boards that show a chart (docs/CHART-TILES.md C9).
const ChartView = lazy(() => import('./ChartView'))

/** The shapes this app draws; a newer server's or package's other shape asks for an update (C5). */
const SHAPES = new Set(['value', 'list', 'status', 'chart'])

const box = 'flex h-full min-h-24 w-full flex-col gap-2 rounded-card border border-border bg-surface p-3'

interface Props {
  tile: BoardTile
  entry: PackageTileEntry | undefined
  /** Refetches the board's tile data (after a tap, or when a countdown ends). */
  refresh: () => void
}

export default function PackageTile({ tile, entry, refresh }: Props) {
  const title = tile.title || entry?.title || tile.ref || 'Package tile'
  if (!entry || (entry.state === 'loading' && !entry.data)) {
    return <div className={cn(box, 'motion-safe:animate-pulse')} role="status" aria-label={`${title}: loading`} />
  }
  const name = commandLabel(entry.command)
  if (entry.state === 'not_installed') {
    // No node reports it now, so there is no title: the package's name stands in.
    return <Problem title={entry.title ?? name} line="Not installed" />
  }
  if (entry.state === 'error') {
    return <Problem title={title} line="This tile isn't working" reason={entry.error} />
  }
  const offline = entry.state === 'offline'
  const node = entry.node_name || 'Its node'
  if (offline && !entry.data) {
    return <Problem title={title} line={`Not available: ${node} is offline`} icon={CloudOff} />
  }
  const data = entry.data as PackageTileData
  return (
    <div className={cn(box, 'justify-between')} aria-label={offline ? `${title}, offline` : title} role="group">
      <Shape title={title} renamed={tile.title} data={data} onCountdownEnd={refresh} act={{ nodeId: entry.node_id, disabled: offline, refresh, risky: entry.risky, title: name, large: tile.size === 'large' }} />
      {offline && (
        <p className="flex gap-1.5 text-caption text-text-muted">
          <CloudOff size={14} aria-hidden className="mt-px shrink-0" />
          <span className="line-clamp-3 min-w-0 break-words">As of {formatServerTime(entry.as_of, { hour: 'numeric', minute: '2-digit' })}, {node} is offline</span>
        </p>
      )}
      {!!data.buttons?.length && <Buttons buttons={data.buttons} act={{ nodeId: entry.node_id, disabled: offline, refresh, risky: entry.risky, title: name }} />}
    </div>
  )
}

function Problem({ title, line, reason, icon: Icon = TriangleAlert }: { title: string; line: string; reason?: string; icon?: typeof TriangleAlert }) {
  return (
    <div className={box} role="group" aria-label={`${title}: ${line}`}>
      <Icon size={20} aria-hidden className="text-text-muted" />
      <span className="mt-auto min-w-0">
        <span className="block truncate text-subheading">{title}</span>
        <span className="block text-small text-text-muted">{line}</span>
        {reason && <span className="line-clamp-2 block text-caption text-text-muted" title={reason}>{reason}</span>}
      </span>
    </div>
  )
}

/** A package's icon by its MaterialCommunityIcons name, drawn as the nearest lucide icon. */
function PkgIcon({ name, size, className }: { name?: string; size: number; className?: string }) {
  return createElement(packageIcon(name), { size, className, 'aria-hidden': true })
}

/** Where a tile's buttons run: the node its data came from; disabled while that node is offline. */
interface Act {
  nodeId?: string
  disabled: boolean
  refresh: () => void
  /** The command is risky: a tap asks first (P1). */
  risky?: boolean
  /** The command's name, for that question ("Shopping list asks before it acts"). */
  title: string
  /** The tile is large: a chart draws taller. */
  large?: boolean
}

function Shape({ title, renamed, data, onCountdownEnd, act }: { title: string; renamed?: string; data: PackageTileData; onCountdownEnd: () => void; act: Act }) {
  if (data.notice) {
    return (
      <div className="flex flex-col gap-1">
        <span className="truncate text-small text-text-muted" title={title}>{title}</span>
        <p className="text-body">{data.notice}</p>
      </div>
    )
  }
  if (!SHAPES.has(data.shape) || (data.shape === 'chart' && !isChartData(data))) {
    return (
      <div className="flex flex-col gap-1">
        <span className="truncate text-small text-text-muted" title={title}>{title}</span>
        <p className="text-body">Update Jarvis to see this tile.</p>
      </div>
    )
  }
  if (data.shape === 'chart' && isChartData(data)) {
    return (
      <div className="flex min-h-0 flex-1 flex-col gap-1">
        <span className="truncate text-subheading" title={title}>{title}</span>
        <Suspense fallback={<div className="min-h-40 flex-1" />}>
          <ChartView data={data} label={chartSummary(title, data)} large={act.large} />
        </Suspense>
      </div>
    )
  }
  if (data.shape === 'list') return <ListShape title={title} data={data} act={act} />
  if (data.shape === 'status') {
    return (
      <>
        <PkgIcon name={data.icon} size={22} className="text-text-muted" />
        <span className="flex min-w-0 flex-col gap-1">
          <span className="truncate text-subheading">{data.title || title}</span>
          <span className="truncate text-small text-text-muted">
            {data.status}
            {data.ends_at && <Countdown endsAt={data.ends_at} onEnd={onCountdownEnd} />}
          </span>
          {typeof data.progress === 'number' && (
            <span role="progressbar" aria-label={data.title || title} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(data.progress * 100)}
              className="mt-1 block h-1.5 overflow-hidden rounded-pill bg-border">
              <span className="block h-full rounded-pill bg-primary" style={{ width: `${Math.round(data.progress * 100)}%` }} />
            </span>
          )}
        </span>
      </>
    )
  }
  return (
    <>
      <PkgIcon name={data.icon} size={22} className="text-text-muted" />
      <span className="flex min-w-0 flex-col">
        {/* A value has no title of its own; the board's name for the tile (Q22) goes above it. */}
        {renamed && <span className="truncate text-small text-text-muted" title={renamed}>{renamed}</span>}
        <span className="truncate text-title tabular-nums">{data.value}</span>
        <span className="truncate text-small text-text-muted">{data.label}</span>
        {data.detail && <span className="truncate text-caption text-text-muted">{data.detail}</span>}
      </span>
    </>
  )
}

/** Counts down to endsAt without asking the server, then asks once for the tile's new data. */
function Countdown({ endsAt, onEnd }: { endsAt: string; onEnd: () => void }) {
  const [now, setNow] = useState(() => Date.now())
  const text = countdownText(endsAt, now)
  useEffect(() => {
    if (text === null) return
    const t = setInterval(() => setNow(Date.now()), 15_000)
    return () => clearInterval(t)
  }, [text])
  useEffect(() => {
    if (text === null) onEnd()
    // Once per end time; onEnd is a fresh closure every render.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [text === null, endsAt])
  return text ? <> · {text}</> : null
}

/**
 * A list tile's rows, each with up to two buttons of its own (B3). A row whose button worked is
 * hidden at once ("Bought" takes milk off the list) until the tile's next data arrives.
 */
function ListShape({ title, data, act }: { title: string; data: PackageTileData; act: Act }) {
  // Kept with the data it hid rows of: new data shows every row it has.
  const [hidden, setHidden] = useState<{ of: PackageTileData; titles: ReadonlySet<string> }>()
  const gone = hidden?.of === data ? hidden.titles : undefined
  const hide = (t: string) => setHidden((h) => ({ of: data, titles: new Set(h?.of === data ? h.titles : []).add(t) }))
  const rows = (data.rows ?? []).filter((r) => !gone?.has(r.title))
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <span className="truncate text-small text-text-muted" title={title}>{title}</span>
      {rows.length === 0 ? (
        <p className="text-body text-text-muted">{data.empty || 'Nothing here'}</p>
      ) : (
        <ul className="flex flex-col divide-y divide-border">
          {rows.map((r, i) => (
            <li key={`${i}-${r.title}`} className="flex min-w-0 items-center gap-2 py-1.5 first:pt-0">
              {r.icon && <PkgIcon name={r.icon} size={16} className="shrink-0 text-text-muted" />}
              <span className="min-w-0 flex-1 truncate text-body" title={r.title}>{r.title}</span>
              {r.subtitle && <span className="shrink-0 text-small text-text-muted tabular-nums">{r.subtitle}</span>}
              {!!r.buttons?.length && (
                <Buttons buttons={r.buttons} act={act} variant="ghost" about={r.title}
                  onDone={() => hide(r.title)} />
              )}
            </li>
          ))}
        </ul>
      )}
      {!!data.more && <span className="text-small text-text-muted">and {data.more} more</span>}
    </div>
  )
}

/**
 * A tile's or a row's buttons (P1, B3): each runs its callback on the node the data came from, as
 * the viewer. about names the row in each button's accessible name ("Bought: Milk").
 */
function Buttons({ buttons, act, variant = 'secondary', about, onDone }: {
  buttons: TileButton[]
  act: Act
  variant?: 'secondary' | 'ghost'
  about?: string
  onDone?: () => void
}) {
  const { nodeId, disabled, refresh, risky, title } = act
  const [pending, setPending] = useState<string | null>(null)
  const [asking, setAsking] = useState<TileButton | null>(null)
  const tap = async (b: TileButton) => {
    if (!nodeId) return
    setPending(b.id)
    try {
      const job = await sendCallback({ command_name: b.command, callback_name: b.callback, data: b.data ?? {}, target_node_id: nodeId, navigation_type: 'stack' })
      const failed = await awaitCallback(job.id)
      if (failed) toast.error(failed)
      else onDone?.()
    } catch (e) {
      toast.error(errorMessage(e, "That didn't work"))
    } finally {
      setPending(null)
      // jarvisd marks the command's tiles due when the callback finishes (4c); ask now, then once
      // more for the fetch that started.
      refresh()
      setTimeout(refresh, 2000)
    }
  }
  return (
    <div className={cn('flex gap-2', about ? 'shrink-0' : 'flex-wrap')}>
      {buttons.slice(0, 2).map((b) => (
        <Button key={b.id} size="sm" variant={variant} disabled={disabled || !nodeId || (pending !== null && pending !== b.id)} loading={pending === b.id}
          title={b.sublabel} aria-label={about ? `${b.label}: ${about}` : undefined} aria-haspopup={risky ? 'dialog' : undefined}
          onClick={() => (risky ? setAsking(b) : void tap(b))}>
          {b.label}
        </Button>
      ))}
      {risky && (
        <Dialog open={asking !== null} onClose={() => setAsking(null)}
          title={asking ? `${asking.label}${about ? `: ${about}` : ''}?` : ''}
          description={`${title} asks before it acts.`}
          footer={
            <>
              <Button onClick={() => setAsking(null)}>Cancel</Button>
              <Button variant="primary" onClick={() => { const b = asking; setAsking(null); if (b) void tap(b) }}>
                {asking?.label}
              </Button>
            </>
          } />
      )}
    </div>
  )
}
