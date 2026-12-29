import { useState } from 'react'
import type { NodeLiveness } from '@/api/nodes'
import { useNodeLiveness } from '@/hooks/useNodes'

/** useNewComputer is the computer that joined since this was first shown, read often so it shows within seconds. */
export function useNewComputer(): NodeLiveness | undefined {
  const nodes = useNodeLiveness(3_000)
  const desktops = (nodes.data ?? []).filter((n) => n.node_kind === 'desktop')
  // The ones already there don't count: only a new one means "it worked".
  const [before, setBefore] = useState<Set<string> | null>(null)
  if (before === null && nodes.data) setBefore(new Set(desktops.map((n) => n.node_id)))
  return before ? desktops.find((n) => !before.has(n.node_id)) : undefined
}
