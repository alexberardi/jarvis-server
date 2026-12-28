import { History } from 'lucide-react'
import type { ConversationSummary } from '@/api/conversations'
import { Button, EmptyState, List, ListItem, SkeletonList } from '@/components/ui'
import { useConversations } from '@/hooks/useConversations'
import { errorMessage } from '@/lib/errors'
import { dayLabel } from '@/lib/format'

const when = (iso: string) => `${dayLabel(iso)}, ${new Date(iso).toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' })}`

/** HistoryList is the member's past conversations, newest first: the first thing they said, and when. */
export default function HistoryList({ hh, onOpen }: { hh: string; onOpen: (c: ConversationSummary) => void }) {
  const q = useConversations(hh)
  if (q.isPending) return <SkeletonList rows={4} label="Loading conversations" className="p-4" />
  if (q.isError) return <p className="p-4 text-small text-danger">{errorMessage(q.error, 'Could not load your conversations')}</p>
  const rows = q.data.pages.flatMap((p) => p.conversations)
  if (rows.length === 0) {
    return <EmptyState icon={<History size={20} />} title="No conversations yet" description="Your chats with Jarvis show up here." className="py-10" />
  }
  return (
    <div className="flex flex-col">
      <List label="Past conversations">
        {rows.map((c) => (
          <ListItem key={c.id} title={c.first_user_text.split('\n')[0] || 'Untitled conversation'} description={when(c.last_at)} onClick={() => onOpen(c)} />
        ))}
      </List>
      {q.hasNextPage && (
        <Button size="sm" variant="ghost" className="m-2 self-center" loading={q.isFetchingNextPage} onClick={() => void q.fetchNextPage()}>
          Load older
        </Button>
      )}
    </div>
  )
}
