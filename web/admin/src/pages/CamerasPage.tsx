import { Link } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { Camera as CameraIcon, LandPlot, Plus, Video } from 'lucide-react'
import { listCameras, type Camera } from '@/api/cameras'
import { facesKey, getFaces } from '@/api/faces'
import { buttonStyles, Card, EmptyState, ErrorState, PageHeader, SkeletonList } from '@/components/ui'
import ScreenAdvanced from '@/components/settings/ScreenAdvanced'
import { ChangeButton, SummaryList, SummaryRow } from '@/components/settings/SummaryRow'
import { useAuth } from '@/hooks/useAuth'
import { useAllSettings } from '@/hooks/useSettings'
import { errorMessage } from '@/lib/errors'

const live = (c: Camera) => `/devices/${encodeURIComponent(c.device_id)}/live`

/**
 * CamerasPage is the Cameras screen (docs/SIMPLE-SETUP.md): each camera to watch live, what Jarvis
 * tells you about, recognising faces and how long video is kept, in plain words. The detection
 * zones and the cameras' settings (stream relay, FFmpeg, the detection models) are under Advanced.
 */
export default function CamerasPage() {
  const { activeHouseholdId: hh, households, state } = useAuth()
  const role = households.find((h) => h.id === hh)?.role
  const isAdmin = role === 'admin' || role === 'owner'
  const superuser = Boolean(state.user?.is_superuser)
  const cameras = useQuery({ queryKey: ['cameras', hh], queryFn: ({ signal }) => listCameras(hh!, signal), enabled: !!hh, retry: false })
  const faces = useQuery({ queryKey: facesKey(hh ?? ''), queryFn: () => getFaces(hh!), enabled: !!hh, retry: false })
  // The same query as Advanced's settings (superusers only): the kept-video line reads it.
  const settings = useAllSettings(superuser)
  const days = settings.data?.services.flatMap((s) => s.settings).find((s) => s.key === 'cameras.retention_days')?.value
  const list = cameras.data ?? []

  if (!hh) return <EmptyState title="Select a household" description="Choose a household to see its cameras." />
  return (
    <div className="mx-auto max-w-4xl space-y-4">
      <PageHeader
        title="Cameras"
        description="Watch your cameras live, and choose what Jarvis tells you about."
        actions={
          <Link to="/devices" className={buttonStyles({})}>
            <Plus size={16} aria-hidden />
            Add a camera
          </Link>
        }
      />
      {cameras.isError ? (
        <Card flush>
          <ErrorState title="Couldn't load your cameras" message={errorMessage(cameras.error)} onRetry={() => cameras.refetch()} />
        </Card>
      ) : cameras.isPending ? (
        <Card flush>
          <SkeletonList rows={2} label="Loading cameras" />
        </Card>
      ) : list.length === 0 ? (
        <Card flush>
          <EmptyState
            icon={<CameraIcon size={20} />}
            titleAs="h2"
            title="No cameras yet"
            description="Add a doorbell or camera, and Jarvis can tell you who's at the door."
            action={
              <Link to="/devices" className={buttonStyles({ variant: 'primary' })}>
                Add a camera
              </Link>
            }
          />
        </Card>
      ) : (
        <ul aria-label="Your cameras" className="grid gap-3 sm:grid-cols-2">
          {list.map((c) => (
            <li key={c.device_id}>
              <Link
                to={live(c)}
                className="group flex min-h-24 items-center gap-3 rounded-card border border-border bg-surface p-4 transition-colors duration-(--duration-hover) hover:bg-surface-alt"
              >
                <span aria-hidden className="flex size-12 shrink-0 items-center justify-center rounded-control bg-surface-alt text-text-muted">
                  <Video size={20} />
                </span>
                <span className="min-w-0">
                  <span className="block truncate text-subheading text-text group-hover:underline group-hover:underline-offset-2">{c.name}</span>
                  <span className="block text-small text-text-muted">
                    {c.room_name ? `${c.room_name} · ` : ''}
                    {c.is_streaming ? 'Someone is watching now' : 'Watch live'}
                  </span>
                </span>
              </Link>
            </li>
          ))}
        </ul>
      )}
      <SummaryList label="What Jarvis does with your cameras">
        <SummaryRow
          title="Tell me when"
          action={
            isAdmin && list.length > 0 && (
              <Link to={live(list[0])} className={buttonStyles({ size: 'sm' })} aria-label="Change: Tell me when">
                Change
              </Link>
            )
          }
        >
          Someone comes to the door, or a car or an animal shows up. Choose it for each camera on its live page.
        </SummaryRow>
        <SummaryRow
          title="Recognise family and friends"
          action={
            <Link to="/household#household-faces" className={buttonStyles({ size: 'sm' })} aria-label="Set up: Recognise family and friends">
              {faces.data?.enabled ? 'Change' : 'Set up'}
            </Link>
          }
        >
          {faces.data?.enabled
            ? 'On. Jarvis names the people you added when a camera sees them.'
            : 'Off. Jarvis can learn faces of people you add, so it says "Jordan is home" instead of "someone". You choose who.'}
        </SummaryRow>
        <SummaryRow
          title={typeof days === 'number' ? `Keep video for ${days} days, on this computer only` : 'Keep video on this computer only'}
          action={superuser && <ChangeButton what="Keep video" target="cameras-advanced" />}
        >
          What the cameras saw never leaves your Jarvis server. After that, only a one-line note of each visit stays.
        </SummaryRow>
      </SummaryList>
      <div id="cameras-advanced" className="scroll-mt-4">
      <ScreenAdvanced screens={['cameras']}>
        {isAdmin && list.length > 0 && (
          <div>
            <p className="text-subheading text-text">Detection zones</p>
            <p className="mb-2 text-small text-text-muted">The parts of each picture Jarvis watches.</p>
            <ul className="flex flex-wrap gap-2">
              {list.map((c) => (
                <li key={c.device_id}>
                  <Link to={`/devices/${encodeURIComponent(c.device_id)}/areas`} className={buttonStyles({ size: 'sm' })}>
                    <LandPlot size={16} aria-hidden />
                    {c.name}
                  </Link>
                </li>
              ))}
            </ul>
          </div>
        )}
      </ScreenAdvanced>
      </div>
    </div>
  )
}
