import { useState, type FormEvent, type ReactNode } from 'react'
import { AlertTriangle, CheckCircle2, Download, Phone, PhoneCall, PhoneIncoming, Play, Radio, Volume2 } from 'lucide-react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  downloadSipTrace,
  getSipStatus,
  getSipTrace,
  startSipTest,
  type SipAccount,
  type SipInbound,
  type SipState,
  type SipTestName,
  type SipTestRun,
} from '@/api/phone'
import { getServiceSettings } from '@/api/settings'
import { Alert, Badge, Banner, Button, buttonStyles, Card, CardHeader, EmptyState, ErrorState, Input, PageHeader, Skeleton, Spinner, toast, type BadgeTone } from '@/components/ui'
import PhoneSettings from '@/components/phone/PhoneSettings'
import ScreenAdvanced from '@/components/settings/ScreenAdvanced'
import { ChangeButton, SummaryList, SummaryRow } from '@/components/settings/SummaryRow'
import { errorMessage } from '@/lib/errors'
import { whoIsOn } from '@/lib/settings'
import type { SettingResponse } from '@/types/settings'
import { formatServerTime, timeAgo } from '@/lib/time'

const sipStatusKey = ['phone', 'sip'] as const
const traceKey = ['phone', 'sip', 'trace'] as const

/** The guide to setting up a phone service account (docs/cc/phone-sip.md). */
const PHONE_GUIDE = 'https://github.com/alexberardi/jarvis-server/blob/main/docs/cc/phone-sip.md'

const stateBadge: Record<SipState, { label: string; tone: BadgeTone }> = {
  registered: { label: 'Registered', tone: 'success' },
  registering: { label: 'Registering', tone: 'neutral' },
  retrying: { label: 'Retrying', tone: 'warning' },
  stopped: { label: 'Stopped', tone: 'danger' },
  closed: { label: 'Shut down', tone: 'neutral' },
  not_started: { label: 'Not started', tone: 'danger' },
}

const tests: { name: SipTestName; title: string; icon: ReactNode; about: string }[] = [
  {
    name: 'connection',
    title: 'Connection',
    icon: <Radio size={16} aria-hidden />,
    about: 'Registers again and pings the PBX with OPTIONS.',
  },
  {
    name: 'echo',
    title: 'Echo test (*43)',
    icon: <Volume2 size={16} aria-hidden />,
    about:
      "Dials the PBX's echo test, plays a phrase after its instructions and transcribes what comes back: both audio directions and the round-trip delay. About 40 seconds.",
  },
  {
    name: 'digits',
    title: 'Hear the PBX (*65)',
    icon: <Phone size={16} aria-hidden />,
    about: "Dials *65, which says this extension's number, and checks that Jarvis hears it right.",
  },
  {
    name: 'call_me',
    title: 'Call my phone',
    icon: <PhoneCall size={16} aria-hidden />,
    about:
      'Sends you the usual confirm card for a call to your own phone. Answer it to check the caller ID and the dial format on your real trunk.',
  },
  {
    name: 'inbound',
    title: 'Inbound call',
    icon: <PhoneIncoming size={16} aria-hidden />,
    about:
      'Watches for 60 seconds while you call this extension, and shows the caller ID and the audio the PBX offers. To have Jarvis answer, turn on Answer calls for the household under Answering calls below.',
  },
]

const runBadge: Record<SipTestRun['state'], { label: string; tone: BadgeTone }> = {
  running: { label: 'Running', tone: 'primary' },
  passed: { label: 'Passed', tone: 'success' },
  failed: { label: 'Failed', tone: 'danger' },
}

function anyRunning(accounts: SipAccount[] | undefined): boolean {
  return !!accounts?.some((a) => Object.values(a.tests).some((r) => r?.state === 'running'))
}

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="min-w-0">
      <dt className="text-caption text-text-muted">{label}</dt>
      <dd className="text-small break-words text-text tabular-nums">{children}</dd>
    </div>
  )
}

const ms = (v: number | null | undefined) => (v == null ? '–' : `${v} ms`)

function inboundLine(i: SipInbound): string {
  const who = i.caller_name ? `${i.caller} (${i.caller_name})` : i.caller || 'unknown caller'
  return `${who} → ${i.to}, ${timeAgo(i.at)}`
}

