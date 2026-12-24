import { useNavigate } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient, type UseQueryResult } from '@tanstack/react-query'
import { useId, useState, type ReactNode } from 'react'
import { CalendarClock, ChevronDown, ClipboardList, Eye, ListChecks, MonitorPlay, Pencil, Target, Workflow } from 'lucide-react'
import { ERRAND_KINDS, listTasks, stopTask, type Task, type TaskKind, type TaskStatus, type TimelineEntry } from '@/api/tasks'
import {
  Alert,
  Badge,
  Button,
  Card,
  CardHeader,
  Dialog,
  EmptyState,
  ErrorState,
  List,
  PageHeader,
  SayItBox,
  SkeletonList,
  Tabs,
  toast,
} from '@/components/ui'
import { useAuth } from '@/hooks/useAuth'
import { errorMessage } from '@/lib/errors'
import { formatServerTime } from '@/lib/time'

const ICONS: Record<TaskKind, typeof Workflow> = {
  errand: Workflow,
  plan: ClipboardList,
  schedule: CalendarClock,
  watch: Eye,
  goal: Target,
}

// Stop's confirm, per kind: what it does, in words, and that it can't be undone.
const STOP: Record<TaskKind, { title: string; action: string; body: string }> = {
  errand: { title: 'Stop this errand?', action: 'Stop errand', body: 'Jarvis stops where it is. Steps it already did stay done.' },
  plan: { title: 'Discard this plan?', action: 'Discard plan', body: 'The plan is thrown away and nothing in it runs.' },
  schedule: { title: 'Cancel this scheduled errand?', action: 'Cancel it', body: "It won't run again. To have it again, ask Jarvis." },
  watch: { title: 'Stop this watch?', action: 'Stop watching', body: "Jarvis stops checking and won't alert you about it again." },
  goal: { title: 'Stop this goal?', action: 'Stop goal', body: "Jarvis stops working on it and won't message you about it again." },
}

// A standing task's Stop also drops what was approved for it.
const STANDING_STOP_BODY = "It won't run again, and what you approved for it is forgotten. To have it again, ask Jarvis."

// How each line of a goal's timeline starts. The member's own words read as "You said" in their
// own list and with their name in the household's.
function timelineWho(kind: TimelineEntry['kind'], owner: string): string {
  switch (kind) {
    case 'member':
      return owner ? `${owner} said` : 'You said'
    case 'ask':
      return 'Jarvis asked'
    case 'update':
      return 'Jarvis told you'
    case 'errand':
      return 'Started an errand'
    case 'watch':
      return 'Set a watch'
    case 'result':
      return 'Result'
    case 'end':
      return 'Ended'
    case 'week':
      return 'Weekly summary'
    default:
      return 'Jarvis noted'
  }
}

const GROUPS: { id: string; title: string; statuses: TaskStatus[] }[] = [
  { id: 'now', title: 'Now', statuses: ['waiting', 'active', 'paused'] },
  { id: 'scheduled', title: 'Scheduled', statuses: ['scheduled'] },
  { id: 'done', title: 'Done this week', statuses: ['done'] },
]

/**
 * TasksPage is "Jobs Jarvis does on its own" (ALWAYS-ON.md G3, "Yours; admins all"; docs/SIMPLE-SETUP.md):
 * scheduled errands, watches and goals, and the ones that finished this week. Errands in Jarvis's
 * browser and plans waiting for approval are on the Errands page, unless a goal here started them.
 * Stop asks first; Edit opens Chat with a message naming the task, and Jarvis makes the change with
 * its tools (docs/decisions/2026-12-13-tasks-edit-in-chat.md).
 */
export default function TasksPage() {
  const { activeHouseholdId: hh } = useAuth()
  const [scope, setScope] = useState<'mine' | 'household'>('mine')
  const q = useQuery({
    queryKey: ['tasks', hh, scope],
    queryFn: () => listTasks(hh, scope),
    enabled: !!hh,
    // While an errand is open in Jarvis's browser, who is watching it can change.
    refetchInterval: (query) => (query.state.data?.tasks.some((t) => t.live) ? 10_000 : false),
  })
  const body = <TaskGroups hh={hh} scope={scope} q={q} />

  return (
    <div className="mx-auto max-w-3xl space-y-4">
      <PageHeader title="Jobs Jarvis does on its own" description="Ongoing jobs that Jarvis keeps an eye on for you, and checks in when something needs you." />
      <SayItBox
        label="Give Jarvis a job"
        action="Start"
        lead="Keep an eye on this for me: "
        hint="Jarvis tells you what it will check and how often, and asks before it does anything new."
        example="Every Sunday, check the school emails for permission slips"
      />
      {q.data?.can_see_household ? (
        <Tabs
          label="Whose jobs"
          value={scope}
          onValueChange={(id) => setScope(id as 'mine' | 'household')}
          tabs={[
            { id: 'mine', label: 'Mine', content: body },
            { id: 'household', label: 'Household', content: body },
          ]}
        />
      ) : (
        body
      )}
    </div>
  )
}

