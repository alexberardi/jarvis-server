import { CheckCircle2 } from 'lucide-react'
import { isConnected, type NodeLiveness } from '@/api/nodes'
import { Spinner } from '@/components/ui'
import { nodeLabel } from '@/lib/chatNode'

/** WaitForComputer follows a computer that just joined until Jarvis hears from it. */
export default function WaitForComputer({ node }: { node: NodeLiveness }) {
  const name = nodeLabel(node)
  return isConnected(node) ? (
    <p role="status" className="flex items-center gap-2 text-body text-success">
      <CheckCircle2 size={18} aria-hidden="true" />
      {name} is online.
    </p>
  ) : (
    <p role="status" className="flex items-center gap-3 text-body text-text">
      <Spinner />
      Waiting for {name} to come online
    </p>
  )
}
