import { apiClient } from './client'
import type { Area } from '@/lib/areas'

const CC = '/api/cc/api/v0'

export interface Camera {
  device_id: string
  name: string
  room_name: string | null
  is_streaming: boolean
}

export async function listCameras(hh: string, signal?: AbortSignal): Promise<Camera[]> {
  return (await apiClient.get(`${CC}/households/${encodeURIComponent(hh)}/cameras`, { signal })).data
}

/**
 * startWebRTC sends a WHEP offer (docs/cc/camera-webrtc.md D2) and returns the answer and the
 * session's path under the admin's /api/cc, for stopWebRTC. cc's Location is cc-relative.
 */
export async function startWebRTC(hh: string, device: string, offer: string, signal?: AbortSignal): Promise<{ answer: string; session: string }> {
  const res = await apiClient.post<string>(`${CC}/households/${encodeURIComponent(hh)}/cameras/${encodeURIComponent(device)}/webrtc`, offer, {
    headers: { 'Content-Type': 'application/sdp' },
    responseType: 'text',
    // The answer is SDP text; an error is cc's JSON {detail}, which errorMessage reads.
    transformResponse: (d: string, h) => (String(h?.['content-type'] ?? '').includes('json') ? JSON.parse(d) : d),
    signal,
    timeout: 30000, // a package camera asks its node for the stream first
  })
  const location = String(res.headers.location ?? '')
  if (!location.startsWith('/api/v0/cameras/webrtc/')) throw new Error('The server did not return a live view session.')
  return { answer: res.data, session: `/api/cc${location}` }
}

/**
 * cameraICEServers is the household's TURN server for the browser's own peer, with a login of its
 * own (camera-webrtc W8): without it, away from home, the TURN server drops the browser's packets.
 * None when the household has none, or the server can't say (on the LAN the view still works).
 */
export async function cameraICEServers(hh: string, signal?: AbortSignal): Promise<RTCIceServer[]> {
  try {
    const res = await apiClient.get<{ ice_servers?: RTCIceServer[] }>(`${CC}/households/${encodeURIComponent(hh)}/cameras/ice-servers`, { signal })
    return res.data.ice_servers ?? []
  } catch (err) {
    if (signal?.aborted) throw err
    return []
  }
}

export async function stopWebRTC(session: string): Promise<void> {
  await apiClient.delete(session)
}

/**
 * A camera's porch feed (docs/cc/porch-feed.md), "Recognise faces" (docs/cc/faces.md) and "Keep
 * the stream ready" (docs/decisions/2026-12-07-camera-stream-ready.md).
 */
export interface PorchConfig {
  enabled: boolean
  areas: Area[]
  faces?: boolean
  ready?: boolean
}

const porchURL = (hh: string, device: string) => `${CC}/households/${encodeURIComponent(hh)}/cameras/${encodeURIComponent(device)}/porch`

export async function getPorch(hh: string, device: string): Promise<PorchConfig> {
  return (await apiClient.get(porchURL(hh, device))).data
}

/** putPorch replaces the camera's porch feed, areas and all; a PUT without faces or ready keeps them as they are. */
export async function putPorch(hh: string, device: string, cfg: PorchConfig): Promise<PorchConfig> {
  return (await apiClient.put(porchURL(hh, device), cfg)).data
}
