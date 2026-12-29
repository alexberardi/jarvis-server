import { useQueries } from '@tanstack/react-query'
import { listInstalledAddons } from '@/api/addonSetup'
import { isConnected, type NodeLiveness } from '@/api/nodes'
import { useAuth } from '@/hooks/useAuth'
import { useNodeLiveness } from '@/hooks/useNodes'
import { nodeLabel } from '@/lib/chatNode'

export interface NodeAddon {
  node: NodeLiveness
  nodeName: string
  name: string
  title: string
}

/** useInstalledAddons is every add-on on the caller's online devices. An offline one can't list its own. */
export function useInstalledAddons(): { addons: NodeAddon[]; offline: NodeLiveness[]; failed: NodeLiveness[]; isLoading: boolean } {
  const { households } = useAuth()
  const nodes = useNodeLiveness()
  const mine = (nodes.data ?? []).filter((n) => households.some((h) => h.id === n.household_id))
  const online = mine.filter(isConnected)
  const lists = useQueries({
    queries: online.map((n) => ({
      queryKey: ['installed-addons', n.node_id],
      queryFn: () => listInstalledAddons(n.node_id),
      staleTime: 30_000,
      retry: false,
    })),
  })
  return {
    addons: online
      .flatMap((node, i) => (lists[i].data ?? []).map((a) => ({ node, nodeName: nodeLabel(node), name: a.name, title: a.title || a.name })))
      .sort((a, b) => a.title.localeCompare(b.title) || a.nodeName.localeCompare(b.nodeName)),
    offline: mine.filter((n) => !isConnected(n)),
    failed: online.filter((_, i) => lists[i].isError),
    isLoading: nodes.isLoading || lists.some((l) => l.isLoading),
  }
}
