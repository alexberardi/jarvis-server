import { beforeEach, expect, it, vi } from 'vitest'
import { apiClient } from '@/api/client'
import { openLiveView } from './liveView'

vi.mock('@/api/client', () => ({ apiClient: { post: vi.fn(), delete: vi.fn() } }))

/** A fake peer: gathering completes when the test says so. */
class FakePC extends EventTarget {
  static last: FakePC
  iceGatheringState: RTCIceGatheringState = 'new'
  localDescription: { sdp: string } | null = null
  remote: unknown
  transceivers: unknown[] = []
  closed = false
  ontrack: ((e: { streams: unknown[]; track: unknown }) => void) | null = null
  constructor() { super(); FakePC.last = this }
  addTransceiver(kind: string, init: unknown) { this.transceivers.push([kind, init]) }
  async createOffer() { return { type: 'offer', sdp: 'offer-no-candidates' } }
  async setLocalDescription() { this.localDescription = { sdp: 'offer-no-candidates' } }
  async setRemoteDescription(d: unknown) { this.remote = d }
  close() { this.closed = true }
  gather() { this.localDescription = { sdp: 'offer-with-candidates' }; this.iceGatheringState = 'complete'; this.dispatchEvent(new Event('icegatheringstatechange')) }
}
vi.stubGlobal('RTCPeerConnection', FakePC)

const answered = { status: 201, data: 'answer-sdp', headers: { location: '/api/v0/cameras/webrtc/s1' } }
const tick = () => new Promise((r) => setTimeout(r, 0))
beforeEach(() => vi.clearAllMocks())

it('posts a recvonly offer once ICE gathering is complete, and applies the answer', async () => {
  vi.mocked(apiClient.post).mockResolvedValue(answered)
  vi.mocked(apiClient.delete).mockResolvedValue({})
  const opening = openLiveView('hh/1', 'cam', () => {}, new AbortController().signal)
  await tick()
  expect(apiClient.post).not.toHaveBeenCalled() // no trickle: waits for every candidate
  FakePC.last.gather()
  const view = await opening
  expect(FakePC.last.transceivers).toEqual([['video', { direction: 'recvonly' }]])
  expect(apiClient.post).toHaveBeenCalledWith('/api/cc/api/v0/households/hh%2F1/cameras/cam/webrtc', 'offer-with-candidates',
    expect.objectContaining({ headers: { 'Content-Type': 'application/sdp' } }))
  expect(FakePC.last.remote).toEqual({ type: 'answer', sdp: 'answer-sdp' })

  view.close()
  view.close()
  expect(FakePC.last.closed).toBe(false) // not before the server has ended the session
  await tick()
  expect(FakePC.last.closed).toBe(true)
  // cc's Location is cc-relative; the browser ends it through the admin's /api/cc.
  expect(apiClient.delete).toHaveBeenCalledTimes(1)
  expect(apiClient.delete).toHaveBeenCalledWith('/api/cc/api/v0/cameras/webrtc/s1')
})

it('ends the session when the view is left before the answer is applied', async () => {
  const controller = new AbortController()
  vi.mocked(apiClient.post).mockImplementation(async () => { controller.abort(); return answered })
  vi.mocked(apiClient.delete).mockResolvedValue({})
  const opening = openLiveView('hh', 'cam', () => {}, controller.signal)
  await tick()
  FakePC.last.gather()
  await expect(opening).rejects.toBeDefined()
  await tick()
  expect(FakePC.last.closed).toBe(true)
  expect(apiClient.delete).toHaveBeenCalledWith('/api/cc/api/v0/cameras/webrtc/s1')
})

it('closes the peer and reports the error when the server refuses', async () => {
  vi.mocked(apiClient.post).mockRejectedValue(new Error('Camera not found'))
  const opening = openLiveView('hh', 'cam', () => {}, new AbortController().signal)
  await tick()
  FakePC.last.gather()
  await expect(opening).rejects.toThrow('Camera not found')
  expect(FakePC.last.closed).toBe(true)
  expect(apiClient.delete).not.toHaveBeenCalled()
})

it('refuses an answer without a session to end', async () => {
  vi.mocked(apiClient.post).mockResolvedValue({ ...answered, headers: {} })
  const opening = openLiveView('hh', 'cam', () => {}, new AbortController().signal)
  await tick()
  FakePC.last.gather()
  await expect(opening).rejects.toThrow('did not return a live view session')
  expect(FakePC.last.closed).toBe(true)
})
