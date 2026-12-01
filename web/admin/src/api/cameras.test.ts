import { expect, it, vi } from 'vitest'
import { apiClient } from './client'
import { startWebRTC } from './cameras'

vi.mock('./client', () => ({ apiClient: { post: vi.fn() } }))

it('keeps the SDP answer as text and reads an error as JSON', async () => {
  vi.mocked(apiClient.post).mockResolvedValue({ data: 'v=0', headers: { location: '/api/v0/cameras/webrtc/s1' } })
  expect(await startWebRTC('h', 'c', 'offer')).toEqual({ answer: 'v=0', session: '/api/cc/api/v0/cameras/webrtc/s1' })
  const transform = vi.mocked(apiClient.post).mock.calls[0][2]!.transformResponse as (d: string, h: Record<string, string>) => unknown
  expect(transform('v=0\r\n', { 'content-type': 'application/sdp' })).toBe('v=0\r\n')
  expect(transform('{"detail":"Camera not found"}', { 'content-type': 'application/json' })).toEqual({ detail: 'Camera not found' })
})
