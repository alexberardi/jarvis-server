import { useEffect, useRef, useState } from 'react'
import { Link, useLocation, useNavigate } from 'react-router-dom'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowLeft } from 'lucide-react'
import { useAuth } from '@/hooks/useAuth'
import { deviceNodeName, getDeviceConfig, updateDeviceConfig, type LANDevice, type LANKind } from '@/api/devices'
import { Alert, Button, buttonStyles, Card, EmptyState, ErrorState, List, PageHeader, SkeletonList } from '@/components/ui'
import NeedsAddons from '@/components/devices/NeedsAddons'
import { errorMessage, errorStatus } from '@/lib/errors'
import { kindNames, rowKey, scanAndImport, smartHomeKinds, type ScanImport } from '@/lib/deviceSetup'

const what: Partial<Record<LANKind, string>> = {
  home_assistant: 'Its lights, plugs and sensors', hue: 'Your Hue lights', tv: 'Turn it on and off and change the volume',
}

/** SmartHomePage is simple setup 5a's "Found on your Wi-Fi" board for Home Assistant, Hue and TVs. */
export default function SmartHomePage() {
  const { activeHouseholdId: household, state } = useAuth()
  if (!household) return <EmptyState title="Select a household" description="Choose a household to add devices to it." />
  return <SmartHome key={household} household={household} superuser={!!state.user?.is_superuser} />
}

function SmartHome({ household, superuser }: { household: string; superuser: boolean }) {
  const navigate = useNavigate()
  const qc = useQueryClient()
  const found = ((useLocation().state as { found?: LANDevice[] } | null)?.found ?? []).filter((d) => smartHomeKinds.includes(d.kind))
  const [ticked, setTicked] = useState(() => new Set(found.map(rowKey)))
  const config = useQuery({ queryKey: ['devices', household, 'config'], queryFn: ({ signal }) => getDeviceConfig(household, signal), retry: false })
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState<{ say: string; detail: string }>()
  const [result, setResult] = useState<ScanImport>()
  const request = useRef<AbortController | null>(null)
  useEffect(() => () => request.current?.abort(), [])
  const chosen = found.filter((d) => ticked.has(rowKey(d)))

  const bringIn = async () => {
    const controller = new AbortController()
    request.current = controller
    setBusy(true); setProblem(undefined); setResult(undefined)
    try {
      if (chosen.some((d) => d.kind === 'home_assistant') && config.data!.device_manager !== 'home_assistant') {
        try {
          await updateDeviceConfig(household, { device_manager: 'home_assistant' }, controller.signal)
        } catch (err) {
          if (errorStatus(err) === 403) throw Object.assign(new Error(errorMessage(err)), { say: 'Only a household admin can let Home Assistant control your home. Ask yours, or untick it.' })
          throw err
        }
      }
      const r = await scanAndImport(household, config.data!, controller.signal, (d) => d.domain !== 'camera') // cameras have their own board
      void qc.invalidateQueries({ queryKey: ['devices', household] })
      if (r.imported.length) navigate('/devices/add/smart-home/rooms', { state: { entityIds: r.imported.map((d) => d.entity_id) } })
      else setResult(r)
    } catch (err) {
      if (controller.signal.aborted) return
      setProblem({ say: (err as { say?: string }).say ?? "Jarvis couldn't bring them in. Check they're on and try again.", detail: errorMessage(err) })
    } finally {
      if (!controller.signal.aborted) setBusy(false)
    }
  }

  const back = <Link className={buttonStyles({ variant: 'ghost' })} to="/devices/add"><ArrowLeft size={16} aria-hidden />Back</Link>
  if (found.length === 0) return <div className="mx-auto max-w-3xl space-y-4">
    <PageHeader title="Found on your Wi-Fi" actions={back} />
    <EmptyState title="Nothing picked yet" description="Look on your Wi-Fi first, then tick your Home Assistant, Hue bridge or TV." action={<Link className={buttonStyles({ variant: 'primary' })} to="/devices/add">Add to your home</Link>} />
  </div>

  const registered = result?.found.filter((d) => d.already_registered) ?? []
  return (
    <div className="mx-auto max-w-3xl space-y-4">
      <PageHeader title="Found on your Wi-Fi" description="Pick what Jarvis should control." actions={back} />
      <Card flush>
        {config.isPending ? <SkeletonList rows={found.length} label="Getting ready" />
          : config.isError ? <ErrorState title="Couldn't get your home's settings" message={errorMessage(config.error)} onRetry={() => void config.refetch()} />
          : <List label="Found on your Wi-Fi">{found.map((d) => (
            <li key={rowKey(d)}>
              <label className="flex cursor-pointer items-center gap-3 px-4 py-4 hover:bg-surface-alt">
                <input type="checkbox" aria-label={`Control ${d.name}`} className="size-5 shrink-0 accent-primary" disabled={busy} checked={ticked.has(rowKey(d))}
                  onChange={(e) => setTicked((old) => { const s = new Set(old); if (e.target.checked) s.add(rowKey(d)); else s.delete(rowKey(d)); return s })} />
                <span className="min-w-0">
                  <span className="block break-words text-subheading">{d.name}</span>
                  <span className="block text-small text-text-muted">{kindNames[d.kind]} · {what[d.kind]}</span>
                </span>
              </label>
            </li>))}</List>}
      </Card>

      {busy && <Alert title="Bringing them in…">Jarvis is asking them what they control. This can take up to two minutes.</Alert>}
      {problem && <Alert tone="danger" title={problem.say}><Button size="sm" className="mt-2" onClick={() => void bringIn()}>Try again</Button></Alert>}
      {result && (registered.length > 0
        ? <Alert tone="success" title="They're already in Jarvis">
          <Link className="text-primary underline underline-offset-4" to="/devices/add/smart-home/rooms" state={{ entityIds: registered.map((d) => d.entity_id) }}>See their rooms</Link>
        </Alert>
        : <Card flush>
          <p className="px-4 pt-4 text-body">Jarvis didn't find anything to control yet. Each of these needs its add-on.</p>
          <NeedsAddons kinds={[...new Set(chosen.map((d) => d.kind))] as ('home_assistant' | 'hue' | 'tv')[]} superuser={superuser} />
        </Card>)}

      <Link className="inline-flex min-h-11 items-center text-small text-primary underline underline-offset-4" to="/devices/add">Don't see yours? Add it by hand</Link>

      <details className="text-small">
        <summary className="cursor-pointer text-text-muted">Advanced</summary>
        <div className="mt-3 space-y-2 text-text-muted">
          <p>Ticking Home Assistant makes it the household's device manager. Jarvis then runs a device scan on {result ? deviceNodeName(result.node) : 'your primary node'} and imports what is new, in the rooms the integrations name.</p>
          {problem && <p className="break-words">Error: {problem.detail}</p>}
          <ul className="space-y-1">{found.map((d) => <li key={rowKey(d)} className="break-all">{d.name}: {d.address}{d.port ? `:${d.port}` : ''} ({d.service})</li>)}</ul>
        </div>
      </details>

      <div className="flex justify-end">
        <Button variant="primary" disabled={chosen.length === 0 || !config.data} loading={busy} onClick={() => void bringIn()}>Continue</Button>
      </div>
    </div>
  )
}
