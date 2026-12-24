import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { ArrowLeft, Plus, RefreshCw, Wifi } from 'lucide-react'
import { useAuth } from '@/hooks/useAuth'
import { listLANDevices, type LANDevice, type LANKind } from '@/api/devices'
import { Button, buttonStyles, Card, EmptyState, ErrorState, Input, List, PageHeader, Select, SkeletonList } from '@/components/ui'
import { errorMessage } from '@/lib/errors'
import { parseLANAddress } from '@/lib/lan'
import { kindNames, rowKey, smartHomeKinds } from '@/lib/deviceSetup'

/** AddDevicePage is "Add to your home" (docs/SIMPLE-SETUP.md, Add 1 and N12). */
export default function AddDevicePage() {
  const { activeHouseholdId: household, state } = useAuth()
  if (!household) return <EmptyState title="Select a household" description="Choose a household to add devices to it." />
  return <AddToHome key={`${state.user?.id}:${household}`} household={household} />
}

function AddToHome({ household }: { household: string }) {
  const scan = useQuery({ queryKey: ['devices', household, 'lan'], queryFn: ({ signal }) => listLANDevices(household, signal), retry: false, refetchOnWindowFocus: false, staleTime: Infinity })
  const [manual, setManual] = useState<LANDevice[]>([])
  const [ticked, setTicked] = useState<Set<string>>(new Set())
  const [address, setAddress] = useState('')
  const [kind, setKind] = useState<LANKind>('home_assistant')
  const [addressError, setAddressError] = useState<string>()
  const [next, setNext] = useState(false)
  const rows = [...(scan.data?.devices ?? []), ...manual.filter((m) => !scan.data?.devices.some((d) => rowKey(d) === rowKey(m)))]
  const chosen = rows.filter((d) => ticked.has(rowKey(d)))
  const tick = (d: LANDevice, on: boolean) => setTicked((old) => { const s = new Set(old); if (on) s.add(rowKey(d)); else s.delete(rowKey(d)); return s })

  const addByHand = () => {
    const parsed = parseLANAddress(address)
    if (!parsed) { setAddressError('Type an address in your home, like 192.168.1.20 or doorbell.local.'); return }
    const d: LANDevice = { kind, name: `${kindNames[kind]} you added`, address: parsed.host, port: parsed.port ?? 0, service: 'by hand' }
    setManual((old) => [...old.filter((m) => rowKey(m) !== rowKey(d)), d])
    tick(d, true)
    setAddress('')
    setAddressError(undefined)
  }

  if (next) return <NextSteps chosen={chosen} onBack={() => setNext(false)} />

  return (
    <div className="mx-auto max-w-3xl space-y-4">
      <PageHeader title="Add to your home" description="Tick what Jarvis found on your Wi-Fi, or add something by hand."
        actions={<>
          <Link className={buttonStyles({ variant: 'ghost' })} to="/devices"><ArrowLeft size={16} aria-hidden />Devices</Link>
          <Button icon={<RefreshCw size={16} aria-hidden />} loading={scan.isFetching} onClick={() => void scan.refetch()}>Look again</Button>
        </>} />
      <Card flush>
        {scan.isPending ? <SkeletonList rows={3} label="Looking on your Wi-Fi" />
          : scan.isError && rows.length === 0 ? <ErrorState title="Couldn't look on your Wi-Fi" message={errorMessage(scan.error)} onRetry={() => void scan.refetch()} />
          : rows.length === 0 ? <EmptyState icon={<Wifi size={20} />} title="Nothing found on your Wi-Fi" description="Check the device is on and on the same Wi-Fi as Jarvis, then look again. Or add it by hand below." />
          : <List label="Found on your Wi-Fi">{rows.map((d) => (
            <li key={rowKey(d)}>
              <label className="flex cursor-pointer items-center gap-3 px-4 py-4 hover:bg-surface-alt">
                <input type="checkbox" aria-label={`Add ${d.name}`} className="size-5 shrink-0 accent-primary" checked={ticked.has(rowKey(d))} onChange={(e) => tick(d, e.target.checked)} />
                <span className="min-w-0">
                  <span className="block break-words text-subheading">{d.name}</span>
                  <span className="block text-small text-text-muted">{kindNames[d.kind]}</span>
                </span>
              </label>
            </li>))}</List>}
      </Card>

      <Card>
        <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); addByHand() }}>
          <h2 className="text-subheading">Add it by hand</h2>
          <div className="grid gap-3 sm:grid-cols-2">
            <Input label="Address" hint="Find it in the device's own app or your router." placeholder="192.168.1.20" autoComplete="off" spellCheck={false}
              value={address} error={addressError} onChange={(e) => { setAddress(e.target.value); setAddressError(undefined) }} />
            <Select label="What is it" value={kind} onValueChange={(v) => setKind(v as LANKind)}
              options={(Object.keys(kindNames) as LANKind[]).map((k) => ({ value: k, label: kindNames[k] }))} />
          </div>
          <Button type="submit" icon={<Plus size={16} aria-hidden />} disabled={!address.trim()}>Add to the list</Button>
        </form>
      </Card>

      <details className="text-small">
        <summary className="cursor-pointer text-text-muted">Advanced</summary>
        <div className="mt-3 space-y-2 text-text-muted">
          <p>Jarvis listens for mDNS announcements on its own network for a few seconds. It doesn't connect to anything it finds.</p>
          {scan.data?.error && <p>Jarvis couldn't listen: {scan.data.error}. If Jarvis runs in Docker, it needs host networking to see devices.</p>}
          {rows.length > 0 && <ul className="space-y-1">{rows.map((d) => (
            <li key={rowKey(d)} className="break-all">{d.name}: {d.address}{d.port ? `:${d.port}` : ''} ({d.service})</li>))}</ul>}
        </div>
      </details>

      <div className="flex justify-end">
        <Button variant="primary" disabled={chosen.length === 0} onClick={() => setNext(true)}>{chosen.length ? `Continue (${chosen.length})` : 'Continue'}</Button>
      </div>
    </div>
  )
}

