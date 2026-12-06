import type { AdapterJob } from '@/api/adapters'
import { parseServerTime } from '@/lib/time'

/** modelName is a catalog id as people say it: "qwen3-4b" is "Qwen3 4B". */
export const modelName = (id: string) =>
  id
    .split('-')
    .map((p, i) => (i === 0 ? p.charAt(0).toUpperCase() + p.slice(1) : p.toUpperCase()))
    .join(' ')

/** spent is what a job has cost: its time on the pod at the pod's hourly price. */
export function spent(j: AdapterJob, now: number = Date.now()): number {
  const from = parseServerTime(j.created_at)?.getTime()
  const to = (j.finished_at && parseServerTime(j.finished_at)?.getTime()) || now
  return from ? (Math.max(0, to - from) / 3_600_000) * j.usd_per_hour : 0
}
