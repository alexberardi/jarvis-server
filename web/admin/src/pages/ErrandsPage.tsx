import { useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ClipboardList, Globe, MonitorPlay, Settings2, Workflow } from 'lucide-react'
import { ERRAND_KINDS, listTasks, stopTask, type Task } from '@/api/tasks'
import { Advanced, Alert, Button, buttonStyles, Card, CardHeader, Dialog, EmptyState, ErrorState, List, PageHeader, SayItBox, SkeletonList, toast } from '@/components/ui'
import { useAuth } from '@/hooks/useAuth'
import { errorMessage } from '@/lib/errors'
import { formatServerTime } from '@/lib/time'

const STOP = {
  errand: { title: 'Stop this errand?', action: 'Stop errand', body: 'Jarvis stops where it is. Steps it already did stay done.' },
  plan: { title: 'Discard this plan?', action: 'Discard plan', body: 'The plan is thrown away and nothing in it runs.' },
}

/**
 * ErrandsPage is what Jarvis does on the web for the member (docs/SIMPLE-SETUP.md, the Errands
 * board): errands in Jarvis's own browser and plans waiting for approval, from the tasks list.
 * Take over opens the live view; Review opens Chat, where the plan's card is approved; Stop asks
 * first. The box drafts a new errand in chat. Repeating errands are on Jobs (TasksPage).
 */
export default function ErrandsPage() {
  const { activeHouseholdId: hh, state } = useAuth()
  const qc = useQueryClient()
  const navigate = useNavigate()
  const q = useQuery({
    queryKey: ['tasks', hh, 'mine'],
    queryFn: () => listTasks(hh, 'mine'),
    enabled: !!hh,
    // A running errand moves on, and who is watching it can change.
    refetchInterval: (query) => (query.state.data?.tasks.some((t) => t.live || t.status === 'active') ? 10_000 : false),
  })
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

  const errands = (q.data?.tasks ?? []).filter((t) => ERRAND_KINDS.includes(t.kind))
  const waiting = errands.filter((t) => t.status === 'waiting')
  const going = errands.filter((t) => t.status !== 'waiting' && t.status !== 'done')
  const done = errands.filter((t) => t.status === 'done')
  const takeOver = (t: Task) => navigate(`/tasks/errand/${encodeURIComponent(t.id)}/live`, { state: { title: t.title, handOff: t.hand_off } })
  const stopKind = (t: Task) => STOP[t.kind === 'plan' ? 'plan' : 'errand']

  const row = (t: Task) => {
    const Icon = t.kind === 'plan' ? ClipboardList : Workflow
    const detail = [t.detail, t.status === 'done' && formatServerTime(t.updated_at, { dateStyle: 'medium', timeStyle: 'short' })].filter(Boolean).join(' · ')
    return (
      <li key={`${t.kind}:${t.id}`} className="grid grid-cols-[auto_1fr] items-start gap-x-3 gap-y-2 px-4 py-3 sm:grid-cols-[auto_1fr_auto] md:px-5">
        <Icon size={18} aria-hidden className="mt-0.5 text-text-muted" />
        <span className="min-w-0">
          <span className="block break-words text-pretty text-subheading text-text">{t.title}</span>
          {detail && <span className="block break-words text-small text-text-muted">{detail}</span>}
        </span>
        {(t.live || t.can_stop) && (
          <span className="col-start-2 flex items-center gap-2 sm:col-start-3 sm:row-start-1">
            {t.live && (
              <Button size="sm" icon={<MonitorPlay size={14} aria-hidden />} aria-label={`Take over: ${t.title}`} onClick={() => takeOver(t)}>
                Take over
              </Button>
            )}
            {t.can_stop && (
              <Button size="sm" aria-label={`Stop: ${t.title}`} onClick={() => setStopping(t)}>
                Stop
              </Button>
            )}
          </span>
        )}
      </li>
    )
  }

  let body
  if (q.isError) {
    body = (
      <Card flush className="overflow-hidden">
        <ErrorState title="Couldn't load your errands" message={errorMessage(q.error, 'Check your connection and try again.')} onRetry={() => q.refetch()} />
      </Card>
    )
  } else if (q.isLoading || !q.data) {
    body = (
      <Card flush className="overflow-hidden">
        <SkeletonList rows={2} label="Loading errands" />
      </Card>
    )
  } else if (errands.length === 0) {
    body = (
      <Card flush className="overflow-hidden">
        <EmptyState icon={<Globe size={20} />} title="No errands right now" description="Send Jarvis on one above, or ask in chat. It shows up here while Jarvis works on it." />
      </Card>
    )
  } else {
    body = (
      <div className="space-y-4">
        {waiting.map((t) => (
          <Alert key={`${t.kind}:${t.id}`} tone="warning" title={`Waiting on you: ${t.title}`}>
            {t.hand_off || t.detail}
            <span className="mt-2 flex flex-wrap gap-2">
              {/* Sign-ins and the like are done in the live view; a plan is approved on its card in chat. */}
              {t.live ? (
                <Button size="sm" variant="primary" aria-label={`Take over: ${t.title}`} onClick={() => takeOver(t)}>
                  Take over
                </Button>
              ) : (
                <Link to="/chat" className={buttonStyles({ size: 'sm', variant: 'primary' })} aria-label={`Review: ${t.title}`}>
                  Review
                </Link>
              )}
              {t.can_stop && (
                <Button size="sm" aria-label={`Stop: ${t.title}`} onClick={() => setStopping(t)}>
                  {stopKind(t).action}
                </Button>
              )}
            </span>
          </Alert>
        ))}
        {[
          { id: 'now', title: 'Now', rows: going },
          { id: 'done', title: 'Done this week', rows: done },
        ].map(
          (g) =>
            g.rows.length > 0 && (
              <Card key={g.id} as="section" aria-labelledby={`errands-${g.id}`} flush className="overflow-hidden">
                <div className="px-4 pt-4 md:px-5 md:pt-5">
                  <CardHeader id={`errands-${g.id}`} title={g.title} />
                </div>
                <List label={g.title}>{g.rows.map(row)}</List>
              </Card>
            ),
        )}
      </div>
    )
  }

  return (
    <div className="mx-auto max-w-3xl">
      <PageHeader title="Errands" description="Things Jarvis does on the web for you while you get on with your day." />
      <SayItBox
        label="Send Jarvis on an errand"
        action="Go"
        lead="Errand: "
        hint="Jarvis works in its own browser. It stops and asks before it signs in, buys or sends anything."
        example="Find rain boots in size 11 with good reviews"
      />
      {body}
      {state.user?.is_superuser && (
        <Advanced summary="Browser, computer and errand settings" className="mt-4">
          <Link to="/admin/settings/all?screen=errands" className={buttonStyles({ size: 'sm', variant: 'ghost' })}>
            <Settings2 size={16} aria-hidden /> Errand settings
          </Link>
        </Advanced>
      )}

      <Dialog
        open={stopping !== null}
        onClose={() => !stop.isPending && setStopping(null)}
        dismissible={!stop.isPending}
        title={stopping ? stopKind(stopping).title : ''}
        footer={
          <>
            <Button disabled={stop.isPending} onClick={() => setStopping(null)}>
              Keep it
            </Button>
            <Button variant="danger" loading={stop.isPending} onClick={() => stopping && stop.mutate(stopping)}>
              {stopping ? stopKind(stopping).action : 'Stop'}
            </Button>
          </>
        }
      >
        {stopping && (
          <Alert tone="warning" title={stopping.title}>
            {stopKind(stopping).body}
          </Alert>
        )}
      </Dialog>
    </div>
  )
}
