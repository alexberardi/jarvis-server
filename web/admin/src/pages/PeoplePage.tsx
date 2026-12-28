import { useState } from 'react'
import { Link } from 'react-router-dom'
import { Check, ChevronRight, Copy, Plus } from 'lucide-react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import {
  createInvite,
  listInvites,
  listMembers,
  removeMember,
  revokeInvite,
  ROLE_LABEL,
  setMemberRole,
  type HouseholdRole,
  type Invite,
  type Member,
} from '@/api/household'
import AccessTokens from '@/components/connectors/AccessTokens'
import ScreenAdvanced from '@/components/settings/ScreenAdvanced'
import { Badge, Button, Card, CardHeader, Dialog, ErrorState, Input, PageHeader, Select, SkeletonList } from '@/components/ui'
import { useAuth } from '@/hooks/useAuth'
import { errorMessage } from '@/lib/errors'
import { nameOf } from '@/lib/session'
import { formatServerTime, parseServerTime } from '@/lib/time'

const ROLES: HouseholdRole[] = ['admin', 'power_user', 'member', 'child', 'guest']

/** Each role in a line, on the member's row (docs/simple-setup/mockups/People.dc.html). */
const ROLE_SUMMARY: Record<string, string> = {
  admin: 'Can change everything',
  power_user: 'Can use everything and invite people',
  member: "Can use everything but can't change settings",
  child: "Child · can't buy things or change settings",
}

/** The exact permissions, under Advanced (N10, docs/SIMPLE-SETUP.md). */
const ROLE_DETAIL: Record<HouseholdRole, string> = {
  admin: 'Changes everything: people and their roles, the home’s settings, house rules and devices.',
  power_user: 'What a member can, and invites people (as anyone but an admin or a guest).',
  member: 'Talks to Jarvis and uses the home’s devices, routines, errands and inbox. Can’t change the home’s settings or its people.',
  child: 'Talks to Jarvis, plays music and keeps their own voice. Can’t buy things, change settings, use the phone line or reach adult content.',
  guest: 'Uses only what they were given (for example lights and music), until the end date you pick. Invite codes can’t make a guest: invite them, then change their role here.',
}

// The capability tags a guest's turn checks (internal/modules/cc/policy/scope.go).
// shortcut: copied by hand; read them from the server once it lists them.
const GUEST_SCOPES = ['lights', 'music', 'climate', 'locks', 'covers', 'timers', 'weather', 'time', 'fun', 'calculator', 'sports']
const scopeLabel = (s: string) => s.charAt(0).toUpperCase() + s.slice(1).replace(/_/g, ' ')

/** A guest's row: until when, and what they can use. */
function guestSummary(m: Member, now: number): string {
  const end = parseServerTime(m.expires_at)
  const date = m.expires_at ? formatServerTime(m.expires_at, { dateStyle: 'medium' }) : ''
  if (end && end.getTime() <= now) return `Guest · access ended ${date}`
  const scopes = m.scopes ?? []
  return `Guest until ${date} · ${scopes.length ? `can use ${scopes.join(' and ')}` : 'nothing picked yet'}`
}

/** The local YYYY-MM-DD of a server time, for a date input. */
function localDate(iso?: string | null): string {
  const d = parseServerTime(iso)
  if (!d) return ''
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
}

/**
 * PeoplePage is the People screen (docs/SIMPLE-SETUP.md, N10): who is in the household, each in a
 * line, an admin's Edit (role, a guest's end date and scopes, remove), invites, and under Advanced
 * each role's exact permissions and the access tokens. Auth enforces who may do what; the page only
 * hides controls the caller's role can't use.
 */
export default function PeoplePage() {
  const { activeHouseholdId: hh, households, state } = useAuth()
  const role = households.find((h) => h.id === hh)?.role ?? 'member'
  const isAdmin = role === 'admin' || role === 'owner'
  const canInvite = isAdmin || role === 'power_user'
  const belowMember = role === 'child' || role === 'guest' // cc refuses them access tokens (N10)

  return (
    <div className="mx-auto max-w-3xl space-y-4">
      <PageHeader title="People" description="Who lives here, who’s visiting, and what each of them can do." />
      <MembersCard id={hh} isAdmin={isAdmin} myId={state.user?.id} />
      {canInvite && <InvitesCard id={hh} />}
      <ScreenAdvanced screens={['people']}>
        <RolesCard />
        {!belowMember && <AccessTokens />}
        {state.user?.is_superuser && (
          <Link to="/admin/users" className="flex min-h-11 items-center justify-between gap-2 rounded-control border border-border px-4 py-2 text-body text-text hover:bg-surface-alt">
            <span>
              Every account on this Jarvis
              <span className="block text-small text-text-muted">Temporary passwords, turned-off accounts, other households</span>
            </span>
            <ChevronRight size={18} aria-hidden className="shrink-0 text-text-muted" />
          </Link>
        )}
      </ScreenAdvanced>
    </div>
  )
}

