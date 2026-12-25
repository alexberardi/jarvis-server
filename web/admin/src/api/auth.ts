import { apiClient } from './client'
import { SETUP_TOKEN_HEADER } from '@/auth/setupToken'
import type { Hardware, Label, Placement, PromptProvider } from './llm'

export interface AuthUser {
  id: number
  email: string
  username?: string
  /** What Jarvis calls the user (PATCH /auth/me); null or absent falls back to the username. */
  display_name?: string | null
  is_superuser: boolean
  must_change_password?: boolean
}

/** One of the caller's households (GET /households). */
export interface Household {
  id: string
  name: string
  role: string
}

export interface TokenResponse {
  access_token: string
  refresh_token: string
  token_type: 'bearer'
  user: AuthUser
  must_change_password?: boolean
}

export async function getSetupStatus(): Promise<{ needs_setup: boolean }> {
  const { data } = await apiClient.get<{ needs_setup: boolean }>('/api/auth/setup-status')
  return data
}

/** setup creates the first superuser. jarvisd requires the setup token while none exists (AD2). */
export async function setup(
  email: string,
  password: string,
  username?: string,
  setupToken?: string | null,
): Promise<TokenResponse> {
  const headers: Record<string, string> = {}
  if (setupToken) headers[SETUP_TOKEN_HEADER] = setupToken
  const { data } = await apiClient.post<TokenResponse>(
    '/api/auth/setup',
    { email, password, username },
    { headers },
  )
  return data
}

export async function login(email: string, password: string): Promise<TokenResponse> {
  const { data } = await apiClient.post<TokenResponse>('/api/auth/login', { email, password })
  return data
}

export async function refresh(refreshToken: string): Promise<TokenResponse> {
  const { data } = await apiClient.post<TokenResponse>('/api/auth/refresh', {
    refresh_token: refreshToken,
  })
  return data
}

/** logout revokes the refresh token's family server-side (always 204). */
export async function logout(refreshToken: string): Promise<void> {
  await apiClient.post('/api/auth/logout', { refresh_token: refreshToken })
}

/** changePassword revokes every session and returns a fresh pair the caller must adopt. */
export async function changePassword(
  currentPassword: string,
  newPassword: string,
): Promise<TokenResponse> {
  const { data } = await apiClient.post<TokenResponse>('/api/auth/change-password', {
    current_password: currentPassword,
    new_password: newPassword,
  })
  return data
}

/** updateMe sets the caller's display name ("" clears it) and answers the updated user. */
export async function updateMe(displayName: string): Promise<AuthUser> {
  const { data } = await apiClient.patch<AuthUser>('/api/auth/me', { display_name: displayName })
  return data
}

/** listHouseholds is the caller's own memberships, never anyone else's. */
export async function listHouseholds(): Promise<Household[]> {
  const { data } = await apiClient.get<Household[]>('/api/households')
  return data
}

/**
 * switchHousehold mints an access token scoped to another of the caller's households. The
 * refresh token is unchanged. `token` overrides the bearer (used right after a refresh).
 */
export async function switchHousehold(
  householdId: string,
  token?: string,
): Promise<{ access_token: string; household_id: string }> {
  const headers: Record<string, string> = {}
  if (token) headers['Authorization'] = `Bearer ${token}`
  const { data } = await apiClient.post<{ access_token: string; household_id: string }>(
    '/api/auth/switch-household',
    { household_id: householdId },
    { headers },
  )
  return data
}

/** The hardware summary the setup wizard's Hardware step starts from (llm `SetupHardware`, AD3). */
export interface SetupHardware {
  hardware: Hardware
  proposal: Record<string, Placement>
  /** Per engine kind ("llama-server", "whisper-server"), the flavours this platform has builds for. */
  flavours: Record<string, string[]>
}

export interface SetupDoctorSummary {
  status: 'ok' | 'warn' | 'fail' | string
  failing: string[]
  ran_at: string
}

/** A model job's state in the setup checklist (AD3b; Go admin.JobSummary). */
export type JobState = 'ready' | 'loading' | 'downloading' | 'failed' | 'missing'

export interface SetupJob {
  /** llm, stt, voice, speaker, memory: also the wizard's step names. */
  job: string
  /** The label that decides the state; labels adds any installed with it (live + background). */
  label: Label | 'ffmpeg'
  labels: Label[]
  required: boolean
  state: JobState | string
  label_state: string
  /** The install it waits on (downloading) or whose failure it reports (failed). */
  install?: {
    id: number
    model_id: string
    state: string
    phase: string
    bytes_done: number
    bytes_total: number
    error?: string
  }
}

/**
 * setupState is the always-open GET /api/setup/state. Anonymous callers (or a non-superuser)
 * get the reduced view; a superuser token adds the rest (A3 "As built" #6).
 */
export interface SetupState {
  needs_superuser: boolean
  setup_token_required: boolean
  version: string
  superuser: boolean
  setup_token_file?: string
  // Superuser view only:
  labels?: Partial<Record<Label, string>>
  /** live is ready, degraded or remote. */
  live_ready?: boolean
  /** live has a model assigned, even while it is still loading. */
  models_configured?: boolean
  /** null without the local engine stack. */
  hardware?: SetupHardware | null
  hardware_url?: string
  prompt_provider?: PromptProvider | null
  doctor?: SetupDoctorSummary
  households?: number
  nodes?: number
  /** The wizard reached Done (admin setting setup.completed). */
  setup_completed?: boolean
  /** Where the wizard resumes in any tab or browser; "" once it was finished (A10 F9, AD3b). */
  setup_step?: string
  /** The per-job model checklist, in wizard order (AD3b). */
  jobs?: SetupJob[]
  /** Why the live cloud brain refuses requests, until one succeeds (N7); absent while it answers. */
  brain_problem?: BrainProblem
  /** Set while live runs on this computer "for now" (N7): background's engine to restore on switching back. */
  brain_switch_back?: string
}

/** The live brain's outage (SIMPLE-SETUP N7): kind key (revoked), credit, unreachable or error. */
export interface BrainProblem {
  kind: 'key' | 'credit' | 'unreachable' | 'error'
  /** The cloud card's name; absent for another computer. */
  provider?: string
  company?: string
  billing_url?: string
  /** The problem in plain words. */
  reason: string
  since: string
}

export async function getSetupState(): Promise<SetupState> {
  const { data } = await apiClient.get<SetupState>('/api/setup/state')
  return data
}

/** A one-use phone sign-in code (N2): the QR carries `url`, and the code lives a few minutes. */
export interface SigninCode {
  code: string
  expires_at: string
  url: string
  qr_svg: string
}

/** createSigninCode makes a QR that signs the phone in as the caller; it replaces their unused one. */
export async function createSigninCode(): Promise<SigninCode> {
  const { data } = await apiClient.post<SigninCode>('/api/auth/signin-codes')
  return data
}
