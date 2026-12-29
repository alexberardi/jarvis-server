import { describe, expect, it } from 'vitest'
import { usesSignIn } from './addonSetup'
import type { AddonSetupOk } from '@/api/addonSetup'

const setup = {
  sign_ins: [
    { provider: 'microsoft', setting: { key: 'CALENDAR_TYPE', value: 'microsoft' } },
    { provider: 'google', setting: { key: 'CALENDAR_TYPE', value: 'google' } },
  ],
  fields: [{ key: 'CALENDAR_TYPE', value: '' }],
} as unknown as AddonSetupOk

describe('usesSignIn', () => {
  it('counts an unset choice as using the only sign-in (staging 12-29: "not used by Calendar")', () => {
    expect(usesSignIn(setup, 'google', {}, ['google'])).toBe(true)
    expect(usesSignIn(setup, 'microsoft', {}, ['google'])).toBe(false)
  })
  it('uses none when two sign-ins could apply, or none is signed in', () => {
    expect(usesSignIn(setup, 'google', {}, ['google', 'microsoft'])).toBe(false)
    expect(usesSignIn(setup, 'google', {}, [])).toBe(false)
  })
  it('follows an explicit choice', () => {
    expect(usesSignIn(setup, 'google', { CALENDAR_TYPE: 'icloud' }, ['google'])).toBe(false)
    expect(usesSignIn(setup, 'microsoft', { CALENDAR_TYPE: 'microsoft' }, ['google'])).toBe(true)
  })
})
