import { useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import {
  addGuest,
  enrolMe,
  facesKey,
  strangersKey,
  forgetLearnedFaces,
  forgetMe,
  getFaces,
  setFaceLearning,
  putFaces,
  removeAddedFaces,
  removeGuest,
  type AddedFaces,
  type EnrolResult,
  type FaceGuest,
  type FacesState,
  type FacesUpdate,
} from '@/api/faces'
import { formatServerTime } from '@/lib/time'
import { Alert, Button, Card, CardHeader, Dialog, ErrorState, Input, Select, SkeletonList, Switch } from '@/components/ui'
import { errorMessage } from '@/lib/errors'
import FacePicture from './FacePicture'
import FacesWarningDialog from './FacesWarningDialog'
import PeopleYouMayKnow from './PeopleYouMayKnow'

const DAYS = [7, 14, 30, 90, 365].map((d) => ({ value: String(d), label: d === 365 ? 'A year' : `${d} days` }))

/** The server's reasons a photo couldn't be used (porch_faces.go, faces/quality.go), said plainly. */
const PROBLEMS: Record<string, string> = {
  'no face': 'No face found',
  'more than one face': 'More than one face: use a photo of just this person',
  'too small': 'Face too small: move closer or crop the photo',
  'turned away': 'Turned too far: face the camera a bit more',
  'too blurred': 'Too blurry: hold still in good light',
}

/** problemsText says which photos couldn't be used and why ("Photo 2: Too blurry: …"). */
function problemsText(r: Pick<EnrolResult, 'problems'>): string[] {
  return Object.entries(r.problems ?? {})
    .sort(([a], [b]) => Number(a) - Number(b))
    .map(([n, why]) => `Photo ${n}: ${PROBLEMS[why] ?? why}`)
}

/** The 422's per-photo problems, when enrolment found no usable face. */
function enrolProblems(err: unknown): string[] {
  const data = (err as { response?: { data?: { problems?: Record<string, string> } } })?.response?.data
  return data?.problems ? problemsText({ problems: data.problems }) : []
}

/**
 * FacialRecognitionCard is the household's facial recognition (docs/cc/faces.md), as in mobile's
 * Household settings: the switch (admins, after the D4 warning), People you may know and how
 * long unreviewed faces are kept, the member's own face, the guests and the strangers to review.
 * The server enforces every rule; this only hides what the caller's role can't use.
 */
export default function FacialRecognitionCard({ hh, isAdmin }: { hh: string; isAdmin: boolean }) {
  const qc = useQueryClient()
  const state = useQuery({ queryKey: facesKey(hh), queryFn: () => getFaces(hh), retry: false })
  const [warning, setWarning] = useState(false)
  const [busy, setBusy] = useState(false)
  const refresh = () => qc.invalidateQueries({ queryKey: facesKey(hh) })

  async function update(st: FacesState, change: Partial<FacesUpdate>, done: string) {
    setBusy(true)
    try {
      const next = await putFaces(hh, { enabled: st.enabled, strangers: st.strangers, unreviewed_days: st.unreviewed_days, ...change })
      qc.setQueryData(facesKey(hh), next)
      await qc.invalidateQueries({ queryKey: strangersKey(hh) })
      toast.success(done)
      return true
    } catch (err) {
      toast.error(errorMessage(err, "Couldn't save facial recognition"))
      return false
    } finally {
      setBusy(false)
    }
  }

  return (
    <Card as="section" aria-labelledby="household-faces" className="space-y-5">
      <CardHeader
        id="household-faces"
        title="Facial recognition"
        description="Jarvis names household members and guests your cameras see. Faces stay on your Jarvis server."
      />
      {state.isPending ? (
        <SkeletonList rows={2} />
      ) : state.isError ? (
        <ErrorState title="Couldn't load facial recognition" message={errorMessage(state.error, 'Reload the page to try again.')} onRetry={() => state.refetch()} />
      ) : (
        <>
          {isAdmin && !state.data.models_installed && (
            <Alert tone="warning" title="The face models aren't installed">
              Install Face finding and Face recognition on the <Link to="/admin/brain" className="underline">Jarvis's brain page</Link> first.
            </Alert>
          )}
          {isAdmin ? (
            <div className="space-y-4">
              <Switch
                label="Recognise faces"
                description={state.data.enabled ? 'On. Turn it on for each camera in its settings.' : 'Off for the whole household.'}
                checked={state.data.enabled}
                disabled={busy}
                onCheckedChange={(on) => {
                  if (on && !state.data.accepted) setWarning(true)
                  else void update(state.data, { enabled: on }, on ? 'Facial recognition is on' : 'Facial recognition is off')
                }}
              />
              {state.data.enabled && (
                <>
                  <Switch
                    label="People you may know"
                    description="Keep the faces of people who aren't members or guests, so you can name or forget them. Off: only members and guests are recognised."
                    checked={state.data.strangers}
                    disabled={busy}
                    onCheckedChange={(on) => void update(state.data, { strangers: on }, on ? 'People you may know is on' : 'People you may know is off')}
                  />
                  {state.data.strangers && (
                    <Select
                      label="Forget faces no one reviewed after"
                      options={DAYS}
                      value={String(state.data.unreviewed_days)}
                      disabled={busy}
                      onValueChange={(v) => void update(state.data, { unreviewed_days: Number(v) }, 'Saved')}
                      wrapperClassName="max-w-xs"
                    />
                  )}
                </>
              )}
            </div>
          ) : (
            <p className="text-small text-text-muted">
              {state.data.enabled ? 'On for this household.' : 'Off. A household admin can turn it on.'}
            </p>
          )}

          <MyFace
            hh={hh}
            count={state.data.my_faces}
            added={state.data.added_faces ?? []}
            learned={state.data.learned_faces ?? 0}
            learn={state.data.learn ?? true}
            onChanged={refresh}
          />
          <Guests hh={hh} guests={state.data.guests} isAdmin={isAdmin} onChanged={refresh} />

          {state.data.enabled && state.data.strangers && (
            <section aria-labelledby="faces-strangers" className="space-y-2">
              <h3 id="faces-strangers" className="text-subheading text-text">
                People you may know
              </h3>
              <PeopleYouMayKnow hh={hh} isAdmin={isAdmin} onChanged={refresh} />
            </section>
          )}

          <FacesWarningDialog
            open={warning}
            busy={busy}
            onClose={() => setWarning(false)}
            onAccept={async (region) => {
              if (await update(state.data, { enabled: true, accept_warning: true, region }, 'Facial recognition is on')) setWarning(false)
            }}
          />
        </>
      )}
    </Card>
  )
}

/** PhotoButton picks up to five photos and hands them over. */
function PhotoButton({ label, busy, onPick, variant = 'secondary' }: { label: string; busy: boolean; onPick: (files: File[]) => void; variant?: 'secondary' | 'primary' }) {
  const input = useRef<HTMLInputElement>(null)
  return (
    <>
      <input
        ref={input}
        type="file"
        accept="image/jpeg,image/png"
        multiple
        hidden
        aria-hidden
        tabIndex={-1}
        onChange={(e) => {
          const files = Array.from(e.target.files ?? []).slice(0, 5)
          e.target.value = ''
          if (files.length) onPick(files)
        }}
      />
      <Button size="sm" variant={variant} loading={busy} onClick={() => input.current?.click()}>
        {label}
      </Button>
    </>
  )
}

/**
 * MyFace is the member's own enrolment (D1): a few clear photos, which aren't kept. Faces an admin
 * saved to them from People you may know are listed apart, each removable on its own. Faces learned
 * at the door (descriptions only) have their own switch and can be forgotten without the rest.
 */
function MyFace({
  hh,
  count,
  added,
  learned,
  learn,
  onChanged,
}: {
  hh: string
  count: number
  added: AddedFaces[]
  learned: number
  learn: boolean
  onChanged: () => void
}) {
  const [busy, setBusy] = useState<string | null>(null) // 'add', 'delete', 'learn', 'forget-learned' or the added faces' id being removed

  async function switchLearning(on: boolean) {
    setBusy('learn')
    try {
      await setFaceLearning(hh, on)
      toast.success(on ? 'Jarvis will learn your face at the door' : 'Jarvis won’t learn your face at the door')
      onChanged()
    } catch (err) {
      toast.error(errorMessage(err, "Couldn't save"))
    } finally {
      setBusy(null)
    }
  }

  async function forgetLearned() {
    setBusy('forget-learned')
    try {
      await forgetLearnedFaces(hh)
      toast.success('Learned faces forgotten')
      onChanged()
    } catch (err) {
      toast.error(errorMessage(err, "Couldn't forget the learned faces"))
    } finally {
      setBusy(null)
    }
  }

  async function removeAdded(a: AddedFaces) {
    setBusy(a.id)
    try {
      await removeAddedFaces(hh, a.id)
      toast.success('Removed')
      onChanged()
    } catch (err) {
      toast.error(errorMessage(err, "Couldn't remove it"))
    } finally {
      setBusy(null)
    }
  }
  const [problems, setProblems] = useState<string[]>([])
  const [confirm, setConfirm] = useState(false)

  async function add(files: File[]) {
    setBusy('add')
    setProblems([])
    try {
      const r = await enrolMe(hh, files)
      setProblems(problemsText(r))
      toast.success(r.added === 1 ? 'Added 1 photo of you' : `Added ${r.added} photos of you`)
      onChanged()
    } catch (err) {
      const p = enrolProblems(err)
      setProblems(p)
      if (!p.length) toast.error(errorMessage(err, "Couldn't add the photos"))
    } finally {
      setBusy(null)
    }
  }

  async function forget() {
    setBusy('delete')
    try {
      await forgetMe(hh)
      toast.success('Your face data is deleted')
      setConfirm(false)
      onChanged()
    } catch (err) {
      toast.error(errorMessage(err, "Couldn't delete your face data"))
    } finally {
      setBusy(null)
    }
  }

  return (
    <section aria-labelledby="faces-me" className="space-y-2">
      <h3 id="faces-me" className="text-subheading text-text">
        Your face
      </h3>
      <p className="text-small text-text-muted">
        {count === 0
          ? 'Add three clear photos of yourself: facing the camera, then with your head turned just a little to the left and just a little to the right. Jarvis keeps only a description of your face, not the photos.'
          : `${count === 1 ? '1 photo' : `${count} photos`} of you. Add more if Jarvis doesn't recognise you.`}
      </p>
      <div className="flex flex-wrap gap-2">
        <PhotoButton label={count ? 'Add photos' : 'Add photos of me'} busy={busy === 'add'} onPick={(f) => void add(f)} variant={count ? 'secondary' : 'primary'} />
        {count > 0 && (
          <Button size="sm" variant="ghost" onClick={() => setConfirm(true)} disabled={busy !== null}>
            Delete my face data
          </Button>
        )}
      </div>
      {(count > 0 || learned > 0) && (
        <div className="space-y-2 pt-2">
          <Switch
            label="Learn my face at the door"
            description="When a camera recognises you clearly, Jarvis keeps a description of how you looked, never the picture, so it knows you in other light. It keeps the 12 newest."
            checked={learn}
            disabled={busy !== null}
            onCheckedChange={(on) => void switchLearning(on)}
          />
          {learned > 0 && (
            <div className="flex flex-wrap items-center gap-3">
              <p className="min-w-0 grow basis-60 text-small text-text-muted">
                {learned === 1 ? '1 face' : `${learned} faces`} learned at the door. Forgetting removes only these, not what you added yourself.
              </p>
              <Button size="sm" variant="ghost" loading={busy === 'forget-learned'} disabled={busy !== null && busy !== 'forget-learned'} onClick={() => void forgetLearned()}>
                Forget learned faces
              </Button>
            </div>
          )}
        </div>
      )}
      {added.length > 0 && (
        <ul className="divide-y divide-border" aria-label="Faces added by others">
          {added.map((a) => (
            <li key={a.id} className="flex flex-wrap items-center gap-3 py-2">
              <p className="min-w-0 flex-1 text-small text-text">
                {a.by_name || 'A household admin'} added {a.faces === 1 ? '1 face' : `${a.faces} faces`} from the door to you,{' '}
                {formatServerTime(a.at, { dateStyle: 'medium' })}.{' '}
                <span className="text-text-muted">Not you? Remove it.</span>
              </p>
              <Button size="sm" variant="ghost" loading={busy === a.id} disabled={busy !== null && busy !== a.id} onClick={() => void removeAdded(a)}>
                Remove
              </Button>
            </li>
          ))}
        </ul>
      )}
      {problems.length > 0 && (
        <Alert tone="warning" title="Some photos couldn't be used">
          <ul>{problems.map((p) => <li key={p}>{p}</li>)}</ul>
        </Alert>
      )}
      <Dialog
        open={confirm}
        onClose={() => setConfirm(false)}
        title="Delete your face data?"
        description="Jarvis forgets your face and your visits it recorded. You won't be recognised until you add photos again."
        footer={
          <>
            <Button variant="ghost" onClick={() => setConfirm(false)} disabled={busy !== null}>
              Cancel
            </Button>
            <Button variant="danger" loading={busy === 'delete'} onClick={() => void forget()}>
              Delete
            </Button>
          </>
        }
      />
    </section>
  )
}

/** Guests are named people who aren't members (door D4); only admins add or remove them (D5). */
function Guests({ hh, guests, isAdmin, onChanged }: { hh: string; guests: FaceGuest[]; isAdmin: boolean; onChanged: () => void }) {
  const [adding, setAdding] = useState(false)
  const [name, setName] = useState('')
  const [photos, setPhotos] = useState<File[]>([])
  const [problems, setProblems] = useState<string[]>([])
  const [removing, setRemoving] = useState<FaceGuest | null>(null)
  const [busy, setBusy] = useState(false)
  if (!isAdmin && guests.length === 0) return null

  function close() {
    setAdding(false)
    setName('')
    setPhotos([])
    setProblems([])
  }

  async function add() {
    setBusy(true)
    setProblems([])
    try {
      const r = await addGuest(hh, name.trim(), photos)
      toast.success(`Added ${name.trim()}`)
      onChanged()
      const p = problemsText(r)
      if (p.length) toast.warning(p.join('. '))
      close()
    } catch (err) {
      const p = enrolProblems(err)
      setProblems(p)
      if (!p.length) toast.error(errorMessage(err, "Couldn't add the guest"))
    } finally {
      setBusy(false)
    }
  }

  async function remove() {
    if (!removing) return
    setBusy(true)
    try {
      await removeGuest(hh, removing.id)
      toast.success(`Removed ${removing.name}`)
      setRemoving(null)
      onChanged()
    } catch (err) {
      toast.error(errorMessage(err, "Couldn't remove the guest"))
    } finally {
      setBusy(false)
    }
  }

  return (
    <section aria-labelledby="faces-guests" className="space-y-2">
      <h3 id="faces-guests" className="text-subheading text-text">
        Guests
      </h3>
      {guests.length === 0 ? (
        <p className="text-small text-text-muted">No guests yet. Add someone who visits often, or save someone from People you may know.</p>
      ) : (
        <ul className="divide-y divide-border">
          {guests.map((g) => (
            <li key={g.id} className="flex items-center gap-3 py-2">
              <FacePicture hh={hh} faceId={g.face_id} label={g.name} size={40} />
              <span className="min-w-0 flex-1 truncate text-body text-text">{g.name}</span>
              {isAdmin && (
                <Button size="sm" variant="ghost" onClick={() => setRemoving(g)}>
                  Remove
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
      {isAdmin && (
        <Button size="sm" onClick={() => setAdding(true)}>
          Add a guest
        </Button>
      )}
      <Dialog
        open={adding}
        onClose={close}
        title="Add a guest"
        description="A name and a few clear photos of their face."
        footer={
          <>
            <Button variant="ghost" onClick={close} disabled={busy}>
              Cancel
            </Button>
            <Button variant="primary" loading={busy} disabled={!name.trim() || photos.length === 0} onClick={() => void add()}>
              Add
            </Button>
          </>
        }
      >
        <div className="space-y-3">
          <Input label="Name" value={name} onChange={(e) => setName(e.target.value)} maxLength={100} autoComplete="off" />
          <div className="flex flex-wrap items-center gap-3">
            <PhotoButton label={photos.length ? 'Choose other photos' : 'Choose photos'} busy={false} onPick={setPhotos} />
            <span className="text-caption text-text-muted">{photos.length ? `${photos.length} chosen` : 'Up to five'}</span>
          </div>
          {problems.length > 0 && (
            <Alert tone="warning" title="No photo had a clear face">
              <ul>{problems.map((p) => <li key={p}>{p}</li>)}</ul>
            </Alert>
          )}
        </div>
      </Dialog>
      <Dialog
        open={removing !== null}
        onClose={() => setRemoving(null)}
        title={removing ? `Remove ${removing.name}?` : 'Remove?'}
        description="Their faces, pictures and visits are deleted now."
        footer={
          <>
            <Button variant="ghost" onClick={() => setRemoving(null)} disabled={busy}>
              Cancel
            </Button>
            <Button variant="danger" loading={busy} onClick={() => void remove()}>
              Remove
            </Button>
          </>
        }
      />
    </section>
  )
}
