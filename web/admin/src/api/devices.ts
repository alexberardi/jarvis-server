import { apiClient } from './client'
import type { ChatAction } from './chat'

const CC = '/api/cc/api/v0'
const household = (id: string) => `${CC}/households/${encodeURIComponent(id)}`
const devicePath = (hh: string, id: string) => `${household(hh)}/devices/${encodeURIComponent(id)}`

export interface DeviceIdentity {
  entity_id: string
  name: string
  domain: string
  protocol: string | null
  manufacturer?: string | null
  model?: string | null
  local_ip?: string | null
  mac_address?: string | null
  cloud_id?: string | null
  device_class?: string | null
}

export interface Device extends DeviceIdentity {
  id: string
  household_id: string
  node_id?: string | null
  room_id: string | null
  room_name: string | null
  source: string
  is_controllable: boolean
  supported_actions: ChatAction[] | null
}

export interface DiscoveredDevice extends DeviceIdentity {
  already_registered: boolean
  existing_device_id: string | null
  source?: string
  area?: string | null
  state?: string | null
  room_name?: string | null
}

export interface DeviceImport extends DeviceIdentity { source: 'direct'; room_id: string | null }
export interface DeviceRoom { id: string; name: string; parent_room_id?: string | null; device_count?: number }
export interface DeviceNode { node_id: string; name: string | null; room: string | null; online: boolean; node_kind?: string | null }
export interface DeviceConfig { device_manager?: string; primary_node_id: string; use_external_devices: boolean; nodes: DeviceNode[] }
export interface DeviceInput { type: string; prompt: string; session_id: string; follow_up_action: string }
export interface DeviceResult { success: boolean; error: string | null; input_required?: DeviceInput | null }
export interface DeviceState { state: Record<string, unknown> | null; ui_hints: { control_type?: string } | null; error: string | null }
export interface DeviceJob { status: 'pending' | 'completed' | 'failed' | 'expired'; devices: DiscoveredDevice[] | null; error_message: string | null; can_edit_devices?: boolean | null; manager_name?: string | null }
export type DeviceJobKind = 'device-scan' | 'device-list'

export const deviceNodeName = (n: DeviceNode) => n.name || n.room || n.node_id
export const defaultDeviceNode = (config: DeviceConfig) =>
  config.nodes.find((n) => n.node_id === config.primary_node_id && n.online) ?? config.nodes.find((n) => n.online)

export async function getDeviceConfig(hh: string, signal?: AbortSignal): Promise<DeviceConfig> {
  return (await apiClient.get(`${household(hh)}/smart-home/config`, { signal })).data
}
/** updateDeviceConfig changes what controls the home (household admins only); cc answers the new config, without nodes. */
export async function updateDeviceConfig(hh: string, config: { device_manager?: 'jarvis_direct' | 'home_assistant'; primary_node_id?: string; use_external_devices?: boolean }, signal?: AbortSignal): Promise<Omit<DeviceConfig, 'nodes'>> {
  return (await apiClient.put(`${household(hh)}/smart-home/config`, config, { signal })).data
}
export async function listDevices(hh: string, signal?: AbortSignal): Promise<Device[]> {
  return (await apiClient.get(`${household(hh)}/devices`, { signal })).data
}
export async function listDeviceRooms(hh: string, signal?: AbortSignal): Promise<DeviceRoom[]> {
  return (await apiClient.get(`${household(hh)}/rooms`, { signal })).data
}
// Rooms (mobile's Rooms): any member of the household adds, renames, nests and deletes them.
export async function createRoom(hh: string, room: { name: string; parent_room_id: string | null }): Promise<DeviceRoom> {
  return (await apiClient.post(`${household(hh)}/rooms`, room)).data
}
/** updateRoom renames or moves a room; parent_room_id null puts it at the top. */
export async function updateRoom(hh: string, id: string, room: { name: string; parent_room_id: string | null }): Promise<DeviceRoom> {
  return (await apiClient.patch(`${household(hh)}/rooms/${encodeURIComponent(id)}`, room)).data
}
/** deleteRoom deletes the room and the rooms inside it; their devices stay, without a room. */
export async function deleteRoom(hh: string, id: string): Promise<void> {
  await apiClient.delete(`${household(hh)}/rooms/${encodeURIComponent(id)}`)
}
export async function importDevices(hh: string, node: string, devices: DeviceImport[], signal: AbortSignal): Promise<{ created: number; updated: number }> {
  return (await apiClient.post(`${household(hh)}/devices/import`, { node_id: node, devices }, { signal, timeout: 30000 })).data
}
export async function updateDevice(hh: string, id: string, data: { name: string; room_id: string | null }, signal: AbortSignal): Promise<Device> {
  return (await apiClient.patch(devicePath(hh, id), data, { signal })).data
}
export async function removeDevice(hh: string, id: string, signal: AbortSignal): Promise<void> {
  await apiClient.delete(devicePath(hh, id), { signal })
}
export async function getDeviceState(hh: string, id: string, signal?: AbortSignal): Promise<DeviceState> {
  return (await apiClient.get(`${devicePath(hh, id)}/state`, { signal, timeout: 15000 })).data
}
export async function controlDevice(hh: string, id: string, action: string, data: Record<string, unknown> | undefined, signal: AbortSignal): Promise<DeviceResult> {
  return (await apiClient.post(`${devicePath(hh, id)}/control`, { action, data }, { signal, timeout: 30000 })).data
}

