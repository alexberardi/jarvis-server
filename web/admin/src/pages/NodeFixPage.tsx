import { useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import { useMutation, useQuery } from '@tanstack/react-query'
import { CheckCircle2, ChevronLeft } from 'lucide-react'
import { listChatNodes } from '@/api/chat'
import { capital, deviceName, sendProblemReport } from '@/api/nodes'
import { Alert, Button, Card, ErrorState, PageHeader, SkeletonList } from '@/components/ui'
import { useAuth } from '@/hooks/useAuth'
import { errorMessage } from '@/lib/errors'
import { offlineSince } from '@/lib/time'

const backLink =
  'inline-flex items-center gap-1 rounded-sm text-small text-text-muted hover:text-text focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary'

/**
 * NodeFixPage is Help me fix it (docs/SIMPLE-SETUP.md N8, the PhoneFix mockup): a few plain checks
 * for an offline device, ending in a report to whoever set up Jarvis (the household's admins; cc
 * sends it). It watches the node and says so when it comes back.
 */
export default function NodeFixPage() {
  const { id = '' } = useParams()
  const { activeHouseholdId: hh } = useAuth()
  const [light, setLight] = useState<boolean | null>(null)
  const nodes = useQuery({
    queryKey: ['node-liveness', 'household', hh],
    queryFn: () => listChatNodes(hh),
    enabled: !!hh,
    refetchInterval: 15_000,
    retry: false,
  })
  const report = useMutation({ mutationFn: () => sendProblemReport(id, light) })
  const node = nodes.data?.find((n) => n.node_id === id)

  const back = (
    <Link to="/nodes" className={backLink}>
      <ChevronLeft size={16} aria-hidden /> Nodes
    </Link>
  )
  if (nodes.isError || (nodes.data && !node)) {
    return (
      <div className="mx-auto max-w-2xl space-y-6">
        {back}
        <Card>
          <ErrorState
            title={nodes.isError ? 'Couldn’t load this device' : 'This device isn’t in your home'}
            message={nodes.isError ? errorMessage(nodes.error, 'Check your connection and try again.') : 'It may have been removed.'}
            onRetry={nodes.isError ? () => nodes.refetch() : undefined}
          />
        </Card>
      </div>
    )
  }
  if (!node) {
    return (
      <div className="mx-auto max-w-2xl space-y-6">
        {back}
        <Card flush>
          <SkeletonList rows={3} label="Loading the device" />
        </Card>
      </div>
    )
  }

  const name = deviceName(node)
  const since = offlineSince(node.last_seen)
  return (
    <div className="mx-auto max-w-2xl space-y-6">
      {back}
      <PageHeader
        title={`${capital(name)} is ${node.online ? 'back online' : 'offline'}`}
        description={node.online ? 'It’s answering again: nothing more to do.' : `It stopped answering${since ? ` at ${since}` : ''}. Let’s check a few things.`}
      />
      {node.online ? (
        <Alert tone="success" title="Fixed">
          {capital(name)} is talking to Jarvis again.
        </Alert>
      ) : (
        <Card>
          <ol className="space-y-5 text-body text-text">
            <li className="flex items-start gap-2">
              <CheckCircle2 size={18} aria-hidden className="mt-0.5 shrink-0 text-success" />
              <span>Your Jarvis computer is on and working.</span>
            </li>
            <li className="space-y-2">
              <p id="fix-light">Is the speaker’s light on?</p>
              <div role="group" aria-labelledby="fix-light" className="flex flex-wrap gap-2">
                <Button size="sm" variant={light === true ? 'primary' : 'secondary'} aria-pressed={light === true} onClick={() => setLight(true)}>
                  Yes
                </Button>
                <Button size="sm" variant={light === false ? 'primary' : 'secondary'} aria-pressed={light === false} onClick={() => setLight(false)}>
                  No, it’s dark
                </Button>
              </div>
              {light === true && <p className="text-text-muted">Then unplug it for 10 seconds and plug it back in. It takes a minute to start; this page will say when it’s back.</p>}
              {light === false && (
                <p className="text-text-muted">Check that it’s plugged in and the outlet works: plug a lamp into the same outlet, or move the speaker to another one.</p>
              )}
            </li>
            <li className="space-y-2 border-t border-border pt-5">
              <p>Still stuck?</p>
              {report.isSuccess ? (
                <Alert tone="success">Sent to {new Intl.ListFormat('en', { type: 'conjunction' }).format(report.data)}.</Alert>
              ) : (
                <>
                  <Button onClick={() => report.mutate()} loading={report.isPending}>
                    Send a report to whoever set up Jarvis
                  </Button>
                  {report.isError && <Alert tone="danger">{errorMessage(report.error, 'The report couldn’t be sent. Try again in a minute.')}</Alert>}
                </>
              )}
            </li>
          </ol>
        </Card>
      )}
    </div>
  )
}
