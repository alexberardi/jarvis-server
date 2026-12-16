import { autocompletion, type Completion, type CompletionContext, type CompletionResult } from '@codemirror/autocomplete'
import { json, jsonParseLinter } from '@codemirror/lang-json'
import { HighlightStyle, syntaxHighlighting, syntaxTree } from '@codemirror/language'
import { linter, type Diagnostic } from '@codemirror/lint'
import type { EditorState, Extension } from '@codemirror/state'
import { EditorView, hoverTooltip } from '@codemirror/view'
import type { SyntaxNode } from '@lezer/common'
import { tags } from '@lezer/highlight'
import { TILE_SIZES, type BoardCheck, type BoardDocument, type BoardPath, type TileType } from '@/api/boards'
import type { TileContext } from '@/lib/boards'

/**
 * CodeMirror extensions for a board written as JSON (docs/BOARDS.md Q20): highlighting, the
 * server's check underlined where it points, completion of keys, sizes and the household's
 * names (room beside each), and hover showing what a name resolves to.
 */

const VALUES = new Set(['Object', 'Array', 'String', 'Number', 'True', 'False', 'Null'])

const valueChildren = (n: SyntaxNode): SyntaxNode[] => {
  const out: SyntaxNode[] = []
  for (let c = n.firstChild; c; c = c.nextSibling) if (VALUES.has(c.name)) out.push(c)
  return out
}

/** The text of a key or string node, unquoted (as typed, when it doesn't parse yet). */
function unquote(state: EditorState, n: SyntaxNode): string {
  const raw = state.sliceDoc(n.from, n.to)
  try {
    return JSON.parse(raw) as string
  } catch {
    return raw.replace(/^"|"$/g, '')
  }
}

const keyOf = (state: EditorState, prop: SyntaxNode) => {
  const k = prop.getChild('PropertyName')
  return k ? unquote(state, k) : ''
}

/** valuePath is where a value node sits in the document: keys and array indexes. */
export function valuePath(state: EditorState, n: SyntaxNode): BoardPath | null {
  const p = n.parent
  if (!p || p.name === 'JsonText') return []
  if (p.name === 'Property') {
    const obj = p.parent
    const base = obj ? valuePath(state, obj) : null
    return base && [...base, keyOf(state, p)]
  }
  if (p.name === 'Array') {
    const base = valuePath(state, p)
    return base && [...base, valueChildren(p).findIndex((c) => c.from === n.from)]
  }
  return null
}

/** rangeAt is the text a path points at: a key's whole `"key": value`, or an array item. */
export function rangeAt(state: EditorState, path: BoardPath): { from: number; to: number } | null {
  let node: SyntaxNode | undefined = valueChildren(syntaxTree(state).topNode)[0]
  for (let i = 0; i < path.length && node; i++) {
    const seg = path[i]
    if (typeof seg === 'number') {
      node = node.name === 'Array' ? valueChildren(node)[seg] : undefined
      continue
    }
    if (node.name !== 'Object') return null
    const prop: SyntaxNode | undefined = node.getChildren('Property').find((p) => keyOf(state, p) === seg)
    if (!prop) return null
    if (i === path.length - 1) return { from: prop.from, to: prop.to }
    node = valueChildren(prop).at(-1)
  }
  return node ? { from: node.from, to: node.to } : null
}

/** The keys an object may hold, by where it is. */
function keysFor(path: BoardPath): Completion[] {
  if (path.length === 0) {
    return [
      { label: 'name', detail: 'the board’s name' },
      { label: 'visibility', detail: 'private or household' },
      { label: 'tiles', detail: 'the list of tiles' },
    ]
  }
  if (path.length === 2 && path[0] === 'tiles') {
    return [
      { label: 'device', detail: 'a device by name' },
      { label: 'scene', detail: 'a scene by name' },
      { label: 'routine', detail: 'a routine by name' },
      { label: 'camera', detail: 'a camera by name' },
      { label: 'room', detail: 'a room tile, or which room a device is in' },
      { label: 'heading', detail: 'a heading’s text' },
      { label: 'now_playing', detail: 'true' },
      { label: 'inbox', detail: 'true: your unread inbox items' },
      { label: 'doorbell', detail: 'a camera by name: its last ring or visitor' },
      { label: 'priority', detail: '"high": an inbox tile’s urgent items only' },
      { label: 'chart', detail: '"line": sensors over time' },
      { label: 'series', detail: 'a chart’s sensors, up to 4' },
      { label: 'range', detail: 'a chart’s span: 6h, 24h, 7d or 30d' },
      { label: 'size', detail: 'small, wide or large' },
      { label: 'title', detail: 'the tile’s name on this board' },
    ]
  }
  if (path.length === 4 && path[0] === 'tiles' && path[2] === 'series') {
    return [
      { label: 'sensor', detail: 'a device by name' },
      { label: 'field', detail: 'a state field, like humidity' },
      { label: 'room', detail: 'which room the sensor is in' },
    ]
  }
  return []
}

const TYPE_KEYS: TileType[] = ['heading', 'device', 'scene', 'camera', 'routine', 'now_playing', 'chart', 'inbox', 'doorbell']

/** The tile type of an object in the document, from its keys. */
function tileTypeOf(state: EditorState, obj: SyntaxNode): TileType | null {
  const keys = obj.getChildren('Property').map((p) => keyOf(state, p))
  return TYPE_KEYS.find((k) => keys.includes(k)) ?? (keys.includes('room') ? 'room' : null)
}

type Catalog = Pick<TileContext, 'devices' | 'routines' | 'rooms'>

