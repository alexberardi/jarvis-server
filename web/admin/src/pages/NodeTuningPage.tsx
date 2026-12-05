import { useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import { ChevronLeft, GraduationCap, History, KeyRound, Square } from 'lucide-react'
import { listChatNodes } from '@/api/chat'
import {
  activateAdapterJob,
  cancelAdapterJob,
  estimateAdapterJob,
  getAdapter,
  removeAdapter,
  startAdapterJob,
  type AdapterEstimate,
  type AdapterJob,
  type AdapterReport,
  type AdapterState,
} from '@/api/adapters'
import { putHouseholdSetting } from '@/api/household'
import { Alert, Badge, Banner, Button, Card, CardHeader, ErrorState, Input, List, PageHeader, SkeletonList, toast, type BadgeTone } from '@/components/ui'
import { useAuth } from '@/hooks/useAuth'
import { errorMessage } from '@/lib/errors'
import { formatServerTime, parseServerTime } from '@/lib/time'
import { modelName, spent } from '@/lib/tuning'

/** The pod's steps in order (scripts/finetune/nodejob/job.sh), in the household's words. */
const STEPS: [string, string][] = [
  ['start', 'Starting the rented GPU'],
  ['eval sandbox: the student', 'Setting up the model'],
  ['teacher jarvisd', 'Setting up the teacher model'],
  ['scenarios', 'Writing practice requests'],
  ['base score', 'Scoring the model as it is'],
  ['teacher answers', 'Writing example answers'],
  ['train', 'Training'],
  ['adapter score', 'Scoring the tuned model'],
]

const running = (j: AdapterJob) => j.status === 'starting' || j.status === 'running'

const minutes = (j: AdapterJob, now: number = Date.now()) => {
  const from = parseServerTime(j.created_at)?.getTime()
  return from ? Math.max(0, Math.round((now - from) / 60_000)) : 0
}

const usd = (n: number) => `$${n.toFixed(2)}`

const STATUS: Record<AdapterJob['status'], [string, BadgeTone]> = {
  starting: ['Starting', 'primary'],
  running: ['Training', 'primary'],
  done: ['Done', 'success'],
  failed: ['Failed', 'danger'],
  cancelled: ['Stopped', 'neutral'],
}

/** Score is a report's line: runs passed, tuned against the model as it is. */
function Score({ report }: { report: AdapterReport }) {
  const { base, adapter } = report
  if (!base || !adapter) return null
  const better = report.improved ?? 0
  const worse = report.regressions?.length ?? 0
  return (
    <p className="text-small text-text">
      Passed <span className="font-semibold tabular-nums">{adapter.passed}</span> of <span className="tabular-nums">{adapter.runs}</span> test runs, against{' '}
      <span className="tabular-nums">{base.passed}</span> before.{' '}
      <span className="text-text-muted">
        {better} {better === 1 ? 'request' : 'requests'} better, {worse} worse
        {adapter.median_turn_seconds !== undefined && base.median_turn_seconds !== undefined && (
          <>
            {' '}
            &middot; {adapter.median_turn_seconds.toFixed(2)} s a turn (was {base.median_turn_seconds.toFixed(2)} s)
          </>
        )}
      </span>
    </p>
  )
}

/** InUse is what the node runs now: the stock model or one of its tuned adapters. */
function InUse({ hh, node, state }: { hh: string; node: string; state: AdapterState }) {
  const qc = useQueryClient()
  const remove = useMutation({
    mutationFn: () => removeAdapter(hh, node),
    onSuccess: () => {
      toast.success('The node uses the model as it is again')
      void qc.invalidateQueries({ queryKey: ['node-adapter', hh, node] })
    },
    onError: (e) => toast.error(errorMessage(e, 'Couldn’t switch the node back')),
  })
  const model = state.live.catalog_id ? modelName(state.live.catalog_id) : 'the household model'
  const job = state.jobs.find((j) => j.active)
  const removeButton = (
    <Button size="sm" loading={remove.isPending} onClick={() => remove.mutate()}>
      Use the model as it is
    </Button>
  )
  if (!state.active) {
    return (
      <Card>
        <CardHeader title="In use" description={`This node uses ${model} as it is.`} />
      </Card>
    )
  }
  if (state.active.needs_retraining) {
    return (
      <Banner tone="warning" title="Needs training again" actions={removeButton}>
        <p>The household model changed after this node was tuned, so the node uses {model} as it is until it’s trained again.</p>
      </Banner>
    )
  }
  return (
    <Card>
      <CardHeader title="In use" description={`This node uses ${model}, tuned for its commands.`} />
      {job?.report && (
        <div className="mt-3">
          <Score report={job.report} />
        </div>
      )}
      <div className="mt-4">{removeButton}</div>
    </Card>
  )
}

/** Running is the job on the pod now: its step, time and spend, and a way to stop it. */
function Running({ hh, node, job }: { hh: string; node: string; job: AdapterJob }) {
  const qc = useQueryClient()
  const [confirming, setConfirming] = useState(false)
  const cancel = useMutation({
    mutationFn: () => cancelAdapterJob(hh, node, job.id),
    onSuccess: () => {
      setConfirming(false)
      toast.success('Training stopped')
      void qc.invalidateQueries({ queryKey: ['node-adapter', hh, node] })
    },
    onError: (e) => toast.error(errorMessage(e, 'Couldn’t stop the training')),
  })
  const at = STEPS.findIndex(([key]) => key === job.step)
  const step = job.status === 'starting' ? 'Waiting for the rented GPU to start' : at >= 0 ? STEPS[at][1] : job.step || 'Starting'
  return (
    <Card>
      <CardHeader
        title="Training"
        icon={<GraduationCap size={18} />}
        actions={
          !confirming && (
            <Button size="sm" variant="ghost" icon={<Square size={14} aria-hidden="true" />} onClick={() => setConfirming(true)}>
              Stop
            </Button>
          )
        }
      />
      <div className="mt-3 space-y-1 text-small">
        {/* Only the step is announced: the minutes and spend change on every poll. */}
        <p className="text-text" aria-live="polite">
          {at >= 0 && (
            <span className="text-text-muted">
              Step {at + 1} of {STEPS.length}:{' '}
            </span>
          )}
          {step}
        </p>
        <p className="text-text-muted tabular-nums">
          {minutes(job)} min so far &middot; about {usd(spent(job))} spent &middot; stops at {usd(job.cap_usd)}
        </p>
        <p className="text-text-muted">You can leave this page: training goes on without it.</p>
      </div>
      {confirming && (
        <Banner
          role="group"
          aria-label="Stop training"
          tone="danger"
          className="mt-4"
          actions={
            <>
              <Button size="sm" variant="danger" loading={cancel.isPending} onClick={() => cancel.mutate()}>
                Stop training
              </Button>
              <Button size="sm" onClick={() => setConfirming(false)}>
                Keep going
              </Button>
            </>
          }
        >
          <p>Stop and release the GPU? Nothing is installed, and what it has spent so far stays spent.</p>
        </Banner>
      )}
    </Card>
  )
}

/** TokenForm saves the household's RunPod API key, a household secret. */
function TokenForm({ hh, node, replacing, onDone }: { hh: string; node: string; replacing: boolean; onDone?: () => void }) {
  const qc = useQueryClient()
  const [token, setToken] = useState('')
  const save = useMutation({
    mutationFn: () => putHouseholdSetting(hh, 'finetune.runpod_token', token.trim()),
    onSuccess: () => {
      setToken('')
      toast.success('RunPod key saved')
      onDone?.()
      void qc.invalidateQueries({ queryKey: ['node-adapter', hh, node] })
    },
    onError: (e) => toast.error(errorMessage(e, 'Couldn’t save the key')),
  })
  return (
    <form
      className="mt-4 grid gap-3 sm:grid-cols-[1fr_auto] sm:items-end"
      onSubmit={(e) => {
        e.preventDefault()
        if (token.trim()) save.mutate()
      }}
    >
      <Input
        label="RunPod API key"
        type="password"
        autoComplete="off"
        value={token}
        onChange={(e) => setToken(e.target.value)}
        hint={
          replacing
            ? 'Replaces the key the household has saved.'
            : 'Training runs on a GPU rented from RunPod, paid by your RunPod account. The key is kept as a household secret.'
        }
      />
      <div className="flex gap-2 sm:mb-6">
        <Button type="submit" variant="primary" icon={<KeyRound size={14} aria-hidden="true" />} loading={save.isPending} disabled={!token.trim()}>
          Save key
        </Button>
        {replacing && (
          <Button type="button" onClick={onDone}>
            Cancel
          </Button>
        )}
      </div>
    </form>
  )
}

/** Train is how a job starts: the cost estimate, then a spending limit to confirm it with. */
function Train({ hh, node, state }: { hh: string; node: string; state: AdapterState }) {
  const qc = useQueryClient()
  const [estimate, setEstimate] = useState<{ estimate: AdapterEstimate; tools: number } | null>(null)
  const [cap, setCap] = useState('')
  const [replacingKey, setReplacingKey] = useState(false)
  const ask = useMutation({
    mutationFn: () => estimateAdapterJob(hh, node),
    onSuccess: (r) => {
      setEstimate(r)
      setCap(r.estimate.cap_usd.toFixed(2))
    },
  })
  const start = useMutation({
    mutationFn: () => startAdapterJob(hh, node, Number(cap)),
    onSuccess: () => {
      setEstimate(null)
      toast.success('Training started')
      void qc.invalidateQueries({ queryKey: ['node-adapter', hh, node] })
    },
  })
  const capValue = Number(cap)
  const capError = !estimate
    ? undefined
    : !Number.isFinite(capValue) || cap.trim() === ''
      ? 'Enter an amount in US dollars.'
      : capValue < estimate.estimate.usd
        ? `At least the estimate, ${usd(estimate.estimate.usd)}.`
        : capValue > 50
          ? 'At most $50.'
          : undefined

  if (!state.live.trainable) {
    return (
      <Card>
        <CardHeader title="Train for this node" icon={<GraduationCap size={18} />} />
        <Alert className="mt-3" title="The household model can’t be trained yet">
          {state.live.catalog_id
            ? `Training works with a model it has been tested on, and ${modelName(state.live.catalog_id)} isn’t one yet.`
            : 'Training works with a model running on this server, and the household model isn’t one.'}{' '}
          Tested models: {state.proven_models.map(modelName).join(', ')}.
        </Alert>
      </Card>
    )
  }
  return (
    <Card>
      <CardHeader
        title="Train for this node"
        icon={<GraduationCap size={18} />}
        description={`Teaches ${modelName(state.live.catalog_id)} this node’s commands, so it picks the right one more often. Only this node uses the result.`}
      />
      {!state.token_set || replacingKey ? (
        <TokenForm hh={hh} node={node} replacing={replacingKey} onDone={() => setReplacingKey(false)} />
      ) : !estimate ? (
        <div className="mt-4 space-y-3">
          {ask.isError && <Alert tone="danger">{errorMessage(ask.error, 'Couldn’t get an estimate')}</Alert>}
          <div className="flex flex-wrap gap-2">
            <Button variant="primary" loading={ask.isPending} onClick={() => ask.mutate()}>
              Estimate the cost
            </Button>
            <Button variant="ghost" onClick={() => setReplacingKey(true)}>
              Replace RunPod key
            </Button>
          </div>
        </div>
      ) : (
        <form
          className="mt-4 space-y-4"
          onSubmit={(e) => {
            e.preventDefault()
            if (!capError) start.mutate()
          }}
        >
          <div className="space-y-1 text-small">
            <p className="text-text">
              About <span className="font-semibold tabular-nums">{estimate.estimate.minutes} min</span> on an {estimate.estimate.gpu}, about{' '}
              <span className="font-semibold tabular-nums">{usd(estimate.estimate.usd)}</span> at {usd(estimate.estimate.usd_per_hour)} an hour.
            </p>
            <p className="text-text-muted">
              Only the definitions of the node’s {estimate.tools} commands leave this server: no conversations, names or recordings.
            </p>
          </div>
          <Input
            label="Spending limit (US dollars)"
            inputMode="decimal"
            value={cap}
            onChange={(e) => setCap(e.target.value)}
            error={capError}
            hint="If training reaches it, it stops, the GPU is released and nothing is installed."
            wrapperClassName="max-w-xs"
          />
          {start.isError && <Alert tone="danger">{errorMessage(start.error, 'Couldn’t start the training')}</Alert>}
          <div className="flex flex-wrap gap-2">
            <Button type="submit" variant="primary" loading={start.isPending} disabled={!!capError}>
              Start training
            </Button>
            <Button type="button" onClick={() => setEstimate(null)}>
              Cancel
            </Button>
          </div>
        </form>
      )}
    </Card>
  )
}

/** JobRow is one past job: its result, what it cost, and switching the node to it. */
function JobRow({ hh, node, job, liveSHA }: { hh: string; node: string; job: AdapterJob; liveSHA: string }) {
  const qc = useQueryClient()
  const activate = useMutation({
    mutationFn: () => activateAdapterJob(hh, node, job.id),
    onSuccess: () => {
      toast.success('The node uses the tuned model now')
      void qc.invalidateQueries({ queryKey: ['node-adapter', hh, node] })
    },
    onError: (e) => toast.error(errorMessage(e, 'Couldn’t switch the node')),
  })
  const [label, tone] = STATUS[job.status]
  const usable = job.status === 'done' && job.has_adapter && !job.active && job.base_sha256 === liveSHA
  const worse = job.report?.regressions ?? []
  return (
    <li className="space-y-2 px-4 py-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <span className="text-small font-medium text-text">{formatServerTime(job.created_at, { dateStyle: 'medium', timeStyle: 'short' })}</span>
          <Badge tone={tone}>{label}</Badge>
          {job.active && <Badge tone="success">In use</Badge>}
        </div>
        {usable && (
          <Button size="sm" loading={activate.isPending} onClick={() => activate.mutate()}>
            Use this one
          </Button>
        )}
      </div>
      <p className="text-small text-text-muted tabular-nums">
        {modelName(job.catalog_id)} &middot; about {usd(spent(job))}
        {job.status === 'done' && job.has_adapter && job.base_sha256 !== liveSHA && ' · trained for an earlier household model'}
      </p>
      {job.error && <p className="text-small text-text">{job.error}</p>}
      {job.report && <Score report={job.report} />}
      {worse.length > 0 && (
        <details className="text-small">
          <summary className="cursor-pointer rounded-sm py-2.5 text-text-muted hover:text-text focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary">
            {worse.length === 1 ? '1 request got worse' : `${worse.length} requests got worse`}
          </summary>
          <ul className="mt-2 space-y-1 pl-4">
            {worse.map((r) => (
              <li key={r.name} className="list-disc text-text">
                {r.name} <span className="text-text-muted tabular-nums">({r.base} before, {r.adapter} after)</span>
              </li>
            ))}
          </ul>
        </details>
      )}
    </li>
  )
}

/**
 * NodeTuningPage is a node's tuned model (docs/llm/SPEC-tuned-models.md §5 B): what it uses now,
 * training a new adapter on RunPod with an estimate and a spending limit, and the jobs so far.
 * cc lets only a household admin in.
 */
export default function NodeTuningPage() {
  const { id = '' } = useParams()
  const { activeHouseholdId: hh } = useAuth()
  const nodes = useQuery({ queryKey: ['node-liveness', 'household', hh], queryFn: () => listChatNodes(hh), enabled: !!hh, retry: false })
  const node = nodes.data?.find((n) => n.node_id === id)
  const q = useQuery({
    queryKey: ['node-adapter', hh, id],
    queryFn: () => getAdapter(hh, id),
    enabled: !!hh && !!id,
    retry: false,
    // A job reports its step every 30 s; poll only while one runs.
    refetchInterval: (query) => (query.state.data?.jobs.some(running) ? 15_000 : false),
  })
  const name = node?.name || node?.room || 'this node'
  const current = q.data?.jobs.find(running)
  const past = q.data?.jobs.filter((j) => !running(j)) ?? []
  const forbidden = isAxiosError(q.error) && q.error.response?.status === 403

  return (
    <div className="mx-auto max-w-3xl space-y-6">
      <Link to="/nodes" className="inline-flex items-center gap-1 rounded-sm text-small text-text-muted hover:text-text focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary">
        <ChevronLeft size={16} aria-hidden /> Nodes
      </Link>
      <PageHeader title="Tuned model" description={`Jarvis trained on ${name}’s own commands.`} />
      {q.isError ? (
        <Card>
          <ErrorState
            title={forbidden ? 'Only a household admin can train a node' : 'Couldn’t load the node’s model'}
            message={forbidden ? 'Ask an admin of this household.' : errorMessage(q.error, 'Check your connection and try again.')}
            onRetry={forbidden ? undefined : () => q.refetch()}
          />
        </Card>
      ) : !q.data ? (
        <Card flush>
          <SkeletonList rows={3} label="Loading the node’s model" />
        </Card>
      ) : (
        <>
          <InUse hh={hh} node={id} state={q.data} />
          {current ? <Running hh={hh} node={id} job={current} /> : <Train hh={hh} node={id} state={q.data} />}
          {past.length > 0 && (
            <section aria-labelledby="tuning-history" className="space-y-3">
              <h2 id="tuning-history" className="flex items-center gap-2 text-subheading text-text">
                <History size={18} className="text-text-muted" aria-hidden="true" /> Past training
              </h2>
              <Card flush>
                <List>
                  {past.map((j) => (
                    <JobRow key={j.id} hh={hh} node={id} job={j} liveSHA={q.data.live.base_sha256} />
                  ))}
                </List>
              </Card>
            </section>
          )}
        </>
      )}
    </div>
  )
}
