import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { BellRing, ImageOff, TriangleAlert } from 'lucide-react'
import type { BoardTile, PackageTileEntry } from '@/api/boards'
import { fetchAttachment } from '@/api/inbox'
import { timeAgo } from '@/lib/time'
import { cn } from '@/lib/utils'

const box = 'flex h-full min-h-24 w-full gap-3 rounded-card border border-border bg-surface p-3'

interface Props {
  tile: BoardTile
  entry: PackageTileEntry | undefined
  /** The tile's name: its rename, or the camera's. */
  name: string
}

/** The card's picture: the gateway wants the bearer header, so it comes as a Blob for an object URL. */
function useSnapshot(itemId: string | undefined, snapshotId: string | undefined) {
  const key = itemId && snapshotId ? `${itemId}/${snapshotId}` : ''
  // Kept with the card it belongs to, so a newer card shows loading until its own picture arrives.
  const [got, setGot] = useState<{ key: string; url: string | null }>({ key: '', url: null })
  useEffect(() => {
    if (!itemId || !snapshotId) return
    const k = `${itemId}/${snapshotId}`
    let live = true
    let made: string | null = null
    fetchAttachment(itemId, snapshotId).then(
      (b) => { if (live) { made = URL.createObjectURL(b); setGot({ key: k, url: made }) } },
      () => { if (live) setGot({ key: k, url: null }) },
    )
    return () => { live = false; if (made) URL.revokeObjectURL(made) }
  }, [itemId, snapshotId])
  const mine = got.key === key && key !== ''
  return { url: mine ? got.url : null, failed: mine && got.url === null }
}

/**
 * A doorbell tile (docs/BOARDS.md Q25): one camera's last ring or visitor, with the card's
 * picture, its time and, when a member or guest was recognised, their name. Tapping opens the card.
 */
export default function DoorbellTile({ tile, entry, name }: Props) {
  const ev = entry?.state === 'ready' ? entry.data?.event : undefined
  const { url, failed } = useSnapshot(ev?.id, ev?.snapshot_id)
  const large = tile.size === 'large'

  if (!entry || entry.state === 'loading') {
    return <div className={cn(box, 'motion-safe:animate-pulse')} role="status" aria-label={`${name}: loading`} />
  }
  if (entry.state !== 'ready' || !entry.data) {
    return (
      <div className={cn(box, 'flex-col')} role="group" aria-label={`${name}: not available`}>
        <TriangleAlert size={20} aria-hidden className="text-text-muted" />
        <span className="mt-auto min-w-0">
          <span className="block truncate text-subheading">{name}</span>
          <span className="block text-small text-text-muted">{entry.error || "This tile isn't working"}</span>
        </span>
      </div>
    )
  }
  if (!ev) {
    return (
      <div className={cn(box, 'flex-col')} role="group" aria-label={`${name}: no rings yet`}>
        <BellRing size={20} aria-hidden className="text-text-muted" />
        <span className="mt-auto min-w-0">
          <span className="block truncate text-subheading">{name}</span>
          <span className="block text-small text-text-muted">No rings or visitors yet</span>
        </span>
      </div>
    )
  }

  const when = timeAgo(ev.created_at)
  return (
    <Link to={`/inbox/${encodeURIComponent(ev.id)}`} aria-label={`${name}: ${ev.title}${ev.name ? `, ${ev.name}` : ''}, ${when}`}
      className={cn(box, large && 'flex-col', 'transition-colors hover:border-primary active:scale-[0.99]')}>
      {ev.snapshot_id && (
        <span className={cn('relative shrink-0 overflow-hidden rounded-md bg-surface-alt', large ? 'aspect-video w-full' : 'aspect-video h-full max-h-28 self-center')}>
          {url
            ? <img src={url} alt="" className="absolute inset-0 h-full w-full object-cover" />
            : failed
            ? <ImageOff size={18} aria-hidden className="absolute inset-0 m-auto text-text-muted" />
            : <span className="absolute inset-0 motion-safe:animate-pulse" />}
        </span>
      )}
      <span className="flex min-w-0 flex-1 flex-col justify-center gap-0.5">
        <span className="flex min-w-0 items-center gap-1.5 text-small text-text-muted">
          <BellRing size={14} aria-hidden className="shrink-0" />
          <span className="truncate" title={name}>{name}</span>
        </span>
        <span className="truncate text-body" title={ev.title}>{ev.title}</span>
        <span className="truncate text-small text-text-muted tabular-nums">
          {ev.name ? <><span className="text-text">{ev.name}</span> · </> : null}{when}
        </span>
      </span>
    </Link>
  )
}
