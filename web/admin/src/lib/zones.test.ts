import { describe, expect, it } from 'vitest'
import { townOf, zoneNow } from './zones'

describe('zones', () => {
  it('guesses the town from the zone', () => {
    expect(townOf('America/New_York')).toBe('New York')
    expect(townOf('America/Indiana/Indianapolis')).toBe('Indianapolis')
    expect(townOf('UTC')).toBe('')
    expect(townOf('Etc/GMT+5')).toBe('')
  })

  it('says the zone with its clock', () => {
    expect(zoneNow('America/New_York', new Date('2026-12-24T15:04:00Z'))).toBe("Eastern Standard Time (it's 10:04 AM)")
    expect(zoneNow('Not/AZone')).toBe('Not / AZone')
  })
})
