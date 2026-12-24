import { apiClient } from './client'

const root = (householdId: string) => `/api/cc/api/v0/mobile/household/${encodeURIComponent(householdId)}/tasks`

export type TaskKind = 'errand' | 'plan' | 'schedule' | 'watch' | 'goal'

/** The kinds the Errands page lists; Jobs (TasksPage) lists the rest. */
export const ERRAND_KINDS: TaskKind[] = ['errand', 'plan']
export type TaskStatus = 'active' | 'waiting' | 'scheduled' | 'paused' | 'done'

/** One of Jarvis's ongoing jobs for a member (ALWAYS-ON.md G3): an errand, a draft plan, a scheduled errand or a watch. */
export interface Task {
  id: string
  kind: TaskKind
  title: string
  status: TaskStatus
  detail: string
  next_at: string | null
  updated_at: string
  user_id: number | null
  /** Set in the household view only. */
  owner: string
  can_stop: boolean
  /** The chat message Edit starts with; absent when the task can't be changed by asking. */
  edit_prompt?: string
  /** The goal that started this errand, plan or watch; Tasks lists it under that goal. */
  goal_id?: string
  /** A goal's log, newest first. */
  timeline?: TimelineEntry[]
  /** A scheduled errand approved once that runs on its own (a standing task). */
  standing?: boolean
  /** An errand open in Jarvis's own browser: it has a live view. */
  live?: boolean
  /** The household admins watching it (the member sees who). */
  watched_by?: string[]
  /** What the errand waits on its member to do in its live view ("example.com wants you to sign in"). */
  hand_off?: string
}

/** One line of a goal's log: what Jarvis noted, asked, told, started or heard, and what the member said. */
export interface TimelineEntry {
  at: string
  kind: 'note' | 'ask' | 'update' | 'member' | 'errand' | 'watch' | 'result' | 'end' | 'week' | string
  text: string
}

export async function listTasks(
  householdId: string,
  scope: 'mine' | 'household',
): Promise<{ tasks: Task[]; can_see_household: boolean }> {
  return (await apiClient.get<{ tasks: Task[]; can_see_household: boolean }>(root(householdId), { params: { scope } })).data
}

export async function stopTask(householdId: string, kind: TaskKind, id: string): Promise<{ message: string }> {
  return (
    await apiClient.post<{ message: string }>(`${root(householdId)}/${encodeURIComponent(kind)}/${encodeURIComponent(id)}/stop`)
  ).data
}
