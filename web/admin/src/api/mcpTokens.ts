import { apiClient } from './client'

/**
 * Access tokens for Jarvis as an MCP server (docs/autonomy/SKILLS-AND-MCP-SERVER.md M3): each
 * acts as the caller in one household. jarvisd keeps only a hash; the token is returned once.
 */
export interface MCPToken {
  id: string
  name: string
  created_at: string
  /** null: never expires. */
  expires_at: string | null
  /** null: never used. */
  last_used_at: string | null
}

export interface NewMCPToken extends MCPToken {
  /** Shown once. */
  token: string
}

const path = (hh: string) => `/api/cc/api/v0/mobile/household/${encodeURIComponent(hh)}/mcp-tokens`

/** mcpURL is Jarvis's MCP endpoint, reached the way this page reached jarvisd. */
export const mcpURL = (origin: string = window.location.origin) => `${origin}/api/cc/api/v0/mcp`

export async function listMCPTokens(hh: string): Promise<MCPToken[]> {
  return (await apiClient.get<{ tokens: MCPToken[] }>(path(hh))).data.tokens
}

/** createMCPToken makes a token; expiresInDays is 0 (never), 30 or 90. */
export async function createMCPToken(hh: string, name: string, expiresInDays: 0 | 30 | 90): Promise<NewMCPToken> {
  return (await apiClient.post<NewMCPToken>(path(hh), { name, expires_in_days: expiresInDays })).data
}

export async function revokeMCPToken(hh: string, id: string): Promise<void> {
  await apiClient.delete(`${path(hh)}/${encodeURIComponent(id)}`)
}
