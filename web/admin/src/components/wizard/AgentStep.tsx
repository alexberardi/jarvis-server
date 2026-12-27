import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { CheckCircle2, ExternalLink } from 'lucide-react'
import { getNodeLiveness } from '@/api/nodes'
import AgentDownload from '@/components/addons/AgentDownload'
import PendingPairings from '@/components/nodes/PendingPairings'
import { Button, buttonStyles } from '@/components/ui'
import { LINKS } from '@/lib/addons'
import { StepActions, StepHeader } from './StepFrame'

/**
 * AgentStep is first run's Get the Jarvis agent (S4): the desktop agent's download for this
 * computer (the others in its picker), the pairing form the Add-ons page uses, and a line once a
 * new desktop node has joined. Later moves on; the home checklist keeps "computer" open.
 */
export default function AgentStep({ onNext, onBack }: { onNext: () => void; onBack: () => void }) {
  // The Add-ons page's node list, polled faster here so a pairing shows within seconds.
  const nodes = useQuery({ queryKey: ['node-liveness'], queryFn: getNodeLiveness, refetchInterval: 3_000, retry: false })
  const desktops = (nodes.data ?? []).filter((n) => n.node_kind === 'desktop')
  // The desktops already there when the step opened: only a new one counts as "it worked".
  const [before, setBefore] = useState<Set<string> | null>(null)
  if (before === null && nodes.data) setBefore(new Set(desktops.map((n) => n.node_id)))
  const paired = before ? desktops.find((n) => !before.has(n.node_id)) : undefined

  return (
    <div className="space-y-5">
      <StepHeader title="Get the Jarvis agent">
        Talk to Jarvis on this computer, and let it run add-ons like Calendar and do errands for you.
      </StepHeader>
      <div className="space-y-3">
        <AgentDownload size="sm" />
        <a href={LINKS.agentGuide} target="_blank" rel="noopener noreferrer" className={buttonStyles({ size: 'sm' })}>
          Install guide
          <ExternalLink size={14} aria-hidden="true" />
        </a>
      </div>
      {paired ? (
        <p role="status" className="flex items-center gap-2 text-body text-success">
          <CheckCircle2 size={18} aria-hidden="true" />
          {paired.name || 'Your computer'} is connected.
        </p>
      ) : (
        <PendingPairings />
      )}
      <StepActions back={<Button onClick={onBack}>Back</Button>}>
        {paired ? (
          <Button variant="primary" onClick={onNext}>
            Next
          </Button>
        ) : (
          <Button onClick={onNext}>Later</Button>
        )}
      </StepActions>
    </div>
  )
}
