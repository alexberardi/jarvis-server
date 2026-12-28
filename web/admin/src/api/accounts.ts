import { apiClient } from './client'

/**
 * Accounts (docs/SIMPLE-SETUP.md N1, N11): the caller's own sign-ins (Google, Microsoft, Spotify) that every
 * add-on shares. jarvisd keeps the tokens and never sends them back.
 */
export interface Account {
  provider: string
  label: string
  /** False until a client ID is set (Jarvis's own app, or the household's: Set up, or Advanced). */
  ready: boolean
  signed_in: boolean
  email: string
  /** What the sign-in granted, as the provider names it. */
  scopes: string[]
  /** Which add-on asks for which permission; empty when no installed add-on uses this sign-in. */
  package_scopes: { scope: string; package: string }[]
  /** The add-ons this sign-in serves ("Calendar"), or would serve before a sign-in (item 254). */
  used_for?: string[]
  /** An add-on now asks for more than the sign-in granted: sign in again. */
  needs_more: boolean
  /** Google: the Email add-on asks Gmail permissions, so Connect Gmail can ask them. */
  gmail_connectable?: boolean
  /** Google: the sign-in holds every Gmail permission Email asks. */
  gmail_connected?: boolean
  /** The redirect URL a household's own app registers (the OAuth relay's, for Spotify once it is set). */
  callback_url: string
  /** PKCE alone: the household's own app needs only a client ID (Spotify). */
  public: boolean
  /** A shared speaker plays as the home's sign-in for someone who hasn't signed in (Spotify, N11). */
  home_account: boolean
  /** The caller's sign-in is the home's. */
  home: boolean
  /** The household has a home sign-in for this provider. */
  home_set: boolean
}

const path = (hh: string) => `/api/cc/api/v0/mobile/household/${encodeURIComponent(hh)}/accounts`

export async function listAccounts(hh: string): Promise<Account[]> {
  return (await apiClient.get<{ accounts: Account[] }>(path(hh))).data.accounts
}

/**
 * accountSignIn returns the provider's sign-in page; the sign-in comes back to Accounts with ?confirm=.
 * pkg 'email' (Connect Gmail) also asks the Gmail permissions the Email add-on uses.
 */
export async function accountSignIn(hh: string, provider: string, pkg?: 'email'): Promise<string> {
  const url = `${path(hh)}/${encodeURIComponent(provider)}/sign-in`
  return (await apiClient.post<{ authorize_url: string }>(url, pkg ? { package: pkg } : undefined)).data.authorize_url
}

export async function accountSignOut(hh: string, provider: string): Promise<void> {
  await apiClient.delete(`${path(hh)}/${encodeURIComponent(provider)}`)
}

/** accountSetHome makes the caller's own sign-in the home's (on), or leaves the home with none. Admins only. */
export async function accountSetHome(hh: string, provider: string, on: boolean): Promise<void> {
  const url = `${path(hh)}/${encodeURIComponent(provider)}/home`
  await (on ? apiClient.put(url) : apiClient.delete(url))
}

/** A sign-in the provider finished, waiting for its member to link it (the callback stores nothing). */
export interface PendingAccount {
  provider: string
  label: string
  /** Who signed in at the provider. */
  email: string
  /** The Jarvis user it would be linked to: the caller. */
  user: string
  household: string
}

const pending = (hh: string, confirm: string) => `${path(hh)}/pending/${encodeURIComponent(confirm)}`

export async function getPendingAccount(hh: string, confirm: string): Promise<PendingAccount> {
  return (await apiClient.get<PendingAccount>(pending(hh, confirm))).data
}

export async function confirmAccount(hh: string, confirm: string): Promise<void> {
  await apiClient.post(`${pending(hh, confirm)}/confirm`)
}

export async function cancelAccount(hh: string, confirm: string): Promise<void> {
  await apiClient.delete(pending(hh, confirm))
}

/** An address's mail servers (N9). `provider` names a provider with its own Connect card. */
export interface MailSettings {
  domain: string
  found: boolean
  provider: '' | 'google' | 'microsoft' | 'apple'
  provider_name: string
  imap_host: string
  imap_port: number
  imap_security: string
  smtp_host: string
  smtp_port: number
  smtp_security: string
  needs_app_password: boolean
  help_url: string
}

export async function lookupMailSettings(hh: string, address: string): Promise<MailSettings> {
  return (await apiClient.get<MailSettings>(`/api/cc/api/v0/mobile/household/${encodeURIComponent(hh)}/mail-settings`, { params: { address } })).data
}

/** usedFor is "Used for: Calendar, Email", the same words the phone shows, or "" when no add-on uses it. */
export function usedFor(a: Account): string {
  return a.used_for?.length ? `Used for: ${a.used_for.join(', ')}` : ''
}
