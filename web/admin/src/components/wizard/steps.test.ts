import { beforeEach, describe, expect, it } from 'vitest'
import { STEPS, STEP_STORAGE_KEY, initialStep, isResumable, saveStep, serverStep } from './steps'

beforeEach(() => sessionStorage.clear())

describe('first-run steps (S4)', () => {
  it('is six steps, What Jarvis can do then the agent before Say hi', () => {
    expect(STEPS).toEqual(['you', 'brain', 'home', 'can', 'agent', 'hi'])
  })

  it('opens at You before the first account exists, and nowhere once one does', () => {
    expect(initialStep(true, false)).toBe('you')
    expect(initialStep(false, false)).toBeNull()
  })

  it('resumes a signed-in tab where it was, never before the brain', () => {
    saveStep('home')
    expect(initialStep(false, true)).toBe('home')
    saveStep('you')
    expect(initialStep(false, true)).toBe('brain')
    // A tab left on the twelve-step wizard: its id is unknown, so the install decides.
    sessionStorage.setItem(STEP_STORAGE_KEY, 'privacy')
    expect(initialStep(false, true)).toBe('server')
    sessionStorage.clear()
    expect(initialStep(true, true)).toBe('brain')
  })

  it('reads the server step, ignoring the old ids', () => {
    expect(serverStep('hi')).toBe('hi')
    expect(serverStep('can')).toBe('can')
    expect(serverStep('agent')).toBe('agent')
    expect(serverStep('you')).toBeNull()
    expect(serverStep('hardware')).toBeNull()
    expect(serverStep('')).toBeNull()
  })

  it('records the brain step on, not You', () => {
    expect(isResumable('you')).toBe(false)
    expect(isResumable('brain')).toBe(true)
    expect(isResumable(null)).toBe(false)
  })
})
