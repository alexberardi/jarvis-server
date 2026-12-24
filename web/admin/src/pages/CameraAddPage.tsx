import { useEffect, useRef, useState } from 'react'
import { Link, useLocation } from 'react-router-dom'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowLeft, Bell, Video } from 'lucide-react'
import { useAuth } from '@/hooks/useAuth'
import { deviceNodeName, getDeviceConfig, listDevices, type Device, type DeviceNode, type LANDevice } from '@/api/devices'
import { Alert, Button, buttonStyles, Card, EmptyState, ErrorState, Input, PageHeader } from '@/components/ui'
import NeedsAddons from '@/components/devices/NeedsAddons'
import { errorMessage } from '@/lib/errors'
import { parseLANAddress } from '@/lib/lan'
import { cameraFor, scanAndImport } from '@/lib/deviceSetup'

/** CameraAddPage is simple setup 5a's camera board: a found camera, or one typed by address. */
export default function CameraAddPage() {
  const { activeHouseholdId: household, state } = useAuth()
  if (!household) return <EmptyState title="Select a household" description="Choose a household to add a camera to it." />
  return <CameraAdd key={household} household={household} superuser={!!state.user?.is_superuser} />
}

function CameraAdd({ household, superuser }: { household: string; superuser: boolean }) {
  const qc = useQueryClient()
  const given = (useLocation().state as { camera?: LANDevice } | null)?.camera
  const config = useQuery({ queryKey: ['devices', household, 'config'], queryFn: ({ signal }) => getDeviceConfig(household, signal), retry: false })
  const [address, setAddress] = useState('')
  const [addressError, setAddressError] = useState<string>()
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState<string>()
  const [done, setDone] = useState<{ node: DeviceNode; cameras: Device[] }>()
  const request = useRef<AbortController | null>(null)
  useEffect(() => () => request.current?.abort(), [])

  const add = async () => {
    const host = given ? given.address : parseLANAddress(address)?.host
    if (!host) { setAddressError('Type an address in your home, like 192.168.1.20 or doorbell.local.'); return }
    const controller = new AbortController()
    request.current = controller
    setBusy(true); setProblem(undefined); setDone(undefined)
    try {
      const pick = cameraFor(host)
      const r = await scanAndImport(household, config.data!, controller.signal, pick)
      const ids = new Set(r.found.filter((d) => pick(d, r.found)).map((d) => d.entity_id))
      const devices = await listDevices(household, controller.signal)
      qc.setQueryData(['devices', household, 'registry'], devices)
      setDone({ node: r.node, cameras: devices.filter((d) => d.domain === 'camera' && ids.has(d.entity_id)) })
    } catch (err) {
      if (!controller.signal.aborted) setProblem(errorMessage(err))
    } finally {
      if (!controller.signal.aborted) setBusy(false)
    }
  }

  return (
    <div className="mx-auto max-w-3xl space-y-4">
      <PageHeader title={given ? 'Found a camera' : 'Add a camera'} description="Jarvis adds it so you can watch it and hear when something happens."
        actions={<Link className={buttonStyles({ variant: 'ghost' })} to="/devices/add"><ArrowLeft size={16} aria-hidden />Back</Link>} />

      {given ? <div className="flex flex-col gap-1 rounded-xl border-2 border-primary bg-primary-soft p-4">
        <span className="break-words text-subheading">{given.name}</span>
        <span className="text-small text-text-muted">On your Wi-Fi</span>
      </div>
        : <Card><form onSubmit={(e) => { e.preventDefault(); void add() }}>
          <Input label="The camera's address" hint="Find it in the camera's own app or your router." placeholder="192.168.1.20" autoComplete="off" spellCheck={false}
            value={address} error={addressError} disabled={busy} onChange={(e) => { setAddress(e.target.value); setAddressError(undefined) }} />
        </form></Card>}

      {config.isError && <ErrorState title="Couldn't get your home's settings" message={errorMessage(config.error)} onRetry={() => void config.refetch()} />}
      {busy && <Alert title="Looking for your camera…">This can take up to two minutes.</Alert>}
      {problem && <Alert tone="danger" title="Jarvis couldn't add the camera. Check it's on and try again."><Button size="sm" className="mt-2" onClick={() => void add()}>Try again</Button></Alert>}

      {done && (done.cameras.length > 0
        ? <div className="space-y-3">{done.cameras.map((c) => <Card key={c.id} as="section" aria-label={c.name}>
          <h2 className="text-subheading">{c.name} is in Jarvis</h2>
          <p className="text-small text-text-muted">Watch it from here, or tell Jarvis what to let you know about.</p>
          <div className="mt-3 flex flex-wrap gap-2">
            <Link className={buttonStyles({ variant: 'primary', size: 'sm' })} to={`/devices/${encodeURIComponent(c.id)}/live`}><Video size={16} aria-hidden />Watch it live</Link>
            <Link className={buttonStyles({ size: 'sm' })} to={`/devices/${encodeURIComponent(c.id)}/areas`}><Bell size={16} aria-hidden />Tell me when…</Link>
          </div>
        </Card>)}</div>
        : <Card flush>
          <p className="px-4 pt-4">Jarvis can't see this camera yet. It needs its add-on.</p>
          <NeedsAddons kinds={['camera']} superuser={superuser} />
        </Card>)}

      <details className="text-small">
        <summary className="cursor-pointer text-text-muted">Advanced</summary>
        <div className="mt-3 space-y-2 text-text-muted">
          <p>Jarvis runs a device scan on {done ? deviceNodeName(done.node) : 'your primary node'} with the camera add-on, then imports the camera at this address (or every camera it finds, when none reports the address).</p>
          {given && <p className="break-all">{given.name}: {given.address}{given.port ? `:${given.port}` : ''} ({given.service})</p>}
          {problem && <p className="break-words">Error: {problem}</p>}
        </div>
      </details>

      {done?.cameras.length ? <div className="flex justify-end"><Link className={buttonStyles({ variant: 'primary' })} to="/devices">Done</Link></div>
        : <div className="flex justify-end">
          <Button variant="primary" disabled={!config.data || (!given && !address.trim())} loading={busy} onClick={() => void add()}>Add camera</Button>
        </div>}
    </div>
  )
}
