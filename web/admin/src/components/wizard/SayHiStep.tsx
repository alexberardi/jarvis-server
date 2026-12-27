import { useState } from 'react'
import { Link } from 'react-router-dom'
import { SendHorizontal } from 'lucide-react'
import MessageBubble from '@/components/chat/MessageBubble'
import PhoneSignInQR from '@/components/setup/PhoneSignInQR'
import { Button, Input } from '@/components/ui'
import { useAuth } from '@/hooks/useAuth'
import { useChat } from '@/hooks/useChat'
import { nameOf } from '@/lib/session'
import { StepActions, StepHeader } from './StepFrame'

const TRY = "What's the weather like this afternoon?"

/** SayHi is a small live chat with Jarvis, through the household's default device. */
function SayHi() {
  const { state, activeHouseholdId } = useAuth()
  const chat = useChat(state.user?.id ?? 0, activeHouseholdId)
  const [text, setText] = useState('')
  const noDevices = !chat.nodesLoading && !chat.nodesError && chat.nodes.length === 0

  if (noDevices) {
    return (
      <div className="rounded-card bg-surface-alt p-4 text-body text-text">
        <p>Jarvis answers through a device in your home, and none is added yet.</p>
        <Link to="/nodes" className="mt-2 inline-block text-small text-primary underline underline-offset-2">
          Add this computer or a speaker
        </Link>
      </div>
    )
  }

  function send(t: string) {
    if (!t.trim() || !chat.node || chat.busy) return
    chat.send(t.trim())
    setText('')
  }

  return (
    <div className="space-y-3 rounded-card bg-surface-alt p-4">
      <div aria-live="polite" className="max-h-80 space-y-3 overflow-y-auto">
        {chat.messages.map((m, i) => (
          <MessageBubble
            key={m.id}
            message={m}
            userName={nameOf(state.user)}
            latest={i === chat.messages.length - 1}
            busy={chat.busy}
            onAnswer={send}
            onAction={(a) => chat.runAction(m.id, a)}
          />
        ))}
      </div>
      <form
        className="flex items-end gap-2"
        onSubmit={(e) => {
          e.preventDefault()
          send(text)
        }}
      >
        <Input
          aria-label="Say something to Jarvis"
          placeholder={TRY}
          value={text}
          onChange={(e) => setText(e.target.value)}
          wrapperClassName="flex-1"
        />
        <Button type="submit" variant="primary" aria-label="Send" disabled={!chat.node || chat.busy || !text.trim()} icon={<SendHorizontal size={16} aria-hidden />} />
      </form>
    </div>
  )
}

/** SayHiStep is the first run's last step (S4): chat and the phone (What Jarvis can do asked about privacy). */
export default function SayHiStep({ onFinish, onBack }: { onFinish: () => void; onBack: () => void }) {
  return (
    <div className="space-y-5">
      <StepHeader title="Say hi to Jarvis">Jarvis is ready. Try asking something.</StepHeader>
      <SayHi />
      <div className="flex flex-col items-center gap-4 rounded-card border border-border p-4 sm:flex-row">
        <PhoneSignInQR />
        <div>
          <p className="text-body font-semibold text-text">Get Jarvis on your phone</p>
          <p className="text-small text-text-muted">
            Scan this with your phone's camera. It opens the Jarvis app already signed in, no typing. The code works once
            and renews itself every few minutes.
          </p>
        </div>
      </div>
      <StepActions back={<Button onClick={onBack}>Back</Button>}>
        <Button variant="primary" onClick={onFinish}>
          Go to Jarvis
        </Button>
      </StepActions>
    </div>
  )
}
