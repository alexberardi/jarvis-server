import { describe, expect, it } from 'vitest'
import { describeState, tapAction } from './boards'

const st = (state: Record<string, unknown>) => ({ state, ui_hints: null, error: null })
const dev = (domain: string, supported_actions: null | { button_action: string }[] = null) => ({ domain, supported_actions }) as Parameters<typeof tapAction>[0]

describe('tapAction (Q4)', () => {
  it('toggles lights, switches and fans by their state', () => {
    expect(tapAction(dev('light'), st({ state: 'on' }))).toEqual({ kind: 'control', action: 'turn_off' })
    expect(tapAction(dev('switch'), st({ state: 'off' }))).toEqual({ kind: 'control', action: 'turn_on' })
    expect(tapAction(dev('fan'), undefined)).toEqual({ kind: 'panel' })
  })
  it('never unlocks a lock and opens climate', () => {
    expect(tapAction(dev('lock'), st({ state: 'locked' }))).toEqual({ kind: 'panel' })
    expect(tapAction(dev('lock'), st({ state: 'unlocked' }))).toEqual({ kind: 'panel' })
    expect(tapAction(dev('climate'), st({ state: 'heat' }))).toEqual({ kind: 'panel' })
  })
  it('opens or closes covers, activates scenes and opens cameras', () => {
    expect(tapAction(dev('cover'), st({ state: 'open' }))).toEqual({ kind: 'control', action: 'close_cover' })
    expect(tapAction(dev('cover'), st({ state: 'closed' }))).toEqual({ kind: 'control', action: 'open_cover' })
    expect(tapAction(dev('scene'), undefined)).toEqual({ kind: 'control', action: 'turn_on' })
    expect(tapAction(dev('scene', [{ button_action: 'activate' }]), undefined)).toEqual({ kind: 'control', action: 'activate' })
    expect(tapAction(dev('camera'), undefined)).toEqual({ kind: 'camera' })
  })
})

describe('describeState', () => {
  it('reads light brightness, locks and climate', () => {
    expect(describeState('light', st({ state: 'on', brightness: 61.6 }))).toEqual({ label: 'On · 62%', on: true })
    expect(describeState('lock', st({ is_locked: true }))).toEqual({ label: 'Locked', on: null })
    expect(describeState('climate', st({ mode: 'heat', target_temperature: 20, current_temperature: 19 })).label).toBe('Heat to 20° · 19° now')
    expect(describeState('light', undefined)).toEqual({ label: 'Not responding', on: null })
  })
})