function TaskGroups({
  hh,
  scope,
  q,
}: {
  hh: string
  scope: 'mine' | 'household'
  q: UseQueryResult<{ tasks: Task[]; can_see_household: boolean }>
}) {
  const qc = useQueryClient()
  const navigate = useNavigate()
  const [stopping, setStopping] = useState<Task | null>(null)
  const stop = useMutation({
    mutationFn: (t: Task) => stopTask(hh, t.kind, t.id),
    onSuccess: (r) => {
      toast.success(r.message)
      setStopping(null)
      void qc.invalidateQueries({ queryKey: ['tasks', hh] })
    },
    onError: (err) => toast.error(errorMessage(err, "Couldn't stop it. Try again.")),
  })

  if (q.isError) {
    return (
      <Card flush className="overflow-hidden">
        <ErrorState
          title="Couldn't load your jobs"
          message={errorMessage(q.error, 'Check your connection and try again.')}
          onRetry={() => q.refetch()}
        />
      </Card>
    )
  }
  if (q.isLoading || !q.data) {
    return (
      <Card flush className="overflow-hidden">
        <SkeletonList rows={3} label="Loading jobs" />
      </Card>
    )
  }
  const all = q.data.tasks
  // A goal's errands, plans and watches are listed under it, when the goal is in the list.
  const goalIds = new Set(all.filter((t) => t.kind === 'goal').map((t) => t.id))
  const kids = new Map<string, Task[]>()
  for (const t of all) {
    if (t.goal_id && goalIds.has(t.goal_id)) kids.set(t.goal_id, [...(kids.get(t.goal_id) ?? []), t])
  }
  // Errands and plans are the Errands page's; one a listed goal started stays under that goal.
  const tasks = all.filter((t) => !(t.goal_id && goalIds.has(t.goal_id)) && !ERRAND_KINDS.includes(t.kind))
  const row = (t: Task, nested = false) => (
    <TaskRow
      key={`${t.kind}:${t.id}`}
      task={t}
      nested={nested}
      needsYou={(kids.get(t.id) ?? []).some((k) => k.status === 'waiting')}
      owner={scope === 'household' ? t.owner : ''}
      onEdit={t.edit_prompt ? () => navigate('/chat', { state: { draft: t.edit_prompt } }) : undefined}
      onWatch={t.live ? () => navigate(`/tasks/errand/${encodeURIComponent(t.id)}/live`, { state: { title: t.title, handOff: t.hand_off } }) : undefined}
      onStop={t.can_stop ? () => setStopping(t) : undefined}
    >
      {t.kind === 'goal' && <GoalParts task={t} owner={scope === 'household' ? t.owner : ''} kids={(kids.get(t.id) ?? []).map((k) => row(k, true))} />}
    </TaskRow>
  )
  if (tasks.length === 0) {
    return (
      <Card flush className="overflow-hidden">
        <EmptyState
          icon={<ListChecks size={20} />}
          title="Nothing on the go"
          description="Ask Jarvis to do something later or keep an eye on something, for example “every Monday at 9, look up coffee bean deals” or “tell me when the kettle drops below $80.”"
        />
      </Card>
    )
  }

  return (
    <div className="space-y-4">
      {GROUPS.map((g) => {
        const rows = tasks.filter((t) => g.statuses.includes(t.status))
        if (rows.length === 0) return null
        const headingId = `tasks-${g.id}`
        return (
          <Card key={g.id} as="section" aria-labelledby={headingId} flush className="overflow-hidden">
            <div className="px-4 pt-4 md:px-5 md:pt-5">
              <CardHeader id={headingId} title={g.title} />
            </div>
            <List label={g.title}>{rows.map((t) => row(t))}</List>
          </Card>
        )
      })}

      <Dialog
        open={stopping !== null}
        onClose={() => !stop.isPending && setStopping(null)}
        dismissible={!stop.isPending}
        title={stopping ? STOP[stopping.kind].title : ''}
        footer={
          <>
            <Button disabled={stop.isPending} onClick={() => setStopping(null)}>
              Keep it
            </Button>
            <Button variant="danger" loading={stop.isPending} onClick={() => stopping && stop.mutate(stopping)}>
              {stopping ? STOP[stopping.kind].action : 'Stop'}
            </Button>
          </>
        }
      >
        {stopping && (
          <Alert tone="warning" title={stopping.title}>
            {stopping.standing ? STANDING_STOP_BODY : STOP[stopping.kind].body}
          </Alert>
        )}
      </Dialog>
    </div>
  )
}

