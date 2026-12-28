import { beforeEach, describe, expect, it, vi } from 'vitest'
import { apiClient } from './client'
import { getConversation, listConversations } from './conversations'

const get = vi.spyOn(apiClient, 'get')
const base = '/api/cc/api/v0/mobile/household/h%201/conversations'

beforeEach(() => {
  vi.clearAllMocks()
  get.mockResolvedValue({ data: { ok: true } })
})

describe('conversations client (cc, loop item 226)', () => {
  it('lists a page, older ones with before=', async () => {
    await listConversations('h 1')
    expect(get).toHaveBeenLastCalledWith(base, { params: {} })
    await listConversations('h 1', 42)
    expect(get).toHaveBeenLastCalledWith(base, { params: { before: 42 } })
  })

  it('reads one conversation', async () => {
    expect(await getConversation('h 1', 'c/1')).toEqual({ ok: true })
    expect(get).toHaveBeenLastCalledWith(`${base}/c%2F1`)
  })
})
