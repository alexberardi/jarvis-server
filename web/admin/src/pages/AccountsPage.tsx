import { useEffect, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useSearchParams } from 'react-router-dom'
import { KeyRound } from 'lucide-react'
import { accountSetHome, accountSignIn, accountSignOut, cancelAccount, confirmAccount, getPendingAccount, listAccounts, type Account } from '@/api/accounts'
import ScreenAdvanced from '@/components/settings/ScreenAdvanced'
import { Button, Card, Dialog, ErrorState, List, ListItem, PageHeader, SkeletonList, toast } from '@/components/ui'
import { useAuth } from '@/hooks/useAuth'
import { errorMessage } from '@/lib/errors'
import { plainScopes } from '@/lib/scopes'

function describe(a: Account): string {
  if (!a.ready && !a.signed_in) return 'Not set up yet'
  if (!a.signed_in) return a.home_set ? "Not signed in · speakers use the home's account for you" : 'Not signed in'
  const what = plainScopes(a.scopes)
  const who = [a.email || 'Signed in', what, a.home && "the home's account"].filter(Boolean).join(' · ')
  return a.needs_more ? `${who} · an add-on needs more access` : who
}

/**
 * AccountsPage is Accounts (docs/SIMPLE-SETUP.md N1, N11): the caller's own Google, Microsoft and
 * Spotify sign-ins, one each, shared by every add-on that asks for them. Each person connects their
 * own; an admin can make their Spotify the home's, which shared speakers play as for anyone who
 * hasn't signed in. The client IDs and the OAuth relay addresses are under Advanced (superusers).
 */
