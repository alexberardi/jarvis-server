import { useId, useState } from 'react'
import { Link } from 'react-router-dom'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Pencil, Play, Sparkles, Trash2, Wand2 } from 'lucide-react'
import { toast } from 'sonner'
import { deleteSkill, listSkills, reviseSkill, trySkill, updateSkill, type Skill, type SkillChange } from '@/api/skills'
import { Advanced, Alert, Badge, Button, Card, Dialog, EmptyState, ErrorState, Input, PageHeader, SayItBox, SkeletonList, Switch } from '@/components/ui'
import { FieldFrame } from '@/components/ui/Field'
import { fieldControl } from '@/components/ui/fieldStyles'
import { useAuth } from '@/hooks/useAuth'
import { errorMessage } from '@/lib/errors'
import { cn } from '@/lib/utils'

/**
 * SkillsPage is the caller's skills and the household's shared ones
 * (docs/autonomy/SKILLS-AND-MCP-SERVER.md S5; docs/SIMPLE-SETUP.md, "Things you've taught Jarvis"):
 * Try it, Edit (by hand or "describe the change"), Delete, and the drafts Jarvis made in chat that
 * wait for Save. The box drafts a new one in chat; a skill's instructions, phrases, sharing and
 * "may send" are under its Advanced fold.
 */
export default function SkillsPage() {
  const { activeHouseholdId: hh } = useAuth()
  const qc = useQueryClient()
  const key = ['skills', hh]
  const list = useQuery({ queryKey: key, queryFn: () => listSkills(hh), retry: false })
  const [editing, setEditing] = useState<Skill | null>(null)
  const [removing, setRemoving] = useState<Skill | null>(null)
  const [busy, setBusy] = useState(false)
  const reload = () => qc.invalidateQueries({ queryKey: key })

  async function remove() {
    if (!removing) return
    setBusy(true)
    try {
      await deleteSkill(hh, removing.id)
      await reload()
      toast(removing.saved ? `${removing.name} deleted` : 'Draft discarded')
      setRemoving(null)
    } catch (err) {
      toast.error(errorMessage(err, 'Could not delete it'))
    } finally {
      setBusy(false)
    }
  }

  const skills = list.data?.skills ?? []
  const drafts = list.data?.drafts ?? []
  return (
    <div className="mx-auto max-w-3xl">
      <PageHeader title="Things you’ve taught Jarvis" description="Your own way of doing things. Jarvis uses them when they fit." />
      <SayItBox
        label="Teach Jarvis something"
        action="Teach"
        lead="Make a skill: "
        hint="Jarvis writes it up and shows you before it starts using it. You can also say “remember how to do that” after any chat."
        example="Make a skill for my grocery list, sorted by aisle"
      />
      {list.isError ? (
        <Card flush>
          <ErrorState title="Couldn't load skills" message={errorMessage(list.error, 'Check your connection and try again.')} onRetry={() => list.refetch()} />
        </Card>
      ) : list.isLoading ? (
        <Card flush>
          <SkeletonList rows={2} label="Loading skills" />
        </Card>
      ) : skills.length === 0 && drafts.length === 0 ? (
        <Card flush>
          <EmptyState
            icon={<Sparkles size={20} />}
            title="No skills yet"
            description="Teach Jarvis something above, or say “make a skill for …” in chat. Jarvis drafts it; you try it and save it."
          />
        </Card>
      ) : (
        <div className="space-y-8">
          {drafts.length > 0 && (
            <section aria-labelledby="skill-drafts">
              <h2 id="skill-drafts" className="mb-1 text-subheading text-text">
                Drafts
              </h2>
              <p className="mb-3 text-small text-text-muted">Jarvis drafted these in chat. They aren't used until you save them.</p>
              <ul className="space-y-3" aria-label="Drafts">
                {drafts.map((s) => (
                  <SkillCard key={s.id} hh={hh} skill={s} onEdit={() => setEditing(s)} onRemove={() => setRemoving(s)} />
                ))}
              </ul>
            </section>
          )}
          {skills.length > 0 && (
            <section aria-labelledby="skill-list">
              {drafts.length > 0 && (
                <h2 id="skill-list" className="mb-3 text-subheading text-text">
                  Saved
                </h2>
              )}
              <ul className="space-y-3" aria-label="Skills">
                {skills.map((s) => (
                  <SkillCard key={s.id} hh={hh} skill={s} onEdit={() => setEditing(s)} onRemove={() => setRemoving(s)} />
                ))}
              </ul>
            </section>
          )}
        </div>
      )}

      {editing && <EditDialog hh={hh} skill={editing} onClose={() => setEditing(null)} />}
      <Dialog
        open={removing !== null}
        onClose={() => !busy && setRemoving(null)}
        dismissible={!busy}
        title={removing ? (removing.saved ? `Delete ${removing.name}?` : `Discard the draft ${removing.name}?`) : undefined}
        description={
          removing?.visibility === 'household' ? 'It is shared, so it goes for everyone in the household.' : 'Jarvis stops using it.'
        }
        footer={
          <>
            <Button disabled={busy} onClick={() => setRemoving(null)}>
              Keep it
            </Button>
            <Button variant="danger" loading={busy} onClick={() => void remove()}>
              {removing?.saved ? 'Delete' : 'Discard'}
            </Button>
          </>
        }
      />
    </div>
  )
}

