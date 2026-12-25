import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { getHouseholdSettings, putHouseholdSetting } from '@/api/household'
import { Alert, Button, Card, CardHeader, Switch, toast } from '@/components/ui'
import { fieldControl } from '@/components/ui/fieldStyles'
import { useAuth } from '@/hooks/useAuth'
import HouseRules from './HouseRules'
import { errorMessage } from '@/lib/errors'

/**
 * The household switches (mobile's Household settings), with each one's default when the
 * household never set it. Learning from conversations needs memory on, as on mobile.
 */
const SWITCHES = [
  {
    key: 'web_search.enabled',
    label: 'Web search',
    help: 'Lets Jarvis search the internet for current events, prices and news. Off, it answers only from what it knows and nothing leaves your network.',
    on: false,
  },
  {
    key: 'pantry.enabled',
    label: 'Pantry',
    help: 'Browse and install packages from the Pantry. On, this app, your nodes and your server contact the Pantry, which sees your IP address and what you browse and install.',
    on: false,
  },
  {
    key: 'watches.enabled',
    label: 'Watches',
    help: 'Lets members ask Jarvis to watch a web page, a search or a signal and tell them when it changes.',
    on: false,
  },
  {
    key: 'goals.enabled',
    label: 'Goals',
    help: 'Lets members give Jarvis goals it works on over days or weeks, such as finding a used car, and message them when there is news.',
    on: false,
  },
  {
    key: 'proposals.enabled',
    label: 'Suggested actions',
    help: "Lets Jarvis's helpers suggest something to do, such as adding an email's event to the calendar, as a card you tap to approve.",
    on: false,
  },
  {
    key: 'browser.enabled',
    label: "Jarvis's own browser",
    help: "Lets members' errands browse on the server when none of their computers can, each in their own browser. Downloads Chromium (130 MB) and uses about 300 MB of memory per member while browsing, which can slow a server with less than 8 GB.",
    on: false,
  },
  {
    key: 'errands.autonomous_enabled',
    label: 'Errand autonomy',
    help: "Lets the household's rules run background errands without asking first.",
    on: false,
  },
  {
    key: 'errands.standing_tasks',
    label: 'Standing tasks',
    help: 'Lets a member approve a repeating errand once so it runs on its own after that. Calls, payments, risky steps and messages to other people still ask.',
    on: true,
  },
  {
    key: 'memory.enabled',
    label: 'Memory',
    help: 'Lets Jarvis remember what you ask it to, recall it later and forget it on request. Off, it neither stores nor uses memories here.',
    on: true,
  },
  {
    key: 'memory.extraction_enabled',
    label: 'Learn from conversations',
    help: 'Lets Jarvis pick up useful facts from what you say, not only what you ask it to remember. Only for speakers it recognises.',
    on: true,
    needs: 'memory.enabled',
  },
] as const

const ADMIN_ROLES = new Set(['admin', 'owner'])

const INSTRUCTIONS_KEY = 'autonomy.instructions'
const INSTRUCTIONS_MAX = 2000

interface Props {
  /** The section's heading id and title. */
  id: string
  title: string
  description?: string
  /** Which switches, in this order. */
  keys: string[]
  /** Show the house rules list (N15) above the switches. */
  rules?: boolean
}

/**
 * HouseholdSettings is a set of the active household's switches (Privacy, Your home's house
 * rules): any member sees them, only a household admin or owner can flip them (cc enforces the
 * same).
 */
