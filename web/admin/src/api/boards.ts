import { apiClient } from './client'

/**
 * Boards (docs/BOARDS.md): pages of tiles, the same server data as the phone's Home. A board is
 * an ordered list of sized tiles with no positions; the web flows it into as many columns as fit.
 * Favorites is addressed by the id "favorites" and is created on the server by its first save.
 */
const base = (hh: string) => `/api/cc/api/v0/mobile/household/${encodeURIComponent(hh)}`

export type TileType = 'device' | 'routine' | 'scene' | 'room' | 'camera' | 'now_playing' | 'heading' | 'package' | 'chart' | 'inbox' | 'doorbell'
export type TileSize = 'small' | 'wide' | 'large' | 'full'

export interface BoardTile {
  type: TileType
  size: TileSize
  /** Device, routine or room id; absent for headings and now playing. */
  ref?: string
  /** Heading text. */
  text?: string
  /** A package tile's settings (docs/PACKAGE-TILES.md P7); its ref is "<command>.<tile id>". */
  params?: Record<string, unknown>
  /** The node a per-node package tile reads (a built-in's, B2); absent: the default node. */
  node?: string
  /** The tile's name on this board (BOARDS.md Q22); absent: its own. Never on headings or now playing. */
  title?: string
  /** A device chart (docs/CHART-TILES.md step 3): its kind, range and device fields. */
  chart?: 'line'
  range?: ChartRange
  series?: { device: string; field: string }[]
  /** An inbox tile (BOARDS.md Q23, Q24): "high" shows only the items a high-priority push backed. */
  priority?: 'high'
}

/** A device chart's spans (C6). */
export type ChartRange = '6h' | '24h' | '7d' | '30d'
export const CHART_RANGES: { value: ChartRange; label: string; long: string }[] = [
  { value: '6h', label: '6 h', long: 'Last 6 hours' },
  { value: '24h', label: '24 h', long: 'Last 24 hours' },
  { value: '7d', label: '7 d', long: 'Last 7 days' },
  { value: '30d', label: '30 d', long: 'Last 30 days' },
]

export interface Board {
  id: string
  kind: 'favorites' | 'custom'
  name: string
  visibility: 'private' | 'household'
  owner_user_id: number
  can_edit: boolean
  tiles: BoardTile[]
  updated_at: string
}

export interface BoardList { boards: Board[]; last_board_id: string }
export type BoardWrite = Pick<Board, 'name' | 'visibility' | 'tiles'>

export const FAVORITES_ID = 'favorites'

/** The sizes each tile type may take, first one the default; mirrors the server's boardTileSizes. */
export const TILE_SIZES: Record<TileType, TileSize[]> = {
  device: ['small', 'wide'],
  routine: ['small', 'wide'],
  scene: ['small', 'wide'],
  room: ['small', 'wide'],
  camera: ['wide', 'large'],
  now_playing: ['wide'],
  heading: ['full'],
  chart: ['wide', 'large'],
  inbox: ['wide', 'large'],
  doorbell: ['wide', 'large'],
  // A package tile's sizes are its shape's, which only its tile-data entry gives (packageSizes).
  package: ['wide', 'small', 'large'],
}

/** A tile button (docs/PACKAGE-TILES.md P1): a notification button's interactive_elements entry. */
export interface TileButton {
  id: string
  label: string
  command: string
  callback: string
  data: Record<string, unknown>
  sublabel?: string
}

/** A package tile's data, in the shape core owns (P3); `notice` replaces the shape's fields. */
export interface PackageTileData {
  shape: 'value' | 'list' | 'status' | 'chart' | 'inbox' | 'doorbell'
  buttons?: TileButton[]
  notice?: string
  icon?: string
  // value
  value?: string
  label?: string
  detail?: string
  // list
  /** A row's buttons (B3): at most 2, run like the tile's. */
  rows?: { title: string; subtitle?: string; icon?: string; buttons?: TileButton[] }[]
  more?: number
  empty?: string
  // status
  title?: string
  status?: string
  progress?: number
  ends_at?: string
  // chart (docs/CHART-TILES.md): ChartData's fields
  kind?: string
  unit?: string
  series?: { label: string; points: [number, number | null][] }[]
  // a device chart's (docs/CHART-TILES.md step 3)
  range?: ChartRange
  /** The first reading, epoch ms; absent before any. */
  collecting_since?: number
  // an inbox tile's (BOARDS.md Q23): the viewer's newest unread items, and how many in all
  items?: InboxTileItem[]
  total?: number
  // a doorbell tile's (BOARDS.md Q25): the camera's last ring or visit, null before any
  event?: DoorbellTileEvent | null
}

export interface DoorbellTileEvent {
  /** The inbox card's id: tapping opens it. */
  id: string
  title: string
  summary: string
  created_at: string
  /** The card's picture, an inbox attachment of the card. */
  snapshot_id?: string
  /** The member or guest recognised at the camera then. */
  name?: string
}

export interface InboxTileItem {
  id: string
  title: string
  created_at: string
  category: string
  high?: boolean
}

export type PackageTileState = 'ready' | 'loading' | 'offline' | 'not_installed' | 'error'