function namesFor(key: string, c: Catalog): Completion[] {
  const devices = [...c.devices.values()]
  const pick = key === 'scene' ? devices.filter((d) => d.domain === 'scene')
    : key === 'camera' || key === 'doorbell' ? devices.filter((d) => d.domain === 'camera')
    : key === 'device' || key === 'sensor' ? devices
    : null
  if (pick) return pick.map((d) => ({ label: d.name, detail: [d.room_name, d.domain.replaceAll('_', ' ')].filter(Boolean).join(' · ') }))
  if (key === 'routine') return [...c.routines.values()].map((r) => ({ label: r.name, detail: 'routine' }))
  if (key === 'room') return [...c.rooms.values()].map((r) => ({ label: r.name, detail: 'room' }))
  return []
}

export function boardCompletions(catalog: () => Catalog) {
  return (ctx: CompletionContext): CompletionResult | null => {
    const node = syntaxTree(ctx.state).resolveInner(ctx.pos, -1)
    const inString = node.name === 'String' || node.name === 'PropertyName'
    if (!inString) return null
    const from = node.from + 1
    const options = (() => {
      const parent = node.parent
      if (node.name === 'PropertyName' || parent?.name === 'Object') {
        // A key: the object it is in decides which keys fit.
        const obj = node.name === 'PropertyName' ? parent?.parent : parent
        const path = obj ? valuePath(ctx.state, obj) : null
        return path ? keysFor(path) : []
      }
      if (parent?.name !== 'Property') return []
      const key = keyOf(ctx.state, parent)
      const obj = parent.parent
      if (key === 'chart') return [{ label: 'line', detail: 'sensors over time' }]
      if (key === 'priority') return [{ label: 'high', detail: 'only items a high-priority alert came with' }]
      if (key === 'range') return [{ label: '6h' }, { label: '24h', detail: 'the default' }, { label: '7d' }, { label: '30d' }]
      if (key === 'visibility') return [{ label: 'private', detail: 'only you' }, { label: 'household', detail: 'everyone in the household' }]
      if (key === 'size') {
        const t = obj && tileTypeOf(ctx.state, obj)
        return (t ? TILE_SIZES[t] : ['small', 'wide', 'large']).map((s) => ({ label: s }))
      }
      // "room" next to a device names a room too.
      return namesFor(key, catalog())
    })()
    if (!options.length) return null
    return { from, options, validFor: /^[^"\n]*$/ }
  }
}

function hover(result: () => BoardCheck | null) {
  return hoverTooltip((view, pos) => {
    const node = syntaxTree(view.state).resolveInner(pos, 1)
    if (node.name !== 'String' || node.parent?.name !== 'Property') return null
    const path = valuePath(view.state, node)
    const hit = path && result()?.resolved.find((r) => JSON.stringify(r.path) === JSON.stringify(path))
    if (!hit) return null
    return {
      pos: node.from,
      end: node.to,
      above: true,
      create: () => {
        const dom = document.createElement('div')
        dom.className = 'cm-board-hover'
        dom.textContent = [hit.name, hit.room, `${hit.type} ${hit.id}`].filter(Boolean).join(' · ')
        return { dom }
      },
    }
  })
}

const syntaxError = jsonParseLinter()

/**
 * boardJson is the editor's extensions. `check` asks the server (debounced by the linter);
 * its answer goes to `onResult` and is kept for hover.
 */
export function boardJson(opts: {
  catalog: () => Catalog
  check: (doc: BoardDocument) => Promise<BoardCheck>
  onResult: (r: BoardCheck | null, error?: unknown) => void
}): Extension {
  let last: BoardCheck | null = null
  const lint = linter(async (view): Promise<Diagnostic[]> => {
    const text = view.state.doc.toString()
    let doc: unknown
    try {
      doc = JSON.parse(text)
    } catch {
      opts.onResult(null)
      return syntaxError(view)
    }
    if (!doc || typeof doc !== 'object' || Array.isArray(doc)) {
      opts.onResult(null)
      return [{ from: 0, to: Math.min(text.length, 1), severity: 'error', message: 'A board is a JSON object: {"name": …, "tiles": […]}' }]
    }
    try {
      last = await opts.check(doc as BoardDocument)
    } catch (e) {
      opts.onResult(null, e)
      return []
    }
    opts.onResult(last)
    return last.errors.map((e) => {
      const r = rangeAt(view.state, e.path) ?? { from: 0, to: Math.min(text.length, 1) }
      return { from: r.from, to: r.to, severity: 'error', message: e.message }
    })
  }, { delay: 500 })
  return [json(), syntaxHighlighting(highlight), lint, autocompletion({ override: [boardCompletions(opts.catalog)], icons: false }), hover(() => last), theme]
}

const highlight = HighlightStyle.define([
  { tag: tags.propertyName, color: 'var(--color-primary)' },
  { tag: tags.string, color: 'var(--color-text)' },
  { tag: [tags.number, tags.bool, tags.null], color: 'var(--color-success)' },
  { tag: tags.punctuation, color: 'var(--color-text-muted)' },
])

const theme = EditorView.theme({
  '.cm-lintRange-error': { backgroundImage: 'none', textDecoration: 'underline wavy var(--color-danger)', textUnderlineOffset: '3px' },
  '.cm-tooltip-lint, .cm-board-hover': { padding: '0.375rem 0.625rem', fontSize: '0.8125rem' },
  '.cm-diagnostic-error': { borderLeft: 'none', color: 'var(--color-text)' },
  '.cm-gutters': { backgroundColor: 'transparent', border: 'none' },
})
