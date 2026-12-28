import { useMemo, useState, type ReactNode } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Cpu, Database, FlaskConical, GraduationCap, Laptop, RefreshCw, Trash2 } from 'lucide-react'
import { Link } from 'react-router-dom'
import NodeSettings from '@/components/nodes/NodeSettings'
import NodePlacement from '@/components/nodes/NodePlacement'
import ResetKey from '@/components/nodes/ResetKey'
import DisplaySettings from '@/components/display/DisplaySettings'
import PendingPairings from '@/components/nodes/PendingPairings'
import { Badge, Banner, Button, Card, EmptyState, ErrorState, PageHeader, Select, SkeletonList, buttonStyles, toast } from '@/components/ui'
import { useNodeLiveness, useNodesView } from '@/hooks/useNodes'
import { errorMessage } from '@/lib/errors'
import { formatVersion } from '@/lib/format'
import { offlineSince, timeAgo } from '@/lib/time'
import type { AdminNode } from '@/api/admin'
import { capital, computerControlState, deviceName, extensionState, keyConfirmName, ledModeState, setLedMode, signOutDevice, websiteAccessState } from '@/api/nodes'
import type { LedMode, NodeLiveness } from '@/api/nodes'

const extensionText = { connected: 'connected', disconnected: 'not connected', disabled: 'off' } as const

/** Detail is one "Label: value" line of a node card. */
function Detail({ label, children, title }: { label: string; children: ReactNode; title?: string }) {
  return (
    <p title={title} className="min-w-0 break-words">
      <span className="text-text-muted">{label}:</span> {children}
    </p>
  )
}

const ledModeOptions = [
  { value: 'always', label: 'Always on' },
  { value: 'responding', label: 'Only when responding' },
  { value: 'off', label: 'Off' },
]

/**
 * LedModeField is one voice node's LED setting: the HAT's LEDs always on, lit only while the node
 * responds (wake, listening, thinking, speaking, errors, alerts), or off. It is per node: it goes
 * to that node alone, and the node keeps it across restarts. The node reports the value back with
 * its next heartbeat, so the choice shows at once and settles on what the node says (the field starts again whenever the reported value changes).
 */
function LedModeField({ nodeId, reported, online }: { nodeId: string; reported: LedMode; online: boolean }) {
  const [mode, setMode] = useState<LedMode>(reported)
  const [saving, setSaving] = useState(false)
  const change = async (next: string) => {
    const previous = mode
    setMode(next as LedMode)
    setSaving(true)
    try {
      await setLedMode(nodeId, next as LedMode)
      toast.success('LED setting sent')
    } catch {
      setMode(previous)
      toast.error("Couldn't send the LED setting to this node")
    } finally {
      setSaving(false)
    }
  }
  return (
    <Select
      label="LEDs"
      hint={online ? undefined : 'The node is offline; it applies the setting when it is back.'}
      options={ledModeOptions}
      value={mode}
      disabled={saving}
      onValueChange={change}
    />
  )
}

/**
 * RemoveNode removes an offline node through cc's sign-out (the owner or a household admin; cc
 * checks): its key stops working and its record goes, so the phone app stops listing it. A Pi
 * that comes back is told to factory-reset; a computer goes back to its setup page.
 */
function RemoveNode({ nodeId, name, desktop }: { nodeId: string; name: string; desktop: boolean }) {
  const qc = useQueryClient()
  const [confirming, setConfirming] = useState(false)
  const remove = useMutation({
    mutationFn: () => signOutDevice(nodeId),
    onSuccess: () => {
      setConfirming(false)
      toast.success(`Removed ${name}`)
      void qc.invalidateQueries({ queryKey: ['admin-nodes-view'] })
      void qc.invalidateQueries({ queryKey: ['node-liveness'] })
    },
    onError: (e) => toast.error(errorMessage(e, `Couldn't remove ${name}`)),
  })
  if (!confirming) {
    return (
      <Button size="sm" variant="ghost" icon={<Trash2 size={14} aria-hidden="true" />} onClick={() => setConfirming(true)}>
        Remove
      </Button>
    )
  }
  return (
    <Banner
      role="group"
      aria-label={`Remove ${name}`}
      tone="danger"
      className="basis-full"
      icon={<Trash2 size={16} />}
      actions={
        <>
          <Button size="sm" variant="danger" loading={remove.isPending} onClick={() => remove.mutate()}>
            Remove
          </Button>
          <Button size="sm" onClick={() => setConfirming(false)}>
            Cancel
          </Button>
        </>
      }
    >
      <p>
        Remove {name} from Jarvis Automation? Its key stops working and it disappears from the phone app.{' '}
        {desktop
          ? 'If it comes back online it returns to its setup page.'
          : 'If it comes back online it resets itself and has to be set up again.'}
      </p>
    </Banner>
  )
}

/**
 * NodeCard is one node: its state, settings and removal. forge adds the Forge test link (an admin
 * page); data the Stored data link (the household's own nodes only: cc checks membership);
 * tuning the Tuned model link (a household admin's: cc checks the role); resetKey the Reset
 * encryption key button (a household admin's, or the superuser's for a node with no household: cc checks);
 * fix the "is offline since … · Help me fix it" line on an offline node (N8: a member of its household's).
 */
