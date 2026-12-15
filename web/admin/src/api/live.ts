import { accessToken, apiClient, refreshAccessToken } from './client'
import { errorFrom } from './chat'
import { SSEParser } from '@/lib/sse'

/** Someone watching an errand in Jarvis's own browser (ALWAYS-ON.md G5, decision 3). */
export interface LiveViewer {
  user_id: number
  name: string
  /** A household admin watching another member's errand. */
  admin: boolean
}

export interface LiveState {
  watchers: LiveViewer[]
  held_by: LiveViewer | null
}

export type LiveEvent =
  | { kind: 'frame'; jpeg: string; width: number; height: number }
  | ({ kind: 'state' } & LiveState)
  | { kind: 'end' }

/** One input from whoever has taken the page over; x and y are in the page's CSS pixels. */
export type LiveInput =
  | { op: 'mouse_down' | 'mouse_up' | 'mouse_move'; x: number; y: number }
  | { op: 'wheel'; x: number; y: number; delta_x: number; delta_y: number }
  | { op: 'text'; text: string }
  | { op: 'key'; key: string }

const path = (hh: string, id: string) =>
  `/api/cc/api/v0/mobile/household/${encodeURIComponent(hh)}/tasks/errand/${encodeURIComponent(id)}/live`

/**
 * streamLive watches the errand's page until it ends or signal aborts: frames, who watches and
 * who has taken it over. fetch, not EventSource, for the bearer header (as streamChat).
 */
export async function streamLive(hh: string, id: string, onEvent: (e: LiveEvent) => void, signal?: AbortSignal): Promise<void> {
  let refreshed = false
  for (;;) {
    const token = accessToken()
    const res = await fetch(path(hh, id), {
      headers: { Accept: 'text/event-stream', ...(token ? { Authorization: `Bearer ${token}` } : {}) },
      signal,
    })
    if (res.status === 401 && !refreshed) {
      refreshed = true
      if (await refreshAccessToken()) continue
    }
    if (!res.ok) throw await errorFrom(res)
    if (!res.body) return
    const reader = res.body.getReader()
    const decoder = new TextDecoder()
    const parser = new SSEParser()
    for (;;) {
      const { done, value } = await reader.read()
      for (const ev of parser.feed(done ? decoder.decode() + '\n\n' : decoder.decode(value, { stream: true }))) {
        try {
          if (ev.event === 'frame' || ev.event === 'state' || ev.event === 'end') onEvent({ kind: ev.event, ...JSON.parse(ev.data) })
        } catch {
          // a malformed event: skip it
        }
      }
      if (done) return
    }
  }
}

/** takeOver / handBack / sendInput control the errand's page. handBack reports whether the errand carried on. */
export async function liveControl(hh: string, id: string, body: { op: 'take_over' | 'hand_back' } | LiveInput): Promise<{ resumed?: boolean }> {
  return (await apiClient.post<{ resumed?: boolean }>(path(hh, id), body)).data
}
