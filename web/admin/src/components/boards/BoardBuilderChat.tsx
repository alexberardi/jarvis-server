import { useRef, useState, type FormEvent, type KeyboardEvent } from 'react'
import { Sparkles } from 'lucide-react'
import { draftBoard, type BoardDocument, type BoardDraft, type BoardDraftTurn } from '@/api/boards'
import { Button } from '@/components/ui'
import { fieldControl } from '@/components/ui/fieldStyles'
import { errorMessage } from '@/lib/errors'
import { cn } from '@/lib/utils'

interface Props {
  hh: string
  /** The board as the editor has it now, or null while it isn't valid JSON. */
  current: () => BoardDocument | null
  onDraft: (d: BoardDraft) => void
}

/**
 * BoardBuilderChat is the board builder's chat (docs/BOARDS.md Q16): describe a board, Jarvis
 * drafts it into the editor, and the next message revises whatever the editor holds then,
 * your own edits included.
 */
export default function BoardBuilderChat({ hh, current, onDraft }: Props) {
  const [turns, setTurns] = useState<BoardDraftTurn[]>([])
  const [text, setText] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const abort = useRef<AbortController | null>(null)

  const send = async (e?: FormEvent) => {
    e?.preventDefault()
    const ask = text.trim()
    if (!ask || busy) return
    const next: BoardDraftTurn[] = [...turns, { role: 'user', content: ask }]
    setTurns(next)
    setText('')
    setError(null)
    setBusy(true)
    abort.current = new AbortController()
    try {
      const d = await draftBoard(hh, next.slice(-20), current() ?? undefined, abort.current.signal)
      setTurns([...next, { role: 'assistant', content: d.reply || 'Here is a draft.' }])
      onDraft(d)
    } catch (err) {
      if (abort.current?.signal.aborted) {
        setTurns(turns)
        setText(ask)
      } else {
        setError(errorMessage(err, 'Jarvis couldn’t draft the board'))
      }
    } finally {
      setBusy(false)
      abort.current = null
    }
  }

  const onKey = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) void send(e)
  }

  return (
    <section aria-label="Build with Jarvis" className="flex min-w-0 flex-col gap-3 rounded-card bg-surface p-4">
      <h2 className="flex items-center gap-2 text-subheading"><Sparkles size={16} aria-hidden className="text-primary" />Build with Jarvis</h2>
      {turns.length === 0 ? (
        <p className="text-small text-text-muted">Describe the board you want, like “a bedtime board with the bedroom lights, the fan and the nursery camera”. Jarvis drafts it into the preview; ask again to change it, or edit the JSON yourself.</p>
      ) : (
        <ol aria-label="Conversation" aria-live="polite" className="flex max-h-72 flex-col gap-2 overflow-y-auto lg:max-h-[calc(100dvh-20rem)]">
          {turns.map((t, i) => (
            <li key={i} className={cn('max-w-[85%] rounded-control px-3 py-2 text-small',
              t.role === 'user' ? 'self-end border border-primary/25 bg-primary-soft text-text' : 'self-start border border-border bg-surface-alt text-text')}>
              <span className="sr-only">{t.role === 'user' ? 'You: ' : 'Jarvis: '}</span>{t.content}
            </li>
          ))}
          {busy && <li className="self-start px-3 py-2 text-small text-text-muted">Drafting…</li>}
        </ol>
      )}
      {error && <p role="alert" className="text-small text-danger">{error}</p>}
      <form onSubmit={(e) => void send(e)} className="flex items-end gap-2">
        <label htmlFor="board-builder-ask" className="sr-only">Ask Jarvis</label>
        <textarea id="board-builder-ask" rows={2} value={text} onChange={(e) => setText(e.target.value)} onKeyDown={onKey}
          placeholder="Add the porch light under an Outside heading" maxLength={4000}
          className={cn(fieldControl, 'h-auto min-w-0 flex-1 resize-none py-2')} />
        {busy
          ? <Button onClick={() => abort.current?.abort()}>Stop</Button>
          : <Button type="submit" variant="primary" disabled={!text.trim()}>Send</Button>}
      </form>
    </section>
  )
}
