import { useState, type ReactNode } from 'react'
import { useNavigate } from 'react-router-dom'
import { useMutation, useQueries, useQuery, useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import { ChartLine, DoorOpen, Music, Pause, Play, Puzzle, TriangleAlert, Workflow, type LucideIcon } from 'lucide-react'
import type { BoardTile as Tile } from '@/api/boards'
import { controlDevice, getDeviceState, type Device, type DeviceRoom } from '@/api/devices'
import { describeState, domainIcon, stateKey, tapAction, TILE_POLL_MS, tileIcon, tileTitle, type TileContext } from '@/lib/boards'
import { controlPlayback, getPlayback, type NodePlayback } from '@/api/playback'
import { runRoutineNow, type Routine } from '@/api/routines'
import { Spinner } from '@/components/ui'
import { errorMessage } from '@/lib/errors'
import { cn } from '@/lib/utils'







const stateQuery = (ctx: TileContext, id: string, enabled = true) => ({
  queryKey: stateKey(ctx.hh, id),
  queryFn: ({ signal }: { signal: AbortSignal }) => getDeviceState(ctx.hh, id, signal),
  staleTime: 30_000,
  retry: false,
  enabled,
  refetchInterval: ctx.live ? TILE_POLL_MS : (false as const),
})


const frame = (active?: boolean) =>
  cn(
    'press flex h-full min-h-24 w-full flex-col justify-between gap-3 rounded-card border p-3 text-left',
    'transition-colors duration-(--duration-hover)',
    active ? 'border-primary/40 bg-primary-soft' : 'border-border bg-surface hover:bg-surface-alt',
  )

function Body({ icon: Icon, title, sub, active, busy, children }: { icon: LucideIcon; title: string; sub?: string; active?: boolean; busy?: boolean; children?: ReactNode }) {
  return (
    <>
      <span className="flex items-center justify-between">
        <Icon size={22} aria-hidden className={active ? 'text-primary' : 'text-text-muted'} />
        {busy && <Spinner />}
      </span>
      <span className="flex min-w-0 items-end gap-2">
        <span className="min-w-0 flex-1">
          <span className="block truncate text-subheading">{title}</span>
          {sub && <span className={cn('block truncate text-small', active ? 'text-primary' : 'text-text-muted')}>{sub}</span>}
        </span>
        {children}
      </span>
    </>
  )
}

function DeviceTile({ ctx, device }: { ctx: TileContext; device: Device }) {
  const qc = useQueryClient()
  const navigate = useNavigate()
  const [busy, setBusy] = useState(false)
  const needsState = device.is_controllable && device.domain !== 'scene' && device.domain !== 'camera'
  const q = useQuery(stateQuery(ctx, device.id, needsState))
  const described = needsState && q.isSuccess ? describeState(device.domain, q.data) : null
  const sub = device.domain === 'scene' ? 'Scene'
    : device.domain === 'camera' ? 'Live view'
    : !needsState ? undefined
    : q.isPending ? 'Checking…'
    : described?.label ?? 'Not responding'
  const active = described?.on === true

  const tap = async () => {
    const a = tapAction(device, q.data)
    if (a.kind === 'camera') return navigate(`/devices/${encodeURIComponent(device.id)}/live`)
    if (a.kind === 'panel') return ctx.openDevice(device)
    setBusy(true)
    try {
      const r = await controlDevice(ctx.hh, device.id, a.action, undefined, new AbortController().signal)
      if (!r.success) toast.error(r.error || `${device.name} didn't respond`)
      else if (device.domain === 'scene') toast.success(`${device.name} on`)
    } catch (e) {
      toast.error(errorMessage(e, `${device.name} didn't respond`))
    } finally {
      setBusy(false)
      if (needsState) void qc.invalidateQueries({ queryKey: stateKey(ctx.hh, device.id) })
    }
  }

  return (
    <button type="button" className={frame(active)} disabled={busy} aria-label={[device.name, sub].filter(Boolean).join(', ')} onClick={() => void tap()}>
      <Body icon={domainIcon(device.domain)} title={device.name} sub={sub} active={active} busy={busy} />
    </button>
  )
}

function RoutineTile({ ctx, routine }: { ctx: TileContext; routine: Routine }) {
  const [busy, setBusy] = useState(false)
  const run = async () => {
    setBusy(true)
    try {
      const r = await runRoutineNow(ctx.hh, routine.id, ctx.routineNode)
      if (r.status === 'timeout') toast.warning(r.message || 'The node did not answer. Some steps may have run.')
      else if (r.success) toast.success(r.message || `${routine.name}: done`)
      else toast.error(r.message || `${routine.name} reported an error`)
    } catch (e) {
      toast.error(errorMessage(e, `Could not run ${routine.name}`))
    } finally {
      setBusy(false)
    }
  }
  return (
    <button type="button" className={frame()} disabled={busy} aria-label={`Run ${routine.name}`} onClick={() => void run()}>
      <Body icon={Workflow} title={routine.name} sub={busy ? 'Running…' : 'Routine'} busy={busy} />
    </button>
  )
}

const ROOM_TOGGLES = new Set(['light', 'switch', 'fan'])

function RoomTile({ ctx, room }: { ctx: TileContext; room: DeviceRoom }) {
  const qc = useQueryClient()
  const [busy, setBusy] = useState(false)
  const targets = [...ctx.devices.values()].filter((d) => d.room_id === room.id && d.is_controllable && ROOM_TOGGLES.has(d.domain))
  const states = useQueries({ queries: targets.map((d) => stateQuery(ctx, d.id)) })
  const on = states.filter((q, i) => describeState(targets[i].domain, q.data).on === true).length
  const allOff = async () => {
    if (on === 0) return void toast(`Nothing is on in ${room.name}`)
    setBusy(true)
    try {
      const results = await Promise.allSettled(targets.map((d) => controlDevice(ctx.hh, d.id, 'turn_off', undefined, new AbortController().signal)))
      const failed = results.filter((r) => r.status === 'rejected' || !r.value.success).length
      if (failed) toast.error(`${room.name}: ${failed} device${failed === 1 ? '' : 's'} did not respond`)
      else toast.success(`${room.name}: all off`)
    } finally {
      setBusy(false)
      targets.forEach((d) => void qc.invalidateQueries({ queryKey: stateKey(ctx.hh, d.id) }))
    }
  }
  return (
    <button type="button" className={frame(on > 0)} disabled={busy} aria-label={`${room.name}, ${on} on. Turn all off`} onClick={() => void allOff()}>
      <Body icon={DoorOpen} title={room.name} sub={on > 0 ? `${on} on · All off` : 'All off'} active={on > 0} busy={busy} />
    </button>
  )
}

function NowPlayingTile({ ctx }: { ctx: TileContext }) {
  const qc = useQueryClient()
  const navigate = useNavigate()
  const key = ['playback', ctx.hh]
  // Same key as the Now playing page, so both share one cache.
  const q = useQuery({ queryKey: key, queryFn: () => getPlayback(ctx.hh), retry: false, refetchInterval: ctx.live ? TILE_POLL_MS : false })
  const control = useMutation({
    mutationFn: controlPlayback,
    onSuccess: (now, c) => qc.setQueryData<NodePlayback[]>(key, (old = []) => (now ? old.map((p) => (p.node_id === c.node_id ? now : p)) : old.filter((p) => p.node_id !== c.node_id))),
    onError: (e) => toast.error(errorMessage(e, 'The player did not respond')),
  })
  const p = q.data?.[0]
  const playing = p?.state.state === 'playing'
  const action = playing ? 'pause' : 'play'
  // The play/pause button sits beside the tile's link, not inside it: no nested buttons.
  return (
    <div className={cn(frame(playing), 'relative p-0')}>
      <button type="button" className="flex h-full w-full flex-col justify-between gap-3 p-3 pr-14 text-left" aria-label={p ? `${p.state.media_title || p.name} on ${p.node_name}. Open Now playing` : 'Nothing playing. Open Now playing'} onClick={() => navigate('/now-playing')}>
        <Body icon={Music} title={p ? p.state.media_title || p.name : 'Nothing playing'} sub={p ? [p.state.media_artist, p.node_name].filter(Boolean).join(' · ') : 'Now playing'} active={playing} />
      </button>
      {p && p.state.actions.includes(action) && (
        <button type="button" aria-label={playing ? 'Pause' : 'Play'} disabled={control.isPending}
          className="press absolute right-2 bottom-2 inline-flex size-10 items-center justify-center rounded-pill text-primary hover:bg-surface-alt"
          onClick={() => control.mutate({ node_id: p.node_id, action })}>
          {playing ? <Pause size={20} aria-hidden /> : <Play size={20} aria-hidden />}
        </button>
      )}
    </div>
  )
}

/** A tile whose device, routine or room no longer exists (the server never cascades). */
function RemovedTile({ tile, onRemove }: { tile: Tile; onRemove?: () => void }) {
  const body = <Body icon={TriangleAlert} title="Removed" sub={onRemove ? 'Remove this tile' : `This ${tile.type.replace('_', ' ')} is gone`} />
  return onRemove
    ? <button type="button" className={frame()} aria-label="Removed. Remove this tile" onClick={onRemove}>{body}</button>
    : <div className={frame()}>{body}</div>
}

/** BoardTile is one tile in normal (non-Arrange) mode. */
export default function BoardTile({ tile, ctx, onRemove }: { tile: Tile; ctx: TileContext; onRemove?: () => void }) {
  if (tile.type === 'heading') return <h2 className="px-1 pt-3 text-subheading text-text-muted">{tile.text}</h2>
  if (tile.type === 'now_playing') return <NowPlayingTile ctx={ctx} />
  // A package's tile in a board preview (the builder); on a board, BoardPage draws PackageTile.
  if (tile.type === 'package') return <div className={frame()}><Body icon={Puzzle} title={tile.title || tile.ref || 'Package tile'} sub="Package tile" /></div>
  // A device chart in a board preview; on a board, BoardPage draws DeviceChartTile.
  if (tile.type === 'chart') return <div className={frame()}><Body icon={ChartLine} title={tileTitle(tile, ctx)} sub="Chart" /></div>
  // An inbox tile in a board preview or Arrange; on a board, BoardPage draws InboxTile.
  if (tile.type === 'inbox') return <div className={frame()}><Body icon={tileIcon(tile, ctx)} title={tileTitle(tile, ctx)} sub={tile.priority === 'high' ? 'High-priority unread' : 'Your unread items'} /></div>
  // A doorbell tile in a board preview or Arrange; on a board, BoardPage draws DoorbellTile.
  if (tile.type === 'doorbell') return <div className={frame()}><Body icon={tileIcon(tile, ctx)} title={tileTitle(tile, ctx)} sub="Doorbell" /></div>
  const ref = tile.ref ?? ''
  if (tile.type === 'routine') {
    const r = ctx.routines.get(ref)
    if (r) return <RoutineTile ctx={ctx} routine={tile.title ? { ...r, name: tile.title } : r} />
  } else if (tile.type === 'room') {
    const room = ctx.rooms.get(ref)
    if (room) return <RoomTile ctx={ctx} room={tile.title ? { ...room, name: tile.title } : room} />
  } else {
    const d = ctx.devices.get(ref)
    // A renamed tile (Q22) uses its board name everywhere it names the device, toasts included.
    if (d) return <DeviceTile ctx={ctx} device={tile.title ? { ...d, name: tile.title } : d} />
  }
  if (!ctx.loaded) return <div className={cn(frame(), 'animate-pulse')} aria-label="Loading" />
  return <RemovedTile tile={tile} onRemove={onRemove} />
}


