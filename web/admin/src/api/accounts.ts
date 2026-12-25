import { apiClient } from './client'

/**
 * Accounts (docs/SIMPLE-SETUP.md N1): the caller's own sign-ins (Google, Microsoft) that every
 * add-on shares. jarvisd keeps the tokens and never sends them back.
 */
export interface Account {
  provider: string
  label: string
  /** False until a client ID is set (Jarvis's own app, or the household's under Advanced). */
  ready: boolean
  signed_in: boolean
  email: string
  /** What the sign-in granted, as the provider names it. */
  scopes: string[]
  /** An add-on now asks for more than the sign-in granted: sign in again. */
  needs_more: boolean
  /** The redirect URL a household's own app registers. */
  callback_url: string
}

const path = (hh: string) => `/api/cc/api/v0/mobile/household/${encodeURIComponent(hh)}/accounts`

export async function listAccounts(hh: string): Promise<Account[]> {
  return (await apiClient.get<{ accounts: Account[] }>(path(hh))).data.accounts
}

/** accountSignIn returns the provider's sign-in page; the sign-in comes back to Accounts with ?confirm=. */
export async function accountSignIn(hh: string, provider: string): Promise<string> {
  return (await apiClient.post<{ authorize_url: string }>(`${path(hh)}/${encodeURIComponent(provider)}/sign-in`)).data.authorize_url
}

export async function accountSignOut(hh: string, provider: string): Promise<void> {
  await apiClient.delete(`${path(hh)}/${encodeURIComponent(provider)}`)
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
