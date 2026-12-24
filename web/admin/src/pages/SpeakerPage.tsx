import { useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { ArrowLeft, Volume2 } from 'lucide-react'
import { listChatNodes } from '@/api/chat'
import { getNodeConfig, saveNodeConfig } from '@/api/nodeConfig'
import { playTestSound, type NodeLiveness } from '@/api/nodes'
import NodePlacement from '@/components/nodes/NodePlacement'
import ScreenAdvanced from '@/components/settings/ScreenAdvanced'
import { Button, Card, EmptyState, ErrorState, PageHeader, SkeletonList, toast } from '@/components/ui'
import { useAuth } from '@/hooks/useAuth'
import { errorMessage } from '@/lib/errors'
import { asNode, nodeStatus, nodeTitle } from '@/lib/devices'
import { NodeCard } from './NodesPage'

/**
 * SpeakerPage is one speaker's page (simple setup 5b, mockup PhoneSpeaker): how it is doing, its
 * volume, a test sound (N5), its room and name, and its technical bits under Advanced.
 */
export default function SpeakerPage() {
  const { id = '' } = useParams()
  const { activeHouseholdId: hh, households } = useAuth()
  const role = households.find((h) => h.id === hh)?.role
  const admin = role === 'admin' || role === 'owner'
  const q = useQuery({
    queryKey: ['node-liveness', 'household', hh],
    queryFn: () => listChatNodes(hh),
    enabled: !!hh,
    refetchInterval: 30_000,
    retry: false,
  })
  const node = q.data?.find((n) => n.node_id === id)
  const back = (
    <Link to="/devices" className="inline-flex items-center gap-1 text-small text-text-muted hover:text-text">
      <ArrowLeft size={14} aria-hidden /> Devices and rooms
    </Link>
  )

  if (q.isError) return <div className="mx-auto max-w-2xl space-y-4">{back}<Card><ErrorState title="Couldn't load this speaker" message={errorMessage(q.error)} onRetry={() => q.refetch()} /></Card></div>
  if (q.isPending) return <div className="mx-auto max-w-2xl space-y-4">{back}<Card flush><SkeletonList rows={3} label="Loading the speaker" /></Card></div>
  if (!node) return <div className="mx-auto max-w-2xl space-y-4">{back}<Card><EmptyState title="Speaker not found" description="It may have been removed, or it belongs to another home." /></Card></div>

  const name = nodeTitle(node)
  return (
    <div className="mx-auto max-w-2xl space-y-4">
      {back}
      <PageHeader title={name} description={nodeStatus(node)} />
      <Card className="space-y-5">
        <Volume node={node} />
        <div className="flex flex-wrap items-center justify-between gap-3 border-t border-border pt-4">
          <div className="min-w-0">
            <p className="text-subheading text-text">Room</p>
            <p className="text-body text-text-muted">{node.room || 'No room yet'}</p>
          </div>
          {node.household_id && <NodePlacement label="Change" nodeId={node.node_id} householdId={node.household_id} name={name} room={node.room} />}
        </div>
      </Card>
      <ScreenAdvanced screens={[]}>
        <p className="text-small text-text-muted">Node ID: <code className="break-all">{node.node_id}</code></p>
        <NodeCard node={asNode(node, hh)} live={node} forge={false} data tuning={admin} resetKey={admin} />
      </ScreenAdvanced>
    </div>
  )
}

/** Volume is the speaker's volume slider (saved when let go) and its test sound. */
function Volume({ node }: { node: NodeLiveness }) {
  // The node answers with its settings, volume included, only while it's online.
  const cfg = useQuery({
    queryKey: ['node-config', node.node_id],
    queryFn: () => getNodeConfig(node.node_id),
    enabled: node.online,
    retry: false,
  })
  const current = cfg.data?.values.volume_percent
  // drag is the slider while it moves, until the speaker has the new volume.
  const [drag, setDrag] = useState<number | null>(null)
  const value = drag ?? (typeof current === 'number' ? current : null)
  const [saving, setSaving] = useState(false)
  const [playing, setPlaying] = useState(false)

  async function commit() {
    if (drag === null || drag === current) return
    setSaving(true)
    try {
      await saveNodeConfig(node.node_id, { volume_percent: drag })
      await cfg.refetch()
    } catch (e) {
      toast.error(`Couldn't change the volume: ${errorMessage(e)}`)
    } finally {
      setDrag(null)
      setSaving(false)
    }
  }
  async function test() {
    setPlaying(true)
    try {
      await playTestSound(node.node_id)
      toast('Playing a test sound. It starts quiet.')
    } catch (e) {
      toast.error(`Couldn't play the test sound: ${errorMessage(e)}`)
    } finally {
      setPlaying(false)
    }
  }

  return (
    <div className="space-y-3">
      <div className="flex items-baseline justify-between gap-3">
        <label htmlFor="speaker-volume" className="text-subheading text-text">Volume</label>
        {value !== null && <span className="text-body text-text-muted tabular-nums">{value}%</span>}
      </div>
      {!node.online ? (
        <p className="text-small text-text-muted">The volume can be changed once the speaker is back online.</p>
      ) : value === null ? (
        <p className="text-small text-text-muted">{cfg.isPending ? 'Asking the speaker…' : cfg.isError ? "Couldn't reach the speaker to read its volume. Try again in a minute." : "This speaker doesn't let Jarvis set its volume."}</p>
      ) : (
        <input
          id="speaker-volume"
          type="range"
          min={0}
          max={100}
          step={5}
          value={value}
          aria-valuetext={`${value}%`}
          disabled={saving}
          onChange={(e) => setDrag(Number(e.target.value))}
          onPointerUp={() => void commit()}
          onKeyUp={() => void commit()}
          className="w-full accent-primary disabled:opacity-60"
        />
      )}
      <Button icon={<Volume2 size={16} aria-hidden />} loading={playing} disabled={!node.online} onClick={() => void test()}>
        Test sound
      </Button>
    </div>
  )
}
