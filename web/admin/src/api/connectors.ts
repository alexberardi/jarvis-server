import { apiClient } from './client'

/**
 * Connectors (docs/autonomy/ALWAYS-ON.md G7): the caller's own MCP servers, whose tools Jarvis
 * may use for them. jarvisd holds each key or sign-in and never sends it back.
 */
export interface ConnectorTool {
  name: string
  description: string
  /** The server's own hint that the tool changes nothing. */
  read_only: boolean
  on: boolean
  /** The check-in calls it every hour (only when checkin_ok). */
  checkin: boolean
  /** It only reads and needs nothing filled in, so the check-in may call it. */
  checkin_ok: boolean
}

export interface Connector {
  id: string
  name: string
  url: string
  auth: 'none' | 'key' | 'oauth'
  has_key: boolean
  /** False for an OAuth connector until its sign-in finishes. */
  signed_in: boolean
  tools: ConnectorTool[]
  /** Why the last listing failed ("" when it didn't). */
  last_error: string
  created_at: string
}

export interface ConnectorList {
  connectors: Connector[]
  /** Set when the chat model is small and many tools are on (decision Q8). */
  model_warning: string
}

const path = (hh: string) => `/api/cc/api/v0/mobile/household/${encodeURIComponent(hh)}/connectors`

export async function listConnectors(hh: string): Promise<ConnectorList> {
  return (await apiClient.get<ConnectorList>(path(hh))).data
}

/** addConnector connects and lists the server's tools; a server that asks for a sign-in comes back as auth "oauth", not signed in. */
export async function addConnector(hh: string, body: { name: string; url: string; key?: string }): Promise<Connector> {
  return (await apiClient.post<Connector>(path(hh), body)).data
}

export async function removeConnector(hh: string, id: string): Promise<void> {
  await apiClient.delete(`${path(hh)}/${encodeURIComponent(id)}`)
}

export async function refreshConnector(hh: string, id: string): Promise<Connector> {
  return (await apiClient.post<Connector>(`${path(hh)}/${encodeURIComponent(id)}/refresh`)).data
}

export async function switchConnectorTool(
  hh: string,
  id: string,
  name: string,
  change: { on: boolean } | { checkin: boolean },
): Promise<Connector> {
  return (await apiClient.put<Connector>(`${path(hh)}/${encodeURIComponent(id)}/tools`, { name, ...change })).data
}

/**
 * connectorSignIn returns the provider's sign-in address to open; it comes back to jarvisd. A
 * server that doesn't let Jarvis register itself answers 409 connector_no_registration with the
 * callback_url to give the provider; the client id (and secret) the member made there go in client.
 */
export async function connectorSignIn(hh: string, id: string, client?: { client_id: string; client_secret?: string }): Promise<string> {
  return (await apiClient.post<{ authorize_url: string }>(`${path(hh)}/${encodeURIComponent(id)}/sign-in`, client ?? {})).data.authorize_url
}
