import { apiClient } from './client'
import type { ChecklistState } from '@/components/setup/checklist'

/**
 * A household's own settings: cc's household-controllable allowlist
 * (internal/modules/cc/household_settings.go) through the gateway's member routes. Any member
 * reads them; cc lets only a household admin (or owner) write.
 */
const root = (householdId: string) => `/api/cc/api/v0/mobile/household/${encodeURIComponent(householdId)}`
const base = (householdId: string) => `${root(householdId)}/settings`

/** getHouseholdSettings is every allowlisted key's effective value for the household. */
export async function getHouseholdSettings(householdId: string): Promise<Record<string, unknown>> {
  const { data } = await apiClient.get<{ settings: Record<string, unknown> }>(base(householdId))
  return data.settings ?? {}
}

export async function putHouseholdSetting(householdId: string, key: string, value: unknown): Promise<void> {
  await apiClient.put(`${base(householdId)}/${encodeURIComponent(key)}`, { value })
}

/**
 * House rules (N15, internal/modules/cc/house_rules.go): plain sentences, each for everyone or one
 * person. Jarvis reads each into a limit it checks before acting (`enforced`) or keeps it as
 * guidance; `reading` says how it read it. Any member lists; a household admin adds and removes.
 */
export interface HouseRule {
  id: string
  text: string
  person_id: number | null
  person_name: string | null
  enforced: boolean
  reading: string
  limit: { tools: string[]; actions?: string[]; device?: string } | null
}

export async function listHouseRules(householdId: string): Promise<HouseRule[]> {
  return (await apiClient.get<{ rules: HouseRule[] }>(`${root(householdId)}/house-rules`)).data.rules ?? []
}

export async function addHouseRule(householdId: string, text: string, personId: number | null): Promise<HouseRule> {
  return (await apiClient.post<HouseRule>(`${root(householdId)}/house-rules`, { text, person_id: personId })).data
}

export async function deleteHouseRule(householdId: string, id: string): Promise<void> {
  await apiClient.delete(`${root(householdId)}/house-rules/${encodeURIComponent(id)}`)
}

/**
 * A household's people (mobile's Household settings), through auth's routes on the gateway.
 * Auth checks the caller's role per route: any member lists; power users invite and revoke;
 * admins rename, change roles and remove; leaving refuses the last admin and an only household.
 */
const hh = (id: string) => `/api/households/${encodeURIComponent(id)}`

export type HouseholdRole = 'admin' | 'power_user' | 'member' | 'child' | 'guest'

export const ROLE_LABEL: Record<string, string> = { admin: 'Admin', power_user: 'Power user', member: 'Member', child: 'Child', guest: 'Guest' }

export interface Member {
  user_id: number
  username: string
  display_name: string | null
  email: string
  role: HouseholdRole
  created_at: string
  /** A guest's only: when their access ends, and the capability tags it covers (lights, music). */
  expires_at?: string | null
  scopes?: string[]
}

export interface Invite {
  id: number
  code: string
  default_role: HouseholdRole
  max_uses: number | null
  use_count: number
  expires_at: string | null
  revoked: boolean
  created_at: string
  /** Only on a new code: the jarvis://join link the phone opens, and its QR as an SVG. */
  url?: string
  qr_svg?: string
}

export async function renameHousehold(id: string, name: string): Promise<void> {
  await apiClient.patch(hh(id), { name })
}

export async function listMembers(id: string): Promise<Member[]> {
  return (await apiClient.get<Member[]>(`${hh(id)}/members`)).data
}

/** setMemberRole changes a member's role; a guest also needs `guest` (auth refuses it for any other role). */
export async function setMemberRole(id: string, userId: number, role: HouseholdRole, guest?: { expires_at: string; scopes: string[] }): Promise<void> {
  await apiClient.patch(`${hh(id)}/members/${userId}`, { role, ...guest })
}

export async function removeMember(id: string, userId: number): Promise<void> {
  await apiClient.delete(`${hh(id)}/members/${userId}`)
}

export async function leaveHousehold(id: string): Promise<void> {
  await apiClient.post(`${hh(id)}/leave`, {})
}

export async function listInvites(id: string): Promise<Invite[]> {
  return (await apiClient.get<Invite[]>(`${hh(id)}/invites`)).data
}

export async function createInvite(id: string, body: { default_role: HouseholdRole; expires_in_days: number; max_uses: number | null }): Promise<Invite> {
  return (await apiClient.post<Invite>(`${hh(id)}/invites`, body)).data
}

export async function revokeInvite(id: string, inviteId: number): Promise<void> {
  await apiClient.delete(`${hh(id)}/invites/${inviteId}`)
}

/** joinHousehold joins another household with an invite code, as the caller, in the invite's role. */
export async function joinHousehold(code: string): Promise<{ household_id: string; household_name: string; role: HouseholdRole }> {
  return (await apiClient.post(`/api/households/join`, { invite_code: code })).data
}

/** The persona starters (mobile's chips): load one into the editor, tweak, save. */
export interface PersonaPresets {
  presets: { id: string; label: string; text: string }[]
  default_preset_id: string
  default_text: string
  max_chars: number
}