export default function AccountsPage() {
  const { activeHouseholdId: hh, households, state } = useAuth()
  const superuser = Boolean(state.user?.is_superuser)
  const role = households.find((h) => h.id === hh)?.role
  const isAdmin = role === 'admin' || role === 'owner' // cc checks it again
  const qc = useQueryClient()
  const key = ['accounts', hh]
  const list = useQuery({ queryKey: key, queryFn: () => listAccounts(hh), retry: false })
  const [leaving, setLeaving] = useState<Account | null>(null)
  const [busy, setBusy] = useState(false)
  const watch = useRef<number | undefined>(undefined)
  useEffect(() => () => window.clearInterval(watch.current), [])

  const reload = () => qc.invalidateQueries({ queryKey: key })

  // A sign-in comes back here with ?confirm=: nothing is stored until this member links it, so a
  // sign-in link someone else sent can't put this person's account under theirs.
  const [params, setParams] = useSearchParams()
  const confirm = params.get('confirm')
  const pending = useQuery({ queryKey: ['accounts', hh, 'pending', confirm], queryFn: () => getPendingAccount(hh, confirm!), enabled: Boolean(confirm), retry: false })
  const [linking, setLinking] = useState(false)
  const doneConfirming = () =>
    setParams(
      (p) => {
        p.delete('confirm')
        return p
      },
      { replace: true },
    )
  useEffect(() => {
    if (!pending.isError) return
    toast.error(errorMessage(pending.error, 'Could not finish the sign-in'))
    doneConfirming()
    // eslint-disable-next-line react-hooks/exhaustive-deps -- once per failed lookup
  }, [pending.isError])

  async function link(yes: boolean) {
    if (!confirm || !pending.data) return
    setLinking(true)
    try {
      if (yes) {
        await confirmAccount(hh, confirm)
        toast(`Signed in with ${pending.data.label}`)
        await reload()
      } else {
        await cancelAccount(hh, confirm)
      }
    } catch (err) {
      toast.error(errorMessage(err, yes ? 'Could not link the sign-in' : 'Could not cancel the sign-in'))
    } finally {
      setLinking(false)
      doneConfirming()
    }
  }

  // As on Use Jarvis in other apps: the window opens in the click (one opened after an await is
  // blocked), goes to the provider once jarvisd answers, and the list reloads when it closes.
  async function signIn(a: Account) {
    const win = window.open('', '_blank')
    if (!win) {
      toast.error('Your browser blocked the sign-in window. Allow pop-ups for Jarvis and try again.')
      return
    }
    win.opener = null
    try {
      win.location.href = await accountSignIn(hh, a.provider)
    } catch (err) {
      win.close()
      // 409 account_provider_not_set_up: its client ID went away; the list then says so.
      toast.error(errorMessage(err, 'Could not start the sign-in'))
      void reload()
      return
    }
    window.clearInterval(watch.current)
    watch.current = window.setInterval(() => {
      if (win.closed) {
        window.clearInterval(watch.current)
        void reload()
      }
    }, 1000)
  }

  async function setHome(a: Account, on: boolean) {
    try {
      await accountSetHome(hh, a.provider, on)
      await reload()
      toast(on ? `Speakers now use your ${a.label} for anyone who hasn't signed in` : `The home has no ${a.label} account now`)
    } catch (err) {
      toast.error(errorMessage(err, 'Could not change the home account'))
    }
  }

  async function signOut() {
    if (!leaving) return
    setBusy(true)
    try {
      await accountSignOut(hh, leaving.provider)
      await reload()
      toast(`Signed out of ${leaving.label}`)
      setLeaving(null)
    } catch (err) {
      toast.error(errorMessage(err, 'Could not sign out'))
    } finally {
      setBusy(false)
    }
  }

  const accounts = list.data ?? []
  const notReady = accounts.some((a) => !a.ready && !a.signed_in)
  const callback = accounts.find((a) => !a.public)?.callback_url
  const spotify = accounts.find((a) => a.provider === 'spotify')

  return (
    <div className="mx-auto max-w-3xl space-y-4">
      <PageHeader title="Accounts" description="Services Jarvis signs in to for you. Each person connects their own." />
      <Card flush>
        {list.isError ? (
          <ErrorState title="Couldn't load your accounts" message={errorMessage(list.error, 'Check your connection and try again.')} onRetry={() => list.refetch()} />
        ) : list.isLoading ? (
          <SkeletonList rows={2} label="Loading accounts" />
        ) : (
          <List label="Your accounts">
            {accounts.map((a) => (
              <ListItem
                key={a.provider}
                title={a.label}
                description={describe(a)}
                leading={<KeyRound size={18} aria-hidden />}
                trailing={
                  <AccountAction
                    account={a}
                    isAdmin={isAdmin}
                    onSignIn={() => void signIn(a)}
                    onSignOut={() => setLeaving(a)}
                    onHome={(on) => void setHome(a, on)}
                  />
                }
              />
            ))}
          </List>
        )}
      </Card>
      {notReady && (
        <p className="text-small text-text-muted">
          {superuser
            ? "A sign-in that isn't set up yet needs your own app's client ID and secret, under Advanced."
            : "A sign-in that isn't set up yet needs an admin to finish setting it up."}
        </p>
      )}
      {spotify?.ready && !spotify.signed_in && (
        <p className="text-small text-text-muted">
          Spotify lets in only the people your home has added to its Spotify app, up to 25. If Spotify turns you away, ask
          an admin to add you.
        </p>
      )}
      <ScreenAdvanced screens={['accounts']}>
        {superuser && (callback || spotify) && (
          <>
            {callback && (
              <p className="text-small text-text-muted">
                Using your own Google or Microsoft app? Register this redirect URL in it:{' '}
                <code className="break-all text-text">{callback}</code>
              </p>
            )}
            {spotify && (
              <p className="text-small text-text-muted">
                Spotify needs your home's own app (developer.spotify.com): enter its client ID here, no secret. Register
                this redirect URL in it: <code className="break-all text-text">{spotify.callback_url}</code>. Until Spotify
                approves the app, add each person's Spotify email under its Users and Access, up to 25.
              </p>
            )}
          </>
        )}
      </ScreenAdvanced>

      <Dialog
        open={Boolean(confirm && pending.data)}
        onClose={() => !linking && void link(false)}
        dismissible={!linking}
        title={pending.data ? `Link ${pending.data.email || `this ${pending.data.label} account`} to ${pending.data.user} in ${pending.data.household}?` : undefined}
        description="Only link it if you just signed in yourself. Add-ons then use this sign-in for you."
        footer={
          <>
            <Button disabled={linking} onClick={() => void link(false)}>
              Cancel
            </Button>
            <Button variant="primary" loading={linking} onClick={() => void link(true)}>
              Link
            </Button>
          </>
        }
      />

      <Dialog
        open={leaving !== null}
        onClose={() => !busy && setLeaving(null)}
        dismissible={!busy}
        title={leaving ? `Sign out of ${leaving.label}?` : undefined}
        description="Add-ons that use this sign-in stop working for you until you sign in again."
        footer={
          <>
            <Button disabled={busy} onClick={() => setLeaving(null)}>
              Stay signed in
            </Button>
            <Button variant="danger" loading={busy} onClick={() => void signOut()}>
              Sign out
            </Button>
          </>
        }
      />
    </div>
  )
}

function AccountAction({
  account: a,
  isAdmin,
  onSignIn,
  onSignOut,
  onHome,
}: {
  account: Account
  isAdmin: boolean
  onSignIn: () => void
  onSignOut: () => void
  onHome: (on: boolean) => void
}) {
  if (a.signed_in) {
    return (
      <>
        {isAdmin && a.home_account && (
          <Button size="sm" onClick={() => onHome(!a.home)}>
            {a.home ? 'Stop using for the home' : 'Use for the home'}
          </Button>
        )}
        {a.needs_more && a.ready && (
          <Button size="sm" variant="primary" aria-label={`Sign in to ${a.label} again`} onClick={onSignIn}>
            Sign in again
          </Button>
        )}
        <Button size="sm" aria-label={`Sign out of ${a.label}`} onClick={onSignOut}>
          Sign out
        </Button>
      </>
    )
  }
  if (!a.ready) return null
  return (
    <Button size="sm" variant="primary" aria-label={`Sign in to ${a.label}`} onClick={onSignIn}>
      Sign in
    </Button>
  )
}
