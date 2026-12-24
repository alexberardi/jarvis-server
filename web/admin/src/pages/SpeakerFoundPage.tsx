import { useEffect, useMemo, useRef, useState } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router-dom'
import { useMutation, useQuery } from '@tanstack/react-query'
import { ArrowLeft, Speaker } from 'lucide-react'
import { useAuth } from '@/hooks/useAuth'
import { getSpeaker, provisionSpeaker, waitForSpeaker, type SpeakerAt } from '@/api/devices'
import { Alert, Button, buttonStyles, Card, EmptyState, ErrorState, Input, PageHeader, Select, SkeletonList } from '@/components/ui'
import ScreenAdvanced from '@/components/settings/ScreenAdvanced'
import { errorMessage } from '@/lib/errors'

/** SpeakerFoundPage is "Found a Jarvis speaker" (docs/SIMPLE-SETUP.md, Speaker 1 of 2): its Wi-Fi. */
export default function SpeakerFoundPage() {
  const { activeHouseholdId: household } = useAuth()
  const [params] = useSearchParams()
  const at: SpeakerAt = { address: params.get('address') ?? '', port: Number(params.get('port')) || 0 }
  const name = params.get('name') || 'Jarvis speaker'
  if (!household) return <EmptyState title="Select a household" description="Choose a household to add the speaker to." />
  if (!at.address || !at.port) return <NotFound />
  return <Found key={`${household}:${at.address}:${at.port}`} household={household} at={at} name={name} />
}

function NotFound() {
  return <EmptyState icon={<Speaker size={20} />} title="That speaker isn't on your Wi-Fi any more" description="Check it is plugged in, then look again."
    action={<Link className={buttonStyles({ variant: 'primary' })} to="/devices/add">Look again</Link>} />
}

function Found({ household, at, name }: { household: string; at: SpeakerAt; name: string }) {
  const navigate = useNavigate()
  const speaker = useQuery({ queryKey: ['speaker', household, at.address, at.port], queryFn: ({ signal }) => getSpeaker(household, at, signal), retry: false, refetchOnWindowFocus: false })
  // One row per network name, strongest first (a scan lists each access point).
  const networks = useMemo(() => {
    const best = new Map<string, { ssid: string; signal_strength: number; security: string }>()
    for (const n of speaker.data?.networks ?? []) {
      if (n.ssid && (best.get(n.ssid)?.signal_strength ?? -Infinity) < n.signal_strength) best.set(n.ssid, n)
    }
    return [...best.values()].sort((a, b) => b.signal_strength - a.signal_strength)
  }, [speaker.data])
  const [picked, setPicked] = useState('')
  const [password, setPassword] = useState('')
  const ssid = picked || networks[0]?.ssid || ''
  const open = networks.find((n) => n.ssid === ssid)?.security === 'OPEN'
  // Leaving the page stops the wait (not the speaker's setup).
  const leaving = useRef(new AbortController())
  useEffect(() => { const c = new AbortController(); leaving.current = c; return () => c.abort() }, [])

  const connect = useMutation({
    mutationFn: async () => {
      const { node_id: node } = await provisionSpeaker(household, at, { wifi_ssid: ssid, wifi_password: open ? '' : password })
      return waitForSpeaker(household, at, node, ssid, leaving.current.signal)
    },
    onSuccess: (node) => navigate(`/devices/add/speaker/room?node=${encodeURIComponent(node)}`),
  })
  const busy = connect.isPending

  return (
    <div className="mx-auto max-w-xl space-y-4">
      <PageHeader title="Found a Jarvis speaker" description="Step 1 of 2. Pick the Wi-Fi it should use."
        actions={<Link className={buttonStyles({ variant: 'ghost' })} to="/devices/add"><ArrowLeft size={16} aria-hidden />Back</Link>} />
      <Card>
        <div className="flex items-center gap-3">
          <span className="grid size-10 shrink-0 place-items-center rounded-full bg-primary-soft text-primary"><Speaker size={20} aria-hidden /></span>
          <span className="min-w-0">
            <span className="block break-words text-subheading">{name}</span>
            <span className="block text-small text-text-muted">On your Wi-Fi, waiting to be set up</span>
          </span>
        </div>
      </Card>
      {speaker.isPending ? <Card flush><SkeletonList rows={2} label="Asking the speaker which Wi-Fi it can see" /></Card>
        : speaker.isError ? ((speaker.error as { response?: { status: number } }).response?.status === 404 ? <NotFound />
          : <ErrorState title="Couldn't reach the speaker" message={errorMessage(speaker.error)} onRetry={() => void speaker.refetch()} />)
        : (
          <Card>
            <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); connect.mutate() }}>
              {networks.length === 0
                ? <p className="text-body text-text-muted">The speaker can't see any Wi-Fi. Move it closer to your router, then look again.</p>
                : <Select label="Wi-Fi" value={ssid} disabled={busy} onValueChange={setPicked} options={networks.map((n) => ({ value: n.ssid, label: n.ssid }))} />}
              {!open && networks.length > 0 && (
                <Input label="Wi-Fi password" type="password" autoComplete="current-password" disabled={busy}
                  hint="If the speaker is already on this Wi-Fi, it keeps its connection." value={password} onChange={(e) => setPassword(e.target.value)} />
              )}
              {connect.isError && <Alert tone="danger">{errorMessage(connect.error)}</Alert>}
              <div className="flex justify-end">
                <Button type="submit" variant="primary" loading={busy} disabled={!ssid || busy}>{busy ? `Connecting to ${ssid}` : 'Connect speaker'}</Button>
              </div>
            </form>
          </Card>
        )}
      <ScreenAdvanced screens={[]}>
        <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-small text-text-muted">
          <dt>Address</dt><dd className="break-all">{at.address}:{at.port}</dd>
          {speaker.data?.info.node_id && <><dt>Speaker id</dt><dd className="break-all">{speaker.data.info.node_id}</dd></>}
          {speaker.data?.info.hardware && <><dt>Hardware</dt><dd>{speaker.data.info.hardware}</dd></>}
          {speaker.data?.info.firmware_version && <><dt>Software</dt><dd>{speaker.data.info.firmware_version}</dd></>}
        </dl>
        <p className="mt-3 text-small text-text-muted">
          Jarvis talks to the speaker for this page, and only to a speaker it heard on its own network. The web doesn't hand the
          speaker its message key (K2): the speaker asks for one, and the Jarvis phone app makes it the next time it opens.
        </p>
      </ScreenAdvanced>
    </div>
  )
}