function RunResult({ run }: { run: SipTestRun }) {
  const b = runBadge[run.state]
  const facts: [string, string][] = []
  if (run.register_rtt_ms != null) facts.push(['REGISTER', `${run.register_rtt_ms} ms`])
  if (run.options_rtt_ms != null) facts.push(['OPTIONS', `${run.options_rtt_ms} ms`])
  if (run.latency_ms != null) facts.push(['Echo delay', `${run.latency_ms} ms`])
  if (run.wer != null) facts.push(['Words wrong', `${Math.round(run.wer * 100)}%`])
  if (run.expected) facts.push(['Expected', run.expected])
  if (run.heard) facts.push(['Heard', `“${run.heard}”`])
  if (run.inbound) {
    facts.push(['Caller', inboundLine(run.inbound)])
    if (run.inbound.media) facts.push(['Audio offer', `${run.inbound.media} · ${run.inbound.codecs.join(', ')}`])
  }
  return (
    <div className="mt-3 space-y-2" aria-live="polite" data-testid={`run-${run.test}`}>
      <div className="flex flex-wrap items-center gap-2">
        <Badge tone={b.tone}>
          {run.state === 'running' && <Spinner />}
          {b.label}
        </Badge>
        <span className="text-caption text-text-muted">{formatServerTime(run.finished ?? run.started)}</span>
      </div>
      {run.state === 'running' && run.steps.length > 0 && <p className="text-small text-text-muted">{run.steps[run.steps.length - 1]}…</p>}
      {run.summary && <p className="text-small break-words text-text">{run.summary}</p>}
      {run.hint && (
        <Alert tone="warning" className="text-small">
          {run.hint}
        </Alert>
      )}
      {facts.length > 0 && (
        <dl className="grid gap-x-4 gap-y-2 sm:grid-cols-2">
          {facts.map(([k, v]) => (
            <Fact key={k} label={k}>
              {v}
            </Fact>
          ))}
        </dl>
      )}
      {run.state !== 'running' && run.steps.length > 0 && (
        <details>
          <summary className="cursor-pointer rounded-control text-caption text-text-muted">Steps</summary>
          <ol className="mt-1 list-decimal space-y-0.5 pl-5 text-caption text-text-muted">
            {run.steps.map((s, i) => (
              <li key={i}>{s}</li>
            ))}
          </ol>
        </details>
      )}
    </div>
  )
}

function TestRow({ account, test, busy }: { account: SipAccount; test: (typeof tests)[number]; busy: boolean }) {
  const qc = useQueryClient()
  const [number, setNumber] = useState('')
  const run = account.tests[test.name]
  const start = useMutation({
    mutationFn: () => startSipTest(account.local_port, test.name, test.name === 'call_me' ? { number } : {}),
    onSuccess: () => void qc.invalidateQueries({ queryKey: sipStatusKey }),
    onError: (err) => toast.error(errorMessage(err, `Couldn't start the ${test.title.toLowerCase()} test`)),
  })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    start.mutate()
  }
  const label = run ? 'Run again' : 'Run'
  return (
    <li className="py-4 first:pt-0 last:pb-0">
      <form onSubmit={submit} className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0">
          <h3 className="flex items-center gap-2 text-subheading text-text">
            <span aria-hidden className="flex shrink-0 text-text-muted">
              {test.icon}
            </span>
            {test.title}
          </h3>
          <p className="mt-0.5 max-w-prose text-small text-text-muted">{test.about}</p>
          {test.name === 'call_me' && (
            <Input
              label="Your phone number"
              type="tel"
              autoComplete="tel"
              inputMode="tel"
              placeholder="(212) 555-0142"
              value={number}
              onChange={(e) => setNumber(e.target.value)}
              wrapperClassName="mt-3 max-w-xs"
              hint="US or Canada. The confirm card goes to your inbox."
            />
          )}
        </div>
        <Button
          type="submit"
          size="sm"
          className="self-start"
          icon={<Play size={14} aria-hidden />}
          loading={start.isPending}
          disabled={busy || (test.name === 'call_me' && number.trim() === '')}
          aria-label={`${label}: ${test.title}`}
        >
          {label}
        </Button>
      </form>
      {run && <RunResult run={run} />}
    </li>
  )
}

