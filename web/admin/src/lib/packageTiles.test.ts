import { describe, expect, it } from 'vitest'
import { CloudRain, Puzzle, Sun, WashingMachine } from 'lucide-react'
import { commandLabel, countdownText, packageIcon, packageSize } from './packageTiles'

describe('package tiles', () => {
  it('maps MaterialCommunityIcons names to lucide, by prefix', () => {
    expect(packageIcon('weather-sunny')).toBe(Sun)
    expect(packageIcon('weather-rainy')).toBe(CloudRain)
    expect(packageIcon('tumble-dryer')).toBe(WashingMachine)
    expect(packageIcon('cartography')).toBe(Puzzle) // a prefix only at a word break
    expect(packageIcon(undefined)).toBe(Puzzle)
  })

  it('names a command as people read it', () => {
    expect(commandLabel('get_weather')).toBe('Get weather')
    expect(commandLabel('shopping-list')).toBe('Shopping list')
  })

  it('counts down to an end time, then stops', () => {
    const now = Date.parse('2026-12-14T12:00:00Z')
    expect(countdownText('2026-12-14T12:11:30Z', now)).toBe('12 min left')
    expect(countdownText('2026-12-14T13:30:00Z', now)).toBe('1 h 30 min left')
    expect(countdownText('2026-12-14T14:00:00Z', now)).toBe('2 h left')
    expect(countdownText('2026-12-14T12:00:00Z', now)).toBeNull()
    expect(countdownText('soon', now)).toBeNull()
  })

  it("renders a size the tile's shape no longer allows at the shape's default (P8)", () => {
    const tile = { type: 'package' as const, size: 'large' as const, ref: 'w.f' }
    const entry = { index: 0, ref: 'w.f', state: 'ready' as const, command: 'w', sizes: ['small' as const, 'wide' as const] }
    expect(packageSize(tile, entry)).toBe('small')
    expect(packageSize({ ...tile, size: 'wide' }, entry)).toBe('wide')
    expect(packageSize(tile, undefined)).toBe('large')
  })
})