export function NodeCard({
  node,
  live,
  forge = true,
  data = false,
  tuning = false,
  resetKey = false,
  fix = false,
}: {
  node: AdminNode
  live?: NodeLiveness
  forge?: boolean
  data?: boolean
  tuning?: boolean
  resetKey?: boolean
  fix?: boolean
}) {
  const desktop = live?.node_kind === 'desktop'
  const ext = extensionState(live)
  // Website access off: the browser is connected but Jarvis can't read or act on its pages.
  const accessOff = ext === 'connected' && websiteAccessState(live) === 'off'
  const computerControl = computerControlState(live)
  const ledMode = ledModeState(live)
  const Icon = desktop ? Laptop : Cpu
  // Only offline nodes cc still lists: an online Pi would reset itself at once.
  const removable = live !== undefined && !live.online
  return (
    <Card as="article" data-testid={`node-${node.node_id}`}>
      {/* The badges drop below the name when both don't fit, rather than squeezing the name. */}
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="flex min-w-0 items-center gap-2">
          <Icon size={18} className="shrink-0 text-text-muted" aria-label={desktop ? 'Computer' : 'Node'} />
          <h3 className="min-w-0 text-subheading break-words text-text">{node.name}</h3>
        </div>
        <div className="flex shrink-0 flex-wrap items-center gap-1.5">
          {live && (
            <Badge tone={live.online ? 'success' : 'neutral'} dot={live.online}>
              {live.online ? 'Online' : 'Offline'}
            </Badge>
          )}
          <Badge tone={node.is_active ? 'neutral' : 'warning'}>{node.is_active ? 'Active' : 'Inactive'}</Badge>
        </div>
      </div>

      {fix && live && !live.online && (
        <p className="mt-2 text-small text-text">
          {capital(deviceName(live))} is offline{live.last_seen && ` since ${offlineSince(live.last_seen)}`}{' '}
          &middot;{' '}
          <Link to={`/nodes/${encodeURIComponent(node.node_id)}/fix`} className="font-medium whitespace-nowrap text-primary underline-offset-2 hover:underline">
            Help me fix it
          </Link>
        </p>
      )}
      <div className="mt-3 space-y-1 text-small text-text">
        {live?.room && <Detail label="Room">{live.room}</Detail>}
        {live && (
          <Detail label="Last seen">
            {timeAgo(live.last_seen)}
            {live.last_seen_version && <> &middot; {formatVersion(live.last_seen_version)}</>}
          </Detail>
        )}
        {ext && (
          <Detail label="Browser extension">
            {extensionText[ext]}
            {accessOff && (
              <span className="text-warning" title='Turn it on with "Turn on" in the Jarvis Browser Control toolbar button on that computer'>
                , website access off
              </span>
            )}
          </Detail>
        )}
        {computerControl && (
          <Detail
            label="Computer control"
            title='Turned on and off with "Computer control" in the Jarvis Automation menu on this computer'
          >
            {computerControl}
          </Detail>
        )}
        {ledMode && live && <LedModeField key={ledMode} nodeId={node.node_id} reported={ledMode} online={live.online} />}
        {live?.capabilities?.display === true && <>
          <Detail label="Display">{String(live.capabilities.display_status || (live.capabilities.display_enabled ? 'Ready' : 'Disabled'))}</Detail>
          <Detail label="Playercast receiver">{String(live.capabilities.display_playercast || 'Disabled')}</Detail>
          <Detail label="Experimental Cast V2">{String(live.capabilities.display_cast || 'Disabled')}</Detail>
          <DisplaySettings scope={node.node_id} label="Display settings" />
        </>}
        {node.services.length > 0 && <Detail label="Services">{node.services.join(', ')}</Detail>}
        {live?.key_fingerprint && (
          <Detail label="Key fingerprint" title="The key this device was enrolled with. The same four words show wherever its secrets are set.">
            {live.key_fingerprint}
          </Detail>
        )}
        <Detail label="ID">
          <code className="font-mono break-all text-text-muted">{node.node_id}</code>
        </Detail>
      </div>
      {(node.is_active || removable) && (
        <div className="mt-4 flex flex-wrap items-start gap-2">
          {node.is_active && <NodeSettings nodeId={node.node_id} name={node.name} online={live?.online === true} desktop={desktop} />}
          {node.is_active && live?.household_id && <NodePlacement nodeId={node.node_id} householdId={live.household_id} name={node.name} room={live.room} />}
          {node.is_active && data && (
            <Link to={`/nodes/${encodeURIComponent(node.node_id)}/data`} className={buttonStyles({ size: 'sm' })}>
              <Database size={14} aria-hidden="true" />
              Stored data
            </Link>
          )}
          {node.is_active && tuning && (
            <Link to={`/nodes/${encodeURIComponent(node.node_id)}/tuning`} className={buttonStyles({ size: 'sm' })}>
              <GraduationCap size={14} aria-hidden="true" />
              Tuned model
            </Link>
          )}
          {node.is_active && forge && (
            <Link to={`/admin/nodes/${encodeURIComponent(node.node_id)}/test`} className={buttonStyles({ size: 'sm' })}>
              <FlaskConical size={14} aria-hidden="true" />
              Test a Forge command
            </Link>
          )}
          {node.is_active && resetKey && live && <ResetKey nodeId={node.node_id} name={keyConfirmName(live)} online={live.online} />}
          {removable && <RemoveNode nodeId={node.node_id} name={node.name} desktop={desktop} />}
        </div>
      )}
    </Card>
  )
}

