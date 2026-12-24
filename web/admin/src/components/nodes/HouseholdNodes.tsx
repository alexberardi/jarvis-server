import { useQuery } from '@tanstack/react-query'
import { Cpu } from 'lucide-react'
import { listChatNodes } from '@/api/chat'
import { asNode } from '@/lib/devices'
import PendingPairings from '@/components/nodes/PendingPairings'
import { Card, EmptyState, ErrorState, SkeletonList } from '@/components/ui'
import { useAuth } from '@/hooks/useAuth'
import { errorMessage } from '@/lib/errors'
import { NodeCard } from '@/pages/NodesPage'

/**
 * HouseholdNodes is the active household's voice nodes and computers with their technical
 * settings, for every member: whether each is online, its settings, approving a computer's code,
 * and removing one that's offline. It is Devices and rooms' Advanced section (/nodes lands there).
 * cc decides who may change what; the admin's Nodes page is the whole install.
 */
export function HouseholdNodes() {
  const { activeHouseholdId: hh, state, households } = useAuth()
  // Training a node's model is a household admin's (cc checks the same).
  const role = households.find((h) => h.id === hh)?.role
  const admin = role === 'admin' || role === 'owner'
  const q = useQuery({
    // Under node-liveness, so adding or removing a node anywhere refreshes it.
    queryKey: ['node-liveness', 'household', hh],
    queryFn: () => listChatNodes(hh),
    enabled: !!hh,
    refetchInterval: 30_000,
    retry: false,
  })
  const nodes = [...(q.data ?? [])].sort((a, b) => (a.name || a.room || '').localeCompare(b.name || b.room || ''))

  return (
    <div className="space-y-3">
      <h3 className="text-subheading text-text">Speakers and computers</h3>
      {/* /api/system/info is the operator's: anyone else gets the default port in the instructions. */}
      <PendingPairings systemInfo={Boolean(state.user?.is_superuser)} />
      {q.isError ? (
        <Card>
          <ErrorState title="Couldn't load the nodes" message={errorMessage(q.error, 'Check your connection and try again.')} onRetry={() => q.refetch()} />
        </Card>
      ) : q.isLoading ? (
        <Card flush>
          <SkeletonList rows={3} label="Loading nodes" />
        </Card>
      ) : nodes.length === 0 ? (
        <Card>
          <EmptyState
            icon={<Cpu size={20} />}
            title="No nodes yet"
            description="Add a voice node with the Jarvis Automation phone app, or install the agent on a computer from Add-ons: its code shows up here to approve."
          />
        </Card>
      ) : (
        <div className="grid grid-cols-1 gap-3">
          {nodes.map((n) => (
            <NodeCard key={n.node_id} node={asNode(n, hh)} live={n} forge={false} data tuning={admin} resetKey={admin} fix />
          ))}
        </div>
      )}
    </div>
  )
}
