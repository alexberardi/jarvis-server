import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import { getCheckin, putCheckin, runCheckin, type Checkin } from '@/api/household'
import { Alert, Button, Card, CardHeader, Select, SkeletonList, Switch } from '@/components/ui'
import { errorMessage } from '@/lib/errors'

/** The sources a member can switch on, by the item kind their package reports. */
const SOURCES = [
  { kind: 'email', label: 'Email', description: 'Unread mail in your inbox. Needs the Email package on one of your nodes.' },
  { kind: 'event', label: 'Calendar', description: 'Your events today and tomorrow. Needs the Calendar package.' },
  {
    kind: 'connector',
    label: 'Connectors',
    description: 'What changed in the connector tools you set to “Use in check-in” on the Connectors page.',
  },
]

/** hourLabel is 7 → "7 AM", 0 and 24 → "midnight". */
function hourLabel(h: number): string {
  if (h === 0 || h === 24) return 'midnight'
  if (h === 12) return 'noon'
  return h < 12 ? `${h} AM` : `${h - 12} PM`
}

const FROM = Array.from({ length: 24 }, (_, h) => ({ value: String(h), label: hourLabel(h) }))
const UNTIL = Array.from({ length: 24 }, (_, i) => ({ value: String(i + 1), label: hourLabel(i + 1) }))

/**
 * CheckinCard is the caller's own check-in in this household (docs/autonomy/ALWAYS-ON.md G1):
 * which sources Jarvis reads every hour inside their hours, for urgent pushes and the morning
 * brief. Each member has their own; it is off until a source is on. A source this card doesn't
 * know (set some other way) is kept when saving.
 */
export default function CheckinCard({ hh }: { hh: string }) {
  const qc = useQueryClient()
  const { data, isLoading, error } = useQuery({ queryKey: ['checkin', hh], queryFn: () => getCheckin(hh) })
  // The edits; until the first one, the card shows what was loaded.
  const [edited, setEdited] = useState<Checkin | null>(null)
  const [saving, setSaving] = useState(false)
  const [running, setRunning] = useState(false)
  const [forget, setForget] = useState(false)
  const draft = edited ?? data ?? null
  const edit = (f: (c: Checkin) => Checkin) =>
    setEdited((d) => {
      const base = d ?? data
      return base ? f(base) : d
    })

  const on = (kind: string) => draft?.sources.includes(kind) ?? false
  const toggle = (kind: string, v: boolean) =>
    edit((d) => ({ ...d, sources: v ? [...d.sources.filter((s) => s !== kind), kind] : d.sources.filter((s) => s !== kind) }))
  const badHours = !!draft && draft.start_hour >= draft.end_hour
  const dirty =
    !!draft &&
    !!data &&
    (draft.start_hour !== data.start_hour ||
      draft.end_hour !== data.end_hour ||
      [...draft.sources].sort().join() !== [...data.sources].sort().join())

  async function save() {
    if (!draft) return
    setSaving(true)
    try {
      const saved = await putCheckin(hh, draft)
      qc.setQueryData(['checkin', hh], saved)
      setEdited(null)
      toast.success(saved.sources.length ? 'Check-in saved' : 'Check-in off')
    } catch (err) {
      toast.error(errorMessage(err, 'Could not save the check-in'))
    } finally {
      setSaving(false)
    }
  }

  async function run() {
    setRunning(true)
    try {
      await runCheckin(hh, forget)
      toast.success('Check-in running. Your brief arrives in your inbox in a minute or two.')
    } catch (err) {
      toast.error(errorMessage(err, 'Could not run the check-in'))
    } finally {
      setRunning(false)
    }
  }
  // Runs what is saved: with no source saved, or changes not yet saved, there is nothing to run yet.
  const canRun = !!data && data.sources.length > 0 && !dirty

  return (
    <Card as="section" aria-labelledby="household-checkin" className="space-y-4">
      <CardHeader
        id="household-checkin"
        title="Check-in"
        description="Every hour in your hours, Jarvis reads what’s new, tells you straight away about anything that can’t wait, and sends you a morning brief. It drafts replies to your inbox for you to send or ignore, and reminds you of deadlines on your phone. Only you see yours."
      />
      {isLoading && <SkeletonList rows={2} />}
      {error && (
        <Alert tone="danger" title="Couldn't load your check-in">
          {errorMessage(error, 'Reload the page to try again.')}
        </Alert>
      )}
      {draft && (
        <form
          className="space-y-4"
          aria-labelledby="household-checkin"
          onSubmit={(e) => {
            e.preventDefault()
            void save()
          }}
        >
          <fieldset className="space-y-3">
            <legend className="sr-only">What Jarvis reads</legend>
            {SOURCES.map((s) => (
              <Switch
                key={s.kind}
                label={s.label}
                description={s.description}
                checked={on(s.kind)}
                disabled={saving}
                onCheckedChange={(v) => toggle(s.kind, v)}
              />
            ))}
          </fieldset>
          <fieldset className="space-y-1">
            <legend className="text-small font-medium text-text">Your hours</legend>
            <div className="grid grid-cols-2 gap-3 sm:max-w-sm">
              <Select
                label="From"
                options={FROM}
                value={String(draft.start_hour)}
                disabled={saving}
                onValueChange={(v) => edit((d) => ({ ...d, start_hour: Number(v) }))}
              />
              <Select
                label="Until"
                options={UNTIL}
                value={String(draft.end_hour)}
                disabled={saving}
                error={badHours ? 'Pick an end after the start' : undefined}
                onValueChange={(v) => edit((d) => ({ ...d, end_hour: Number(v) }))}
              />
            </div>
          </fieldset>
          {data?.testing && (
            <Switch
              label="Forget what it has seen"
              description="Staging and dev installs only: Run now sorts the items it has already seen again."
              checked={forget}
              disabled={running}
              onCheckedChange={setForget}
            />
          )}
          <div className="flex flex-wrap items-center justify-end gap-3">
            <p className="mr-auto text-small text-text-muted">
              {dirty ? 'Save to run it with these changes.' : 'Run it now for a brief from what’s new.'}
            </p>
            <Button type="button" variant="ghost" loading={running} disabled={!canRun || saving} onClick={() => void run()}>
              Run now
            </Button>
            <Button type="submit" loading={saving} disabled={!dirty || badHours}>
              Save
            </Button>
          </div>
        </form>
      )}
    </Card>
  )
}