export async function getPersonaPresets(id: string): Promise<PersonaPresets> {
  return (await apiClient.get<PersonaPresets>(`${root(id)}/persona/presets`)).data
}

/** The zone in effect: the setting, else the nodes' (source "node"), else UTC ("default"). */
export interface HouseholdTimezone {
  timezone: string
  source: 'setting' | 'node' | 'default'
  /** What the most recently seen node reported ("" = none). */
  node_timezone: string
}

export async function getHouseholdTimezone(id: string): Promise<HouseholdTimezone> {
  return (await apiClient.get<HouseholdTimezone>(`${root(id)}/timezone`)).data
}

/**
 * Signal automations (mobile's Automations): a plain-English instruction per signal kind ("Lock
 * the front door" when I leave home). Any member reads; cc lets only a household admin write. A
 * blank instruction clears the rule.
 */
export type Delivery = 'automatic' | 'notification'

export interface SignalAutomation {
  kind: string
  label: string
  description: string
  example: string
  /** True once this kind has actually fired for the household. */
  observed: boolean
  instruction: string
  enabled: boolean
  delivery: Delivery
  /** "Send me a push notification" when it happens, with or without an instruction. */
  push: boolean
}

export async function listSignalAutomations(id: string): Promise<SignalAutomation[]> {
  return (await apiClient.get<{ automations: SignalAutomation[] }>(`${root(id)}/signal-automations`)).data.automations ?? []
}

export async function putSignalAutomation(
  id: string,
  kind: string,
  rule: { instruction: string; enabled: boolean; delivery: Delivery; push: boolean },
): Promise<{ instruction: string; enabled: boolean; delivery: Delivery; push: boolean }> {
  return (await apiClient.put(`${root(id)}/signal-automations/${encodeURIComponent(kind)}`, rule)).data
}

/** The caller's own check-in in a household: which sources it reads (email, event) and the hours it runs. */
export interface Checkin {
  sources: string[]
  start_hour: number
  end_hour: number
  /** A staging or dev install (JARVIS_ENVIRONMENT): Run now may forget what the check-in has seen. */
  testing?: boolean
}

export async function getCheckin(id: string): Promise<Checkin> {
  return (await apiClient.get<Checkin>(`${root(id)}/checkin`)).data
}

export async function putCheckin(id: string, c: Checkin): Promise<Checkin> {
  const { sources, start_hour, end_hour } = c
  return (await apiClient.put<Checkin>(`${root(id)}/checkin`, { sources, start_hour, end_hour })).data
}

/** runCheckin runs the caller's check-in now; forget (staging and dev only) sorts seen items again. */
export async function runCheckin(id: string, forget = false): Promise<void> {
  await apiClient.post(`${root(id)}/checkin/run`, forget ? { forget: true } : {})
}

/** An autonomy rule (docs/autonomy/PLAN.md §1): what a tool may do without asking. */
export interface AutonomyRule {
  id: number
  scope: string
  scope_id: string
  tool: string
  target: string
  effect: 'allow' | 'ask' | 'block'
  note: string
  updated_by: number | null
  updated_at: string
}

/** A tool a rule can name: a server tool or a command of one of the household's nodes. */
export interface AutonomyTool {
  name: string
  description: string
  is_risky: boolean
  run_without_confirmation: boolean
}

export interface Autonomy {
  can_edit: boolean
  rules: AutonomyRule[]
  tools: AutonomyTool[]
}

/** One entry of the autonomy activity log: what ran, asked or was blocked, and why. */
export interface AutonomyEvent {
  id: number
  user_id: number | null
  source: string
  source_id: string
  tool: string
  effect: string
  outcome: string
  rule_id: number | null
  reason: string
  created_at: string
}

export async function getAutonomy(id: string): Promise<Autonomy> {
  return (await apiClient.get<Autonomy>(`${root(id)}/autonomy`)).data
}

export async function putAutonomyRule(
  id: string,
  rule: { tool: string; effect: AutonomyRule['effect']; note: string; target?: string },
): Promise<AutonomyRule> {
  return (await apiClient.put<AutonomyRule>(`${root(id)}/autonomy/rules`, rule)).data
}

export async function deleteAutonomyRule(id: string, ruleId: number): Promise<void> {
  await apiClient.delete(`${root(id)}/autonomy/rules/${ruleId}`)
}

/** The activity log: everyone's for a household admin (all_members), the caller's own otherwise. */
export async function getAutonomyActivity(id: string): Promise<{ events: AutonomyEvent[]; all_members: boolean }> {
  return (await apiClient.get<{ events: AutonomyEvent[]; all_members: boolean }>(`${root(id)}/autonomy/activity`)).data
}

/** getSetupChecklist is the caller's Get more out of Jarvis steps in household id, as jarvisd keeps them. */
export async function getSetupChecklist(id: string): Promise<ChecklistState> {
  return (await apiClient.get<ChecklistState>(`/api/cc/api/v0/mobile/household/${encodeURIComponent(id)}/setup-checklist`)).data
}
