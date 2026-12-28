import { useEffect, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useSearchParams } from 'react-router-dom'
import { Check, Copy, ExternalLink, KeyRound } from 'lucide-react'
import { accountSetHome, accountSignOut, cancelAccount, confirmAccount, getPendingAccount, listAccounts, usedFor, type Account } from '@/api/accounts'
import { putHouseholdSetting } from '@/api/household'
import { browseStore, pantryOff, type StorePackage } from '@/api/store'
import InstallDialog from '@/components/store/InstallDialog'
import ConnectGmailButton from '@/components/accounts/ConnectGmailButton'
import { updateSetting } from '@/api/settings'
import ScreenAdvanced from '@/components/settings/ScreenAdvanced'
import { Badge, Button, Card, Dialog, ErrorState, Input, List, ListItem, PageHeader, SkeletonList, toast } from '@/components/ui'
import { useAccountSignIn } from '@/hooks/useAccountSignIn'
import { useAuth } from '@/hooks/useAuth'
import { errorMessage } from '@/lib/errors'
import { plainScopes } from '@/lib/scopes'

function describe(a: Account, canSetUp: boolean): string {
  // Google and Microsoft sign in with Jarvis Automation's app; until it's approved there is nothing to press (S6).
  if (!a.ready && !a.signed_in && !a.public) return `${a.label} sign-in is coming soon`
  if (!a.ready && !a.signed_in) return canSetUp ? 'Not set up yet' : `Ask an admin to set up ${a.label} sign-in`
  if (!a.signed_in) return [a.home_set ? "Not signed in · speakers use the home's account for you" : 'Not signed in', usedFor(a)].filter(Boolean).join(' · ')
  const what = usedFor(a) || plainScopes(a.scopes)
  const who = [a.email || 'Signed in', what, a.home && "the home's account"].filter(Boolean).join(' · ')
  return a.needs_more ? `${who} · an add-on needs more access` : who
}

/**
 * AccountsPage is Accounts (docs/SIMPLE-SETUP.md N1, N11): the caller's own Google, Microsoft and
 * Spotify sign-ins, one each, shared by every add-on that asks for them. Each person connects their
 * own; an admin can make their Spotify the home's, which shared speakers play as for anyone who
 * hasn't signed in. Google and Microsoft show Continue with Google/Microsoft (Jarvis Automation's
 * app, S6) or "coming soon", never a client ID form: an admin's own app for them is under Advanced
 * (Use your own Google app). Spotify, which has no Jarvis app, keeps Set up on its row. Both write
 * the household's accounts.<p>.client_id/secret; the raw keys and the OAuth relay addresses stay
 * under Advanced (superusers).
 */
