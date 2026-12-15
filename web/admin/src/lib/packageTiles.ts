import {
  AlarmClock, Bell, Calendar, Car, Check, Clock, Cloud, CloudFog, CloudLightning, CloudRain, CloudSnow, CloudSun, Droplet, Home, Lightbulb,
  ListChecks, Mail, Moon, Music, Package, Printer, Puzzle, ShoppingCart, Sun, Thermometer, Timer, Truck, Utensils, WashingMachine,
  Wind, Zap, type LucideIcon,
} from 'lucide-react'
import type { BoardTile, PackageTileEntry, TileSize } from '@/api/boards'

/**
 * Package tiles (docs/PACKAGE-TILES.md): packages name icons from MaterialCommunityIcons, as the
 * phone renders them; the web draws lucide, so the common names map to their nearest lucide icon.
 * shortcut: a prefix table, not every MDI name; an unknown name falls back to the puzzle piece.
 */
const ICONS: [string, LucideIcon][] = [
  ['weather-sunny', Sun], ['weather-partly', CloudSun], ['weather-night', Moon], ['weather-rainy', CloudRain],
  ['weather-pouring', CloudRain], ['weather-snowy', CloudSnow], ['weather-lightning', CloudLightning], ['weather-fog', CloudFog],
  ['weather-windy', Wind], ['weather', Cloud], ['thermometer', Thermometer], ['calendar', Calendar], ['cart', ShoppingCart],
  ['basket', ShoppingCart], ['shopping', ShoppingCart], ['package', Package], ['truck', Truck], ['email', Mail], ['mail', Mail],
  ['washing-machine', WashingMachine], ['tumble-dryer', WashingMachine], ['printer', Printer], ['timer', Timer], ['alarm', AlarmClock], ['clock', Clock],
  ['bell', Bell], ['check', Check], ['format-list', ListChecks], ['clipboard-list', ListChecks], ['home', Home], ['flash', Zap],
  ['lightning', Zap], ['water', Droplet], ['music', Music], ['lightbulb', Lightbulb], ['car', Car], ['food', Utensils],
  ['silverware', Utensils],
]

export function packageIcon(name: string | undefined): LucideIcon {
  if (!name) return Puzzle
  return ICONS.find(([prefix]) => name === prefix || name.startsWith(`${prefix}-`))?.[1] ?? Puzzle
}

/** A command's name as people read it: "get_weather" is "Get weather". */
export function commandLabel(command: string): string {
  const s = command.replaceAll(/[_-]+/g, ' ').trim()
  return s ? s[0].toUpperCase() + s.slice(1) : 'This package'
}

/** A countdown's text ("12 min left"); null once it has reached zero. */
export function countdownText(endsAt: string, now: number): string | null {
  const ms = Date.parse(endsAt) - now
  if (Number.isNaN(ms) || ms <= 0) return null
  const min = Math.ceil(ms / 60_000)
  if (min < 60) return `${min} min left`
  const h = Math.floor(min / 60)
  return min % 60 ? `${h} h ${min % 60} min left` : `${h} h left`
}

/** The size a package tile renders at: its stored size, or its shape's default when the shape no
 * longer allows it (P8; the stored board is left alone, so a downgrade puts it back). */
export function packageSize(tile: BoardTile, entry: PackageTileEntry | undefined): TileSize {
  const sizes = entry?.sizes
  return sizes?.length && !sizes.includes(tile.size) ? sizes[0] : tile.size
}

export const tileDataKey = (hh: string, boardId: string) => ['boards', hh, boardId, 'tile-data']
