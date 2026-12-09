import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import {
  claimStranger,
  facesKey,
  getFaces,
  ignoreStranger,
  listStrangers,
  saveStranger,
  saveStrangerToGuest,
  splitFace,
  strangerFaces,
  strangersKey,
  type FaceGuest,
  type Stranger,
} from '@/api/faces'
import { listMembers, type Member } from '@/api/household'
import { Button, Dialog, EmptyState, ErrorState, Input, Select, SkeletonList } from '@/components/ui'
import { errorMessage } from '@/lib/errors'
import { timeAgo } from '@/lib/time'
import FacePicture from './FacePicture'

const visits = (n: number) => (n === 1 ? 'Seen once' : `Seen ${n} times`)

const orList = new Intl.ListFormat('en', { type: 'disjunction' })
/** guessList is an unsure face's guesses as a question: "Nana or Alex?". */
const guessList = (s: Stranger) => orList.format(s.guesses.map((g) => g.name)) + '?'

/**
 * PeopleYouMayKnow lists the faces the cameras saw that aren't a member or guest, one entry per
 * person however many visits (docs/cc/faces.md; door D7, D8). Every member sees it (D3) and may
 * say "That's me" (D1); household admins save someone as a guest or to a member ("This is…"),
 * forget them, or split off a face that isn't the same person. A face Jarvis wasn't sure of at the
 * door (decision 2026-12-07-light-aware-faces) asks "Who was this?" with its closest guesses;
 * the same actions resolve it.
 */
export default function PeopleYouMayKnow({ hh, isAdmin, onChanged }: { hh: string; isAdmin: boolean; onChanged: () => void }) {
  const qc = useQueryClient()
  const list = useQuery({ queryKey: strangersKey(hh), queryFn: () => listStrangers(hh), retry: false })
  const [saving, setSaving] = useState<Stranger | null>(null)
  const [naming, setNaming] = useState<Stranger | null>(null)
  const [ignoring, setIgnoring] = useState<Stranger | null>(null)
  const [looking, setLooking] = useState<Stranger | null>(null)
  const [busy, setBusy] = useState(false)

  async function act(fn: () => Promise<unknown>, done: string, fail: string) {
    setBusy(true)
    try {
      await fn()
      await qc.invalidateQueries({ queryKey: strangersKey(hh) })
      onChanged()
      toast.success(done)
      return true
    } catch (err) {
      toast.error(errorMessage(err, fail))
      return false
    } finally {
      setBusy(false)
    }
  }

  if (list.isPending) return <SkeletonList rows={2} />
  if (list.isError)
    return <ErrorState title="Couldn't load People you may know" message={errorMessage(list.error, 'Try again.')} onRetry={() => list.refetch()} />
  if (list.data.length === 0)
    return <EmptyState title="No one new yet" description="Faces your cameras see that aren't a member or guest show up here, one entry per person." />

  return (
    <>
      <ul className="divide-y divide-border" aria-label="People you may know">
        {list.data.map((s, i) => {
          const label = `Person ${i + 1}`
          return (
            <li key={s.id} className="flex flex-wrap items-center gap-3 py-3">
              <button
                type="button"
                className="rounded-control focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary"
                onClick={() => setLooking(s)}
                aria-label={`${label}: show all ${s.faces} faces`}
              >
                <FacePicture hh={hh} faceId={s.face_id} label={label} size={56} />
              </button>
              <div className="min-w-0 flex-1">
                {s.guesses.length > 0 ? (
                  <>
                    <p className="text-body font-medium text-text">Who was this?</p>
                    <p className="text-body text-text">{guessList(s)}</p>
                  </>
                ) : (
                  <p className="text-body font-medium text-text">{visits(s.visits)}</p>
                )}
                <p className="text-caption text-text-muted">Last {timeAgo(s.last_seen)}</p>
              </div>
              <div className="flex flex-wrap gap-2">
                <Button size="sm" variant="ghost" disabled={busy} onClick={() => void act(() => claimStranger(hh, s.id), 'Added to your face', "Couldn't add it to your face")}>
                  That’s me
                </Button>
                {isAdmin && (
                  <>
                    <Button size="sm" variant="secondary" disabled={busy} onClick={() => setNaming(s)}>
                      This is…
                    </Button>
                    <Button size="sm" disabled={busy} onClick={() => setSaving(s)}>
                      Save as guest
                    </Button>
                    <Button size="sm" variant="ghost" disabled={busy} onClick={() => setIgnoring(s)}>
                      Forget
                    </Button>
                  </>
                )}
              </div>
            </li>
          )
        })}
      </ul>

      <SaveGuestDialog
        key={saving?.id} // a fresh name and pick for each entry
        stranger={saving}
        hh={hh}
        busy={busy}
        onClose={() => setSaving(null)}
        onSave={async (to) => {
          if (!saving) return
          const ok =
            typeof to === 'string'
              ? await act(() => saveStranger(hh, saving.id, to), `Saved ${to} as a guest`, "Couldn't save the guest")
              : await act(() => saveStrangerToGuest(hh, saving.id, to.id), `Saved to ${to.name}`, "Couldn't save it to them")
          if (ok) setSaving(null)
        }}
      />
      <SaveMemberDialog
        key={naming?.id} // a fresh pick for each entry
        stranger={naming}
        hh={hh}
        busy={busy}
        onClose={() => setNaming(null)}
        onSave={async (m) => {
          if (naming && (await act(() => claimStranger(hh, naming.id, m.user_id), `Saved to ${memberName(m)}`, "Couldn't save it to them")))
            setNaming(null)
        }}
      />
      <Dialog
        open={ignoring !== null}
        onClose={() => setIgnoring(null)}
        title="Forget this person?"
        description="Their faces, pictures and visits are deleted now. If they come back, they'll show up here again."
        footer={
          <>
            <Button variant="ghost" onClick={() => setIgnoring(null)} disabled={busy}>
              Cancel
            </Button>
            <Button
              variant="danger"
              loading={busy}
              onClick={async () => {
                if (ignoring && (await act(() => ignoreStranger(hh, ignoring.id), 'Forgotten', "Couldn't forget them"))) setIgnoring(null)
              }}
            >
              Forget
            </Button>
          </>
        }
      />
      <GroupDialog
        hh={hh}
        stranger={looking}
        isAdmin={isAdmin}
        onClose={() => setLooking(null)}
        onSplit={async (faceId) => {
          if (await act(() => splitFace(hh, faceId), 'Moved to its own entry', "Couldn't move it")) setLooking(null)
        }}
      />
    </>
  )
}

