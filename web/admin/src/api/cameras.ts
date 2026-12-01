import { apiClient } from './client'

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

export async function stopWebRTC(session: string): Promise<void> {
  await apiClient.delete(session)
}
