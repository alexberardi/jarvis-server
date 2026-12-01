import { useEffect, useRef, useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { ArrowLeft, VideoOff } from 'lucide-react'
import { listCameras } from '@/api/cameras'
import { Badge, Card, EmptyState, ErrorState, PageHeader, Skeleton, Spinner, buttonStyles } from '@/components/ui'
import { useAuth } from '@/hooks/useAuth'
import { errorMessage } from '@/lib/errors'
import { openLiveView } from '@/lib/liveView'

type Status = { kind: 'connecting' } | { kind: 'live' } | { kind: 'error'; message: string }

/**
 * CameraLivePage plays a camera over WebRTC (docs/cc/camera-webrtc.md D8: the browser player that
 * proves the server path). Video only; talk-back comes later (W6). Leaving ends the session.
 */
export default function CameraLivePage() {
  const { id = '' } = useParams()
  const { activeHouseholdId: hh } = useAuth()
  const cameras = useQuery({ queryKey: ['cameras', hh], queryFn: ({ signal }) => listCameras(hh!, signal), enabled: !!hh, retry: false })
  const camera = cameras.data?.find((c) => c.device_id === id)

  return (
    <div className="mx-auto max-w-4xl space-y-4">
      <Link to="/devices" className="inline-flex min-h-10 items-center gap-1 rounded-control text-small text-text-muted transition-colors duration-(--duration-hover) hover:text-text">
        <ArrowLeft size={16} aria-hidden /> Devices
      </Link>
      {!hh ? <EmptyState title="Select a household" description="Choose a household to watch its cameras." />
        : cameras.isError ? <Card flush><ErrorState title="Couldn't load the camera" message={errorMessage(cameras.error)} onRetry={() => cameras.refetch()} /></Card>
        : !camera ? cameras.isPending ? <Skeleton className="aspect-video h-auto w-full rounded-card" /> : <Card flush><EmptyState icon={<VideoOff size={20} />} title="Camera not found" description="It may have been removed from this household."
            action={<Link to="/devices" className={buttonStyles({})}>Back to devices</Link>} /></Card>
        : <LiveView key={`${hh}:${id}`} household={hh} device={id} name={camera.name} room={camera.room_name} />}
    </div>
  )
}

function LiveView({ household, device, name, room }: { household: string; device: string; name: string; room: string | null }) {
  const video = useRef<HTMLVideoElement>(null)
  const [status, setStatus] = useState<Status>({ kind: 'connecting' })
  const [attempt, setAttempt] = useState(0)

  useEffect(() => {
    const controller = new AbortController()
    const el = video.current
    let close: (() => void) | undefined
    openLiveView(household, device, (stream) => { if (el) el.srcObject = stream }, controller.signal)
      .then((view) => {
        close = view.close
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
      if (el) el.srcObject = null
    }
  }, [household, device, attempt])

  return <>
    <PageHeader title={name} description={room || 'Live view'}
      actions={status.kind === 'live' ? <Badge tone="success" dot>Live</Badge> : status.kind === 'connecting' ? <Badge>Connecting</Badge> : <Badge tone="danger">Offline</Badge>} />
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
    </Card>
  </>
}
