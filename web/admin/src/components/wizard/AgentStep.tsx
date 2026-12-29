import { ExternalLink } from 'lucide-react'
import { isConnected } from '@/api/nodes'
import AgentDownload from '@/components/addons/AgentDownload'
import PendingPairings from '@/components/nodes/PendingPairings'
import WaitForComputer from '@/components/nodes/WaitForComputer'
import { Button, buttonStyles } from '@/components/ui'
import { useNewComputer } from '@/hooks/useNewComputer'
import { useNodeLiveness } from '@/hooks/useNodes'
import { LINKS } from '@/lib/addons'
import { StepActions, StepHeader } from './StepFrame'

/**
 * AgentStep is first run's Get the Jarvis agent (S4): the desktop agent's download for this
 * computer (the others in its picker), the pairing form the Add-ons page uses, and once a new
 * computer has joined, a wait until it is online: only then does Next show. Later moves on; the home checklist keeps "computer" open.
 */
export default function AgentStep({ onNext, onBack }: { onNext: () => void; onBack: () => void }) {
  const paired = useNewComputer()
  // A computer that joined before this page opened (a reload, a second visit) counts too.
  const anyOnline = (useNodeLiveness(3_000).data ?? []).some((n) => n.node_kind === 'desktop' && isConnected(n))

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
      {paired ? <WaitForComputer node={paired} /> : <PendingPairings />}
      <StepActions back={<Button onClick={onBack}>Back</Button>}>
        {isConnected(paired) || (!paired && anyOnline) ? (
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