function RolesCard() {
  return (
    <section aria-labelledby="people-roles" className="space-y-2">
      <h2 id="people-roles" className="text-subheading text-text">
        What each role can do
      </h2>
      <dl className="divide-y divide-border rounded-control border border-border">
        {ROLES.map((r) => (
          <div key={r} className="px-3 py-2">
            <dt className="text-body font-medium text-text">{ROLE_LABEL[r]}</dt>
            <dd className="text-small text-text-muted">{ROLE_DETAIL[r]}</dd>
          </div>
        ))}
      </dl>
    </section>
  )
}

function MembersCard({ id, isAdmin, myId }: { id: string; isAdmin: boolean; myId?: number }) {
  const list = useQuery({ queryKey: ['household', id, 'members'], queryFn: () => listMembers(id), retry: false })
  const [editing, setEditing] = useState<Member | null>(null)
  const [now] = useState(() => Date.now())

  return (
    <Card as="section" aria-labelledby="people-members" flush className="overflow-hidden">
      <div className="px-4 pt-4 md:px-5 md:pt-5">
        <CardHeader id="people-members" title="Members" />
      </div>
      {list.isError ? (
        <ErrorState title="Couldn't load the members" message={errorMessage(list.error, 'Reload the page to try again.')} onRetry={() => list.refetch()} />
      ) : list.isLoading ? (
        <SkeletonList rows={3} label="Loading members" />
      ) : (
        <ul aria-label="Members" className="divide-y divide-border border-t border-border">
          {(list.data ?? []).map((m) => {
            const self = m.user_id === myId
            return (
              <li key={m.user_id} data-member={nameOf(m)} className="flex items-center gap-3 px-4 py-3 md:px-5">
                <span className="min-w-0 flex-1">
                  <span className="block text-body text-text">
                    {nameOf(m)}
                    {self && <span className="text-text-muted"> (you)</span>}
                  </span>
                  <span className="block text-small text-text-muted">{m.role === 'guest' ? guestSummary(m, now) : (ROLE_SUMMARY[m.role] ?? ROLE_LABEL[m.role] ?? m.role)}</span>
                </span>
                {isAdmin && !self ? (
                  <Button size="sm" aria-label={`Edit ${nameOf(m)}`} onClick={() => setEditing(m)}>
                    Edit
                  </Button>
                ) : (
                  <Badge tone={m.role === 'admin' ? 'primary' : 'neutral'}>{ROLE_LABEL[m.role] ?? m.role}</Badge>
                )}
              </li>
            )
          })}
        </ul>
      )}
      {editing && <EditMember id={id} member={editing} onClose={() => setEditing(null)} />}
    </Card>
  )
}

