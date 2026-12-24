import { useEffect, useRef, useState, type KeyboardEvent, type PointerEvent } from 'react'
import { Link, useLocation, useParams } from 'react-router-dom'
import { ArrowLeft, Hand, MonitorPlay } from 'lucide-react'
import { liveControl, streamLive, type LiveInput, type LiveState } from '@/api/live'
import { Alert, Button, Card, EmptyState, ErrorState, PageHeader, toast } from '@/components/ui'
import { useAuth } from '@/hooks/useAuth'
import { errorMessage } from '@/lib/errors'

interface Frame {
  src: string
  width: number
  height: number
}

// Keys sent by name (the server's liveKeys); any other single character is typed as text.
const NAMED_KEYS = new Set(['Enter', 'Backspace', 'Tab', 'Escape', 'Delete', 'ArrowLeft', 'ArrowUp', 'ArrowRight', 'ArrowDown', 'Home', 'End', 'PageUp', 'PageDown'])

/**
 * LiveViewPage shows an errand working in Jarvis's own browser (ALWAYS-ON.md G5 slice 2,
 * decision 3): its member and household admins watch, one of them takes it over (Jarvis pauses
 * at its next step) and hands it back. The member sees which admin is watching; an admin sees
 * that the member can see them.
 */
export default function LiveViewPage() {
  const { id = '' } = useParams()
  const from = useLocation().state as { title?: string; handOff?: string } | null
  const title = from?.title
  // What the errand waits on the member for (a sign-in, a robot check), until they hand it back.
  const [handOff, setHandOff] = useState(from?.handOff)
  const { activeHouseholdId: hh, state: auth } = useAuth()
  const me = auth.user?.id
  const [frame, setFrame] = useState<Frame | null>(null)
  const [live, setLive] = useState<LiveState>({ watchers: [], held_by: null })
  const [ended, setEnded] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [attempt, setAttempt] = useState(0)
  const [busy, setBusy] = useState(false)
  const screen = useRef<HTMLDivElement>(null)
  const pressed = useRef(false)
  const moving = useRef(false)
  const size = useRef({ width: 0, height: 0 }) // the page's, which input is in

  useEffect(() => {
    if (!hh || !id) return
    const ctl = new AbortController()
    streamLive(
      hh,
      id,
      (e) => {
        if (e.kind === 'frame') {
          size.current = { width: e.width, height: e.height }
          setFrame({ src: `data:image/jpeg;base64,${e.jpeg}`, width: e.width, height: e.height })
        }
        else if (e.kind === 'state') setLive({ watchers: e.watchers, held_by: e.held_by })
        else setEnded(true)
      },
      ctl.signal,
    )
      .then(() => setEnded(true))
      .catch((err) => {
        if (!ctl.signal.aborted) setError(errorMessage(err, "Couldn't open the live view."))
      })
    return () => ctl.abort()
  }, [hh, id, attempt])

  const mine = live.held_by?.user_id === me
  const send = (input: LiveInput) => liveControl(hh, id, input).catch((err) => toast.error(errorMessage(err, "That didn't reach the page.")))

  // A point on the shown frame, in the page's CSS pixels.
  const at = (clientX: number, clientY: number) => {
    const r = screen.current?.getBoundingClientRect()
    if (!r || r.width === 0) return { x: 0, y: 0 }
    return { x: ((clientX - r.left) / r.width) * size.current.width, y: ((clientY - r.top) / r.height) * size.current.height }
  }
  const hasFrame = frame !== null
  // Wheel scrolls the page, not this one: a non-passive listener, which React's onWheel isn't.
  useEffect(() => {
    const el = screen.current
    if (!el || !mine || !hasFrame) return
    const onWheel = (e: WheelEvent) => {
      e.preventDefault()
      const r = el.getBoundingClientRect()
      const x = ((e.clientX - r.left) / r.width) * size.current.width
      const y = ((e.clientY - r.top) / r.height) * size.current.height
      void liveControl(hh, id, { op: 'wheel', x, y, delta_x: e.deltaX, delta_y: e.deltaY }).catch(() => {})
    }
    el.addEventListener('wheel', onWheel, { passive: false })
    return () => el.removeEventListener('wheel', onWheel)
  }, [mine, hh, id, hasFrame])

  async function control(op: 'take_over' | 'hand_back') {
    setBusy(true)
    try {
      const r = await liveControl(hh, id, { op })
      if (op === 'take_over') {
        screen.current?.focus()
        toast.success('You have control. Jarvis waits at its next step.')
      } else {
        setHandOff(undefined)
        toast.success(r.resumed ? 'Handed back. Jarvis carries on.' : 'Handed back.')
      }
    } catch (err) {
      toast.error(errorMessage(err, op === 'take_over' ? "Couldn't take it over." : "Couldn't hand it back."))
    } finally {
      setBusy(false)
    }
  }

  function pointer(e: PointerEvent<HTMLDivElement>, op: 'mouse_down' | 'mouse_up' | 'mouse_move') {
    if (!mine || !frame) return
    if (op === 'mouse_move') {
      // Only drags matter (selecting, sliders), one request at a time.
      if (!pressed.current || moving.current) return
      moving.current = true
      void send({ op, ...at(e.clientX, e.clientY) }).finally(() => (moving.current = false))
      return
    }
    pressed.current = op === 'mouse_down'
    if (op === 'mouse_down') e.currentTarget.focus()
    void send({ op, ...at(e.clientX, e.clientY) })
  }

  function key(e: KeyboardEvent<HTMLDivElement>) {
    if (!mine || e.ctrlKey || e.metaKey || e.altKey) return
    if (NAMED_KEYS.has(e.key)) {
      e.preventDefault()
      void send({ op: 'key', key: e.key })
    } else if (e.key.length === 1) {
      e.preventDefault()
      void send({ op: 'text', text: e.key })
    }
  }

  const admins = live.watchers.filter((w) => w.admin && w.user_id !== me)
  const meAdmin = live.watchers.find((w) => w.user_id === me)?.admin
  const holder = live.held_by
  const status = holder
    ? mine
      ? 'You have control. Click and type in the page; Jarvis waits until you hand it back.'
      : `${holder.name} has taken it over. Jarvis waits until they hand it back.`
    : handOff
      ? `Paused: ${handOff}. Take over, do it in the page, then hand it back and Jarvis carries on.`
      : 'Jarvis is working. Take over to use the page yourself: Jarvis pauses at its next step.'

  return (
    <div className="mx-auto max-w-5xl space-y-4">
      <Link to="/errands" className="inline-flex items-center gap-1.5 text-small text-text-muted hover:text-text">
        <ArrowLeft size={14} aria-hidden />
        Errands
      </Link>
      <PageHeader title="Live view" description={title ?? 'An errand in Jarvis’s own browser.'} />

      {admins.length > 0 && (
        <Alert tone="warning" title={`${admins.map((a) => a.name).join(' and ')} ${admins.length === 1 ? 'is' : 'are'} watching`}>
          A household admin can watch your errands in Jarvis’s browser and take them over.
        </Alert>
      )}
      {meAdmin && (
        <Alert tone="info" title="The errand’s owner can see you’re watching">
          Your view is written to the activity log.
        </Alert>
      )}

      {error ? (
        <Card flush className="overflow-hidden">
          <ErrorState title="Couldn't open the live view" message={error} onRetry={() => {
              setError(null)
              setAttempt((n) => n + 1)
            }} />
        </Card>
      ) : ended ? (
        <Card flush className="overflow-hidden">
          <EmptyState
            icon={<MonitorPlay size={20} />}
            title="The errand closed its page"
            description="It finished, stopped or moved on. Its result is in your inbox."
          />
        </Card>
      ) : (
        <Card as="section" aria-label="Jarvis’s browser" className="space-y-3">
          <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
            <p className="text-small text-pretty text-text-muted" role="status">
              {status}
            </p>
            {mine ? (
              <Button variant="primary" icon={<Hand size={16} aria-hidden />} loading={busy} onClick={() => void control('hand_back')}>
                Hand back
              </Button>
            ) : (
              <Button icon={<Hand size={16} aria-hidden />} loading={busy} disabled={!frame || (holder !== null && !mine)} onClick={() => void control('take_over')}>
                Take over
              </Button>
            )}
          </div>
          <div
            ref={screen}
            tabIndex={mine ? 0 : -1}
            role="img"
            aria-label={mine ? 'The page, under your control: click and type here' : 'The page Jarvis is working on'}
            onPointerDown={(e) => pointer(e, 'mouse_down')}
            onPointerUp={(e) => pointer(e, 'mouse_up')}
            onPointerMove={(e) => pointer(e, 'mouse_move')}
            onKeyDown={key}
            onContextMenu={(e) => mine && e.preventDefault()}
            className={`relative overflow-hidden rounded-control border bg-surface-alt select-none ${
              mine ? 'cursor-default touch-none border-primary focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary' : 'border-border'
            }`}
            style={frame ? { aspectRatio: `${frame.width} / ${frame.height}` } : { aspectRatio: '4 / 3' }}
          >
            {frame ? (
              <img src={frame.src} alt="" draggable={false} className="block size-full" />
            ) : (
              <p className="absolute inset-0 grid place-items-center text-small text-text-muted">Connecting…</p>
            )}
          </div>
        </Card>
      )}
    </div>
  )
}
