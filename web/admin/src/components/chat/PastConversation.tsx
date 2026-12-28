import { ArrowLeft } from 'lucide-react'
import type { Conversation, ConversationSummary } from '@/api/conversations'
import { Button, SkeletonList } from '@/components/ui'
import { useConversation } from '@/hooks/useConversations'
import { errorMessage } from '@/lib/errors'
import ThreadHistory from './ThreadHistory'

interface Props {
  hh: string
  summary: ConversationSummary
  userName: string
  onBack: () => void
  /** Offered only while the conversation is still open on the server. */
  onContinue: (c: Conversation) => void
}

/** PastConversation is one conversation from History, read-only, with Continue while it is open. */
export default function PastConversation({ hh, summary, userName, onBack, onContinue }: Props) {
  const q = useConversation(hh, summary.id)
  return (
    <div className="mx-auto flex max-w-3xl flex-col gap-4">
      <div className="flex items-center gap-2">
        <Button variant="ghost" size="sm" icon={<ArrowLeft size={16} aria-hidden="true" />} onClick={onBack}>
          Back to chat
        </Button>
        {q.data?.open ? (
          <Button size="sm" variant="primary" className="ml-auto" onClick={() => onContinue(q.data)}>
            Continue
          </Button>
        ) : (
          q.data && <span className="ml-auto text-caption text-text-muted">This conversation has ended</span>
        )}
      </div>
      {q.isPending ? (
        <SkeletonList rows={3} label="Loading conversation" />
      ) : q.isError ? (
        <p className="text-small text-danger">{errorMessage(q.error, 'Could not load this conversation')}</p>
      ) : (
        <ThreadHistory hh={hh} userName={userName} pages={[q.data.messages]} hasOlder={false} loadingOlder={false} onOlder={() => {}} />
      )}
    </div>
  )
}
