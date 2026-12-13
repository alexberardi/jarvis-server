import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { getInboxItem } from '@/api/inbox'
import type { ThreadMessage } from '@/api/thread'
import InboxCardActions from '@/components/inbox/InboxCardActions'
import { Button } from '@/components/ui'
import { inboxKeys } from '@/hooks/useInbox'
import MessageBubble from './MessageBubble'

/** A card reads as its title, in bold, over its summary (cc stores them a line apart). */
const bubbleText = (t: ThreadMessage) => {
  if (t.source !== 'inbox') return t.text
  const [title, ...rest] = t.text.split('\n')
  return rest.length ? `**${title}**\n\n${rest.join('\n')}` : t.text
}

/** "Today", "Yesterday", or the date, in the browser's time zone. */
function dayLabel(iso: string): string {
  const d = new Date(iso)
  const today = new Date()
  const yesterday = new Date(today)
  yesterday.setDate(today.getDate() - 1)
  if (d.toDateString() === today.toDateString()) return 'Today'
  if (d.toDateString() === yesterday.toDateString()) return 'Yesterday'
  return d.toLocaleDateString(undefined, { weekday: 'short', month: 'short', day: 'numeric', ...(d.getFullYear() === today.getFullYear() ? {} : { year: 'numeric' }) })
}

const sourceNote: Record<ThreadMessage['source'], string> = { chat: '', channel: 'In your chat app', voice: 'Said aloud', inbox: '' }

/** A card of Jarvis's in the thread: its text, then the inbox item's buttons and fields. */
function CardActions({ hh, id }: { hh: string; id: string }) {
  const q = useQuery({ queryKey: inboxKeys.item(hh, id), queryFn: () => getInboxItem(id), retry: false })
  if (q.isError) return <p className="mt-1 text-caption text-text-muted">This card was removed from the inbox.</p>
  if (!q.data) return null
  return (
    <div className="mt-2 flex flex-col gap-2">
      <InboxCardActions key={q.data.id} item={q.data} refresh={() => q.refetch().then((r) => r.data)} />
      <Link to={`/inbox/${encodeURIComponent(id)}`} className="w-fit rounded-control text-small text-primary underline-offset-2 hover:underline">
        Open in inbox
      </Link>
    </div>
  )
}

interface Props {
  hh: string
  userName: string
  pages: ThreadMessage[][]
  hasOlder: boolean
  loadingOlder: boolean
  onOlder: () => void
}

/** ThreadHistory is what came before this conversation: chat, voice, chat apps and Jarvis's cards. */
export default function ThreadHistory({ hh, userName, pages, hasOlder, loadingOlder, onOlder }: Props) {
  const msgs = [...pages].reverse().flat()
  return (
    <>
      {hasOlder && (
        <Button size="sm" variant="ghost" className="self-center" loading={loadingOlder} onClick={onOlder}>
          Show earlier messages
        </Button>
      )}
      {msgs.map((t, i) => {
        const day = dayLabel(t.created_at)
        return (
          <div key={`t${t.id}`} className="flex flex-col gap-4">
            {(i === 0 || dayLabel(msgs[i - 1].created_at) !== day) && (
              <p className="flex items-center gap-3 text-caption text-text-muted before:h-px before:flex-1 before:bg-border after:h-px after:flex-1 after:bg-border">{day}</p>
            )}
            <div>
              <MessageBubble message={{ id: `t${t.id}`, role: t.role, text: bubbleText(t) }} userName={userName} latest={false} busy={false} />
              {t.role === 'user' && sourceNote[t.source] && <p className="mt-1 text-right text-caption text-text-muted">{sourceNote[t.source]}</p>}
              {t.inbox_item_id && (
                <div className="max-w-[88%] sm:max-w-[75%]">
                  <CardActions hh={hh} id={t.inbox_item_id} />
                </div>
              )}
            </div>
          </div>
        )
      })}
    </>
  )
}