const NEW_GUEST = 'new'

/**
 * SaveGuestDialog saves a stranger as a new guest by name, or to a guest who already exists: a
 * returning guest whose new faces didn't match, so they don't become a second guest.
 */
function SaveGuestDialog({
  stranger,
  hh,
  busy,
  onClose,
  onSave,
}: {
  stranger: Stranger | null
  hh: string
  busy: boolean
  onClose: () => void
  /** A new guest's name, or the existing guest. */
  onSave: (to: string | FaceGuest) => void
}) {
  // The card above already loaded the guests; this reads the same cache.
  const guests = useQuery({ queryKey: facesKey(hh), queryFn: () => getFaces(hh), enabled: stranger !== null, retry: false }).data?.guests ?? []
  const [picked, setPicked] = useState(NEW_GUEST)
  const [name, setName] = useState('')
  const guest = guests.find((g) => g.id === picked)
  const to = guest ?? name.trim()
  const valid = to !== ''
  return (
    <Dialog
      open={stranger !== null}
      onClose={onClose}
      title="Save as a guest"
      description="Jarvis names them on their next visit."
      footer={
        <>
          <Button variant="ghost" onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button variant="primary" loading={busy} disabled={!valid} onClick={() => onSave(to)}>
            Save
          </Button>
        </>
      }
    >
      <form
        className="flex items-start gap-3"
        onSubmit={(e) => {
          e.preventDefault()
          if (valid) onSave(to)
        }}
      >
        {stranger && <FacePicture hh={hh} faceId={stranger.face_id} label="Their face" size={56} />}
        <div className="flex min-w-0 flex-1 flex-col gap-3">
          {guests.length > 0 && (
            <Select
              label="Guest"
              options={[{ value: NEW_GUEST, label: 'A new guest' }, ...guests.map((g) => ({ value: g.id, label: g.name }))]}
              value={guest ? picked : NEW_GUEST}
              onValueChange={setPicked}
            />
          )}
          {!guest && <Input label="Name" value={name} onChange={(e) => setName(e.target.value)} maxLength={100} autoComplete="off" />}
        </div>
      </form>
    </Dialog>
  )
}

