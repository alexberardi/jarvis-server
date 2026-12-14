import { describe, expect, it } from 'vitest'
import { CompletionContext, type CompletionResult } from '@codemirror/autocomplete'
import { json } from '@codemirror/lang-json'
import { ensureSyntaxTree, syntaxTree } from '@codemirror/language'
import { EditorState } from '@codemirror/state'
import type { Device, DeviceRoom } from '@/api/devices'
import type { Routine } from '@/api/routines'
import { boardCompletions, rangeAt, valuePath } from './boardJson'

const text = `{
  "name": "Bedtime",
  "tiles": [
    {"heading": "Bedroom"},
    {"device": "Lamp", "room": "Bedroom"},
    {"camera": "Nursery", "size": "large"}
  ]
}`

function state(doc: string) {
  const s = EditorState.create({ doc, extensions: [json()] })
  ensureSyntaxTree(s, s.doc.length, 5000)
  return s
}

const dev = (id: string, name: string, domain: string, room_name: string | null) => ({ id, name, domain, room_name }) as Device
const catalog = () => ({
  devices: new Map([dev('d1', 'Lamp', 'light', 'Bedroom'), dev('d2', 'Lamp', 'light', 'Office'), dev('c1', 'Nursery', 'camera', null)].map((d) => [d.id, d])),
  routines: new Map([['r1', { id: 'r1', name: 'Good night' } as Routine]]),
  rooms: new Map([['rm', { id: 'rm', name: 'Bedroom' } as DeviceRoom]]),
})

function complete(doc: string, marker = '|') {
  const pos = doc.indexOf(marker)
  const s = state(doc.replace(marker, ''))
  return boardCompletions(catalog)(new CompletionContext(s, pos, true)) as CompletionResult | null
}

describe('board JSON paths', () => {
  it('finds the text a server path points at', () => {
    const s = state(text)
    const at = (p: (string | number)[]) => { const r = rangeAt(s, p); return r && s.sliceDoc(r.from, r.to) }
    expect(at(['tiles', 1, 'device'])).toBe('"device": "Lamp"')
    expect(at(['tiles', 2, 'size'])).toBe('"size": "large"')
    expect(at(['tiles', 0])).toBe('{"heading": "Bedroom"}')
    expect(at(['name'])).toBe('"name": "Bedtime"')
    expect(at(['tiles', 9, 'device'])).toBeNull()
    expect(at(['colour'])).toBeNull()
  })

  it('names the path of a value', () => {
    const s = state(text)
    const node = syntaxTree(s).resolveInner(text.indexOf('"Nursery"') + 2, 1)
    expect(valuePath(s, node)).toEqual(['tiles', 2, 'camera'])
  })
})

describe('board JSON completion', () => {
  it('offers the household’s names, with the room beside each', () => {
    const r = complete('{"tiles": [{"device": "La|"}]}')
    expect(r?.options.map((o) => [o.label, o.detail])).toEqual([['Lamp', 'Bedroom · light'], ['Lamp', 'Office · light'], ['Nursery', 'camera']])
    expect(complete('{"tiles": [{"camera": "|"}]}')?.options.map((o) => o.label)).toEqual(['Nursery'])
    expect(complete('{"tiles": [{"routine": "|"}]}')?.options.map((o) => o.label)).toEqual(['Good night'])
  })

  it('offers the sizes a tile’s type allows, and the keys that fit where you are', () => {
    expect(complete('{"tiles": [{"camera": "Nursery", "size": "|"}]}')?.options.map((o) => o.label)).toEqual(['wide', 'large'])
    expect(complete('{"visibility": "|"}')?.options.map((o) => o.label)).toEqual(['private', 'household'])
    expect(complete('{"tiles": [{"|": 1}]}')?.options.map((o) => o.label)).toContain('device')
    expect(complete('{"|": 1}')?.options.map((o) => o.label)).toEqual(['name', 'visibility', 'tiles'])
    expect(complete('{"tiles": [|]}')).toBeNull()
  })
})
