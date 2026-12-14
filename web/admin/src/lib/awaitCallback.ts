import { callbackStatus, failureMessage } from '@/api/callbacks'

// A tap is watched until its job finishes, as mobile does, so a failure shows instead of a tick.
const POLL_MS = 1000
const POLL_TIMEOUT_MS = 30_000

/** awaitCallback polls a callback job until it finishes: null when it worked (or is still running
 * after 30 s), else what went wrong. */
export async function awaitCallback(jobId: string): Promise<string | null> {
  const started = Date.now()
  for (;;) {
    const s = await callbackStatus(jobId).catch(() => null) // a failed poll is retried until the timeout
    if (s && s.status !== 'pending') return s.status === 'completed' ? null : failureMessage(s)
    if (Date.now() - started >= POLL_TIMEOUT_MS) return null
    await new Promise((r) => setTimeout(r, POLL_MS))
  }
}