/** EditMember is an admin's Edit: the role, a guest's end date and scopes, and removing them. */
function EditMember({ id, member, onClose }: { id: string; member: Member; onClose: () => void }) {
  const qc = useQueryClient()
  const [role, setRole] = useState<HouseholdRole>(member.role)
  const [ends, setEnds] = useState(localDate(member.expires_at))
  const [scopes, setScopes] = useState<string[]>(member.scopes ?? [])
  const [busy, setBusy] = useState(false)
  const [removing, setRemoving] = useState(false)
  const name = nameOf(member)
  const guest = role === 'guest'
  const today = localDate(new Date().toISOString())
  const choices = [...new Set([...GUEST_SCOPES, ...(member.scopes ?? [])])] // keeps tags set elsewhere

  async function save() {
    setBusy(true)
    try {
      // The end of the picked day, in the browser's zone.
      await setMemberRole(id, member.user_id, role, guest ? { expires_at: new Date(`${ends}T23:59:59`).toISOString(), scopes } : undefined)
      await qc.invalidateQueries({ queryKey: ['household', id, 'members'] })
      toast.success(`${name} is now ${ROLE_LABEL[role].toLowerCase()}`)
      onClose()
    } catch (err) {
      toast.error(errorMessage(err, 'Could not change the role'))
    } finally {
      setBusy(false)
    }
  }

  async function remove() {
    setBusy(true)
    try {
      await removeMember(id, member.user_id)
      await qc.invalidateQueries({ queryKey: ['household', id, 'members'] })
      toast(`Removed ${name}`)
      onClose()
    } catch (err) {
      toast.error(errorMessage(err, 'Could not remove them'))
      setBusy(false)
    }
  }

  if (removing) {
    return (
      <Dialog
        open
        onClose={() => !busy && setRemoving(false)}
        dismissible={!busy}
        title={`Remove ${name}?`}
        description="They lose access to this household’s nodes, devices and settings. An invite brings them back."
        footer={
          <>
            <Button disabled={busy} onClick={() => setRemoving(false)}>
              Keep them
            </Button>
            <Button variant="danger" loading={busy} onClick={() => void remove()}>
              Remove
            </Button>
          </>
        }
      />
    )
  }

  return (
    <Dialog
      open
      onClose={() => !busy && onClose()}
      dismissible={!busy}
      title={`Edit ${name}`}
      footer={
        <>
          <Button variant="ghost" className="mr-auto text-danger" disabled={busy} aria-label={`Remove ${name}`} onClick={() => setRemoving(true)}>
            Remove
          </Button>
          <Button disabled={busy} onClick={onClose}>
            Cancel
          </Button>
          <Button variant="primary" loading={busy} disabled={guest && !(ends && ends >= today)} onClick={() => void save()}>
            Save
          </Button>
        </>
      }
    >
      <div className="space-y-4">
        <Select label="Role" value={role} onValueChange={(v) => setRole(v as HouseholdRole)} options={ROLES.map((r) => ({ value: r, label: ROLE_LABEL[r] }))} />
        <p className="text-small text-text-muted">{ROLE_DETAIL[role]}</p>
        {guest && (
          <>
            <Input label="Access ends" type="date" min={today} value={ends} onChange={(e) => setEnds(e.target.value)} />
            <fieldset className="space-y-2">
              <legend className="mb-1.5 text-small font-medium text-text">What they can use</legend>
              {choices.map((s) => (
                <label key={s} className="flex min-h-11 items-center gap-3 text-body text-text">
                  <input
                    type="checkbox"
                    className="size-4 accent-[var(--color-primary)]"
                    checked={scopes.includes(s)}
                    onChange={(e) => setScopes(e.target.checked ? [...scopes, s] : scopes.filter((x) => x !== s))}
                  />
                  {scopeLabel(s)}
                </label>
              ))}
            </fieldset>
          </>
        )}
      </div>
    </Dialog>
  )
}

const EXPIRY_OPTIONS = [1, 7, 30, 90].map((d) => ({ value: String(d), label: d === 1 ? '1 day' : `${d} days` }))
const USES_OPTIONS = [
  { value: '1', label: 'Once' },
  { value: '5', label: '5 people' },
  { value: '', label: 'No limit' },
]
// Auth refuses an invite code for an admin or a guest (a guest needs an end date: edit them after).
const INVITE_ROLES = (['member', 'child', 'power_user'] as const).map((r) => ({ value: r, label: ROLE_LABEL[r] }))

