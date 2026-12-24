import { createElement, useState, type DragEvent } from 'react'
import { Link, useLocation, useNavigate, useParams } from 'react-router-dom'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import { Braces, LayoutGrid, Sparkles, Lock, Maximize2, Minimize2, Pencil, Plus, Star, Trash2, Users, X } from 'lucide-react'
import { deleteBoard, FAVORITES_ID, getTileData, moveTile, nextSize, saveBoard, TILE_SIZES, type Board, type BoardTile as Tile, type PackageTileEntry, type TileSize } from '@/api/boards'
import { deviceNodeName, getDeviceConfig, listDeviceRooms, listDevices, type Device } from '@/api/devices'
import { listRoutines } from '@/api/routines'
import { Button, buttonStyles, Dialog, EmptyState, ErrorState, Input, PageHeader, Select, SkeletonList } from '@/components/ui'
import BoardTile from '@/components/boards/BoardTile'
import InboxTile from '@/components/boards/InboxTile'
import DoorbellTile from '@/components/boards/DoorbellTile'
import DeviceChartTile from '@/components/boards/DeviceChartTile'
import PackageTile from '@/components/boards/PackageTile'
import { ownTitle, TILE_POLL_MS, tileIcon, tileSpan, tileTitle, type TileContext } from '@/lib/boards'
import { packageSize, tileDataKey } from '@/lib/packageTiles'
import AddTileDialog from '@/components/boards/AddTileDialog'
import BoardJsonView from '@/components/boards/BoardJsonView'
import ScreenAdvanced from '@/components/settings/ScreenAdvanced'
import DeviceDetails from '@/components/devices/DeviceDetails'
import { useAuth } from '@/hooks/useAuth'
import { boardsKey, putBoardInCache, useBoards } from '@/hooks/useBoards'
import { errorMessage } from '@/lib/errors'
import { cn } from '@/lib/utils'

/** Opening a board with this state starts Arrange (a board just made; Cancel deletes it). */
export interface BoardNavState { arrange?: boolean; isNew?: boolean }

/**
 * BoardPage is one board (docs/BOARDS.md): its tiles flowed into as many columns as fit, and
 * Arrange, which turns the same view into its editor (Q7, Q8d). Each board is its own menu entry.
 */
export default function BoardPage() {
  const { id = FAVORITES_ID } = useParams()
  const { activeHouseholdId: hh, state } = useAuth()
  const boards = useBoards(hh)
  if (!hh) return <EmptyState title="Select a household" description="Choose a household to see its boards." />
  if (boards.isError) return <ErrorState title="Couldn't load boards" message={errorMessage(boards.error)} onRetry={() => boards.refetch()} />
  if (boards.isPending) return <div className="mx-auto max-w-5xl"><SkeletonList rows={3} label="Loading board" /></div>
  const board = boards.data.boards.find((b) => b.id === id)
  if (!board) return <EmptyState icon={<LayoutGrid size={20} />} title="Board not found" description="It was deleted, or it is no longer shared with the household."
    action={<Link to={`/boards/${FAVORITES_ID}`} className={buttonStyles()}>Open Favorites</Link>} />
  // A new board, household or user gets a fresh lifetime: no draft leaks between boards.
  return <BoardView key={`${state.user?.id}:${hh}:${board.id}`} hh={hh} board={board} />
}

interface Draft { name: string; visibility: Board['visibility']; tiles: Tile[] }

