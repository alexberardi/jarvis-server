import { Link } from 'react-router-dom'
import { BellRing, Inbox, TriangleAlert } from 'lucide-react'
import type { BoardTile, PackageTileEntry } from '@/api/boards'
import { timeAgo } from '@/lib/time'
import { cn } from '@/lib/utils'

const box = 'flex h-full min-h-24 w-full flex-col gap-2 rounded-card border border-border bg-surface p-3'

interface Props {
  tile: BoardTile
  entry: PackageTileEntry | undefined
}

/**
 * An inbox tile (docs/BOARDS.md Q23, Q24): the viewer's own unread items, newest first, each
 * opening the item; "high" priority shows only the urgent ones. Each member sees their own, so a
 * Household board shows everyone a different list.
 */
export default function InboxTile({ tile, entry }: Props) {
  const high = tile.priority === 'high'
  const title = tile.title || (high ? 'Alerts' : 'Inbox')
  const Icon = high ? BellRing : Inbox
  if (!entry || entry.state === 'loading') {
    return <div className={cn(box, 'motion-safe:animate-pulse')} role="status" aria-label={`${title}: loading`} />
  }
  if (entry.state !== 'ready' || !entry.data) {
    return (
      <div className={box} role="group" aria-label={`${title}: not available`}>
        <TriangleAlert size={20} aria-hidden className="text-text-muted" />
        <span className="mt-auto min-w-0">
          <span className="block truncate text-subheading">{title}</span>
          <span className="block text-small text-text-muted">{entry.error || "This tile isn't working"}</span>
        </span>
      </div>
    )
  }
  const items = entry.data.items ?? []
  const total = entry.data.total ?? items.length
  const more = total - items.length
  return (
    <div className={box} role="group" aria-label={`${title}, ${total} unread`}>
      <div className="flex min-w-0 items-center gap-2">
        <Icon size={16} aria-hidden className="shrink-0 text-text-muted" />
        <Link to="/inbox" className="min-w-0 flex-1 truncate text-small text-text-muted hover:text-text" title={title}>{title}</Link>
        {total > 0 && <span className="inline-flex h-5 min-w-5 shrink-0 items-center justify-center rounded-pill bg-primary px-1.5 text-caption text-on-primary tabular-nums">{total}</span>}
      </div>
      {items.length === 0 ? (
        <p className="text-body text-text-muted">{high ? 'No alerts' : 'Nothing unread'}</p>
      ) : (
        <ul className="flex flex-col divide-y divide-border">
          {items.map((it) => (
            <li key={it.id} className="min-w-0 py-1.5 first:pt-0">
              <Link to={`/inbox/${encodeURIComponent(it.id)}`} className="flex min-w-0 items-center gap-2 rounded-sm hover:text-primary">
                {it.high && !high && <BellRing size={14} aria-label="High priority" className="shrink-0 text-danger" />}
                <span className="min-w-0 flex-1 truncate text-body" title={it.title}>{it.title}</span>
                <span className="shrink-0 text-small text-text-muted tabular-nums">{timeAgo(it.created_at)}</span>
              </Link>
            </li>
          ))}
        </ul>
      )}
      {more > 0 && <Link to="/inbox" className="text-small text-text-muted hover:text-text">and {more} more</Link>}
    </div>
  )
}