export default function AccountsPage() {
  const { activeHouseholdId: hh, households, state } = useAuth()
  const superuser = Boolean(state.user?.is_superuser)
  const role = households.find((h) => h.id === hh)?.role
  const isAdmin = role === 'admin' || role === 'owner' // cc checks it again
  const canSetUp = isAdmin || superuser
  const qc = useQueryClient()
  const key = ['accounts', hh]
  const list = useQuery({ queryKey: key, queryFn: () => listAccounts(hh), retry: false })
  const [leaving, setLeaving] = useState<Account | null>(null)
  const [busy, setBusy] = useState(false)
  const [settingUp, setSettingUp] = useState<Account | null>(null)
  // exact: not the pending sign-in under it, which a refetch after its Link would call expired
  const reload = () => qc.invalidateQueries({ queryKey: key, exact: true })
  const signIn = useAccountSignIn(hh, () => void reload())

  // A sign-in comes back here with ?confirm=: nothing is stored until this member links it, so a
  // sign-in link someone else sent can't put this person's account under theirs.
  const [params, setParams] = useSearchParams()
  const confirm = params.get('confirm')
  const pending = useQuery({ queryKey: ['accounts', hh, 'pending', confirm], queryFn: () => getPendingAccount(hh, confirm!), enabled: Boolean(confirm), retry: false })
  const [linking, setLinking] = useState(false)
  // The provider just signed in with: a sign-in alone does nothing, so offer the add-ons that use it.
  // Superusers only: the admin gateway serves the Store to them alone; members get it in the app (#213).
  const [offer, setOffer] = useState<string | null>(null)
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
        setOffer(pending.data.provider)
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
  const own = accounts.filter((a) => !a.public)
  const callback = own[0]?.callback_url
  const spotify = accounts.find((a) => a.provider === 'spotify')
  const offered = offer ? accounts.find((a) => a.provider === offer) : undefined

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
                description={describe(a, canSetUp)}
                leading={<KeyRound size={18} aria-hidden />}
                trailing={
                  <AccountAction
                    account={a}
                    isAdmin={isAdmin}
                    canSetUp={canSetUp}
                    onSetUp={() => setSettingUp(a)}
                    onSignIn={() => void signIn(a.provider)}
                    onSignOut={() => setLeaving(a)}
                    onHome={(on) => void setHome(a, on)}
                  />
                }
              />
            ))}
          </List>
        )}
      </Card>
      {superuser && offered && <UseWithOffer householdId={hh} isAdmin={isAdmin} account={offered} onClose={() => setOffer(null)} />}
      {spotify?.ready && !spotify.signed_in && (
        <p className="text-small text-text-muted">
          Spotify lets in only the people your home has added to its Spotify app, up to 25. If Spotify turns you away, ask
          an admin to add you.
        </p>
      )}
      <ScreenAdvanced screens={['accounts']}>
        {/* one child: ScreenAdvanced hides itself only when there is none */}
        {canSetUp && (callback || spotify) && (
          <>
            {callback && (
              <>
                <p className="text-small text-text-muted">
                  Using your own Google or Microsoft app? Register this redirect URL in it:{' '}
                  <code className="break-all text-text">{callback}</code>
                </p>
                <div className="flex flex-wrap gap-2">
                  {own.map((a) => (
                    <Button key={a.provider} size="sm" onClick={() => setSettingUp(a)}>
                      Use your own {a.label} app
                    </Button>
                  ))}
                </div>
              </>
            )}
            {superuser && spotify && (
              <p className="text-small text-text-muted">
                Spotify needs your home's own app (developer.spotify.com): enter its client ID here, no secret. Register
                this redirect URL in it: <code className="break-all text-text">{spotify.callback_url}</code>. Until Spotify
                approves the app, add each person's Spotify email under its Users and Access, up to 25.
              </p>
            )}
          </>
        )}
      </ScreenAdvanced>

      {settingUp && (
        <SetUpDialog
          account={settingUp}
          // A household admin writes through cc's household allowlist; a superuser who isn't one,
          // through the admin settings API. Both at household scope, where accountClient reads.
          save={(key, value) => (isAdmin ? putHouseholdSetting(hh, key, value) : updateSetting('cc', key, value, hh))}
          onClose={() => setSettingUp(null)}
          onSaved={() => {
            toast(`${settingUp.label} sign-in is set up`)
            setSettingUp(null)
            void reload()
          }}
        />
      )}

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

/**
 * UseWithOffer lists the Pantry add-ons that use a sign-in just made, each with Install, or On when
 * this member's add-ons already use it. With the household's Pantry off it says so, with Turn on
 * Pantry (the household switch Privacy has). Nothing shows when there are none or the Pantry can't
 * be read otherwise: the sign-in itself went through. The web sets no package setting (Calendar picks the one
 * sign-in itself; the app sets it when there are two).
 */