function BoardView({ hh, board }: { hh: string; board: Board }) {
  const qc = useQueryClient()
  const navigate = useNavigate()
  const nav = (useLocation().state ?? {}) as BoardNavState
  const favorites = board.kind === 'favorites'
  const [draft, setDraft] = useState<Draft | null>(nav.arrange && board.can_edit ? { name: board.name, visibility: board.visibility, tiles: board.tiles } : null)
  const [isNew, setIsNew] = useState(!!nav.isNew)
  const [picked, setPicked] = useState<number | null>(null)
  const [dragFrom, setDragFrom] = useState<number | null>(null)
  const [adding, setAdding] = useState(false)
  const [renaming, setRenaming] = useState<string | null>(null)
  // Renaming a tile (Q22): its index and the name being typed.
  const [titling, setTitling] = useState<{ i: number; value: string } | null>(null)
  const [deleting, setDeleting] = useState(false)
  const [busy, setBusy] = useState(false)
  const [details, setDetails] = useState<Device | null>(null)
  const [jsonOpen, setJsonOpen] = useState(false)

  const config = useQuery({ queryKey: ['devices', hh, 'config'], queryFn: ({ signal }) => getDeviceConfig(hh, signal), retry: false })
  const external = !!config.data?.use_external_devices
  const devices = useQuery({ queryKey: ['devices', hh, 'registry'], queryFn: ({ signal }) => listDevices(hh, signal), enabled: !!config.data && !external, retry: false })
  const rooms = useQuery({ queryKey: ['devices', hh, 'rooms'], queryFn: ({ signal }) => listDeviceRooms(hh, signal), enabled: !!config.data && !external, retry: false })
  const routines = useQuery({ queryKey: ['routines', hh, 'list'], queryFn: () => listRoutines(hh), retry: false })
  const arranging = draft !== null
  // The board's package tiles' data (docs/PACKAGE-TILES.md P5): one request for all of them, asked
  // again soon while any is still loading, else at the tiles' usual poll.
  const tileData = useQuery({
    queryKey: tileDataKey(hh, board.id),
    queryFn: ({ signal }) => getTileData(hh, board.id, signal),
    enabled: !arranging && board.tiles.some((t) => t.type === 'package' || t.type === 'chart' || t.type === 'inbox' || t.type === 'doorbell'),
    retry: false,
    refetchInterval: (q) => (q.state.data?.some((e) => e.state === 'loading') ? 2_000 : TILE_POLL_MS),
  })
  const packages = new Map((tileData.data ?? []).map((e) => [e.index, e]))
  // By ref, not index: Arrange moves tiles, and a tile's sizes are its declaration's.
  const packageSizes = new Map((tileData.data ?? []).flatMap((e) => (e.sizes?.length ? [[e.ref, e.sizes] as const] : [])))
  // A per-node tile (a built-in's, B2) reads one node: Arrange picks it among the nodes offering
  // it, and with two or more its name follows the tile's title.
  const householdNodes = config.data?.nodes ?? []
  const nodeName = (id?: string) => {
    const n = householdNodes.find((x) => x.node_id === id)
    return n ? deviceNodeName(n) : undefined
  }
  const perNode = new Map<string, { offering: string[]; fallback?: string }>()
  for (const e of tileData.data ?? []) {
    if (!e.per_node) continue
    const p = perNode.get(e.ref) ?? { offering: e.nodes ?? [] }
    // The default is what a tile with no node of its own reads.
    if (!board.tiles[e.index]?.node) p.fallback = e.node
    perNode.set(e.ref, p)
  }
  const nodeOptions = (t: Tile) => {
    const p = t.type === 'package' && t.ref ? perNode.get(t.ref) : undefined
    if (!p || (p.offering.length < 2 && !t.node)) return undefined
    const def = nodeName(p.fallback)
    const ids = t.node && !p.offering.includes(t.node) ? [...p.offering, t.node] : p.offering
    return [{ value: '', label: def ? `Default (${def})` : 'Default' },
      ...ids.map((id) => ({ value: id, label: nodeName(id) ?? id.slice(0, 8) }))]
  }
  const titled = (e?: PackageTileEntry) => {
    const name = e?.per_node && (e.nodes?.length ?? 0) > 1 ? nodeName(e.node) : undefined
    return e && name && e.title ? { ...e, title: `${e.title} · ${name}` } : e
  }
  const sizesOf = (t: Tile) => (t.type === 'package' ? (t.ref ? packageSizes.get(t.ref) ?? [] : []) : TILE_SIZES[t.type])
  const refreshTiles = () => void qc.invalidateQueries({ queryKey: tileDataKey(hh, board.id) })
  const ctx: TileContext = {
    hh,
    live: !arranging,
    devices: new Map((devices.data ?? []).map((d) => [d.id, d])),
    routines: new Map((routines.data ?? []).map((r) => [r.id, r])),
    rooms: new Map((rooms.data ?? []).map((r) => [r.id, r])),
    loaded: !config.isPending && (external || (!devices.isPending && !rooms.isPending)) && !routines.isPending,
    routineNode: config.data?.primary_node_id || null,
    openDevice: setDetails,
    packageTitles: new Map((tileData.data ?? []).flatMap((e) => (e.title ? [[e.ref, e.title] as const] : []))),
  }
  const tiles = draft?.tiles ?? board.tiles
  const setTiles = (f: (t: Tile[]) => Tile[]) => setDraft((d) => d && { ...d, tiles: f(d.tiles) })

  const persist = async (body: Draft) => {
    const saved = await saveBoard(hh, board.id, body)
    putBoardInCache(qc, hh, saved)
  }

  const done = async () => {
    if (!draft) return
    setBusy(true)
    try {
      await persist(draft)
      setDraft(null); setIsNew(false); setPicked(null)
    } catch (e) {
      toast.error(errorMessage(e, 'Could not save the board'))
    } finally {
      setBusy(false)
    }
  }

  const remove = async (leave: boolean) => {
    setBusy(true)
    try {
      await deleteBoard(hh, board.id)
      await qc.invalidateQueries({ queryKey: boardsKey(hh) })
      if (!leave) toast(`Deleted “${board.name}”`)
      navigate(`/boards/${FAVORITES_ID}`, { replace: true })
    } catch (e) {
      toast.error(errorMessage(e, 'Could not delete the board'))
      setBusy(false)
    }
  }

  // Cancel discards every change since Arrange opened; on a board just made it removes it (Q8d).
  const cancel = () => (isNew ? void remove(true) : (setDraft(null), setPicked(null)))

  // Tap a tile, then tap where it goes: it takes that tile's place.
  const tapTile = (i: number) => {
    if (picked === null) return setPicked(i)
    if (picked !== i) setTiles((t) => moveTile(t, picked, i))
    setPicked(null)
  }
  const drop = (e: DragEvent, i: number) => {
    e.preventDefault()
    if (dragFrom !== null) setTiles((t) => moveTile(t, dragFrom, i))
    setDragFrom(null); setPicked(null)
  }

  const removeRemoved = (i: number) => async () => {
    try {
      await persist({ name: board.name, visibility: board.visibility, tiles: board.tiles.filter((_, j) => j !== i) })
    } catch (e) {
      toast.error(errorMessage(e, 'Could not remove the tile'))
    }
  }

  // The JSON tab (Q19, Q20): custom boards only; stars manage Favorites.
  if (jsonOpen) return <BoardJsonView hh={hh} board={board} ctx={{ ...ctx, live: false }} onClose={() => setJsonOpen(false)} />

  const description = favorites ? 'Your starred devices, scenes and routines.'
    : (draft?.visibility ?? board.visibility) === 'household' ? 'Shared with the household.' : 'Only you can see this board.'

  return (
    <div className="mx-auto max-w-5xl space-y-4">
      <PageHeader title={draft?.name ?? board.name} description={description}
        actions={arranging
          ? <><Button disabled={busy} onClick={cancel}>Cancel</Button><Button variant="primary" loading={busy} onClick={() => void done()}>Done</Button></>
          : board.can_edit && <>
              <Button icon={<LayoutGrid size={16} aria-hidden />} onClick={() => setDraft({ name: board.name, visibility: board.visibility, tiles: board.tiles })}>Edit</Button>
            </>} />

      {arranging && (
        <div role="toolbar" aria-label="Edit tiles" className="flex flex-wrap items-center gap-2">
          <Button variant="primary" size="sm" icon={<Plus size={16} aria-hidden />} onClick={() => setAdding(true)}>Add tile</Button>
          {!favorites && <>
            <Button size="sm" icon={<Pencil size={16} aria-hidden />} onClick={() => setRenaming(draft.name)}>Rename</Button>
            <Button size="sm" aria-pressed={draft.visibility === 'household'}
              icon={draft.visibility === 'household' ? <Users size={16} aria-hidden /> : <Lock size={16} aria-hidden />}
              onClick={() => setDraft({ ...draft, visibility: draft.visibility === 'household' ? 'private' : 'household' })}>
              {draft.visibility === 'household' ? 'Household' : 'Only me'}
            </Button>
            {!isNew && <Button size="sm" variant="ghost" icon={<Trash2 size={16} aria-hidden />} onClick={() => setDeleting(true)}>Delete board</Button>}
          </>}
          <p className="w-full text-small text-text-muted">Drag a tile to move it, or select it and then select where it goes.</p>
        </div>
      )}

      {tiles.length === 0 ? (
        <EmptyState icon={<Star size={20} />}
          title={favorites ? 'No favorites yet' : 'This board is empty'}
          description={favorites ? 'Star devices, scenes and routines on the Devices and Routines pages, or add them here with Edit.' : board.can_edit ? 'Press Edit, then Add tile.' : 'Its owner has not added any tiles yet.'}
          action={arranging ? undefined : board.can_edit && <Button icon={<LayoutGrid size={16} aria-hidden />} onClick={() => setDraft({ name: board.name, visibility: board.visibility, tiles: board.tiles })}>Edit</Button>} />
      ) : (
        <ul aria-label={`${board.name} tiles`} className="grid grid-cols-[repeat(auto-fill,minmax(9rem,1fr))] gap-3">
          {tiles.map((t, i) => (
            <li key={`${i}:${t.type}:${t.ref ?? t.text ?? ''}`}
              className={cn(tileSpan(t.type === 'package' && !arranging ? { ...t, size: packageSize(t, packages.get(i)) } : t), t.type === 'heading' && !arranging && 'self-end')}>
              {arranging ? (
                <ArrangeTile tile={t} ctx={ctx} favorites={favorites} picked={picked === i} target={picked !== null && picked !== i}
                  sizes={sizesOf(t)} onTap={() => tapTile(i)} nodes={nodeOptions(t)}
                  onNode={(node) => setTiles((ts) => ts.map((x, j) => (j === i ? { ...x, node: node || undefined } : x)))}
                  onResize={() => setTiles((ts) => ts.map((x, j) => (j === i ? { ...x, size: nextSize(x, sizesOf(x)) } : x)))}
                  onRemove={() => { setTiles((ts) => ts.filter((_, j) => j !== i)); setPicked(null) }}
                  onRename={t.type === 'heading' || t.type === 'now_playing' ? undefined : () => setTitling({ i, value: t.title ?? '' })}
                  drag={{ draggable: true, onDragStart: () => setDragFrom(i), onDragEnd: () => setDragFrom(null), onDragOver: (e: DragEvent) => e.preventDefault(), onDrop: (e: DragEvent) => drop(e, i) }} />
              ) : (
                t.type === 'package'
                  ? <PackageTile tile={t} entry={titled(packages.get(i))} refresh={refreshTiles} />
                  : t.type === 'inbox'
                  ? <InboxTile tile={t} entry={packages.get(i)} />
                  : t.type === 'doorbell'
                  ? <DoorbellTile tile={t} entry={packages.get(i)} name={tileTitle(t, ctx)} />
                  : t.type === 'chart'
                  ? <DeviceChartTile tile={t} entry={packages.get(i)} hh={hh} boardId={board.id} index={i} />
                  : <BoardTile tile={t} ctx={ctx} onRemove={board.can_edit ? removeRemoved(i) : undefined} />
              )}
            </li>
          ))}
        </ul>
      )}

      {!arranging && board.can_edit && !favorites && (
        <>
          <p className="flex flex-wrap items-center gap-x-2 text-small text-text-muted">
            <span>Change it by asking: “Add the laundry status to {board.name}”, or press Edit to drag tiles around.</span>
            <Button variant="ghost" size="sm" icon={<Sparkles size={16} aria-hidden />} onClick={() => setJsonOpen(true)}>Ask</Button>
          </p>
          <ScreenAdvanced screens={[]}>
            <p className="text-small text-text-muted">The board as text (JSON), checked as you type, with the builder's chat beside it.</p>
            <Button icon={<Braces size={16} aria-hidden />} onClick={() => setJsonOpen(true)}>Edit as JSON</Button>
          </ScreenAdvanced>
        </>
      )}
      {adding && <AddTileDialog ctx={ctx} favorites={favorites} onClose={() => setAdding(false)} onAdd={(t) => { setTiles((ts) => [...ts, t]); setAdding(false) }} />}
      {renaming !== null && draft && (
        <Dialog open onClose={() => setRenaming(null)} title="Rename board"
          footer={<><Button onClick={() => setRenaming(null)}>Cancel</Button><Button variant="primary" type="submit" form="rename-board" disabled={!renaming.trim()}>Rename</Button></>}>
          <form id="rename-board" onSubmit={(e) => { e.preventDefault(); setDraft({ ...draft, name: renaming.trim() }); setRenaming(null) }}>
            <Input label="Name" value={renaming} maxLength={60} onChange={(e) => setRenaming(e.target.value)} autoFocus />
          </form>
        </Dialog>
      )}
      {titling !== null && tiles[titling.i] && (() => {
        const own = ownTitle(tiles[titling.i], ctx)
        const save = (title: string) => {
          setTiles((ts) => ts.map((x, j) => (j === titling.i ? { ...x, title: title.trim() || undefined } : x)))
          setTitling(null)
        }
        return (
          <Dialog open onClose={() => setTitling(null)} title="Rename tile"
            description={`On this board only. Leave it empty to show “${own}”.`}
            footer={<><Button onClick={() => setTitling(null)}>Cancel</Button><Button variant="primary" type="submit" form="rename-tile">Rename</Button></>}>
            <form id="rename-tile" onSubmit={(e) => { e.preventDefault(); save(titling.value) }}>
              <Input label="Name on this board" value={titling.value} placeholder={own} maxLength={60}
                onChange={(e) => setTitling({ ...titling, value: e.target.value })} autoFocus />
            </form>
          </Dialog>
        )
      })()}
      {deleting && (
        <Dialog open onClose={() => setDeleting(false)} title={`Delete “${board.name}”?`}
          description={board.visibility === 'household' ? 'It is removed for everyone in the household.' : undefined}
          footer={<><Button disabled={busy} onClick={() => setDeleting(false)}>Keep board</Button><Button variant="danger" loading={busy} onClick={() => void remove(false)}>Delete board</Button></>} />
      )}
      {details && <DeviceDetails key={details.id} device={details} rooms={rooms.data ?? []} roomsError={rooms.isError} onClose={() => setDetails(null)}
        onChanged={() => void qc.invalidateQueries({ queryKey: ['devices', hh, 'registry'] })} />}
    </div>
  )
}

