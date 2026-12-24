import { createRoom, defaultDeviceNode, importDevices, listDeviceRooms, requestDeviceJob } from '@/api/devices'
import type { DeviceConfig, DeviceNode, DiscoveredDevice, LANDevice, LANKind } from '@/api/devices'

export const kindNames: Record<LANKind, string> = {
  home_assistant: 'Home Assistant', hue: 'Hue bridge', tv: 'TV', camera: 'Camera', speaker: 'Jarvis speaker',
}
// What to search the store for to find the add-on that controls a kind (by name: no package ids here).
export const addonSearch: Record<Exclude<LANKind, 'speaker'>, string> = {
  home_assistant: 'Home Assistant', hue: 'Hue', tv: 'TV', camera: 'Camera',
}
/** The kinds the SmartHome board takes (its mockup: Home Assistant, Hue, a TV). */
export const smartHomeKinds: LANKind[] = ['home_assistant', 'hue', 'tv']
export const rowKey = (d: LANDevice) => `${d.kind} ${d.address}`

export interface ScanImport { node: DeviceNode; found: DiscoveredDevice[]; imported: DiscoveredDevice[] }

/**
 * scanAndImport is simple setup 5a's "bring them in": one device scan on the household's default
 * node, then an import of what is new and `want`s, each in the room its integration names (Home
 * Assistant's area), making the rooms that don't exist yet. A failed import is not repeated here:
 * a fresh scan's already_registered flags tell what went in (as DeviceDiscovery does).
 */
export async function scanAndImport(hh: string, config: DeviceConfig, signal: AbortSignal,
  want: (d: DiscoveredDevice, found: DiscoveredDevice[]) => boolean = () => true): Promise<ScanImport> {
  const node = defaultDeviceNode(config)
  if (!node) throw new Error('No Jarvis speaker is online to look for devices. Turn one on and try again.')
  const found = (await requestDeviceJob(node.node_id, 'device-scan', signal)).devices ?? []
  const imported = found.filter((d) => !d.already_registered && want(d, found))
  if (imported.length === 0) return { node, found, imported }

  const rooms = new Map((await listDeviceRooms(hh, signal)).map((r) => [r.name.trim().toLowerCase(), r.id]))
  for (const name of new Set(imported.map(roomName).filter(Boolean))) {
    if (!rooms.has(name.toLowerCase())) rooms.set(name.toLowerCase(), (await createRoom(hh, { name, parent_room_id: null })).id)
  }
  await importDevices(hh, node.node_id, imported.map((d) => ({
    entity_id: d.entity_id, domain: d.domain, protocol: d.protocol, name: d.name,
    room_id: rooms.get(roomName(d).toLowerCase()) ?? null,
    source: 'direct', manufacturer: d.manufacturer, model: d.model,
    local_ip: d.local_ip, mac_address: d.mac_address, cloud_id: d.cloud_id, device_class: d.device_class,
  })), signal)
  return { node, found, imported }
}

const roomName = (d: DiscoveredDevice) => (d.area ?? d.room_name ?? '').trim()

const isCamera = (d: DiscoveredDevice) => d.domain === 'camera'
/**
 * cameraFor picks the scan's cameras for an address: the one at that address when the scan names
 * one there, otherwise every camera (a .local name or a camera that doesn't report its address).
 */
export const cameraFor = (host: string) => (d: DiscoveredDevice, found: DiscoveredDevice[]) =>
  isCamera(d) && (d.local_ip === host || !found.some((f) => isCamera(f) && f.local_ip === host))