function NodeGrid({ nodes, liveness }: { nodes: AdminNode[]; liveness: Map<string, NodeLiveness> }) {
  if (nodes.length === 0) {
    return (
      <Card>
        <p className="text-small text-text-muted">No nodes in this household yet.</p>
      </Card>
    )
  }
  return (
    <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
      {nodes.map((node) => (
        // The operator resets keys here only for nodes with no household; a household's admins do it on its Nodes page.
        <NodeCard key={node.node_id} node={node} live={liveness.get(node.node_id)} resetKey={!liveness.get(node.node_id)?.household_id} />
      ))}
    </div>
  )
}

function NodeGroup({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="space-y-3" aria-label={title}>
      <h2 className="text-heading text-text">{title}</h2>
      {children}
    </section>
  )
}

/**
 * NodesPage lists every household and node on the install (S13: the operator manages them all,
 * through auth's /superuser views), with cc's liveness when available. Train Adapter is gone
 * with LoRA (PLAN §7). A signed-out registration (auth keeps it inactive after Sign out, Delete,
 * or a computer enrolling again) is hidden until the operator asks for it.
 */
export default function NodesPage() {
  const { data, isLoading, isError, error, refetch, isFetching } = useNodesView()
  const { data: liveness } = useNodeLiveness()
  const [showInactive, setShowInactive] = useState(false)

  const liveMap = useMemo(() => new Map((liveness ?? []).map((n) => [n.node_id, n])), [liveness])

  const grouped = useMemo(() => {
    if (!data) return { byHousehold: new Map<string, AdminNode[]>(), orphans: [] as AdminNode[] }
    const known = new Set(data.households.map((h) => h.id))
    const byHousehold = new Map<string, AdminNode[]>()
    const orphans: AdminNode[] = []
    for (const n of data.nodes) {
      if (!n.is_active && !showInactive) continue
      if (n.household_id && known.has(n.household_id)) {
        byHousehold.set(n.household_id, [...(byHousehold.get(n.household_id) ?? []), n])
      } else {
        orphans.push(n)
      }
    }
    return { byHousehold, orphans }
  }, [data, showInactive])
  const inactiveCount = useMemo(() => (data?.nodes ?? []).filter((n) => !n.is_active).length, [data])

  const header = (
    <PageHeader
      title="Nodes"
      description="Voice nodes and computers on this install, by household."
      actions={
        <Button size="sm" icon={<RefreshCw size={16} aria-hidden />} loading={isFetching} onClick={() => refetch()}>
          Refresh
        </Button>
      }
    />
  )

  if (isLoading) {
    return (
      <div className="mx-auto max-w-5xl">
        {header}
        <Card flush>
          <SkeletonList rows={3} label="Loading nodes" />
        </Card>
      </div>
    )
  }

  if (isError) {
    return (
      <div className="mx-auto max-w-5xl">
        {header}
        <Card>
          <ErrorState
            title="Couldn't load the nodes"
            message={errorMessage(error, 'The server did not answer. Check that Jarvis Automation is running.')}
            onRetry={() => refetch()}
          />
        </Card>
      </div>
    )
  }

  const households = data?.households ?? []

  return (
    <div className="mx-auto max-w-5xl">
      {header}
      <div className="space-y-8">
        <PendingPairings />

        {households.length === 0 && grouped.orphans.length === 0 && (
          <Card>
            <EmptyState
              icon={<Cpu size={20} />}
              title="No nodes yet"
              description="Add a voice node with the Jarvis Automation phone app (scan its QR code), or pair a computer: its code shows up under Pending pairings."
            />
          </Card>
        )}

        {households.map((h) => (
          <NodeGroup key={h.id} title={h.name}>
            <NodeGrid nodes={grouped.byHousehold.get(h.id) ?? []} liveness={liveMap} />
          </NodeGroup>
        ))}

        {grouped.orphans.length > 0 && (
          <NodeGroup title="No household">
            <NodeGrid nodes={grouped.orphans} liveness={liveMap} />
          </NodeGroup>
        )}

        {inactiveCount > 0 && (
          <Button variant="ghost" size="sm" onClick={() => setShowInactive((v) => !v)}>
            {showInactive
              ? 'Hide signed-out nodes'
              : `Show ${inactiveCount} signed-out node${inactiveCount === 1 ? '' : 's'}`}
          </Button>
        )}
      </div>
    </div>
  )
}
