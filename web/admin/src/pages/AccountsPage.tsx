import { useEffect, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { KeyRound } from 'lucide-react'
import { accountSignIn, accountSignOut, listAccounts, type Account } from '@/api/accounts'
import ScreenAdvanced from '@/components/settings/ScreenAdvanced'
import { Button, Card, Dialog, ErrorState, List, ListItem, PageHeader, SkeletonList, toast } from '@/components/ui'
import { useAuth } from '@/hooks/useAuth'
import { errorMessage } from '@/lib/errors'
import { plainScopes } from '@/lib/scopes'

function describe(a: Account): string {
  if (!a.ready && !a.signed_in) return 'Not set up yet'
  if (!a.signed_in) return 'Not signed in'
  const what = plainScopes(a.scopes)
  const who = [a.email || 'Signed in', what].filter(Boolean).join(' · ')
  return a.needs_more ? `${who} · an add-on needs more access` : who
}

/**
 * AccountsPage is Accounts (docs/SIMPLE-SETUP.md N1): the caller's own Google and Microsoft
 * sign-ins, one each, shared by every add-on that asks for them. Each person connects their own.
 * The client IDs and the OAuth relay addresses are under Advanced (superusers).
 */
export default function AccountsPage() {
  const { activeHouseholdId: hh, state } = useAuth()
  const superuser = Boolean(state.user?.is_superuser)
  const qc = useQueryClient()
  const key = ['accounts', hh]
  const list = useQuery({ queryKey: key, queryFn: () => listAccounts(hh), retry: false })
  const [leaving, setLeaving] = useState<Account | null>(null)
  const [busy, setBusy] = useState(false)
  const watch = useRef<number | undefined>(undefined)
  useEffect(() => () => window.clearInterval(watch.current), [])

  const reload = () => qc.invalidateQueries({ queryKey: key })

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
  const callback = accounts[0]?.callback_url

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
                trailing={<AccountAction account={a} onSignIn={() => void signIn(a)} onSignOut={() => setLeaving(a)} />}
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
      <ScreenAdvanced screens={['accounts']}>
        {superuser && callback && (
          <p className="text-small text-text-muted">
            Using your own Google or Microsoft app? Register this redirect URL in it:{' '}
            <code className="break-all text-text">{callback}</code>
          </p>
        )}
      </ScreenAdvanced>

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

function AccountAction({ account: a, onSignIn, onSignOut }: { account: Account; onSignIn: () => void; onSignOut: () => void }) {
  if (a.signed_in) {
    return (
      <>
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