function delay(signal: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    signal.throwIfAborted()
    const abort = () => { clearTimeout(timer); reject(signal.reason) }
    const timer = setTimeout(() => { signal.removeEventListener('abort', abort); resolve() }, 2000)
    signal.addEventListener('abort', abort, { once: true })
  })
}

/** A bounded node job. Closing/switching views cancels HTTP and polling, not the node scan. */
export async function requestDeviceJob(node: string, kind: DeviceJobKind, signal: AbortSignal): Promise<DeviceJob> {
  signal.throwIfAborted()
  const controller = new AbortController()
  const abort = () => controller.abort(signal.reason)
  signal.addEventListener('abort', abort, { once: true })
  const timeout = setTimeout(() => controller.abort(new Error('Device request expired. Check the node and try again.')), 120000)
  const path = `${CC}/nodes/${encodeURIComponent(node)}/${kind}`
  const options = { signal: controller.signal, timeout: 15000 }
  try {
    const { data: request } = await apiClient.post<{ id: string }>(`${path}/request`, undefined, options)
    for (;;) {
      controller.signal.throwIfAborted()
      let result: DeviceJob | undefined
      try {
        result = (await apiClient.get<DeviceJob>(`${path}/${encodeURIComponent(request.id)}`, options)).data
      } catch (error) {
        controller.signal.throwIfAborted()
        const status = (error as { response?: { status: number } }).response?.status
        if (status && status < 500) throw error
      }
      controller.signal.throwIfAborted()
      if (result?.status === 'completed') return result
      if (result?.status === 'failed') throw new Error(result.error_message || 'The node could not complete the request.')
      if (result?.status === 'expired') throw new Error('Device request expired. Try again.')
      await delay(controller.signal)
    }
  } catch (error) {
    if (controller.signal.aborted) throw controller.signal.reason
    throw error
  } finally {
    clearTimeout(timeout)
    signal.removeEventListener('abort', abort)
  }
}

/** LANDevice is one thing jarvisd heard on its Wi-Fi (N12, docs/SIMPLE-SETUP.md). */
export type LANKind = 'home_assistant' | 'hue' | 'tv' | 'camera' | 'speaker'
export interface LANDevice { kind: LANKind; name: string; address: string; port: number; service: string }
// Takes about 4 s: jarvisd listens for mDNS announcements. error is set when it couldn't listen.
export async function listLANDevices(hh: string, signal?: AbortSignal): Promise<{ devices: LANDevice[]; error?: string }> {
  return (await apiClient.get(`${household(hh)}/lan-devices`, { signal })).data
}

// Setting up a Jarvis speaker jarvisd heard on the LAN (Speaker 1-2): jarvisd talks to the
// speaker for the browser, and only to one its own browse heard.
export interface SpeakerNetwork { ssid: string; signal_strength: number; security: string }
export interface SpeakerInfo { node_id?: string; firmware_version?: string; hardware?: string }
export interface SpeakerStatus { state: 'AP_MODE' | 'CONNECTING' | 'REGISTERING' | 'PROVISIONED' | 'ERROR'; error_code?: string | null }
export interface SpeakerAt { address: string; port: number }
const speakerPath = (hh: string) => `${household(hh)}/lan-devices/speaker`
export async function getSpeaker(hh: string, at: SpeakerAt, signal?: AbortSignal): Promise<{ info: SpeakerInfo; networks: SpeakerNetwork[] }> {
  return (await apiClient.get(speakerPath(hh), { params: at, signal, timeout: 30000 })).data
}
/** provisionSpeaker puts the speaker on the Wi-Fi and gives it this household; the new node's id. */
export async function provisionSpeaker(hh: string, at: SpeakerAt, wifi: { wifi_ssid: string; wifi_password: string }): Promise<{ node_id: string }> {
  return (await apiClient.post(`${speakerPath(hh)}/provision`, { ...at, ...wifi }, { timeout: 30000 })).data
}
export async function getSpeakerStatus(hh: string, at: SpeakerAt, nodeId: string, signal?: AbortSignal): Promise<SpeakerStatus> {
  return (await apiClient.get(`${speakerPath(hh)}/status`, { params: { ...at, node_id: nodeId }, signal, timeout: 15000 })).data
}

/**
 * waitForSpeaker polls the speaker's setup until it has joined this home, and resolves with its
 * node id. The speaker drops off while it changes networks, so a failed poll only counts once it
 * has been quiet for 3 minutes.
 */
export async function waitForSpeaker(household: string, at: SpeakerAt, node: string, ssid: string, signal: AbortSignal, everyMs = 2000): Promise<string> {
  const deadline = Date.now() + 3 * 60 * 1000
  for (;;) {
    await new Promise((resolve) => setTimeout(resolve, everyMs))
    signal.throwIfAborted()
    const status = await getSpeakerStatus(household, at, node, signal).catch(() => undefined)
    if (status?.state === 'PROVISIONED') return node
    if (status?.state === 'ERROR') {
      throw new Error(status.error_code === 'wifi_connect_failed' ? `The speaker couldn't join ${ssid}. Check the password, then try again.`
        : "The speaker couldn't finish setting up. Try again.")
    }
    if (Date.now() > deadline) throw new Error('The speaker went quiet. Check it is plugged in, then try again.')
  }
}
