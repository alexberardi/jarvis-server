import { describe, expect, it } from 'vitest'
import type { ServiceSettingsResult } from '@/types/settings'
import { DEFAULT_RELAY_URL, PRIVACY_TOGGLES, firstRunPrivacy, privacyChanges, readPrivacy, relayChange, SIGNIN_RELAY } from './privacy'

describe('relayChange', () => {
  it('turns push on with the project relay', () => {
    expect(relayChange('', true)).toEqual({ service: 'notifications', key: 'relay.url', value: DEFAULT_RELAY_URL })
  })
  it('keeps a configured relay when already on', () => {
    expect(relayChange('https://relay.example.lan', true)).toBeNull()
  })
  it('clears the relay when turned off', () => {
    expect(relayChange('https://relay.example.lan', false)).toEqual({ service: 'notifications', key: 'relay.url', value: '' })
  })
  it('writes nothing when off stays off', () => {
    expect(relayChange('', false)).toBeNull()
  })
})

describe('relayChange for Google and Microsoft sign-in', () => {
  it('turns sign-in on with the project relay', () => {
    expect(relayChange('', true, SIGNIN_RELAY)).toEqual({ service: 'cc', key: 'oauth.relay_url', value: DEFAULT_RELAY_URL })
  })
  it('keeps a configured relay when already on', () => {
    expect(relayChange('https://relay.example.lan', true, SIGNIN_RELAY)).toBeNull()
  })
  it('clears the relay when turned off', () => {
    expect(relayChange('https://relay.example.lan', false, SIGNIN_RELAY)).toEqual({ service: 'cc', key: 'oauth.relay_url', value: '' })
  })
  it('writes nothing when off stays off', () => {
    expect(relayChange('', false, SIGNIN_RELAY)).toBeNull()
  })
})

describe('Pantry privacy toggle', () => {
  const ccSettings = (value: unknown): ServiceSettingsResult[] =>
    [{ service_name: 'cc', success: true, error: null, latency_ms: 1, settings: [{ key: 'pantry.enabled', value }] }] as unknown as ServiceSettingsResult[]

  it('is an off-box cc toggle', () => {
    const t = PRIVACY_TOGGLES.find((x) => x.key === 'pantry.enabled')
    expect(t).toMatchObject({ service: 'cc', title: 'Add-on store (Pantry)', offBox: true, firstRunOn: true })
    expect(t?.what).toMatch(/Pantry/)
    expect(t?.what).toMatch(/IP address/)
  })

  it('reads the current value and writes only a change', () => {
    const current = readPrivacy(ccSettings(false))
    expect(current['cc/pantry.enabled']).toBe(false)
    expect(privacyChanges(current, { ...current })).toEqual([])
    expect(privacyChanges(current, { ...current, 'cc/pantry.enabled': true })).toEqual([
      { service: 'cc', key: 'pantry.enabled', value: true },
    ])
    expect(readPrivacy(ccSettings('true'))['cc/pantry.enabled']).toBe(true)
  })

  it('is left out when this jarvisd does not define it', () => {
    expect('cc/pantry.enabled' in readPrivacy([])).toBe(false)
  })
})

describe('first run (What Jarvis can do)', () => {
  const row = (key: string, value: unknown, from_db: boolean) => ({ key, value, from_db })
  const svc = (service_name: string, settings: object[]) => ({ service_name, success: true, error: null, latency_ms: 1, settings })

  it('starts web search and the reader proxy off, everything else on', () => {
    const on = Object.fromEntries(PRIVACY_TOGGLES.map((t) => [t.key, t.firstRunOn]))
    expect(on).toEqual({
      'web_search.enabled': false,
      'web_scraping.allow_external': false,
      'updates.enabled': true,
      'pantry.enabled': true,
      'memory.enabled': true,
      'memory.extraction_enabled': true,
      'ambient_context.enabled': true,
      'voice.recognition_enabled': true,
    })
  })

  it('gives every switch a plain line with no web addresses', () => {
    for (const t of PRIVACY_TOGGLES) expect(t.plain).toMatch(/^[^/]+\.$/)
  })

  it('keeps a stored value and starts the rest at the first-run default', () => {
    const services = [
      svc('cc', [row('pantry.enabled', false, false), row('web_search.enabled', true, true), row('memory.enabled', false, true)]),
    ] as unknown as ServiceSettingsResult[]
    expect(firstRunPrivacy(services)).toEqual({ 'cc/pantry.enabled': true, 'cc/web_search.enabled': true, 'cc/memory.enabled': false })
  })
})
