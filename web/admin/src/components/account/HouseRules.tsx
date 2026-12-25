import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { addHouseRule, deleteHouseRule, listHouseRules, listMembers, type HouseRule } from '@/api/household'
import { Button, ErrorState, Input, Select, SkeletonList, toast } from '@/components/ui'
import { errorMessage } from '@/lib/errors'

const MAX_LENGTH = 300

const rulesKey = (hh: string) => ['household', hh, 'house-rules']

/**
 * HouseRules is Your home's list of house rules (N15): plain sentences, each for everyone or one
 * person, with how Jarvis read it under it. A household admin adds and removes them (cc enforces
 * the same); everyone else reads them.
 */
export default function HouseRules({ hh, canEdit }: { hh: string; canEdit: boolean }) {
  const qc = useQueryClient()
  const rules = useQuery({ queryKey: rulesKey(hh), queryFn: () => listHouseRules(hh) })
  const [adding, setAdding] = useState(false)
  const remove = useMutation({
    mutationFn: (r: HouseRule) => deleteHouseRule(hh, r.id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: rulesKey(hh) })
      toast.success('Rule removed')
    },
    onError: (err) => toast.error(errorMessage(err, "Couldn't remove the rule")),
  })

  return (
    <div className="mb-6 border-b border-border pb-5">
      {rules.isLoading ? (
        <SkeletonList rows={2} label="Loading house rules" />
      ) : rules.error ? (
        <ErrorState title="Couldn't load the house rules" message={errorMessage(rules.error, 'Reload the page to try again.')} onRetry={() => rules.refetch()} />
      ) : rules.data?.length ? (
        <ul aria-label="Rules" className="space-y-3">
          {rules.data.map((r) => (
            <li key={r.id} className="flex items-start justify-between gap-3">
              <div className="min-w-0">
                <p className="text-body text-text">{r.text}</p>
                <p className="text-small text-text-muted">{r.reading}</p>
              </div>
              {canEdit && (
                <Button variant="ghost" size="sm" aria-label={`Remove “${r.text}”`} disabled={remove.isPending} onClick={() => remove.mutate(r)}>
                  Remove
                </Button>
              )}
            </li>
          ))}
        </ul>
      ) : (
        <p className="text-small text-text-muted">No rules yet.</p>
      )}
      <p className="mt-3 text-small text-text-muted">
        A rule for one person holds when Jarvis knows it&rsquo;s them: by their voice, or when they&rsquo;re signed in.
      </p>
      {canEdit && (adding ? <AddRule hh={hh} onDone={() => setAdding(false)} /> : (
        <Button className="mt-4" onClick={() => setAdding(true)}>
          Add a rule
        </Button>
      ))}
    </div>
  )
}

function AddRule({ hh, onDone }: { hh: string; onDone: () => void }) {
  const qc = useQueryClient()
  const members = useQuery({ queryKey: ['household', hh, 'members'], queryFn: () => listMembers(hh) })
  const [text, setText] = useState('')
  const [person, setPerson] = useState('')
  const add = useMutation({
    mutationFn: () => addHouseRule(hh, text.trim(), person ? Number(person) : null),
    onSuccess: (r) => {
      qc.invalidateQueries({ queryKey: rulesKey(hh) })
      toast.success(r.enforced ? 'Rule added' : 'Rule added as guidance')
      onDone()
    },
    onError: (err) => toast.error(errorMessage(err, "Couldn't add the rule")),
  })
  const over = text.length > MAX_LENGTH

  return (
    <form
      className="mt-4 space-y-3"
      onSubmit={(e) => {
        e.preventDefault()
        add.mutate()
      }}
    >
      <Input
        label="Rule"
        value={text}
        maxLength={MAX_LENGTH}
        placeholder="Riley can't change the thermostat."
        hint="Jarvis reads it when you save and shows how it read it."
        error={over ? `At most ${MAX_LENGTH} characters` : undefined}
        onChange={(e) => setText(e.target.value)}
        autoFocus
      />
      <Select
        label="Who it's for"
        value={person}
        onValueChange={setPerson}
        options={[
          { value: '', label: 'Everyone' },
          ...(members.data ?? []).map((m) => ({ value: String(m.user_id), label: m.display_name || m.username })),
        ]}
      />
      <div className="flex gap-2">
        <Button type="submit" variant="primary" disabled={!text.trim() || over || add.isPending}>
          {add.isPending ? 'Reading it…' : 'Save rule'}
        </Button>
        <Button type="button" variant="ghost" onClick={onDone} disabled={add.isPending}>
          Cancel
        </Button>
      </div>
    </form>
  )
}

/** HouseRulesAdvanced is the technical side of each rule, for the screen's Advanced fold. */
export function HouseRulesAdvanced({ hh }: { hh: string }) {
  const rules = useQuery({ queryKey: rulesKey(hh), queryFn: () => listHouseRules(hh) })
  if (!rules.data?.length) return null
  return (
    <section aria-labelledby="house-rules-checks">
      <h3 id="house-rules-checks" className="text-body text-text">How each house rule is checked</h3>
      <ul className="mt-2 space-y-2">
        {rules.data.map((r) => (
          <li key={r.id} className="text-small">
            <p className="text-text">{r.text}</p>
            <p className="font-mono text-text-muted">
              {r.limit
                ? [
                    `person: ${r.person_id ?? 'everyone'}`,
                    `tools: ${r.limit.tools.join(', ')}`,
                    r.limit.actions?.length ? `actions: ${r.limit.actions.join(', ')}` : '',
                    r.limit.device ? `device: ${r.limit.device}` : '',
                  ]
                    .filter(Boolean)
                    .join(' · ')
                : 'guidance only: auto-review reads it, nothing blocks on it'}
            </p>
          </li>
        ))}
      </ul>
    </section>
  )
}