function UseWithOffer({
  householdId,
  isAdmin,
  account,
  onClose,
}: {
  householdId: string
  isAdmin: boolean
  account: Account
  onClose: () => void
}) {
  const list = useQuery({
    queryKey: ['store', householdId, 'provider', account.provider],
    queryFn: () => browseStore(householdId, '', undefined, account.provider),
    retry: false,
  })
  const [installing, setInstalling] = useState<StorePackage | null>(null)
  const [turningOn, setTurningOn] = useState(false)
  // Pantry filters by ?provider=; checked again here in case a store ignores it.
  const pkgs = (list.data ?? []).filter((p) => p.sign_ins?.some((s) => s.provider === account.provider))

  async function turnOnPantry() {
    setTurningOn(true)
    try {
      // As SetUpDialog: a superuser who isn't a household admin writes through the admin settings API.
      await (isAdmin
        ? putHouseholdSetting(householdId, 'pantry.enabled', true)
        : updateSetting('cc', 'pantry.enabled', true, householdId))
      await list.refetch()
    } catch (err) {
      toast.error(errorMessage(err, "Couldn't turn on the Pantry"))
    } finally {
      setTurningOn(false)
    }
  }

  if (pantryOff(list.error)) {
    return (
      <Card>
        <p className="text-body text-text">
          The Pantry add-on store is off, so Jarvis can't offer add-ons that use your {account.label} account.
        </p>
        <div className="mt-3 flex justify-end gap-2">
          <Button size="sm" onClick={onClose}>
            Not now
          </Button>
          <Button size="sm" variant="primary" loading={turningOn} onClick={() => void turnOnPantry()}>
            Turn on Pantry
          </Button>
        </div>
      </Card>
    )
  }
  if (pkgs.length === 0) return null
  const on = new Set(account.package_scopes.map((s) => s.package))
  return (
    <Card flush>
      <p className="px-4 pt-3 font-medium text-text">Use your {account.label} account with:</p>
      <List label={`Use your ${account.label} account with`}>
        {pkgs.map((p) => (
          <ListItem
            key={p.command_name}
            title={p.display_name}
            description={p.description}
            trailing={
              // Email on with Google: Gmail is its own consent (item 232), asked only from here or Connect
              p.command_name === 'email' && account.gmail_connectable && !account.gmail_connected ? (
                <ConnectGmailButton size="sm" />
              ) : on.has(p.command_name) ? (
                <Badge tone="success">On</Badge>
              ) : (
                <Button size="sm" variant="primary" aria-label={`Install ${p.display_name}`} onClick={() => setInstalling(p)}>
                  Install
                </Button>
              )
            }
          />
        ))}
      </List>
      <div className="flex justify-end px-4 pb-3">
        <Button size="sm" onClick={onClose}>
          Not now
        </Button>
      </div>
      {installing && (
        <InstallDialog names={[installing.command_name]} label={installing.display_name} householdId={householdId} onClose={() => setInstalling(null)} />
      )}
    </Card>
  )
}

