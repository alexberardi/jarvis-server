import { useState } from 'react'
import { Link } from 'react-router-dom'
import { accountSignOut, type Account } from '@/api/accounts'
import { Button, Dialog, toast } from '@/components/ui'
import { errorMessage } from '@/lib/errors'
import { isGmail, signInState } from '@/lib/addonSetup'

interface AddonSignInRowProps {
  householdId: string
  pkg: string
  title: string
  account: Account
  /** The add-on's settings pick this sign-in. */
  used: boolean
  superuser: boolean
  disabled: boolean
  onConnect: () => void
  /** Already signed in, but the add-on is set to something else: choose this one. */
  onUse: () => void
  onSignedOut: () => void
}

/** AddonSignInRow is one provider's button on the Secrets page: the shared sign-in, for the person on it. */
export default function AddonSignInRow({ householdId, pkg, title, account: a, used, superuser, disabled, onConnect, onUse, onSignedOut }: AddonSignInRowProps) {
  const [leaving, setLeaving] = useState(false)
  const [busy, setBusy] = useState(false)
  const state = signInState(pkg, a)
  const name = isGmail(pkg, a.provider) ? 'Gmail' : a.label
  const again = state === 'needs-more' && !isGmail(pkg, a.provider)

  async function signOut() {
    setBusy(true)
    try {
      await accountSignOut(householdId, a.provider)
      toast(`Signed out of ${a.label}`)
      setLeaving(false)
      onSignedOut()
    } catch (err) {
      toast.error(errorMessage(err, 'Could not sign out'))
    } finally {
      setBusy(false)
    }
  }

  let line: string
  if (state === 'connected') line = used ? `Connected as ${a.email || `your ${a.label} account`}` : `Signed in as ${a.email || `your ${a.label} account`}, not used by ${title}`
  else if (again) line = `Sign in again: ${title} needs more access`
  else if (state === 'not-ready') line = `Signing in with ${a.label} isn’t set up on this Jarvis yet.`
  else line = `${a.label} asks you to approve. Jarvis never sees your ${a.label} password.`

  return (
    <li className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 py-3 first:pt-0 last:pb-0">
      <div className="min-w-0 flex-1 basis-60">
        <p className="text-subheading text-text">{name}</p>
        <p className="text-small break-words text-text-muted">{line}</p>
      </div>
      <div className="flex flex-wrap gap-2">
        {state === 'connected' && !used && (
          <Button size="sm" disabled={disabled} onClick={onUse}>
            Use {name}
          </Button>
        )}
        {(state === 'signed-out' || state === 'needs-more') && (
          <Button size="sm" variant="primary" disabled={disabled} onClick={onConnect}>
            {again ? 'Sign in again' : `Connect ${name}`}
          </Button>
        )}
        {state === 'not-ready' && superuser && (
          <Link className="text-small text-text underline" to="/accounts?advanced=accounts">
            Set it up in Accounts
          </Link>
        )}
        {a.signed_in && (
          <Button size="sm" variant="ghost" disabled={disabled} aria-label={`Sign out of ${a.label}`} onClick={() => setLeaving(true)}>
            Sign out
          </Button>
        )}
      </div>
      <Dialog
        open={leaving}
        onClose={() => !busy && setLeaving(false)}
        dismissible={!busy}
        title={`Sign out of ${a.label}?`}
        description="Every add-on that uses this sign-in stops working for you until you sign in again."
        footer={
          <>
            <Button disabled={busy} onClick={() => setLeaving(false)}>
              Stay signed in
            </Button>
            <Button variant="danger" loading={busy} onClick={() => void signOut()}>
              Sign out
            </Button>
          </>
        }
      />
    </li>
  )
}