function SkillCard({ hh, skill: s, onEdit, onRemove }: { hh: string; skill: Skill; onEdit: () => void; onRemove: () => void }) {
  const qc = useQueryClient()
  const [trying, setTrying] = useState(false)
  const [sharing, setSharing] = useState(false)
  const [saving, setSaving] = useState(false)
  const blocked = s.missing.length > 0

  async function tryIt() {
    setTrying(true)
    try {
      const r = await trySkill(hh, s.id)
      toast.success(r.message)
    } catch (err) {
      toast.error(errorMessage(err, 'Could not try it'))
    } finally {
      setTrying(false)
    }
  }

  async function change(body: SkillChange, failed: string) {
    setSharing(true)
    try {
      await updateSkill(hh, s.id, body)
      await qc.invalidateQueries({ queryKey: ['skills', hh] })
    } catch (err) {
      toast.error(errorMessage(err, failed))
    } finally {
      setSharing(false)
    }
  }

  async function save() {
    setSaving(true)
    try {
      await updateSkill(hh, s.id, { saved: true })
      await qc.invalidateQueries({ queryKey: ['skills', hh] })
      toast.success(`${s.name} saved`)
    } catch (err) {
      toast.error(errorMessage(err, 'Could not save it'))
    } finally {
      setSaving(false)
    }
  }

  return (
    <li>
      <Card as="article" aria-label={s.name} flush className="overflow-hidden">
        <div className="flex flex-wrap items-start gap-3 px-4 pt-3">
          <div className="min-w-0 flex-1">
            <h3 className="text-body font-semibold text-text [overflow-wrap:anywhere]">{s.name}</h3>
            {!s.saved ? (
              <p className="mt-1.5">
                <Badge tone="warning">Draft</Badge>
              </p>
            ) : (
              <p className="mt-0.5 text-small text-text-muted">
                {s.mine
                  ? s.visibility === 'household'
                    ? 'Yours · shared with the family'
                    : 'Yours'
                  : `Shared with the family by ${s.owner_name || 'someone at home'}`}
              </p>
            )}
          </div>
          <div className="flex shrink-0 gap-1">
            {s.can_edit && (
              <Button size="icon" variant="ghost" aria-label={`Edit ${s.name}`} onClick={onEdit}>
                <Pencil size={16} aria-hidden />
              </Button>
            )}
            {s.can_edit && (
              <Button size="icon" variant="ghost" aria-label={s.saved ? `Delete ${s.name}` : `Discard ${s.name}`} onClick={onRemove}>
                <Trash2 size={16} aria-hidden />
              </Button>
            )}
          </div>
        </div>
        {blocked && (
          <div className="px-4 pt-3">
            <Alert tone="warning" title="Needs something you haven't connected">
              <ul className="list-disc pl-4">
                {s.missing.map((m) => (
                  <li key={m.what}>
                    {m.what} ({m.why})
                  </li>
                ))}
              </ul>
              <Link to="/connectors" className="mt-2 inline-block font-medium text-primary underline underline-offset-2">
                Add it on the Connectors page
              </Link>
            </Alert>
          </div>
        )}
        <Advanced summary="Instructions text, trigger phrases, sharing, what it may send" className="px-4 py-2">
        <dl className="space-y-3">
          {s.when_to_use && (
            <div>
              <dt className="text-small text-text-muted">When to use it</dt>
              <dd className="text-body text-text [overflow-wrap:anywhere]">{s.when_to_use}</dd>
            </div>
          )}
          {s.examples.length > 0 && (
            <div>
              <dt className="text-small text-text-muted">Ask like</dt>
              <dd>
                <ul className="flex flex-wrap gap-1.5 pt-1">
                  {s.examples.map((e) => (
                    <li key={e} className="rounded-pill bg-surface-alt px-2.5 py-0.5 text-small text-text [overflow-wrap:anywhere]">
                      “{e}”
                    </li>
                  ))}
                </ul>
              </dd>
            </div>
          )}
          <div>
            <dt className="text-small text-text-muted">Instructions</dt>
            <dd className="text-body whitespace-pre-line text-text [overflow-wrap:anywhere]">{s.instructions}</dd>
          </div>
        </dl>
          {s.mine && (
            <div className="flex flex-wrap items-center gap-x-5 gap-y-2">
              <Switch
                checked={s.may_send}
                disabled={sharing}
                onCheckedChange={(v) => void change({ may_send: v }, 'Could not change it')}
                label="May send to others"
              />
              {s.saved && (
                <Switch
                  checked={s.visibility === 'household'}
                  disabled={sharing}
                  onCheckedChange={(v) => void change({ visibility: v ? 'household' : 'private' }, 'Could not change sharing')}
                  label="Share with the family"
                />
              )}
            </div>
          )}
        </Advanced>
        <div className="flex flex-wrap items-center gap-2 border-t border-border px-4 py-2.5">
          <Button size="sm" icon={<Play size={14} aria-hidden />} loading={trying} disabled={blocked} onClick={() => void tryIt()}>
            Try it
          </Button>
          {!s.saved && (
            <Button size="sm" variant="primary" loading={saving} disabled={blocked} onClick={() => void save()}>
              Save
            </Button>
          )}
        </div>
      </Card>
    </li>
  )
}

