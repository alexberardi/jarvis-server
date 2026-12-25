import type { AdminNode } from '@/api/admin'
import type { Device, DeviceRoom, DiscoveredDevice } from '@/api/devices'
import type { NodeLiveness } from '@/api/nodes'
import { formatServerTime } from '@/lib/time'

/** asNode is the card's node from cc's liveness: cc lists only active registrations. */
export const asNode = (n: NodeLiveness, household: string): AdminNode => ({
  node_id: n.node_id,
  name: n.name || n.room || n.node_id,
  household_id: n.household_id ?? household,
  is_active: true,
  registered_by_user_id: n.owner_user_id ?? null,
  created_at: '',
  updated_at: null,
  last_rotated_at: null,
  services: [],
})

/** nodeTitle is what a speaker or computer is called on the Devices pages. */
export const nodeTitle = (n: NodeLiveness) => n.name || (n.room ? `${n.room} speaker` : n.node_id)

/** nodeStatus is a node's state as a sentence (SIMPLE-SETUP writing rules: a problem is a sentence). */
export function nodeStatus(n: NodeLiveness): string {
  if (n.online) return 'Working'
  const since = formatServerTime(n.last_seen, { weekday: 'short', hour: 'numeric', minute: '2-digit' })
  return since ? `Offline since ${since}` : 'Offline'
}

export const NO_ROOM = 'No room yet'

type Thing = { kind: 'node'; node: NodeLiveness } | { kind: 'device'; device: Device | DiscoveredDevice }
export interface RoomGroup { room: string; things: Thing[] }

/**
 * groupByRoom puts the household's speakers and computers (by their room) and its smart home
 * devices (by theirs) together, room by room in the household's order, then rooms only a node
 * names, then "No room yet" last. A computer that joined without one ("desktop") has no room.
 */
export function groupByRoom(nodes: NodeLiveness[], devices: (Device | DiscoveredDevice)[], rooms: DeviceRoom[]): RoomGroup[] {
  const groups = new Map<string, Thing[]>(rooms.map((r) => [r.name.toLowerCase(), []]))
  const names = new Map<string, string>(rooms.map((r) => [r.name.toLowerCase(), r.name]))
  const add = (room: string | null | undefined, t: Thing) => {
    const label = room?.trim() || NO_ROOM
    const key = label.toLowerCase()
    if (!names.has(key)) names.set(key, label)
    groups.set(key, [...(groups.get(key) ?? []), t])
  }
  for (const n of nodes) add(n.node_kind === 'desktop' && n.room === 'desktop' ? null : n.room, { kind: 'node', node: n })
  for (const d of devices) add(d.room_name || ('area' in d ? d.area : null), { kind: 'device', device: d })
  const out = [...groups].filter(([, t]) => t.length).map(([k, things]) => ({ room: names.get(k)!, things }))
  return [...out.filter((g) => g.room !== NO_ROOM), ...out.filter((g) => g.room === NO_ROOM)]
}