function AccountAction({
  account: a,
  isAdmin,
  canSetUp,
  onSetUp,
  onSignIn,
  onSignOut,
  onHome,
}: {
  account: Account
  isAdmin: boolean
  canSetUp: boolean
  onSetUp: () => void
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
  if (!a.ready) {
    return canSetUp && a.public ? (
      <Button size="sm" variant="primary" aria-label={`Set up ${a.label} sign-in`} onClick={onSetUp}>
        Set up
      </Button>
    ) : null
  }
  if (!a.public) {
    return (
      <Button size="sm" variant="primary" onClick={onSignIn}>
        Continue with {a.label}
      </Button>
    )
  }
  return (
    <Button size="sm" variant="primary" aria-label={`Sign in to ${a.label}`} onClick={onSignIn}>
      Sign in
    </Button>
  )
}

/** Where each provider's app is made, and what to do there (SIMPLE-SETUP: plain steps, opened on purpose). */
const SETUP: Record<string, { console: string; where: string; make: string }> = {
  google: {
    console: 'https://console.cloud.google.com/apis/credentials',
    where: 'Google Cloud credentials',
    make: 'Create an OAuth client ID of type "Web application".',
  },
  microsoft: {
    console: 'https://entra.microsoft.com/#view/Microsoft_AAD_RegisteredApps/ApplicationsListBlade',
    where: 'Microsoft Entra app registrations',
    make: 'Register a new app for personal and work accounts, then add a client secret under "Certificates & secrets".',
  },
  spotify: {
    console: 'https://developer.spotify.com/dashboard',
    where: 'the Spotify developer dashboard',
    make: 'Create an app that uses the Web API. Then add each person\'s Spotify email under "User Management", up to 25.',
  },
}

function SetUpDialog({
  account: a,
  save,
  onClose,
  onSaved,
}: {
  account: Account
  save: (key: string, value: string) => Promise<unknown>
  onClose: () => void
  onSaved: () => void
}) {
  const [id, setId] = useState('')
  const [secret, setSecret] = useState('')
  const [saving, setSaving] = useState(false)
  const [copied, setCopied] = useState(false)
  const how = SETUP[a.provider]
  const valid = id.trim() !== '' && (a.public || secret.trim() !== '')

  async function submit() {
    setSaving(true)
    try {
      // The secret first: the client ID is what makes the sign-in ready.
      if (!a.public) await save(`accounts.${a.provider}.client_secret`, secret.trim())
      await save(`accounts.${a.provider}.client_id`, id.trim())
      onSaved()
    } catch (err) {
      toast.error(errorMessage(err, `Could not set up ${a.label} sign-in`))
    } finally {
      setSaving(false)
    }
  }

  return (
    <Dialog
      open
      onClose={() => !saving && onClose()}
      dismissible={!saving}
      title={a.public ? `Set up ${a.label} sign-in` : `Use your own ${a.label} app`}
      description={`Your home signs in with its own ${a.label} app${a.public ? '' : " instead of Jarvis Automation's"}. It takes a few minutes, once.`}
      footer={
        <>
          <Button disabled={saving} onClick={onClose}>
            Cancel
          </Button>
          <Button variant="primary" type="submit" form="account-setup" loading={saving} disabled={!valid}>
            Save
          </Button>
        </>
      }
    >
      <form
        id="account-setup"
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          if (valid) void submit()
        }}
      >
        <ol className="list-decimal space-y-3 pl-5 text-small text-text">
          <li>
            {how ? (
              <>
                Open{' '}
                <a href={how.console} target="_blank" rel="noreferrer" className="inline-flex items-center gap-1 font-medium text-primary underline">
                  {how.where}
                  <ExternalLink size={12} aria-hidden />
                </a>
                . {how.make}
              </>
            ) : (
              `Create an app with ${a.label}.`
            )}
          </li>
          <li className="space-y-2">
            <span>Add this redirect URL to it:</span>
            <div className="flex items-start gap-2">
              <code data-testid="setup-redirect" className="min-w-0 flex-1 rounded-control bg-surface-alt px-3 py-2 font-mono text-small break-all">
                {a.callback_url}
              </code>
              <Button
                size="sm"
                className="mt-1"
                icon={copied ? <Check size={14} aria-hidden /> : <Copy size={14} aria-hidden />}
                aria-label="Copy the redirect URL"
                onClick={() => {
                  void navigator.clipboard?.writeText(a.callback_url).then(
                    () => setCopied(true),
                    () => {},
                  )
                }}
              >
                {copied ? 'Copied' : 'Copy'}
              </Button>
            </div>
          </li>
          <li>{a.public ? 'Paste its client ID here.' : 'Paste its client ID and client secret here.'}</li>
        </ol>
        <Input label="Client ID" value={id} onChange={(e) => setId(e.target.value)} autoComplete="off" spellCheck={false} required />
        {!a.public && (
          <Input label="Client secret" type="password" value={secret} onChange={(e) => setSecret(e.target.value)} autoComplete="off" required />
        )}
      </form>
    </Dialog>
  )
}
