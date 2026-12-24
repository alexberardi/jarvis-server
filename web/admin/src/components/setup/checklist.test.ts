import { describe, expect, it } from 'vitest'
import { checklist } from './checklist'

const ids = (c: ReturnType<typeof checklist>) => c.items.map((i) => i.id)

describe('checklist', () => {
  it('lists what left the first run, with the voice item locked and last on a fresh install', () => {
    const c = checklist({ nodeKinds: [], members: 1 })
    expect(ids(c)).toEqual(['phone', 'family', 'inbox', 'speaker', 'computer', 'voice'])
    expect(c.done).toBe(0)
    expect(c.total).toBe(6)
    const voice = c.items.at(-1)!
    expect(voice.locked).toBe(true)
    expect(voice.to).toBeUndefined()
    expect(voice.line2).toMatch(/^Opens once a speaker or this computer can hear the room/)
  })

  it('ticks a speaker, a computer and the family from what exists, and opens the voice item', () => {
    const c = checklist({ nodeKinds: [null, 'desktop'], members: 3 })
    const by = Object.fromEntries(c.items.map((i) => [i.id, i]))
    expect(by.speaker.done).toBe(true)
    expect(by.computer.done).toBe(true)
    expect(by.family.done).toBe(true)
    expect(by.family.line2).toBe('3 people in your home')
    expect(by.voice.locked).toBe(false)
    expect(by.voice.to).toBeDefined()
    expect(c.done).toBe(3)
    expect(ids(c).at(-1)).toBe('voice')
  })

  it('counts a desktop agent as a computer, not a speaker, and unlocks voice with it alone', () => {
    const c = checklist({ nodeKinds: ['desktop'], members: 1 })
    const by = Object.fromEntries(c.items.map((i) => [i.id, i]))
    expect(by.speaker.done).toBe(false)
    expect(by.computer.done).toBe(true)
    expect(by.voice.locked).toBe(false)
    expect(c.done).toBe(1)
  })

  it('gives every open item a way in and done items none', () => {
    const c = checklist({ nodeKinds: [null], members: 2 })
    for (const i of c.items) {
      if (i.done || i.locked) expect(i.cta).toBeUndefined()
      else expect(i.cta).toBeTruthy()
    }
  })
})
