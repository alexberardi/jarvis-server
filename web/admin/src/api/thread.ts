import { apiClient } from './client'

/** One message of the member's thread (docs/autonomy/ALWAYS-ON.md G3), as cc stores it. */
export interface ThreadMessage {
  id: number
  role: 'user' | 'assistant'
  source: 'chat' | 'channel' | 'voice' | 'inbox'
  text: string
  /** Jarvis's card: open it for its buttons. */
  inbox_item_id: string | null
  category: string
  created_at: string
}

export interface ThreadPage {
  messages: ThreadMessage[]
  retention_days: number
}

const path = (hh: string) => `/api/cc/api/v0/mobile/household/${encodeURIComponent(hh)}/thread`

/** getThread is a page of the caller's thread, oldest first: the newest, or those before `before`. */
export async function getThread(hh: string, before?: number, limit = 50): Promise<ThreadPage> {
  return (await apiClient.get<ThreadPage>(path(hh), { params: { limit, ...(before ? { before } : {}) } })).data
}

/** clearThread deletes the caller's whole thread in this household. */
export async function clearThread(hh: string): Promise<void> {
  await apiClient.delete(path(hh))
}

/** setThreadRetention sets how many days the caller's thread is kept, in every household. */
export async function setThreadRetention(hh: string, days: number): Promise<number> {
  return (await apiClient.put<{ retention_days: number }>(`${path(hh)}/retention`, { days })).data.retention_days
}