export default function HouseholdSettings({ id, title, description, keys, rules = false }: Props) {
  const { households, activeHouseholdId } = useAuth()
  const qc = useQueryClient()
  const hh = activeHouseholdId
  const membership = households.find((h) => h.id === hh)
  const canEdit = !!membership && ADMIN_ROLES.has(membership.role)
  const queryKey = ['household-settings', hh]
  const { data, isLoading, error } = useQuery({
    queryKey,
    queryFn: () => getHouseholdSettings(hh),
    enabled: !!hh,
  })
  const write = useMutation({
    mutationFn: ({ key, value }: { key: string; value: boolean }) => putHouseholdSetting(hh, key, value),
    onSuccess: (_, { key, value }) => {
      qc.setQueryData<Record<string, unknown>>(queryKey, (old) => ({ ...old, [key]: value }))
      toast.success('Saved')
    },
    onError: (err) => toast.error(errorMessage(err, 'Could not save the setting')),
  })

  if (!hh) return null
  return (
    <Card as="section" aria-labelledby={id}>
      <CardHeader
        id={id}
        title={title}
        description={membership && !canEdit ? 'Only a household admin can change these.' : description}
      />
      {error && (
        <Alert tone="danger" title="Couldn't load the household's settings" className="mb-4">
          {errorMessage(error, 'Reload the page to try again.')}
        </Alert>
      )}
      {rules && <HouseRules hh={hh} canEdit={canEdit} />}
      <ul className="space-y-4">
        {keys.flatMap((k) => SWITCHES.filter((s) => s.key === k)).map((s) => (
          <li key={s.key}>
            <Switch
              id={`hh-${s.key.replace(/\W/g, '-')}`}
              label={s.label}
              description={`${s.help} ${s.on ? 'On' : 'Off'} by default.`}
              checked={(data?.[s.key] ?? s.on) === true}
              disabled={!canEdit || isLoading || !!error || write.isPending || ('needs' in s && data?.[s.needs] === false)}
              onCheckedChange={(value) => write.mutate({ key: s.key, value })}
            />
          </li>
        ))}
      </ul>
    </Card>
  )
}

/**
 * AutonomyInstructions is the free-text instructions auto-review reads before an errand step or a
 * "Just do it" trigger runs on its own, beside the house rules: Your home's Advanced fold.
 */
export function AutonomyInstructions({ hh, canEdit }: { hh: string; canEdit: boolean }) {
  const qc = useQueryClient()
  const queryKey = ['household-settings', hh]
  const { data, isLoading, error } = useQuery({ queryKey, queryFn: () => getHouseholdSettings(hh), enabled: !!hh })
  // The box holds an edit until it is saved; untouched, it shows the stored text.
  const [draft, setDraft] = useState<string | null>(null)
  const write = useMutation({
    mutationFn: ({ key, value }: { key: string; value: string }) => putHouseholdSetting(hh, key, value),
    onSuccess: (_, { key, value }) => {
      qc.setQueryData<Record<string, unknown>>(queryKey, (old) => ({ ...old, [key]: value }))
      setDraft(null)
      toast.success('Saved')
    },
    onError: (err) => toast.error(errorMessage(err, 'Could not save the setting')),
  })
  const stored = typeof data?.[INSTRUCTIONS_KEY] === 'string' ? (data[INSTRUCTIONS_KEY] as string) : ''
  const instructions = draft ?? stored
  const over = instructions.length - INSTRUCTIONS_MAX

  return (
    <form
      onSubmit={(e) => {
        e.preventDefault()
        write.mutate({ key: INSTRUCTIONS_KEY, value: instructions.trim() })
      }}
    >
      <label htmlFor="hh-autonomy-instructions" className="block text-body text-text">
        Instructions for working on its own
      </label>
      <p id="hh-autonomy-instructions-help" className="mb-3 text-small text-text-muted">
        Before an errand step or a &ldquo;Just do it&rdquo; trigger runs without asking, Jarvis checks it against
        these, the house rules and what was asked. Anything that goes against them asks first.
      </p>
      <textarea
        id="hh-autonomy-instructions"
        rows={4}
        className={`${fieldControl} h-auto py-2`}
        value={instructions}
        placeholder="Never spend money without asking. Never contact my boss. No music after 9 PM."
        aria-describedby={canEdit ? 'hh-autonomy-instructions-help hh-autonomy-instructions-count' : 'hh-autonomy-instructions-help'}
        aria-invalid={over > 0 || undefined}
        readOnly={!canEdit}
        disabled={isLoading || !!error}
        onChange={(e) => setDraft(e.target.value)}
      />
      {canEdit && (
        <div className="mt-2 flex items-center justify-between gap-3">
          <p id="hh-autonomy-instructions-count" className={`text-small tabular-nums ${over > 0 ? 'text-danger' : 'text-text-muted'}`}>
            {over > 0
              ? `${over} ${over === 1 ? 'character' : 'characters'} over the ${INSTRUCTIONS_MAX} limit`
              : `${instructions.length} / ${INSTRUCTIONS_MAX}`}
          </p>
          <Button type="submit" disabled={draft === null || draft === stored || over > 0 || write.isPending}>
            Save
          </Button>
        </div>
      )}
    </form>
  )
}
