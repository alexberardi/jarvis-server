import { apiClient } from './client'

/**
 * Skills (docs/autonomy/SKILLS-AND-MCP-SERVER.md S1, S2, S5): a member's own way of doing
 * something, in plain words, that Jarvis follows when a request fits. Each is its member's, or
 * shared with the household. Drafts come from asking Jarvis "make a skill for …" in chat and are
 * not skills until saved.
 */
export interface SkillMissing {
  /** What a step needs that the member hasn't connected ("an email connector"). */
  what: string
  why: string
}

export interface Skill {
  id: string
  name: string
  aliases: string[]
  when_to_use: string
  examples: string[]
  instructions: string
  /** Set on a draft that needs a tool the member doesn't have: it can't be saved. */
  missing: SkillMissing[]
  visibility: 'private' | 'household'
  /** "May send to others": its runs may email, text or post to other people without asking. */
  may_send: boolean
  saved: boolean
  owner_user_id: number
  /** The owner's name, on someone else's shared skill. */
  owner_name?: string
  mine: boolean
  can_edit: boolean
  created_at: string
  updated_at: string
}

export interface SkillList {
  skills: Skill[]
  drafts: Skill[]
}

export type SkillChange = Partial<Pick<Skill, 'name' | 'aliases' | 'when_to_use' | 'examples' | 'instructions' | 'visibility' | 'may_send' | 'saved'>>

const path = (hh: string) => `/api/cc/api/v0/mobile/household/${encodeURIComponent(hh)}/skills`
const one = (hh: string, id: string) => `${path(hh)}/${encodeURIComponent(id)}`

export async function listSkills(hh: string): Promise<SkillList> {
  return (await apiClient.get<SkillList>(path(hh))).data
}

/** updateSkill edits, shares (owner only) or saves a draft (saved: true). */
export async function updateSkill(hh: string, id: string, change: SkillChange): Promise<Skill> {
  return (await apiClient.put<Skill>(one(hh, id), change)).data
}

export async function deleteSkill(hh: string, id: string): Promise<void> {
  await apiClient.delete(one(hh, id))
}

/** reviseSkill has Jarvis rewrite the skill as described; nothing is saved until updateSkill. */
export async function reviseSkill(hh: string, id: string, change: string): Promise<Skill> {
  return (await apiClient.post<Skill>(`${one(hh, id)}/revise`, { change })).data
}

/** trySkill runs it once for real (the first example when request is empty); the result goes to the thread. */
export async function trySkill(hh: string, id: string, request?: string): Promise<{ request: string; message: string }> {
  return (await apiClient.post<{ request: string; message: string }>(`${one(hh, id)}/try`, { request: request ?? '' })).data
}
