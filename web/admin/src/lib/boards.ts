import {
  ChartLine, Inbox, BellRing,
  Blinds, DoorOpen, Fan, Heading, Lightbulb, Lock, Music, Puzzle, Radio, Sparkles, Speaker, Thermometer, ToggleRight, Video, Workflow,
  type LucideIcon,
} from 'lucide-react'
import type { BoardTile as Tile, TileType } from '@/api/boards'
import type { Device, DeviceRoom, DeviceState } from '@/api/devices'
import type { Routine } from '@/api/routines'

// What the board tiles (components/boards) share: how a tap acts, how state reads, and how a
// tile is named, drawn and sized.

/** Tiles poll their state this often while the board is on screen and the tab is in front (Q10). */
export const TILE_POLL_MS = 15_000

const TOGGLES = new Set(['light', 'switch', 'fan', 'input_boolean'])

export type TapAction = { kind: 'control'; action: string } | { kind: 'panel' } | { kind: 'camera' }

/**
 * What a click on a device tile does (Q4): the obvious action, else the device's details.
 * A lock never unlocks from a tap, and climate always opens its details.
 */
export function tapAction(device: Pick<Device, 'domain' | 'supported_actions'>, state: DeviceState | undefined): TapAction {
  const raw = typeof state?.state?.state === 'string' ? state.state.state : null
  switch (device.domain) {
    case 'camera':
      return { kind: 'camera' }
    case 'scene':
      return { kind: 'control', action: device.supported_actions?.[0]?.button_action ?? 'turn_on' }
    case 'cover':
      if (raw === 'open' || raw === 'opening') return { kind: 'control', action: 'close_cover' }
      if (raw === 'closed' || raw === 'closing') return { kind: 'control', action: 'open_cover' }
      return { kind: 'panel' }
    default:
      if (TOGGLES.has(device.domain) && (raw === 'on' || raw === 'off')) return { kind: 'control', action: raw === 'on' ? 'turn_off' : 'turn_on' }
      return { kind: 'panel' }
  }
}

/** describeState is a device's state in a few words, and whether it is on (null: no on/off). */
export function describeState(domain: string, state: DeviceState | undefined): { label: string; on: boolean | null } {
  const s = state?.state ?? null
  if (!s) return { label: 'Not responding', on: null }
  const raw = typeof s.state === 'string' ? s.state : null
  switch (domain) {
    case 'light': {
      if (raw !== 'on' && raw !== 'off') return { label: 'Unknown', on: null }
      const b = typeof s.brightness === 'number' ? ` · ${Math.round(s.brightness)}%` : ''
      return { label: raw === 'on' ? `On${b}` : 'Off', on: raw === 'on' }
    }
    case 'switch':
    case 'fan':
    case 'input_boolean':
      if (raw !== 'on' && raw !== 'off') return { label: 'Unknown', on: null }
      return { label: raw === 'on' ? 'On' : 'Off', on: raw === 'on' }
    case 'lock': {
      const locked = typeof s.is_locked === 'boolean' ? s.is_locked : raw === 'locked' ? true : raw === 'unlocked' ? false : null
      return locked === null ? { label: 'Unknown', on: null } : { label: locked ? 'Locked' : 'Unlocked', on: null }
    }
    case 'climate': {
      const mode = typeof s.mode === 'string' ? s.mode : null
      const target = typeof s.target_temperature === 'number' ? s.target_temperature : null
      const current = typeof s.current_temperature === 'number' ? s.current_temperature : null
      const parts = [
        mode && mode !== 'off' && target != null ? `${mode[0].toUpperCase()}${mode.slice(1)} to ${target}°` : mode === 'off' ? 'Off' : null,
        current != null ? `${current}° now` : null,
      ].filter(Boolean)
      return { label: parts.join(' · ') || 'Unknown', on: null }
    }
    default:
      return { label: raw ? `${raw[0].toUpperCase()}${raw.slice(1).replaceAll('_', ' ')}` : 'Unknown', on: null }
  }
}

const DOMAIN_ICONS: Record<string, LucideIcon> = {
  light: Lightbulb, switch: ToggleRight, input_boolean: ToggleRight, fan: Fan, cover: Blinds, lock: Lock,
  climate: Thermometer, camera: Video, scene: Sparkles, media_player: Speaker,
}
export const domainIcon = (domain: string | undefined): LucideIcon => DOMAIN_ICONS[domain ?? ''] ?? Radio

