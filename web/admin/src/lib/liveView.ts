import { cameraICEServers, startWebRTC, stopWebRTC } from '@/api/cameras'

/** How long ICE gathering may take before the offer goes with the candidates found so far. */
const GATHER_LIMIT_MS = 5000

/** What the camera's sound allows (the answer's audio direction, camera-webrtc W6): talk (it has a speaker), listen only, or nothing. */
export type CameraAudio = 'talk' | 'listen' | 'none'

export interface LiveView {
  pc: RTCPeerConnection
  audio: CameraAudio
  /** Sends a microphone track to the camera's speaker, or stops sending (null): hold to talk sends nothing while up. */
  talk: (track: MediaStreamTrack | null) => Promise<void>
  /** Ends the view: closes the peer and the server's session. Safe to call more than once. */
  close: () => void
}

/**
 * openLiveView watches a camera over WebRTC (WHEP, docs/cc/camera-webrtc.md D2): a receive-only
 * video peer with a two-way audio m-line (talk-back muted until used), its offer posted once ICE
 * gathering is complete (no trickle), then cc's answer. onStream gets the camera's video and sound. An abort before it resolves ends whatever was started.
 */
export async function openLiveView(hh: string, device: string, onStream: (s: MediaStream) => void, signal: AbortSignal): Promise<LiveView> {
  const pc = new RTCPeerConnection({ iceServers: await cameraICEServers(hh, signal) })
  let session: string | null = null
  let closed = false
  const close = () => {
    if (closed) return
    closed = true
    // The session ends before the peer: a closed peer ends it on the server too, and a DELETE
    // that lost that race would 404. The server also ends a peer that just goes away.
    if (session) void stopWebRTC(session).catch(() => {}).finally(() => pc.close())
    else pc.close()
  }
  try {
    pc.addTransceiver('video', { direction: 'recvonly' })
    const sound = pc.addTransceiver('audio', { direction: 'sendrecv' })
    // Every track goes into one stream: a track the answer gave no stream id arrives alone, and
    // handing that on replaced the video (a black picture with a running clock).
    let stream: MediaStream | undefined
    pc.ontrack = (e) => {
      stream ??= new MediaStream()
      stream.addTrack(e.track)
      onStream(stream)
    }
    await pc.setLocalDescription(await pc.createOffer())
    await gathered(pc, signal)
    const res = await startWebRTC(hh, device, pc.localDescription!.sdp, signal)
    session = res.session
    signal.throwIfAborted()
    await pc.setRemoteDescription({ type: 'answer', sdp: res.answer })
    signal.throwIfAborted()
    const dir = sound.currentDirection
    const audio: CameraAudio = dir === 'sendrecv' ? 'talk' : dir === 'recvonly' ? 'listen' : 'none'
    return { pc, audio, talk: (track) => sound.sender.replaceTrack(track), close }
  } catch (err) {
    close()
    throw err
  }
}

function gathered(pc: RTCPeerConnection, signal: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    if (signal.aborted) return reject(signal.reason)
    if (pc.iceGatheringState === 'complete') return resolve()
    const done = () => {
      clearTimeout(timer)
      pc.removeEventListener('icegatheringstatechange', check)
      signal.removeEventListener('abort', abort)
    }
    const check = () => { if (pc.iceGatheringState === 'complete') { done(); resolve() } }
    const abort = () => { done(); reject(signal.reason) }
    const timer = setTimeout(() => { done(); resolve() }, GATHER_LIMIT_MS)
    pc.addEventListener('icegatheringstatechange', check)
    signal.addEventListener('abort', abort, { once: true })
  })
}
