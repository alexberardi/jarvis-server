import { useState } from 'react'
import { ChevronLeft } from 'lucide-react'
import { TILE_SIZES, type BoardTile, type TileType } from '@/api/boards'
import { Button, Dialog, EmptyState, Input, List } from '@/components/ui'
import { domainIcon, itemsFor, tileIcon, type TileContext } from '@/lib/boards'

const TYPES: { type: TileType; label: string }[] = [
  { type: 'device', label: 'Device' },
  { type: 'scene', label: 'Scene' },
  { type: 'routine', label: 'Routine' },
  { type: 'camera', label: 'Camera' },
  { type: 'room', label: 'Room' },
  { type: 'now_playing', label: 'Now playing' },
  { type: 'inbox', label: 'Inbox' },
  { type: 'doorbell', label: 'Doorbell' },
  { type: 'heading', label: 'Heading' },
]


interface Props {
  ctx: Pick<TileContext, 'devices' | 'routines' | 'rooms'>
  /** Favorites takes only devices, scenes and routines (Q3). */
  favorites: boolean
  onAdd: (t: BoardTile) => void
  onClose: () => void
}

/** AddTileDialog picks a tile type, then the item it shows (or a heading's text). */
export default function AddTileDialog({ ctx, favorites, onAdd, onClose }: Props) {
  const [type, setType] = useState<TileType | null>(null)
  const [search, setSearch] = useState('')
  const [heading, setHeading] = useState('')
  const types = favorites ? TYPES.filter((t) => t.type === 'device' || t.type === 'scene' || t.type === 'routine') : TYPES
  const add = (t: Omit<BoardTile, 'size'>) => onAdd({ ...t, size: TILE_SIZES[t.type][0] })
  const pick = (t: TileType) => (t === 'now_playing' || t === 'inbox' ? add({ type: t }) : setType(t))
  const items = type ? itemsFor(type, ctx).filter((i) => `${i.name} ${i.sub}`.toLowerCase().includes(search.toLowerCase())) : []
  const label = TYPES.find((t) => t.type === type)?.label

  return (
    <Dialog open onClose={onClose} title={type ? `Add ${label?.toLowerCase()}` : 'Add tile'}
      footer={type ? <Button icon={<ChevronLeft size={16} aria-hidden />} onClick={() => { setType(null); setSearch('') }}>Back</Button> : <Button onClick={onClose}>Cancel</Button>}>
      {!type ? (
        <List label="Tile types">
          {types.map((t) => {
            const Icon = tileIcon({ type: t.type, size: 'small' }, ctx)
            return <li key={t.type}><button type="button" className="flex w-full items-center gap-3 px-4 py-3 text-left hover:bg-surface-alt" onClick={() => pick(t.type)}>
              <Icon size={18} aria-hidden className="text-text-muted" />{t.label}
            </button></li>
          })}
        </List>
      ) : type === 'heading' ? (
        <form className="space-y-3" onSubmit={(e) => { e.preventDefault(); if (heading.trim()) add({ type, text: heading.trim() }) }}>
          <Input label="Heading" value={heading} maxLength={60} onChange={(e) => setHeading(e.target.value)} autoFocus />
          <Button variant="primary" type="submit" disabled={!heading.trim()}>Add heading</Button>
        </form>
      ) : (
        <div className="space-y-3">
          <Input type="search" label={`Search ${label?.toLowerCase()}s`} value={search} onChange={(e) => setSearch(e.target.value)} autoFocus />
          {items.length === 0 ? <EmptyState title={search ? 'Nothing matches' : `No ${label?.toLowerCase()}s yet`} description={search ? 'Try another name.' : undefined} />
            : <List label={`${label}s`}>{items.map((i) => {
              const Icon = type === 'routine' || type === 'room' ? tileIcon({ type, size: 'small' }, ctx) : domainIcon(i.domain)
              return <li key={i.id}><button type="button" className="flex w-full items-center gap-3 px-4 py-3 text-left hover:bg-surface-alt" onClick={() => add({ type, ref: i.id })}>
                <Icon size={18} aria-hidden className="shrink-0 text-text-muted" />
                <span className="min-w-0"><span className="block truncate">{i.name}</span><span className="block truncate text-small text-text-muted">{i.sub}</span></span>
              </button></li>
            })}</List>}
        </div>
      )}
    </Dialog>
  )
}
