import { describe, expect, it } from 'vitest'
import { checklist, type ChecklistStep } from './checklist'

const fresh: ChecklistStep[] = [
  { id: 'phone', state: 'todo' },
  { id: 'family', state: 'todo', count: 1 },
  { id: 'inbox', state: 'todo' },
  { id: 'speaker', state: 'todo' },
  { id: 'computer', state: 'todo' },
  { id: 'voice', state: 'locked' },
]

const by = (c: ReturnType<typeof checklist>) => Object.fromEntries(c.items.map((i) => [i.id, i]))

describe('checklist', () => {
  it('words what jarvisd sends, in its order, with the voice item locked on a fresh install', () => {
    const c = checklist({ items: fresh, done: 0, total: 6 })
    expect(c.items.map((i) => i.id)).toEqual(['phone', 'family', 'inbox', 'speaker', 'computer', 'voice'])
    expect([c.done, c.total]).toEqual([0, 6])
    const voice = c.items.at(-1)!
    expect(voice.locked).toBe(true)
    expect(voice.to).toBeUndefined()
    expect(voice.line2).toMatch(/^Opens once a speaker or this computer can hear the room/)
  })

  it('says a done step is done, with the family count, and gives it no button', () => {
    const items = fresh.map((s): ChecklistStep => (s.id === 'family' ? { ...s, state: 'done', count: 3 } : { ...s, state: 'done' }))
    const c = by(checklist({ items, done: 6, total: 6 }))
    expect(c.family.line2).toBe('3 people in your home')
    expect(c.inbox.line2).toBe('Your inbox and calendar are connected')
    for (const i of Object.values(c)) expect(i.cta).toBeUndefined()
  })

  it('names the computer it is waiting for, with no button', () => {
    const items = fresh.map((s): ChecklistStep => (s.id === 'computer' ? { id: 'computer', state: 'waiting', name: 'Study Mac' } : s))
    const c = by(checklist({ items, done: 0, total: 6 }))
    expect(c.computer.waiting).toBe(true)
    expect(c.computer.line2).toBe('Waiting for Study Mac to come online')
    expect(c.computer.cta).toBeUndefined()
  })

  it('gives every open step a way in', () => {
    for (const i of checklist({ items: fresh, done: 0, total: 6 }).items) {
      if (i.locked) expect(i.cta).toBeUndefined()
      else expect(i.cta).toBeTruthy()
    }
  })
})
