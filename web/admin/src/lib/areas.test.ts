import { describe, expect, it } from 'vitest'
import { clampPoint, kindLabel, needsApproach, newID, toPicture, validateAreas, type Area } from './areas'

const square = (id: string, kind = 'porch'): Area => ({ id, kind, points: [[0.1, 0.1], [0.4, 0.1], [0.4, 0.4], [0.1, 0.4]] })

describe('validateAreas matches the server limits', () => {
  it('accepts no areas and good ones, including a bin', () => {
    expect(validateAreas([])).toBeNull()
    expect(validateAreas([square('porch'), square('bin', 'bin')])).toBeNull()
  })
  it('caps the number of areas at 16', () => {
    expect(validateAreas(Array.from({ length: 16 }, (_, i) => square(`a${i}`)))).toBeNull()
    expect(validateAreas(Array.from({ length: 17 }, (_, i) => square(`a${i}`)))).toMatch(/at most 16 areas/)
  })
  it('needs 3 to 32 points', () => {
    expect(validateAreas([{ id: 'a', kind: 'path', points: [[0, 0], [1, 1]] }])).toMatch(/Path area needs at least 3/)
    const many = Array.from({ length: 33 }, (_, i): [number, number] => [i / 33, 0.5])
    expect(validateAreas([{ id: 'a', kind: 'path', points: many.slice(0, 32) }])).toBeNull()
    expect(validateAreas([{ id: 'a', kind: 'path', points: many }])).toMatch(/at most 32 points/)
  })
  it('rejects bad and repeated ids, unknown kinds and points off the picture', () => {
    expect(validateAreas([square('has space')])).toMatch(/invalid name/)
    expect(validateAreas([square('x'.repeat(41))])).toMatch(/invalid name/)
    expect(validateAreas([square('a'), square('a')])).toMatch(/invalid name/)
    expect(validateAreas([square('a', 'lawn')])).toMatch(/not a kind/)
    expect(validateAreas([{ id: 'a', kind: 'porch', points: [[0, 0], [1.01, 0], [0, 1]] }])).toMatch(/outside the picture/)
    expect(validateAreas([{ id: 'a', kind: 'porch', points: [[0, 0], [NaN, 0], [0, 1]] }])).toMatch(/outside the picture/)
  })
})

it('warns only when there are areas but none people approach on', () => {
  expect(needsApproach([])).toBe(false)
  expect(needsApproach([square('street', 'street'), square('bin', 'bin')])).toBe(true)
  expect(needsApproach([square('street', 'street'), square('path', 'path')])).toBe(false)
})

it('names a new area after its kind, first free number', () => {
  expect(newID('bin', [])).toBe('bin')
  expect(newID('bin', [square('bin', 'bin'), square('bin-2', 'bin')])).toBe('bin-3')
})

it('maps pointer positions onto the picture, clamped to its edges', () => {
  const box = { left: 100, top: 50, width: 400, height: 300 }
  expect(toPicture(300, 200, box)).toEqual([0.5, 0.5])
  expect(toPicture(50, 400, box)).toEqual([0, 1])
  expect(clampPoint(0.123456, -0.2)).toEqual([0.1235, 0])
})

it('labels kinds in plain words', () => {
  expect(['porch', 'path', 'driveway', 'curb', 'street', 'bin'].map(kindLabel)).toEqual(['Porch', 'Path', 'Driveway', 'Curb', 'Street', 'Bin'])
})
