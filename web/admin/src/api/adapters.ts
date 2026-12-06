import { apiClient } from './client'

/**
 * A node's tuned model: a small adapter trained on RunPod on the node's commands, applied on top
 * of the household's live model for that node only (docs/llm/SPEC-tuned-models.md §5 B). cc lets
 * only a household admin use these routes.
 */
const base = (hh: string, node: string) =>
  `/api/cc/api/v0/households/${encodeURIComponent(hh)}/nodes/${encodeURIComponent(node)}/adapter`

export type AdapterJobStatus = 'starting' | 'running' | 'done' | 'failed' | 'cancelled'

export interface AdapterScore {
  passed: number
  runs: number
  median_turn_seconds?: number
}

export interface AdapterReport {
  scenarios?: number
  base?: AdapterScore
  adapter?: AdapterScore
  regressions?: { name: string; base: string; adapter: string; failures?: string[] }[]
  improved?: number
}

export interface AdapterJob {
  id: string
  status: AdapterJobStatus
  step: string
  error?: string
  catalog_id: string
  base_sha256: string
  cap_usd: number
  usd_per_hour: number
  report?: AdapterReport
  has_adapter: boolean
  active: boolean
  created_at: string
  finished_at?: string
}

export interface AdapterState {
  live: { catalog_id: string; base_sha256: string; trainable: boolean }
  token_set: boolean
  active: { base_sha256: string; needs_retraining: boolean } | null
  jobs: AdapterJob[]
  proven_models: string[]
}

export interface AdapterEstimate {
  minutes: number
  usd: number
  cap_usd: number
  gpu: string
  usd_per_hour: number
}

export async function getAdapter(hh: string, node: string): Promise<AdapterState> {
  return (await apiClient.get<AdapterState>(base(hh, node))).data
}

export async function estimateAdapterJob(hh: string, node: string): Promise<{ estimate: AdapterEstimate; catalog_id: string; tools: number }> {
  return (await apiClient.post(`${base(hh, node)}/estimate`)).data
}

export async function startAdapterJob(hh: string, node: string, capUSD: number): Promise<void> {
  await apiClient.post(`${base(hh, node)}/jobs`, { cap_usd: capUSD })
}

export async function cancelAdapterJob(hh: string, node: string, job: string): Promise<void> {
  await apiClient.post(`${base(hh, node)}/jobs/${encodeURIComponent(job)}/cancel`)
}

export async function activateAdapterJob(hh: string, node: string, job: string): Promise<void> {
  await apiClient.post(`${base(hh, node)}/jobs/${encodeURIComponent(job)}/activate`)
}

export async function removeAdapter(hh: string, node: string): Promise<void> {
  await apiClient.delete(base(hh, node))
}