function AccountCard({ account }: { account: SipAccount }) {
  const b = stateBadge[account.state] ?? stateBadge.not_started
  const busy = Object.values(account.tests).some((r) => r?.state === 'running')
  const id = `sip-${account.local_port}`
  const owner = account.household_id ? `Household ${account.household_id}` : 'System account'
  const problem = account.state !== 'registered' && (account.last_error || account.hint)
  return (
    <Card as="section" aria-labelledby={id} className="space-y-5">
      <CardHeader
        id={id}
        title={`Extension ${account.extension} on ${account.server}:${account.port}`}
        description={`${owner} · ${account.transport.toUpperCase()} · local port ${account.local_port} · dials ${account.dial_prefix}${account.dial_format}`}
        actions={<Badge tone={b.tone}>{b.label}</Badge>}
      />
      {problem && (
        <Alert tone={account.state === 'stopped' || account.state === 'not_started' ? 'danger' : 'warning'} title={account.last_error || undefined}>
          {account.hint}
        </Alert>
      )}
      <dl className="grid grid-cols-2 gap-x-4 gap-y-3 md:grid-cols-4">
        <Fact label="Since">{account.since ? timeAgo(account.since) : '–'}</Fact>
        <Fact label="OPTIONS round trip">{ms(account.options_rtt_ms)}</Fact>
        <Fact label="REGISTER round trip">{ms(account.register_rtt_ms)}</Fact>
        <Fact label="Active calls">{account.active_calls}</Fact>
        <Fact label="Attempts">{account.attempts}</Fact>
        <Fact label="Refusals in a row">{account.auth_failures}</Fact>
        <div className="col-span-2">
          <Fact label="Last inbound call">{account.last_inbound ? inboundLine(account.last_inbound) : 'None yet'}</Fact>
        </div>
      </dl>
      <div className="border-t border-border pt-4">
        <h3 className="mb-3 text-subheading text-text">Self-tests</h3>
        <ul className="divide-y divide-border">
          {tests.map((t) => (
            <TestRow key={t.name} account={account} test={t} busy={busy} />
          ))}
        </ul>
      </div>
    </Card>
  )
}

function TraceCard() {
  const { data, isLoading, isError, error, refetch } = useQuery({ queryKey: traceKey, queryFn: getSipTrace, refetchInterval: 15_000 })
  const [saving, setSaving] = useState(false)
  const calls = data?.filter((d) => d.kind === 'call') ?? []
  const save = async () => {
    setSaving(true)
    try {
      await downloadSipTrace()
    } catch (err) {
      toast.error(errorMessage(err, "Couldn't export the SIP trace"))
    } finally {
      setSaving(false)
    }
  }
  return (
    <Card as="section" aria-labelledby="sip-trace">
      <CardHeader
        id="sip-trace"
        title="SIP trace"
        description="The last 20 calls' SIP messages and the recent registrations, kept in memory. Passwords and digest responses are removed, and no audio is kept. Export it to send with a support request."
        actions={
          <Button size="sm" icon={<Download size={14} aria-hidden />} loading={saving} onClick={() => void save()}>
            Export
          </Button>
        }
      />
      {isLoading && <Skeleton className="h-10 w-full" />}
      {isError && <ErrorState title="Couldn't read the SIP trace" message={errorMessage(error)} onRetry={() => refetch()} />}
      {data &&
        (calls.length === 0 ? (
          <p className="text-small text-text-muted">
            No calls traced since Jarvis started{data.length > 0 ? `; ${data.length} registration exchanges are kept` : ''}.
          </p>
        ) : (
          <ul className="divide-y divide-border">
            {calls.slice(0, 10).map((d) => (
              <li key={d.call_id} className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1 py-2">
                <span className="min-w-0 font-mono text-caption break-all text-text">{d.messages[0]?.first_line ?? d.method}</span>
                <span className="shrink-0 text-caption text-text-muted tabular-nums">
                  {d.messages.length} messages · {timeAgo(d.started)}
                </span>
              </li>
            ))}
          </ul>
        ))}
    </Card>
  )
}

/** A setting's list value, whether the server sent it parsed or as its JSON text. */
function listOf(v: unknown): unknown[] {
  if (Array.isArray(v)) return v
  if (typeof v !== 'string' || !v.trim()) return []
  try {
    const parsed: unknown = JSON.parse(v)
    return Array.isArray(parsed) ? parsed : []
  } catch {
    return []
  }
}

/** answering says in a sentence what happens when someone calls. */
function answering(on: SettingResponse | undefined, delay: SettingResponse | undefined): string {
  if (!on || whoIsOn(on) === 'Off for every household') return "Jarvis doesn't answer calls yet"
  const secs = typeof delay?.value === 'number' ? delay.value : 0
  return secs > 0 ? `Jarvis answers after ${secs} seconds and takes a message` : 'Jarvis answers straight away and takes a message'
}

/** puttingThrough names who Jarvis transfers a caller to. */
function puttingThrough(targets: SettingResponse | undefined): string {
  const names = listOf(targets?.value).flatMap((t) => (t && typeof t === 'object' && 'label' in t ? [String(t.label)] : []))
  return names.length ? names.join(', ') : 'No one yet: Jarvis takes a message instead'
}

