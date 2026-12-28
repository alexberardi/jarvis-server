import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Trash2 } from 'lucide-react'
import { clearThread, getThread, setThreadRetention } from '@/api/thread'
import { Alert, Button, Card, Dialog, Select, toast } from '@/components/ui'
import { useAuth } from '@/hooks/useAuth'
import { conversationsKey } from '@/hooks/useConversations'
import { chatKey } from '@/lib/chatState'
import { errorMessage } from '@/lib/errors'

const DAYS = [7, 30, 90, 180, 365]

const daysLabel = (d: number) => (d === 365 ? '1 year' : `${d} days`)

/**
 * ChatHistoryCard is the member's control over their thread (ALWAYS-ON.md G3, decision 4): how
 * long it is kept (90 days by default, for every household) and clearing it in this household.
 */
export default function ChatHistoryCard() {
  const { activeHouseholdId: hh, state } = useAuth()
  const qc = useQueryClient()
  const [confirming, setConfirming] = useState(false)
  const retentionKey = ['thread-retention', hh] as const
  const q = useQuery({
    queryKey: retentionKey,
    queryFn: async () => (await getThread(hh, undefined, 1)).retention_days,
    enabled: !!hh,
  })

  const keep = useMutation({
    mutationFn: (days: number) => setThreadRetention(hh, days),
    onSuccess: (days) => {
      qc.setQueryData(retentionKey, days)
      toast.success(`Kept for ${daysLabel(days)}`)
    },
    onError: (err) => toast.error(errorMessage(err, "Couldn't change it. Try again.")),
  })
  const clear = useMutation({
    mutationFn: () => clearThread(hh),
    onSuccess: () => {
      setConfirming(false)
      void qc.invalidateQueries({ queryKey: conversationsKey(hh) })
      // The chat page's open conversation is in the tab, not the thread: it goes too.
      if (state.user) sessionStorage.removeItem(chatKey(state.user.id, hh))
      toast.success('Chat history cleared')
    },
    onError: (err) => toast.error(errorMessage(err, "Couldn't clear it. Try again.")),
  })

  const days = q.data
  // A value set some other way (the API) is still shown as the current choice.
  const options = [...new Set([...DAYS, ...(days ? [days] : [])])]
    .sort((a, b) => a - b)
    .map((d) => ({ value: String(d), label: daysLabel(d) }))

  return (
    <Card as="section" aria-labelledby="account-chat-history">
      <h2 id="account-chat-history" className="text-subheading text-text">
        Chat history
      </h2>
      <p className="mt-1 text-small text-pretty text-text-muted">
        Your chats with Jarvis, what you said to a node that knew your voice, and Jarvis’s messages to you. Only you can see it.
      </p>
      <div className="mt-4 flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between">
        <Select
          id="chat-history-keep"
          label="Keep for"
          wrapperClassName="sm:w-48"
          value={days ? String(days) : ''}
          disabled={!days || keep.isPending}
          options={days ? options : [{ value: '', label: q.isError ? 'Unavailable' : 'Loading…' }]}
          onValueChange={(v) => keep.mutate(Number(v))}
        />
        {/* Quiet until confirmed, as Delete board: only the dialog's button is red. */}
        <Button variant="ghost" icon={<Trash2 size={16} aria-hidden />} className="self-start sm:self-auto" onClick={() => setConfirming(true)} disabled={!hh}>
          Clear history
        </Button>
      </div>

      <Dialog
        open={confirming}
        onClose={() => !clear.isPending && setConfirming(false)}
        dismissible={!clear.isPending}
        title="Clear your chat history?"
        footer={
          <>
            <Button disabled={clear.isPending} onClick={() => setConfirming(false)}>
              Keep it
            </Button>
            <Button variant="danger" loading={clear.isPending} onClick={() => clear.mutate()}>
              Clear history
            </Button>
          </>
        }
      >
        <Alert tone="warning" title="This can't be undone">
          Every message in this household's chat history is deleted. Jarvis won't remember earlier turns, and the cards stay in your inbox.
        </Alert>
      </Dialog>
    </Card>
  )
}
