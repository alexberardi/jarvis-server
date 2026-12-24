import { useState } from 'react'
import { Link } from 'react-router-dom'
import { QrCode, SendHorizontal } from 'lucide-react'
import MessageBubble from '@/components/chat/MessageBubble'
import { brainOf } from '@/components/brain/brain'
import { Button, Input } from '@/components/ui'
import { useAuth } from '@/hooks/useAuth'
import { useChat } from '@/hooks/useChat'
import { useLabels } from '@/hooks/useModelManager'
import { useAllSettings } from '@/hooks/useSettings'
import { nameOf } from '@/lib/session'
import { readPrivacy } from './privacy'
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

/** The one line of privacy summary (S4), from the settings Privacy changes. */
function PrivacyLine() {
  const settings = useAllSettings()
  const labels = useLabels()
  const search = readPrivacy(settings.data?.services)['cc/web_search.enabled']
  const brain = brainOf(labels.data?.labels.find((l) => l.label === 'live')?.config)
  const away = brain?.cloud ? `Conversations go to ${brain.name} to be answered. ` : ''
  return (
    <p className="text-small text-text-muted">
      <span className="font-semibold text-text">Privacy:</span> web search is {search ? 'on' : 'off'}. {away}
      Everything else stays on this computer.{' '}
      <Link to="/admin/settings/all?screen=privacy" className="text-primary underline underline-offset-2">
        Change
      </Link>
    </p>
  )
}

/** SayHiStep is the first run's last step (S4): chat, the phone, and the privacy line. */
export default function SayHiStep({ onFinish, onBack }: { onFinish: () => void; onBack: () => void }) {
  return (
    <div className="space-y-5">
      <StepHeader title="Say hi to Jarvis">Jarvis is ready. Try asking something.</StepHeader>
      <SayHi />
      <div className="flex items-center gap-4 rounded-card border border-border p-4">
        {/* Placeholder until simple setup 1d puts the phone's sign-in QR here. */}
        <span aria-hidden className="flex size-20 shrink-0 items-center justify-center rounded-control bg-surface-alt text-text-muted">
          <QrCode size={40} />
        </span>
        <div>
          <p className="text-body font-semibold text-text">Get Jarvis on your phone</p>
          <p className="text-small text-text-muted">
            Soon you'll scan a code here with your phone's camera to sign in, no typing. For now, install the Jarvis app and
            sign in with the email and password you just made.
          </p>
        </div>
      </div>
      <PrivacyLine />
      <StepActions back={<Button onClick={onBack}>Back</Button>}>
        <Button variant="primary" onClick={onFinish}>
          Go to Jarvis
        </Button>
      </StepActions>
    </div>
  )
}