/**
 * NextSteps: smart-home finds go to the SmartHome board, each camera to CameraAdd (simple setup
 * 5a); a speaker Jarvis heard is set up next (Speaker 1-2).
 */
function NextSteps({ chosen, onBack }: { chosen: LANDevice[]; onBack: () => void }) {
  const smart = chosen.filter((d) => smartHomeKinds.includes(d.kind))
  const smartNames = [...new Set(smart.map((d) => kindNames[d.kind]))].join(', ')
  const go = buttonStyles({ variant: 'primary', size: 'sm' })
  return (
    <div className="mx-auto max-w-3xl space-y-4">
      <PageHeader title="Set them up" description="Jarvis walks you through each one."
        actions={<Button variant="ghost" icon={<ArrowLeft size={16} aria-hidden />} onClick={onBack}>Back</Button>} />
      <Card flush>
        <List label="What to set up">
          {smart.length > 0 && <li className="flex flex-wrap items-center gap-3 px-4 py-4">
            <span className="min-w-0 flex-1">
              <span className="block text-subheading">{smartNames}</span>
              <span className="block text-small text-text-muted">Jarvis brings in what they control and sorts it into rooms.</span>
            </span>
            <Link className={go} to="/devices/add/smart-home" state={{ found: smart }}>Set up</Link>
          </li>}
          {chosen.filter((d) => d.kind === 'camera').map((d) => <li key={rowKey(d)} className="flex flex-wrap items-center gap-3 px-4 py-4">
            <span className="min-w-0 flex-1">
              <span className="block break-words text-subheading">{d.name}</span>
              <span className="block text-small text-text-muted">Jarvis adds it so you can watch it and hear when something happens.</span>
            </span>
            <Link className={go} to="/devices/add/camera" state={{ camera: d }} aria-label={`Set up ${d.name}`}>Set up</Link>
          </li>)}
          {chosen.filter((d) => d.kind === 'speaker').map((d) => <li key={rowKey(d)} className="flex flex-wrap items-center gap-3 px-4 py-4">
            <span className="min-w-0 flex-1">
              <span className="block break-words text-subheading">{d.name}</span>
              <span className="block text-small text-text-muted">{d.service === 'by hand' ? 'Finish setting it up in the Jarvis phone app.' : 'Put it on your Wi-Fi and choose its room.'}</span>
            </span>
            {d.service !== 'by hand' && <Link className={go}
              to={`/devices/add/speaker?${new URLSearchParams({ address: d.address, port: String(d.port), name: d.name })}`}>Set it up</Link>}
          </li>)}
        </List>
      </Card>
    </div>
  )
}