/** TextArea is a multi-line field on the base components' frame and field style. */
function TextArea({ label, hint, value, rows, onChange }: { label: string; hint?: string; value: string; rows: number; onChange: (v: string) => void }) {
  const id = useId()
  return (
    <FieldFrame id={id} label={label} hint={hint}>
      <textarea id={id} rows={rows} className={cn(fieldControl, 'h-auto py-2')} value={value} onChange={(e) => onChange(e.target.value)} />
    </FieldFrame>
  )
}

function EditDialog({ hh, skill, onClose }: { hh: string; skill: Skill; onClose: () => void }) {
  const qc = useQueryClient()
  const [name, setName] = useState(skill.name)
  const [when, setWhen] = useState(skill.when_to_use)
  const [examples, setExamples] = useState(skill.examples.join('\n'))
  const [instructions, setInstructions] = useState(skill.instructions)
  const [change, setChange] = useState('')
  const [rewriting, setRewriting] = useState(false)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const ready = name.trim() !== '' && instructions.trim() !== ''

  async function rewrite() {
    setRewriting(true)
    setError('')
    try {
      const d = await reviseSkill(hh, skill.id, change.trim())
      setName(d.name)
      setWhen(d.when_to_use)
      setExamples(d.examples.join('\n'))
      setInstructions(d.instructions)
      setChange('')
      toast('Rewritten. Check it, then save.')
    } catch (err) {
      setError(errorMessage(err, 'Jarvis could not change it'))
    } finally {
      setRewriting(false)
    }
  }

  async function save() {
    setSaving(true)
    setError('')
    try {
      await updateSkill(hh, skill.id, {
        name: name.trim(),
        when_to_use: when.trim(),
        examples: examples
          .split('\n')
          .map((e) => e.trim())
          .filter(Boolean),
        instructions: instructions.trim(),
      })
      await qc.invalidateQueries({ queryKey: ['skills', hh] })
      toast.success(`${name.trim()} updated`)
      onClose()
    } catch (err) {
      setError(errorMessage(err, 'Could not save it'))
      setSaving(false)
    }
  }

  return (
    <Dialog
      open
      onClose={() => !saving && onClose()}
      dismissible={!saving}
      title={`Edit ${skill.name}`}
      description="Change it by hand, or describe the change and let Jarvis rewrite it."
      footer={
        <>
          <Button disabled={saving} onClick={onClose}>
            Cancel
          </Button>
          <Button variant="primary" type="submit" form="skill-form" loading={saving} disabled={!ready || rewriting}>
            Save changes
          </Button>
        </>
      }
    >
      <form
        id="skill-form"
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          if (ready) void save()
        }}
      >
        <div className="flex items-end gap-2">
          <Input
            wrapperClassName="flex-1"
            label="Describe the change"
            value={change}
            placeholder="e.g. also text me when the order is placed"
            onChange={(e) => setChange(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') {
                e.preventDefault()
                if (change.trim()) void rewrite()
              }
            }}
          />
          <Button icon={<Wand2 size={16} aria-hidden />} loading={rewriting} disabled={!change.trim()} onClick={() => void rewrite()}>
            Rewrite
          </Button>
        </div>
        <Input label="Name" maxLength={60} value={name} onChange={(e) => setName(e.target.value)} />
        <TextArea label="When to use it" rows={2} value={when} onChange={setWhen} />
        <TextArea label="Ways you'd ask" hint="One per line. Jarvis uses them to recognise when you mean this skill." rows={3} value={examples} onChange={setExamples} />
        <TextArea label="Instructions" rows={6} value={instructions} onChange={setInstructions} />
        {error && <Alert tone="danger">{error}</Alert>}
      </form>
    </Dialog>
  )
}
