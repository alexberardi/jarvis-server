import { beforeEach, expect, it, vi } from 'vitest'
import { apiClient } from '@/api/client'
import { openLiveView } from './liveView'

vi.mock('@/api/client', () => ({ apiClient: { get: vi.fn(), post: vi.fn(), delete: vi.fn() } }))

/** A fake peer: gathering completes when the test says so. */
class FakePC extends EventTarget {
  static last: FakePC
  iceGatheringState: RTCIceGatheringState = 'new'
  localDescription: { sdp: string } | null = null
  remote: unknown
  transceivers: unknown[] = []
  closed = false
  ontrack: ((e: { streams: unknown[]; track: unknown }) => void) | null = null
  config?: RTCConfiguration
  constructor(config?: RTCConfiguration) { super(); this.config = config; FakePC.last = this }
  /** The audio direction the answer settles on (null: the answer has no audio). */
  static answeredAudio: RTCRtpTransceiverDirection | null = 'sendrecv'
  sent: unknown[] = []
  audio = { currentDirection: null as RTCRtpTransceiverDirection | null, sender: { replaceTrack: async (t: unknown) => { this.sent.push(t) } } }
  addTransceiver(kind: string, init: unknown) {
    this.transceivers.push([kind, init])
    return this.audio
  }
  async createOffer() { return { type: 'offer', sdp: 'offer-no-candidates' } }
  async setLocalDescription() { this.localDescription = { sdp: 'offer-no-candidates' } }
  async setRemoteDescription(d: unknown) { this.remote = d; this.audio.currentDirection = FakePC.answeredAudio }
  close() { this.closed = true }
  gather() { this.localDescription = { sdp: 'offer-with-candidates' }; this.iceGatheringState = 'complete'; this.dispatchEvent(new Event('icegatheringstatechange')) }
}
vi.stubGlobal('RTCPeerConnection', FakePC)

const answered = { status: 201, data: 'answer-sdp', headers: { location: '/api/v0/cameras/webrtc/s1' } }
const tick = () => new Promise((r) => setTimeout(r, 0))
beforeEach(() => {
  vi.clearAllMocks()
  FakePC.answeredAudio = 'sendrecv'
  vi.mocked(apiClient.get).mockResolvedValue({ data: { ice_servers: [] } })
})

it("gives the peer the household's TURN server, and opens without one when the server can't say", async () => {
  const turn = { urls: ['turn:turn.example.com:3478'], username: '1767225600:user2', credential: 'c' }
  vi.mocked(apiClient.get).mockResolvedValueOnce({ data: { ice_servers: [turn] } })
  vi.mocked(apiClient.post).mockResolvedValue(answered)
  let opening = openLiveView('hh/1', 'cam', () => {}, new AbortController().signal)
  await tick()
  expect(apiClient.get).toHaveBeenCalledWith('/api/cc/api/v0/households/hh%2F1/cameras/ice-servers', expect.anything())
  expect(FakePC.last.config).toEqual({ iceServers: [turn] })
  FakePC.last.gather()
  await opening

  vi.mocked(apiClient.get).mockRejectedValueOnce(new Error('Request failed with status code 404'))
  opening = openLiveView('hh', 'cam', () => {}, new AbortController().signal)
  await tick()
  expect(FakePC.last.config).toEqual({ iceServers: [] })
  FakePC.last.gather()
  await opening
})

it('posts a video-recvonly, audio-sendrecv offer once ICE gathering is complete, and applies the answer', async () => {
  vi.mocked(apiClient.post).mockResolvedValue(answered)
  vi.mocked(apiClient.delete).mockResolvedValue({})
  const opening = openLiveView('hh/1', 'cam', () => {}, new AbortController().signal)
  await tick()
  expect(apiClient.post).not.toHaveBeenCalled() // no trickle: waits for every candidate
  FakePC.last.gather()
  const view = await opening
  expect(FakePC.last.transceivers).toEqual([['video', { direction: 'recvonly' }], ['audio', { direction: 'sendrecv' }]])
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

it.each([
  ['sendrecv', 'talk'],
  ['recvonly', 'listen'], // cc answered sendonly: the camera has no speaker
  ['inactive', 'none'],
  [null, 'none'],
] as const)('an answered audio direction of %s means %s', async (dir, audio) => {
  FakePC.answeredAudio = dir
  vi.mocked(apiClient.post).mockResolvedValue(answered)
  const opening = openLiveView('hh', 'cam', () => {}, new AbortController().signal)
  await tick()
  FakePC.last.gather()
  expect((await opening).audio).toBe(audio)
})

it('talks by putting the microphone on the audio sender, and stops with null', async () => {
  vi.mocked(apiClient.post).mockResolvedValue(answered)
  const opening = openLiveView('hh', 'cam', () => {}, new AbortController().signal)
  await tick()
  FakePC.last.gather()
  const view = await opening
  const mic = { kind: 'audio' }
  await view.talk(mic as unknown as MediaStreamTrack)
  await view.talk(null)
  expect(FakePC.last.sent).toEqual([mic, null])
})

it('keeps the video and the sound in one stream, whatever stream ids the answer gave', async () => {
  class FakeStream { tracks: unknown[] = []; addTrack(t: unknown) { this.tracks.push(t) } }
  vi.stubGlobal('MediaStream', FakeStream)
  vi.mocked(apiClient.post).mockResolvedValue(answered)
  const got: unknown[] = []
  const opening = openLiveView('hh', 'cam', (s) => got.push(s), new AbortController().signal)
  await tick()
  FakePC.last.gather()
  await opening
  const video = { kind: 'video' }, sound = { kind: 'audio' }
  FakePC.last.ontrack!({ streams: [{ id: 'jarvis-camera' }], track: video })
  FakePC.last.ontrack!({ streams: [], track: sound }) // no a=msid for the audio
  expect(got).toHaveLength(2)
  expect(got[1]).toBe(got[0])
  expect((got[0] as FakeStream).tracks).toEqual([video, sound])
  vi.unstubAllGlobals()
  vi.stubGlobal('RTCPeerConnection', FakePC)
})