function TaskRow({
  task: t,
  owner,
  nested = false,
  needsYou = false,
  onEdit,
  onWatch,
  onStop,
  children,
}: {
  task: Task
  owner: string
  /** Listed under its goal: tighter, and no owner (the goal names it). */
  nested?: boolean
  needsYou?: boolean
  onEdit?: () => void
  onWatch?: () => void
  onStop?: () => void
  children?: ReactNode
}) {
  const Icon = ICONS[t.kind] ?? Workflow
  const detail = [
    t.detail,
    t.status === 'done' && formatServerTime(t.updated_at, { dateStyle: 'medium', timeStyle: 'short' }),
    !nested && owner && `for ${owner}`,
  ]
    .filter(Boolean)
    .join(' · ')
  let actions: ReactNode = null
  if (onEdit || onWatch || onStop) {
    actions = (
      <span className="col-start-2 flex items-center gap-2 sm:col-start-3 sm:row-start-1">
        {onWatch && (
          <Button size="sm" icon={<MonitorPlay size={14} aria-hidden />} aria-label={`Watch: ${t.title}`} onClick={onWatch}>
            Watch
          </Button>
        )}
        {onEdit && (
          <Button size="sm" icon={<Pencil size={14} aria-hidden />} aria-label={`Edit: ${t.title}`} onClick={onEdit}>
            Edit
          </Button>
        )}
        {onStop && (
          <Button size="sm" aria-label={`Stop: ${t.title}`} onClick={onStop}>
            Stop
          </Button>
        )}
      </span>
    )
  }
  return (
    // A grid, so on a phone the buttons wrap under the text, not under the icon.
    <li
      className={
        nested
          ? 'grid grid-cols-[auto_1fr] items-start gap-x-3 gap-y-2 py-2.5 sm:grid-cols-[auto_1fr_auto]'
          : 'grid grid-cols-[auto_1fr] items-start gap-x-3 gap-y-2 px-4 py-3 sm:grid-cols-[auto_1fr_auto] md:px-5'
      }
    >
      <Icon size={nested ? 16 : 18} aria-hidden className="mt-0.5 text-text-muted" />
      <span className="min-w-0">
        <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <span className={`break-words text-pretty text-text ${nested ? 'text-body' : 'text-subheading'}`}>{t.title}</span>
          {/* The detail says the rest; only a task waiting on the member earns a badge. */}
          {(t.status === 'waiting' || needsYou) && <Badge tone="warning">Needs you</Badge>}
          {/* G5 decision 3: the member sees which household admin is watching. */}
          {t.watched_by && t.watched_by.length > 0 && <Badge tone="warning">{t.watched_by.join(' and ')} watching</Badge>}
        </span>
        {detail && <span className="block break-words text-small text-text-muted">{detail}</span>}
      </span>
      {actions}
      {children}
    </li>
  )
}

/**
 * GoalParts is what sits under a goal's row: the errands, plans and watches it started, and its
 * timeline behind a toggle (closed by default: the row's detail already shows the latest line).
 */
function GoalParts({ task: t, owner, kids }: { task: Task; owner: string; kids: ReactNode[] }) {
  const [open, setOpen] = useState(false)
  const timelineId = useId()
  const timeline = t.timeline ?? []
  if (kids.length === 0 && timeline.length === 0) return null
  return (
    <div className="col-start-2 min-w-0 space-y-2 sm:col-end-4">
      {kids.length > 0 && (
        <ul aria-label={`Started for ${t.title}`} className="divide-y divide-border border-l border-border pl-3">
          {kids}
        </ul>
      )}
      {timeline.length > 0 && (
        <>
          <Button
            size="sm"
            variant="ghost"
            className="-ml-3"
            aria-expanded={open}
            aria-controls={timelineId}
            icon={<ChevronDown size={14} aria-hidden className={open ? 'rotate-180' : undefined} />}
            onClick={() => setOpen((o) => !o)}
          >
            {open ? 'Hide timeline' : 'Show timeline'}
          </Button>
          {/* Kept in the DOM, hidden, so the toggle's aria-controls always points at it. */}
          <ol id={timelineId} hidden={!open} aria-label={`Timeline of ${t.title}`} className="space-y-2 border-l border-border pl-3">
            {timeline.map((e, i) => (
              <li key={`${e.at}:${i}`} className="text-small">
                <span className="block text-text-muted">
                  {timelineWho(e.kind, owner)} · {formatServerTime(e.at, { dateStyle: 'medium', timeStyle: 'short' })}
                </span>
                <span className="block break-words text-pretty text-text">{e.text}</span>
              </li>
            ))}
          </ol>
        </>
      )}
    </div>
  )
}