interface ArrangeTileProps {
  tile: Tile
  ctx: TileContext
  favorites: boolean
  picked: boolean
  /** Another tile is picked: selecting this one moves it here. */
  target: boolean
  /** The sizes it may take; a package tile's from its tile-data entry, none while unknown. */
  sizes: TileSize[]
  onTap: () => void
  onResize: () => void
  onRemove: () => void
  /** Renames the tile on this board (Q22); undefined: it can't be renamed. */
  onRename?: () => void
  /** A per-node tile's node choices; undefined: no choice to make. */
  nodes?: { value: string; label: string }[]
  onNode: (node: string) => void
  drag: { draggable: boolean; onDragStart: () => void; onDragEnd: () => void; onDragOver: (e: DragEvent) => void; onDrop: (e: DragEvent) => void }
}

/** In Arrange, a tile is a handle to move it, plus rename, resize and remove. */
function ArrangeTile({ tile, ctx, favorites, picked, target, sizes, onTap, onResize, onRemove, onRename, nodes, onNode, drag }: ArrangeTileProps) {
  const title = tileTitle(tile, ctx)
  // Favorites is all small tiles (Q6); a tile with one size has nothing to cycle.
  const resizable = !favorites && sizes.length > 1
  const Resize = tile.size === sizes[0] ? Maximize2 : Minimize2
  // A heading is one row; a tile puts its controls under its name, so a small tile keeps the name's width.
  const row = tile.type === 'heading'
  return (
    <div {...drag} className={cn(
      'flex h-full cursor-grab gap-1 rounded-card border border-dashed p-1 active:cursor-grabbing',
      row ? 'items-center' : 'min-h-24 flex-col',
      picked ? 'border-primary bg-primary-soft' : 'border-border-strong bg-surface',
    )}>
      <button type="button" aria-pressed={picked} onClick={onTap}
        aria-label={picked ? `${title}: selected. Select another tile to move it there` : target ? `Move here, to ${title}` : `Move ${title}`}
        className="flex min-h-10 min-w-0 flex-1 items-center gap-2 rounded-control px-2 text-left hover:bg-surface-alt">
        {createElement(tileIcon(tile, ctx), { size: 18, 'aria-hidden': true, className: 'shrink-0 text-text-muted' })}
        <span className="min-w-0">
          <span className="block truncate text-subheading">{title}</span>
          <span className="block text-small text-text-muted capitalize">{row ? 'Heading' : tile.size}</span>
        </span>
      </button>
      {nodes && <Select aria-label={`${title}: node`} options={nodes} value={tile.node ?? ''} onValueChange={onNode} className="h-9 text-small" />}
      <span className="flex justify-end">
        {onRename && <Button variant="ghost" size="icon" aria-label={`Rename ${title}`} onClick={onRename}><Pencil size={16} aria-hidden /></Button>}
        {resizable && <Button variant="ghost" size="icon" aria-label={`Resize ${title}`} onClick={onResize}><Resize size={16} aria-hidden /></Button>}
        <Button variant="ghost" size="icon" aria-label={`Remove ${title}`} onClick={onRemove}><X size={16} aria-hidden /></Button>
      </span>
    </div>
  )
}
