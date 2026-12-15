import { apiClient } from './client'

/** Jarvis's own browser for the caller (docs/autonomy/ALWAYS-ON.md G5, decision 6). */
export interface ServerBrowser {
  /** A household admin turned it on for this household. */
  household_on: boolean
  /** The caller lets their errands use it (every household). */
  use: boolean
}

const path = (hh: string) => `/api/cc/api/v0/mobile/household/${encodeURIComponent(hh)}/server-browser`

export async function getServerBrowser(hh: string): Promise<ServerBrowser> {
  return (await apiClient.get<ServerBrowser>(path(hh))).data
}

/** setServerBrowser switches it on or off for the caller's own errands. */
export async function setServerBrowser(hh: string, use: boolean): Promise<boolean> {
  return (await apiClient.put<{ use: boolean }>(path(hh), { use })).data.use
}