function InvitesCard({ id }: { id: string }) {
  const qc = useQueryClient()
  const key = ['household', id, 'invites']
  const list = useQuery({ queryKey: key, queryFn: () => listInvites(id), retry: false })
  const [role, setRole] = useState<HouseholdRole>('member')
  const [days, setDays] = useState('7')
  const [uses, setUses] = useState('1')
  const [creating, setCreating] = useState(false)
  const [made, setMade] = useState<Invite | null>(null)
  const [revoking, setRevoking] = useState<Invite | null>(null)
  const [busy, setBusy] = useState(false)
  // Only codes that still work: not revoked, not used up, not expired.
  const [now] = useState(() => Date.now()) // when the card opened; a code expiring meanwhile stays until reload
  const live = (list.data ?? []).filter(
    (i) => !i.revoked && (i.max_uses == null || i.use_count < i.max_uses) && !(i.expires_at && (parseServerTime(i.expires_at)?.getTime() ?? Infinity) <= now),
  )

  async function create() {
    setCreating(true)
    try {
      const inv = await createInvite(id, { default_role: role, expires_in_days: Number(days), max_uses: uses ? Number(uses) : null })
      setMade(inv)
      await qc.invalidateQueries({ queryKey: key })
    } catch (err) {
      toast.error(errorMessage(err, 'Could not make an invite'))
    } finally {
      setCreating(false)
    }
  }

  async function revoke() {
    if (!revoking) return
    setBusy(true)
    try {
      await revokeInvite(id, revoking.id)
      await qc.invalidateQueries({ queryKey: key })
      if (made?.id === revoking.id) setMade(null)
      toast(`Revoked ${revoking.code}`)
      setRevoking(null)
    } catch (err) {
      toast.error(errorMessage(err, 'Could not revoke it'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Card as="section" aria-labelledby="people-invites" className="space-y-4">
      <CardHeader
        id="people-invites"
        title="Invite someone"
        description="They enter the code when they sign up in the Jarvis Automation app, or under Join a household on Your home."
      />
      <div className="space-y-3">
        <div className="grid gap-3 sm:grid-cols-3">
          <Select label="Joins as" value={role} onValueChange={(v) => setRole(v as HouseholdRole)} options={INVITE_ROLES} />
          <Select label="Expires after" value={days} onValueChange={setDays} options={EXPIRY_OPTIONS} />
          <Select label="Can be used" value={uses} onValueChange={setUses} options={USES_OPTIONS} />
        </div>
        <Button icon={<Plus size={16} aria-hidden />} loading={creating} onClick={() => void create()}>
          New invite code
        </Button>
        {made && <NewCode invite={made} />}
      </div>
      {list.isError ? (
        <p className="text-small text-danger">{errorMessage(list.error, 'Couldn’t load the invites.')}</p>
      ) : live.length > 0 ? (
        <ul aria-label="Invite codes" className="divide-y divide-border rounded-control border border-border">
          {live.map((i) => (
            <li key={i.id} className="flex flex-wrap items-center gap-x-3 px-3 py-2">
              <code className="font-mono text-body tracking-wider text-text">{i.code}</code>
              {/* Under the code on a phone, beside it from sm. */}
              <span className="order-last basis-full text-small text-text-muted sm:order-none sm:basis-auto sm:flex-1">
                {[
                  ROLE_LABEL[i.default_role] ?? i.default_role,
                  i.max_uses ? `${i.use_count} of ${i.max_uses} used` : `${i.use_count} used`,
                  i.expires_at ? `expires ${formatServerTime(i.expires_at, { dateStyle: 'medium' })}` : null,
                ]
                  .filter(Boolean)
                  .join(' · ')}
              </span>
              <Button size="sm" variant="ghost" className="ml-auto" aria-label={`Revoke ${i.code}`} onClick={() => setRevoking(i)}>
                Revoke
              </Button>
            </li>
          ))}
        </ul>
      ) : (
        !list.isLoading && <p className="text-small text-text-muted">No open invites.</p>
      )}
      <Dialog
        open={revoking !== null}
        onClose={() => !busy && setRevoking(null)}
        dismissible={!busy}
        title={revoking ? `Revoke ${revoking.code}?` : 'Revoke?'}
        description="Nobody can join with it after this. People who already joined stay."
        footer={
          <>
            <Button disabled={busy} onClick={() => setRevoking(null)}>
              Keep it
            </Button>
            <Button variant="danger" loading={busy} onClick={() => void revoke()}>
              Revoke
            </Button>
          </>
        }
      />
    </Card>
  )
}

function NewCode({ invite }: { invite: Invite }) {
  const [copied, setCopied] = useState(false)
  async function copy() {
    try {
      await navigator.clipboard.writeText(invite.code)
      setCopied(true)
    } catch {
      toast.error('Could not copy; select the code instead')
    }
  }
  return (
    <div role="status" className="flex flex-wrap items-center gap-3 rounded-control bg-primary-soft px-4 py-3">
      {invite.qr_svg && (
        <figure className="flex basis-full flex-col items-start gap-1">
          {/* White behind the code in both themes: phone cameras read dark on light. */}
          <img
            src={`data:image/svg+xml;utf8,${encodeURIComponent(invite.qr_svg)}`}
            alt={`Invite code ${invite.code} for the Jarvis app`}
            className="size-40 shrink-0 rounded-control bg-white p-2"
          />
          <figcaption className="text-small text-text-muted">Scan with the Jarvis app to join, or type the code.</figcaption>
        </figure>
      )}
      <span className="text-small text-text">New code:</span>
      <code className="font-mono text-subheading tracking-wider text-primary select-all">{invite.code}</code>
      <Button size="sm" icon={copied ? <Check size={14} aria-hidden /> : <Copy size={14} aria-hidden />} onClick={() => void copy()}>
        {copied ? 'Copied' : 'Copy'}
      </Button>
    </div>
  )
}
