import { apiClient } from './client'
import type { ThreadMessage } from './thread'

/** What the conversation's node gained or lost since it started (display names, cc's tools_changed). */
export interface ToolsChanged {
  added: string[]
  removed: string[]
}

/** One row of the History list (cc's GET …/conversations). */
export interface ConversationSummary {
  id: string
  node_id: string | null
  first_user_text: string
  started_at: string
  last_at: string
  /** Still warm on the server: it can be continued. */
  open: boolean
}

export interface ConversationPage {
  conversations: ConversationSummary[]
  next_before: number | null
}

export interface Conversation {
  id: string
  messages: ThreadMessage[]
  open: boolean
  tools_changed?: ToolsChanged
}

const path = (hh: string) => `/api/cc/api/v0/mobile/household/${encodeURIComponent(hh)}/conversations`

/** listConversations is a page of the caller's conversations, newest first. */
export async function listConversations(hh: string, before?: number): Promise<ConversationPage> {
  return (await apiClient.get<ConversationPage>(path(hh), { params: before ? { before } : {} })).data
}

/** getConversation is one conversation, oldest message first. */
export async function getConversation(hh: string, id: string): Promise<Conversation> {
  return (await apiClient.get<Conversation>(`${path(hh)}/${encodeURIComponent(id)}`)).data
}