export interface TileContext {
  hh: string
  /** The board is on screen and not being arranged: poll. */
  live: boolean
  devices: Map<string, Device>
  routines: Map<string, Routine>
  rooms: Map<string, DeviceRoom>
  /** False until the lists have loaded: a missing ref then means loading, not Removed. */
  loaded: boolean
  /** The node a routine runs on (the household's primary; cc falls back when null). */
  routineNode: string | null
  openDevice: (d: Device) => void
  /** Package tiles' titles by ref, from the board's tile-data. */
  packageTitles?: Map<string, string>
}

export const stateKey = (hh: string, id: string) => ['devices', hh, id, 'state']

/** The tile's box: its size sets the grid span (the board page's grid). */
export const tileSpan = (t: Tile) =>
  t.size === 'full' ? 'col-span-full' : t.size === 'large' ? 'col-span-2 row-span-2 min-h-51' : t.size === 'wide' ? 'col-span-2' : ''

/** How a tile reads in Arrange mode and in the Add tile list. */
export function tileTitle(tile: Tile, ctx: Pick<TileContext, 'devices' | 'routines' | 'rooms' | 'packageTitles'>): string {
  const own = ownTitle(tile, ctx)
  // A renamed tile (Q22) keeps "Removed" when its item is gone: the name no longer means anything.
  return tile.title && own !== 'Removed' ? tile.title : own
}

/** The tile's name before any rename on the board. */
export function ownTitle(tile: Tile, ctx: Pick<TileContext, 'devices' | 'routines' | 'rooms' | 'packageTitles'>): string {
  switch (tile.type) {
    case 'heading': return tile.text ?? ''
    case 'now_playing': return 'Now playing'
    case 'inbox': return tile.priority === 'high' ? 'Alerts' : 'Inbox'
    case 'doorbell': return ctx.devices.get(tile.ref ?? '')?.name ?? 'Removed'
    case 'package': return ctx.packageTitles?.get(tile.ref ?? '') ?? tile.ref ?? 'Package tile'
    case 'chart': {
      const names = (tile.series ?? []).map((s) => ctx.devices.get(s.device)?.name ?? 'Removed')
      if (names.length === 0) return 'Chart'
      return names.length <= 2 ? names.join(' and ') : `${names[0]} and ${names.length - 1} more`
    }
    case 'routine': return ctx.routines.get(tile.ref ?? '')?.name ?? 'Removed'
    case 'room': return ctx.rooms.get(tile.ref ?? '')?.name ?? 'Removed'
    default: return ctx.devices.get(tile.ref ?? '')?.name ?? 'Removed'
  }
}

export function tileIcon(tile: Tile, ctx: Pick<TileContext, 'devices'>): LucideIcon {
  switch (tile.type) {
    case 'heading': return Heading
    case 'now_playing': return Music
    case 'package': return Puzzle
    case 'chart': return ChartLine
    case 'inbox': return tile.priority === 'high' ? BellRing : Inbox
    case 'doorbell': return BellRing
    case 'routine': return Workflow
    case 'room': return DoorOpen
    default: return domainIcon(ctx.devices.get(tile.ref ?? '')?.domain)
  }
}

/** The items a tile of this type can point at, with a line under each. */
export function itemsFor(type: TileType, ctx: Pick<TileContext, 'devices' | 'routines' | 'rooms'>): { id: string; name: string; sub: string; domain?: string }[] {
  const devices = [...ctx.devices.values()]
  switch (type) {
    case 'routine': return [...ctx.routines.values()].map((r) => ({ id: r.id, name: r.name, sub: 'Routine' }))
    case 'room': return [...ctx.rooms.values()].map((r) => ({ id: r.id, name: r.name, sub: 'Room' }))
    case 'scene': return devices.filter((d) => d.domain === 'scene').map((d) => ({ id: d.id, name: d.name, sub: d.room_name || 'Scene', domain: d.domain }))
    case 'camera': case 'doorbell': return devices.filter((d) => d.domain === 'camera').map((d) => ({ id: d.id, name: d.name, sub: d.room_name || 'Camera', domain: d.domain }))
    case 'device': return devices.filter((d) => d.domain !== 'scene' && d.domain !== 'camera').map((d) => ({ id: d.id, name: d.name, sub: [d.room_name, d.domain.replaceAll('_', ' ')].filter(Boolean).join(' · '), domain: d.domain }))
    default: return []
  }
}
