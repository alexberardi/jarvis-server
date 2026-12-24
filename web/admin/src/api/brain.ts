/** The brain cards' backend (docs/SIMPLE-SETUP.md S3, N6): describe, check and estimate only.
 * A card is saved through the labels write path (putLabels), never a route of its own. */
import { apiClient } from './client'

export interface BrainPreset {
  id: string
  name: string
  url: string
  api: string
  model: string
  background_model: string
  context: number
  key_url: string
}

export interface BrainDay {
  questions: number
  errands: number
  skills: number
}

export interface BrainProviders {
  providers: BrainPreset[]
  day: BrainDay
  prices_as_of: string
}

export async function getBrainProviders(): Promise<BrainProviders> {
  const { data } = await apiClient.get<BrainProviders>('/api/brain/providers')
  return data
}

export interface BrainCheck {
  ok: boolean
  reason?: string
  url?: string
  api?: string
  /** "Another computer" only: ollama, or openai (OpenAI-compatible). */
  server?: string
  models: { id: string; context?: number }[] | null
  model?: string
  background_model?: string
}

/** checkBrain lists the models a key (or, for "other", an address) can use. */
export async function checkBrain(req: { provider: string; key?: string; url?: string }): Promise<BrainCheck> {
  const { data } = await apiClient.post<BrainCheck>('/api/brain/check', req)
  return data
}

export interface BrainEstimate {
  day: BrainDay
  known: boolean
  monthly_usd: number | null
}

/** getBrainEstimate prices a day of use (the server's default day when none is given). */
export async function getBrainEstimate(model: string, backgroundModel: string, day?: BrainDay): Promise<BrainEstimate> {
  const { data } = await apiClient.get<BrainEstimate>('/api/brain/estimate', {
    params: { model, background_model: backgroundModel, ...day },
  })
  return data
}
