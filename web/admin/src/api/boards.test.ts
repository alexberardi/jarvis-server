import { describe, expect, it } from 'vitest'
import { isStarred, moveTile, nextSize, withStar, type Board, type BoardTile } from './boards'

describe('board helpers', () => {
  it('moves a tile into the target place in either direction', () => {
    expect(moveTile(['a', 'b', 'c', 'd'], 0, 2)).toEqual(['b', 'c', 'a', 'd'])
    expect(moveTile(['a', 'b', 'c', 'd'], 3, 1)).toEqual(['a', 'd', 'b', 'c'])
    const same = ['a', 'b']
    expect(moveTile(same, 1, 1)).toBe(same)
    expect(moveTile(same, 0, 5)).toBe(same)
  })

  it('cycles a tile through the sizes its type allows', () => {
    expect(nextSize({ type: 'device', size: 'small' })).toBe('wide')
    expect(nextSize({ type: 'device', size: 'wide' })).toBe('small')
    expect(nextSize({ type: 'camera', size: 'wide' })).toBe('large')
    expect(nextSize({ type: 'now_playing', size: 'wide' })).toBe('wide')
    // A package tile's sizes depend on its shape, which the web doesn't know yet: it keeps its size.
    expect(nextSize({ type: 'package', size: 'small', ref: 'weather.now' })).toBe('small')
  })

  it('stars by appending a small tile and un-stars by removing it', () => {
    const tiles: BoardTile[] = [{ type: 'routine', size: 'small', ref: 'r1' }]
    const on = withStar(tiles, 'device', 'd1', true)
    expect(on).toEqual([...tiles, { type: 'device', size: 'small', ref: 'd1' }])
    expect(withStar(on, 'device', 'd1', true)).toEqual(on) // no duplicate
    expect(withStar(on, 'device', 'd1', false)).toEqual(tiles)
    const fav = { tiles: on } as Board
    expect(isStarred(fav, 'device', 'd1')).toBe(true)
    expect(isStarred(fav, 'scene', 'd1')).toBe(false)
    expect(isStarred(undefined, 'device', 'd1')).toBe(false)
  })
})
