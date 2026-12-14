import { useState, type ReactNode } from 'react'
import { useNavigate } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient, type UseQueryResult } from '@tanstack/react-query'
import { CalendarClock, ClipboardList, Eye, ListChecks, Pencil, Target, Workflow } from 'lucide-react'
import { listTasks, stopTask, type Task, type TaskKind, type TaskStatus } from '@/api/tasks'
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

const GROUPS: { id: string; title: string; statuses: TaskStatus[] }[] = [
  { id: 'now', title: 'Now', statuses: ['waiting', 'active', 'paused'] },
  { id: 'scheduled', title: 'Scheduled', statuses: ['scheduled'] },
  { id: 'done', title: 'Done this week', statuses: ['done'] },
]

/**
 * TasksPage lists what Jarvis is doing for the member (ALWAYS-ON.md G3, "Yours; admins all"):
 * running errands, plans waiting for approval, scheduled errands, watches and goals, and the ones that
 * finished this week. Stop asks first; Edit opens Chat with a message naming the task, and Jarvis
 * makes the change with its tools (docs/decisions/2026-12-13-tasks-edit-in-chat.md).
 */
export default function TasksPage() {
  const { activeHouseholdId: hh } = useAuth()
  const [scope, setScope] = useState<'mine' | 'household'>('mine')
  const q = useQuery({ queryKey: ['tasks', hh, scope], queryFn: () => listTasks(hh, scope), enabled: !!hh })
  const body = <TaskGroups hh={hh} scope={scope} q={q} />

  return (
    <div className="mx-auto max-w-3xl space-y-4">
      <PageHeader title="Tasks" description="What Jarvis is doing for you, and what it will do later." />
      {q.data?.can_see_household ? (
        <Tabs
          label="Whose tasks"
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
          title="Couldn't load your tasks"
          message={errorMessage(q.error, 'Check your connection and try again.')}
          onRetry={() => q.refetch()}
        />
      </Card>
    )
  }
  if (q.isLoading || !q.data) {
    return (
      <Card flush className="overflow-hidden">
        <SkeletonList rows={3} label="Loading tasks" />
      </Card>
    )
  }
  const tasks = q.data.tasks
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
            <List label={g.title}>
              {rows.map((t) => (
                <TaskRow
                  key={`${t.kind}:${t.id}`}
                  task={t}
                  owner={scope === 'household' ? t.owner : ''}
                  onEdit={t.edit_prompt ? () => navigate('/chat', { state: { draft: t.edit_prompt } }) : undefined}
                  onStop={t.can_stop ? () => setStopping(t) : undefined}
                />
              ))}
            </List>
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
            {STOP[stopping.kind].body}
          </Alert>
        )}
      </Dialog>
    </div>
  )
}

function TaskRow({
  task: t,
  owner,
  onEdit,
  onStop,
}: {
  task: Task
  owner: string
  onEdit?: () => void
  onStop?: () => void
}) {
  const Icon = ICONS[t.kind] ?? Workflow
  const detail = [
    t.detail,
    t.status === 'done' && formatServerTime(t.updated_at, { dateStyle: 'medium', timeStyle: 'short' }),
    owner && `for ${owner}`,
  ]
    .filter(Boolean)
    .join(' · ')
  let actions: ReactNode = null
  if (onEdit || onStop) {
    actions = (
      <span className="col-start-2 flex items-center gap-2 sm:col-start-3 sm:row-start-1">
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
    <li className="grid grid-cols-[auto_1fr] items-start gap-x-3 gap-y-2 px-4 py-3 sm:grid-cols-[auto_1fr_auto] md:px-5">
      <Icon size={18} aria-hidden className="mt-0.5 text-text-muted" />
      <span className="min-w-0">
        <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <span className="break-words text-subheading text-pretty text-text">{t.title}</span>
          {/* The detail says the rest; only a task waiting on the member earns a badge. */}
          {t.status === 'waiting' && <Badge tone="warning">Needs you</Badge>}
        </span>
        {detail && <span className="block break-words text-small text-text-muted">{detail}</span>}
      </span>
      {actions}
    </li>
  )
}