/** LineState is the line in one sentence: working, or what is wrong and a button that fixes it. */
function LineState({ account }: { account: SipAccount }) {
  const qc = useQueryClient()
  const retry = useMutation({
    mutationFn: () => startSipTest(account.local_port, 'connection', {}),
    onSuccess: () => void qc.invalidateQueries({ queryKey: sipStatusKey }),
    onError: (err) => toast.error(errorMessage(err, "Couldn't try the line again")),
  })
  if (account.state === 'registered') {
    return (
      <Banner role="status" tone="success" icon={<CheckCircle2 size={18} />} title="Your phone line is working">
        {account.last_inbound ? `The last call came in ${timeAgo(account.last_inbound.at)}.` : 'No calls have come in yet.'}
      </Banner>
    )
  }
  if (account.state === 'registering') {
    return <Banner role="status" icon={<Spinner />} title="Jarvis is connecting to your phone line…" />
  }
  return (
    <Banner
      role="alert"
      tone="warning"
      icon={<AlertTriangle size={18} />}
      title="Jarvis can't reach your phone line"
      actions={
        <Button size="sm" loading={retry.isPending} disabled={anyRunning([account])} onClick={() => retry.mutate()}>
          Try again
        </Button>
      }
    >
      {account.hint || 'Check the phone service account under Advanced, then try again.'}
    </Banner>
  )
}

/**
 * PhonePage is the Phone line screen (docs/SIMPLE-SETUP.md): what the line does in plain words,
 * with everything about the SIP account (docs/cc/phone-sip.md §6: registration, self-tests, the
 * trace for support, every phone setting) under Advanced. It polls while a self-test runs.
 */
export default function PhonePage() {
  const { data, isLoading, isError, error, refetch } = useQuery({
    queryKey: sipStatusKey,
    queryFn: getSipStatus,
    refetchInterval: (q) => (anyRunning(q.state.data?.accounts) ? 1000 : 10_000),
  })
  // The same query as PhoneSettings, so Advanced edits show here at once.
  const settings = useQuery({ queryKey: ['settings', 'cc'], queryFn: () => getServiceSettings('cc'), staleTime: 30_000 })
  const cc = settings.data?.services.find((s) => s.service_name === 'cc')
  const setting = (key: string) => cc?.settings.find((s) => s.key === key)
  return (
    <div className="mx-auto max-w-3xl space-y-4">
      <PageHeader title="Your home phone line" description="Jarvis can answer calls to your home number, take messages, and call places for you." />
      {isLoading && (
        <Card role="status" aria-label="Loading the phone line" className="space-y-3">
          <Skeleton className="h-6 w-1/2" />
          <Skeleton className="h-4 w-3/4" />
        </Card>
      )}
      {isError && (
        <Card>
          <ErrorState title="Couldn't check the phone line" message={errorMessage(error)} onRetry={() => refetch()} />
        </Card>
      )}
      {data &&
        (data.accounts.length === 0 ? (
          <Card>
            <EmptyState
              icon={<Phone size={20} />}
              titleAs="h2"
              title="Connect a phone line"
              description="This needs a phone service account (SIP) that you set up yourself, so it's for people comfortable with that. The guide walks you through it, and the details go in Advanced below."
              action={
                <a href={PHONE_GUIDE} target="_blank" rel="noreferrer" className={buttonStyles({ variant: 'primary' })}>
                  Read the phone line guide
                </a>
              }
            />
          </Card>
        ) : (
          data.accounts.map((a) => <LineState key={a.local_port} account={a} />)
        ))}
      {cc?.success && (
        <SummaryList label="How Jarvis handles calls">
          <SummaryRow title="When someone calls" action={<ChangeButton what="When someone calls" target="phone-inbound-section" />}>
            {answering(setting('phone.inbound.enabled'), setting('phone.inbound.answer_delay_seconds'))}
          </SummaryRow>
          <SummaryRow
            title="Who Jarvis puts straight through"
            action={<ChangeButton what="Who Jarvis puts straight through" target="phone-inbound-section" />}
          >
            {puttingThrough(setting('phone.inbound.transfer_targets'))}
          </SummaryRow>
        </SummaryList>
      )}
      <ScreenAdvanced screens={['phone_line']} listed={false}>
        <p className="text-small text-text-muted">SIP account, server, codecs and call traces.</p>
        {data?.accounts.map((a) => <AccountCard key={a.local_port} account={a} />)}
        <PhoneSettings />
        <TraceCard />
      </ScreenAdvanced>
    </div>
  )
}
