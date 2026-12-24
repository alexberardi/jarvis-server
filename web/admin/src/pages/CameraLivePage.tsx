import { useEffect, useRef, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { ArrowLeft, LandPlot, Mic, VideoOff, Volume2, VolumeX } from 'lucide-react'
import { listCameras } from '@/api/cameras'
import { Badge, Button, Card, EmptyState, ErrorState, PageHeader, Skeleton, Spinner, buttonStyles } from '@/components/ui'
import { useAuth } from '@/hooks/useAuth'
import CameraWatchCard from '@/components/faces/CameraWatchCard'
import { errorMessage } from '@/lib/errors'
import { openLiveView, type LiveView as Session } from '@/lib/liveView'

type Status = { kind: 'connecting' } | { kind: 'live' } | { kind: 'error'; message: string }

/**
 * CameraLivePage plays a camera over WebRTC (docs/cc/camera-webrtc.md D8: the browser player that
 * proves the server path), with the camera's sound and hold to talk (W6, D4) when the camera has
 * them. Leaving ends the session.
 */
export default function CameraLivePage() {
  const { id = '' } = useParams()
  const { activeHouseholdId: hh, households } = useAuth()
  const role = households.find((h) => h.id === hh)?.role
  const isAdmin = role === 'admin' || role === 'owner'
  const cameras = useQuery({ queryKey: ['cameras', hh], queryFn: ({ signal }) => listCameras(hh!, signal), enabled: !!hh, retry: false })
  const camera = cameras.data?.find((c) => c.device_id === id)

  return (
    <div className="mx-auto max-w-4xl space-y-4">
      <Link to="/cameras" className="inline-flex min-h-10 items-center gap-1 rounded-control text-small text-text-muted transition-colors duration-(--duration-hover) hover:text-text">
        <ArrowLeft size={16} aria-hidden /> Cameras
      </Link>
      {!hh ? <EmptyState title="Select a household" description="Choose a household to watch its cameras." />
        : cameras.isError ? <Card flush><ErrorState title="Couldn't load the camera" message={errorMessage(cameras.error)} onRetry={() => cameras.refetch()} /></Card>
        : !camera ? cameras.isPending ? <Skeleton className="aspect-video h-auto w-full rounded-card" /> : <Card flush><EmptyState icon={<VideoOff size={20} />} title="Camera not found" description="It may have been removed from this household."
            action={<Link to="/cameras" className={buttonStyles({})}>Back to cameras</Link>} /></Card>
        : <>
          <LiveView key={`${hh}:${id}`} household={hh} device={id} name={camera.name} room={camera.room_name} />
          {isAdmin && <CameraWatchCard hh={hh} device={id} />}
        </>}
    </div>
  )
}

function LiveView({ household, device, name, room }: { household: string; device: string; name: string; room: string | null }) {
  const video = useRef<HTMLVideoElement>(null)
  const [status, setStatus] = useState<Status>({ kind: 'connecting' })
  const [attempt, setAttempt] = useState(0)
  const [session, setSession] = useState<Session | null>(null)
  const [muted, setMuted] = useState(true) // browsers only autoplay muted
  const navigate = useNavigate()
  useEffect(() => { if (video.current) video.current.muted = muted }, [muted])

  useEffect(() => {
    const controller = new AbortController()
    const el = video.current
    let close: (() => void) | undefined
    openLiveView(household, device, (stream) => { if (el) el.srcObject = stream }, controller.signal)
      .then((view) => {
        close = view.close
        setSession(view)
        view.pc.onconnectionstatechange = () => {
          if (view.pc.connectionState === 'failed') setStatus({ kind: 'error', message: 'The connection to the camera was lost.' })
        }
      })
      .catch((err) => {
        if (!controller.signal.aborted) setStatus({ kind: 'error', message: errorMessage(err, 'Could not start the live view.') })
      })
    return () => {
      controller.abort()
      close?.()
      setSession(null)
      if (el) el.srcObject = null
    }
  }, [household, device, attempt])

  const areas = `/devices/${encodeURIComponent(device)}/areas`
  return <>
    <PageHeader title={name} description={room || 'Live view'}
      actions={<>
        {status.kind === 'live' ? <Badge tone="success" dot>Live</Badge> : status.kind === 'connecting' ? <Badge>Connecting</Badge> : <Badge tone="danger">Offline</Badge>}
        {/* The area editor draws on the frame showing now, frozen. */}
        <Link to={areas} className={buttonStyles({ size: 'sm' })}
          onClick={(e) => { e.preventDefault(); navigate(areas, { state: { frame: frameOf(video.current) } }) }}>
          <LandPlot size={16} aria-hidden />Detection zones
        </Link>
      </>} />
    <Card flush className="overflow-hidden">
      <div className="relative aspect-video bg-background">
        <video ref={video} autoPlay muted playsInline aria-label={`${name} live video`}
          className={status.kind === 'live' ? 'size-full object-contain' : 'invisible size-full'}
          onPlaying={() => setStatus((s) => s.kind === 'connecting' ? { kind: 'live' } : s)} />
        {status.kind === 'connecting' && <div role="status" className="absolute inset-0 flex flex-col items-center justify-center gap-3 text-small text-text-muted">
          <Spinner className="size-6" />Connecting to the camera…
        </div>}
        {status.kind === 'error' && <ErrorState className="absolute inset-0 justify-center overflow-auto py-4" title="Live view unavailable" message={status.message} onRetry={() => { setStatus({ kind: 'connecting' }); setAttempt((n) => n + 1) }} />}
      </div>
      {status.kind === 'live' && session && session.audio !== 'none' && <Controls session={session} muted={muted} onToggleSound={() => setMuted((m) => !m)} />}
    </Card>
  </>
}

/**
 * Controls are the sound toggle and, on a camera with a speaker, hold to talk (D4): the
 * microphone goes to the camera only while the button is held, by pointer or Space/Enter.
 */
function Controls({ session, muted, onToggleSound }: { session: Session; muted: boolean; onToggleSound: () => void }) {
  const [talking, setTalking] = useState(false)
  const [micError, setMicError] = useState('')
  const mic = useRef<MediaStreamTrack | null>(null)
  const held = useRef(false)
  useEffect(() => () => mic.current?.stop(), [])

  const start = async () => {
    if (held.current) return
    held.current = true
    setMicError('')
    try {
      if (!mic.current) {
        if (!navigator.mediaDevices) throw new Error('Talking needs a secure connection: open Jarvis over HTTPS.')
        mic.current = (await navigator.mediaDevices.getUserMedia({ audio: true })).getAudioTracks()[0]
      }
      if (!held.current) return // let go while the browser asked for the microphone
      await session.talk(mic.current)
      if (held.current) setTalking(true)
    } catch (err) {
      held.current = false
      setMicError(micMessage(err))
    }
  }
  const stop = () => {
    if (!held.current) return
    held.current = false
    setTalking(false)
    void session.talk(null).catch(() => {})
  }
  const isTalkKey = (e: React.KeyboardEvent) => e.key === ' ' || e.key === 'Enter'

  return <div className="flex flex-wrap items-center gap-3 border-t border-border p-3">
    <Button aria-pressed={!muted} onClick={onToggleSound} icon={muted ? <VolumeX size={16} aria-hidden /> : <Volume2 size={16} aria-hidden />}>Sound</Button>
    {session.audio === 'talk'
      ? <Button variant={talking ? 'primary' : 'secondary'} aria-pressed={talking} className="touch-none max-sm:flex-1 sm:ms-auto"
          icon={<Mic size={16} aria-hidden />}
          onPointerDown={(e) => {
            if (e.button) return // the main button or a touch only
            e.currentTarget.setPointerCapture(e.pointerId)
            void start()
          }}
          onPointerUp={stop} onPointerCancel={stop} onLostPointerCapture={stop} onBlur={stop}
          onKeyDown={(e) => { if (isTalkKey(e)) { e.preventDefault(); if (!e.repeat) void start() } }}
          onKeyUp={(e) => { if (isTalkKey(e)) { e.preventDefault(); stop() } }}
          onContextMenu={(e) => e.preventDefault()}>
          {talking ? 'Talking' : 'Hold to talk'}
        </Button>
      : <p className="text-small text-text-muted sm:ms-auto">Listen only: this camera has no speaker.</p>}
    {micError && <p role="alert" className="w-full text-small text-danger">{micError}</p>}
  </div>
}

/** frameOf is the video's current picture as a JPEG data URL, or undefined while it shows none. */
function frameOf(v: HTMLVideoElement | null): string | undefined {
  if (!v?.videoWidth || !v.videoHeight) return undefined
  const c = document.createElement('canvas')
  c.width = v.videoWidth
  c.height = v.videoHeight
  const ctx = c.getContext('2d')
  if (!ctx) return undefined
  ctx.drawImage(v, 0, 0)
  return c.toDataURL('image/jpeg', 0.85)
}

function micMessage(err: unknown): string {
  const name = err instanceof DOMException ? err.name : ''
  if (name === 'NotAllowedError') return "Jarvis isn't allowed to use your microphone. Allow it in your browser's site settings, then hold to talk again."
  if (name === 'NotFoundError') return 'No microphone found on this device.'
  return errorMessage(err, "Couldn't start the microphone.")
}