/** One package tile's state on a board, from GET …/boards/{id}/tile-data (P5, P8). */
export interface PackageTileEntry {
  index: number
  ref: string
  state: PackageTileState
  command: string
  title?: string
  shape?: PackageTileData['shape']
  sizes?: TileSize[]
  data?: PackageTileData
  /** When the data was fetched. */
  as_of?: string
  /** The node the data came from; a button's callback runs there. */
  node_id?: string
  /** Offline: the node it last came from. */
  node_name?: string | null
  /** The command is risky (is_risky): ask before running its buttons (P1). */
  risky?: boolean
  error?: string
  /** The data is one node's own (a built-in's list, timers): it reads only `node`. */
  per_node?: boolean
  /** A per-node tile's node: the stored one, else the default jarvisd picked. */
  node?: string
  /** A per-node tile's choices: the household's active nodes that offer it. */
  nodes?: string[]
}

export async function getTileData(hh: string, boardId: string, signal?: AbortSignal, only?: { index: number; range: ChartRange }): Promise<PackageTileEntry[]> {
  // only: one device chart over another range (the larger view's chips); the board is unchanged.
  const params = only ? { index: only.index, range: only.range } : undefined
  return (await apiClient.get<{ tiles: PackageTileEntry[] }>(`${base(hh)}/boards/${encodeURIComponent(boardId)}/tile-data`, { signal, params })).data.tiles
}

export async function listBoards(hh: string): Promise<BoardList> {
  return (await apiClient.get<BoardList>(`${base(hh)}/boards`)).data
}
export async function createBoard(hh: string, body: BoardWrite): Promise<Board> {
  return (await apiClient.post<Board>(`${base(hh)}/boards`, body)).data
}
export async function saveBoard(hh: string, id: string, body: BoardWrite): Promise<Board> {
  return (await apiClient.put<Board>(`${base(hh)}/boards/${encodeURIComponent(id)}`, body)).data
}
export async function deleteBoard(hh: string, id: string): Promise<void> {
  await apiClient.delete(`${base(hh)}/boards/${encodeURIComponent(id)}`)
}

/** Moves tile `from` into tile `to`'s place, whichever direction it goes (Q8d). */
export function moveTile<T>(tiles: T[], from: number, to: number): T[] {
  if (from === to || from < 0 || to < 0 || from >= tiles.length || to >= tiles.length) return tiles
  const next = tiles.slice()
  const [t] = next.splice(from, 1)
  next.splice(to, 0, t)
  return next
}

/** The next size a tile can take, cycling; a package tile's sizes come from its tile-data entry,
 * and without them it keeps its size. A size its sizes don't allow moves to the first. */
export function nextSize(t: BoardTile, packageSizes?: TileSize[]): TileSize {
  const sizes = t.type === 'package' ? (packageSizes ?? []) : TILE_SIZES[t.type]
  if (sizes.length < 2) return t.size
  return sizes[(sizes.indexOf(t.size) + 1) % sizes.length]
}

export type StarType = 'device' | 'routine' | 'scene'

export const isStarred = (fav: Board | undefined, type: StarType, ref: string) =>
  !!fav?.tiles.some((t) => t.type === type && t.ref === ref)

/** Starring appends a small tile to Favorites; un-starring removes it. */
export function withStar(tiles: BoardTile[], type: StarType, ref: string, on: boolean): BoardTile[] {
  const rest = tiles.filter((t) => !(t.type === type && t.ref === ref))
  return on ? [...rest, { type, size: 'small', ref }] : rest
}

// ── The board builder's JSON (docs/BOARDS.md Q20): names in the text, ids on the server ──

/** A board as text: tiles name their item ({"device": "Lamp"}); see BOARDS.md Q20. */
export interface BoardDocument {
  name?: unknown
  visibility?: unknown
  tiles?: unknown
  [key: string]: unknown
}

export type BoardPath = (string | number)[]

export interface BoardCheck {
  ok: boolean
  /** The body to save, when ok. */
  board: BoardWrite | null
  errors: { path: BoardPath; message: string }[]
  /** What each name points at, for hover. */
  resolved: { path: BoardPath; type: TileType; id: string; name: string; room?: string }[]
}

/** checkBoard resolves a document to a board, or says what is wrong where. It saves nothing. */
export async function checkBoard(hh: string, doc: BoardDocument, signal?: AbortSignal): Promise<BoardCheck> {
  return (await apiClient.post<BoardCheck>(`${base(hh)}/boards/check`, doc, { signal })).data
}

/** boardDocument is a board as text, with today's names. */
export async function boardDocument(hh: string, id: string): Promise<BoardDocument> {
  return (await apiClient.get<BoardDocument>(`${base(hh)}/boards/${encodeURIComponent(id)}/document`)).data
}

export interface BoardDraftTurn {
  role: 'user' | 'assistant'
  content: string
}

export interface BoardDraft {
  reply: string
  document: BoardDocument
  check: BoardCheck
}

/** draftBoard asks Jarvis for a board (on boards.model), starting from document; it saves nothing. */
export async function draftBoard(hh: string, messages: BoardDraftTurn[], document?: BoardDocument, signal?: AbortSignal): Promise<BoardDraft> {
  return (await apiClient.post<BoardDraft>(`${base(hh)}/boards/draft`, { messages, document }, { signal })).data
}
