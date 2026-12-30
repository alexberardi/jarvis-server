import type { OwnSignIn } from '@/lib/addonOAuth'
import { hpkeSeal, randomId, SEALED_INFO } from '@/lib/hpke'
import { apiClient } from './client'
import type { InstallStatus } from './store'

/**
 * An add-on's Secrets page (docs/SETUP-PARITY.md, build item 3). Its node says what the add-on
 * needs from the caller and whether it works; values go to the node sealed, so jarvisd relays them
 * without reading them.
 */

/** SetupField is one setting the add-on declares; a sensitive one never carries its value. */
export interface SetupField {
  key: string
  /** "user": each person has their own. */
  scope: string
  description: string
  value_type: string
  required: boolean
  is_sensitive: boolean
  friendly_name?: string
  enum_values?: string[]
  /** Picking a value fills in others: value -> key -> value. */
  presets?: Record<string, Record<string, string>>
  /** Shown only while each named field has one of these values. */
  show_when?: Record<string, string[]>
  /** The real choices, when the add-on can list them. */
  options?: { value: string; label: string }[]
  is_set: boolean
  value?: string
}

/** AddonSignIn is a shared sign-in the add-on can use, and the setting that picks it. */
export interface AddonSignIn {
  provider: string
  setting?: { key: string; value: string } | null
}

export interface AddonSetupOk {
  ok: true
  name: string
  title: string
  fields: SetupField[]
  sign_ins: AddonSignIn[]
  /** The add-on's own sign-ins (Spotify's): this browser signs in and seals the tokens to the device. */
  own_sign_ins?: OwnSignIn[]
  /** The relay's https bounce an add-on's own sign-in returns through, when the install has one. */
  sign_in_redirect?: string
  /** Markdown, as the add-on wrote it. */
  setup_guide?: unknown
  example?: string
}

export interface AddonRefusal {
  ok: false
  /** no_answer, not_installed or failed. */
  code: string
  error: string
}

export interface AddonCheckOk {
  ok: true
  state: 'ready' | 'failed' | 'unchecked' | 'refused' | 'waiting'
  message?: string
}

const node = (id: string) => `/api/cc/api/v0/nodes/${encodeURIComponent(id)}`
const addon = (id: string, pkg: string) => `${node(id)}/packages/${encodeURIComponent(pkg)}`

/** getAddonSetup reads the add-on's sign-ins and fields. draft: choices not saved yet, never a secret. */
export async function getAddonSetup(nodeId: string, pkg: string, draft: Record<string, string>): Promise<AddonSetupOk | AddonRefusal> {
  return (await apiClient.post<AddonSetupOk | AddonRefusal>(`${addon(nodeId, pkg)}/setup`, { draft })).data
}

/** checkAddon tries the add-on for the caller, after the sealed write `requestId` names was applied. */
export async function checkAddon(nodeId: string, pkg: string, requestId?: string): Promise<AddonCheckOk | AddonRefusal> {
  return (await apiClient.post<AddonCheckOk | AddonRefusal>(`${addon(nodeId, pkg)}/check`, requestId ? { request_id: requestId } : {})).data
}

export type SealedValues = Record<string, string | null>

/**
 * saveAddonValues seals values (null clears one) to the node's key and sends them; it returns the write's request id.
 * With provider, values are a sign-in's tokens for the add-on's own provider: the device hands them to the add-on.
 */
export async function saveAddonValues(
  to: { nodeId: string; publicKey: string },
  pkg: string,
  userId: number,
  values: SealedValues,
  now = Date.now(),
  provider?: string,
): Promise<string> {
  const requestId = randomId()
  const plaintext = JSON.stringify({
    node_id: to.nodeId,
    package: pkg,
    user_id: userId,
    request_id: requestId,
    sealed_at: Math.floor(now / 1000),
    values,
    ...(provider ? { provider } : {}),
  })
  await apiClient.post(`${node(to.nodeId)}/secrets/sealed`, {
    package: pkg,
    request_id: requestId,
    keys: Object.keys(values),
    ...hpkeSeal(to.publicKey, SEALED_INFO, to.nodeId, plaintext),
  })
  return requestId
}

/** requestUninstall removes an add-on from one node; the node deletes its settings and secrets with it. */
export async function requestUninstall(nodeId: string, pkg: string): Promise<string> {
  return (await apiClient.post<{ id: string }>(`${node(nodeId)}/package-uninstall`, { command_name: pkg, component_type: '' })).data.id
}

export async function pollUninstall(nodeId: string, requestId: string): Promise<InstallStatus> {
  return (await apiClient.get<InstallStatus>(`${node(nodeId)}/package-uninstall/${encodeURIComponent(requestId)}`)).data
}

/** An add-on installed on a node, as the node lists it. */
export interface InstalledAddon {
  name: string
  title?: string
}

export async function listInstalledAddons(nodeId: string): Promise<InstalledAddon[]> {
  const { data } = await apiClient.get<{ installed_packages?: InstalledAddon[] }>(`/api/cc/api/v0/mobile/nodes/${encodeURIComponent(nodeId)}/tools`)
  return data.installed_packages ?? []
}

/** addonPath is the add-on's Secrets page. */
export const addonPath = (nodeId: string, pkg: string) => `/addons/${encodeURIComponent(nodeId)}/${encodeURIComponent(pkg)}`