const memberName = (m: Member) => m.display_name || m.username

/**
 * SaveMemberDialog is an admin's "This is [member]" (decision 2026-12-07-door-face-signal point
 * 4): the face becomes that member's, and they are told and can remove it.
 */
function SaveMemberDialog({
  stranger,
  hh,
  busy,
  onClose,
  onSave,
}: {
  stranger: Stranger | null
  hh: string
  busy: boolean
  onClose: () => void
  onSave: (m: Member) => void
}) {
  const members = useQuery({ queryKey: ['household', hh, 'members'], queryFn: () => listMembers(hh), enabled: stranger !== null, retry: false })
  const [picked, setPicked] = useState('')
  const member = members.data?.find((m) => String(m.user_id) === picked)
  return (
    <Dialog
      open={stranger !== null}
      onClose={onClose}
      title="Who is this?"
      description="Jarvis recognises them as this member from now on. They get a notification and can remove the face if it isn't them."
      footer={
        <>
          <Button variant="ghost" onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button variant="primary" loading={busy} disabled={!member} onClick={() => member && onSave(member)}>
            Save
          </Button>
        </>
      }
    >
      <div className="flex items-center gap-3">
        {stranger && <FacePicture hh={hh} faceId={stranger.face_id} label="Their face" size={56} />}
        {members.isError ? (
          <ErrorState title="Couldn't load the members" message={errorMessage(members.error, 'Try again.')} onRetry={() => members.refetch()} />
        ) : (
          <Select
            label="Member"
            placeholder={members.isPending ? 'Loading…' : 'Pick a member'}
            options={(members.data ?? []).map((m) => ({ value: String(m.user_id), label: memberName(m) }))}
            value={picked}
            onValueChange={setPicked}
            disabled={members.isPending}
            wrapperClassName="flex-1"
          />
        )}
      </div>
    </Dialog>
  )
}

/** GroupDialog shows every face of one entry; an admin moves a face that isn't the same person out. */
function GroupDialog({
  hh,
  stranger,
  isAdmin,
  onClose,
  onSplit,
}: {
  hh: string
  stranger: Stranger | null
  isAdmin: boolean
  onClose: () => void
  onSplit: (faceId: number) => void
}) {
  const faces = useQuery({
    queryKey: ['faces', hh, 'group', stranger?.id],
    queryFn: () => strangerFaces(hh, stranger!.id),
    enabled: stranger !== null,
    retry: false,
  })
  return (
    <Dialog
      open={stranger !== null}
      onClose={onClose}
      title="Faces seen"
      description={isAdmin ? 'If one of these is someone else, move it to its own entry.' : undefined}
      footer={
        <Button variant="ghost" onClick={onClose}>
          Close
        </Button>
      }
    >
      {faces.isPending ? (
        <SkeletonList rows={1} />
      ) : faces.isError ? (
        <ErrorState title="Couldn't load the faces" message={errorMessage(faces.error, 'Try again.')} onRetry={() => faces.refetch()} />
      ) : (
        <ul className="grid grid-cols-2 gap-3 sm:grid-cols-3">
          {faces.data.map((f, i) => (
            <li key={f.id} className="flex flex-col items-center gap-2">
              <FacePicture hh={hh} faceId={f.id} label={`Face ${i + 1}`} size={96} />
              <span className="text-caption text-text-muted">{timeAgo(f.seen_at)}</span>
              {isAdmin && faces.data.length > 1 && (
                <Button size="sm" variant="ghost" onClick={() => onSplit(f.id)}>
                  Not the same person
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
    </Dialog>
  )
}
