import { useState, type ReactNode } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { ArrowLeft, ExternalLink } from 'lucide-react'
import { listAccounts, lookupMailSettings, usedFor, type Account, type MailSettings } from '@/api/accounts'
import PhoneSignInQR from '@/components/setup/PhoneSignInQR'
import ScreenAdvanced from '@/components/settings/ScreenAdvanced'
import { Alert, Button, buttonStyles, Card, Dialog, ErrorState, Input, List, ListItem, PageHeader, SkeletonList } from '@/components/ui'
import ConnectGmailButton from '@/components/accounts/ConnectGmailButton'
import { useAccountSignIn } from '@/hooks/useAccountSignIn'
import { useAuth } from '@/hooks/useAuth'
import { errorMessage } from '@/lib/errors'

/*
 * Connect your inbox and calendar (docs/SIMPLE-SETUP.md, Connect 1–4). Google and Microsoft are
 * one shared sign-in (N1). The Google one covers the calendar; Gmail is asked only when the member
 * presses Connect Gmail (item 232), the same sign-in again with the Email add-on's Gmail permissions,
 * so a Calendar-only member never sees a Gmail consent. Apple and other inboxes need an app password, which is only ever typed
 * in the phone app: it is sealed for the node there, and the web never holds it (decision
 * 2026-10-14), so those screens show the steps and finish on the phone.
 */

const options = [
  { to: 'google', mark: 'G', name: 'Google', sub: 'Gmail and Google Calendar' },
  { to: 'apple', mark: 'A', name: 'Apple iCloud', sub: 'iCloud Mail and Calendar' },
  { to: 'microsoft', mark: 'M', name: 'Microsoft', sub: 'Outlook, Hotmail and Microsoft 365' },
  { to: 'other', mark: '@', name: 'Something else', sub: 'Yahoo, Proton, your work email and others' },
]

const Mark = ({ children }: { children: ReactNode }) => (
  <span aria-hidden className="flex size-9 shrink-0 items-center justify-center rounded-full bg-surface-alt text-subheading text-text">
    {children}
  </span>
)

const back = (
  <Link className={buttonStyles({ variant: 'ghost' })} to="/connect">
    <ArrowLeft size={16} aria-hidden />
    Back
  </Link>
)

function useAccounts() {
  const { activeHouseholdId: hh } = useAuth()
  return useQuery({ queryKey: ['accounts', hh], queryFn: () => listAccounts(hh), retry: false })
}

/** ConnectPick: where the inbox is. A connected Google or Microsoft account says so. */
export function ConnectPick() {
  const accounts = useAccounts().data ?? []
  return (
    <div className="mx-auto max-w-3xl space-y-4">
      <PageHeader title="Connect your inbox and calendar" description="Where is your inbox? Microsoft connects your mail and calendar with one sign-in. Google connects your calendar, and Gmail when you choose Connect Gmail." />
      <Card flush>
        <List label="Where your inbox is">
          {options.map((o) => {
            const a = accounts.find((x) => x.provider === o.to && x.signed_in)
            return <ListItem key={o.to} wrap to={`/connect/${o.to}`} title={o.name} description={a ? `Connected${a.email ? ` as ${a.email}` : ''}` : o.sub} leading={<Mark>{o.mark}</Mark>} />
          })}
        </List>
      </Card>
      <p className="text-small text-text-muted">Jarvis always asks you before it sends an email or changes your calendar.</p>
    </div>
  )
}

const calendar = { name: 'Calendar', sub: 'Tell you what’s on, and add events when you ask.' }
const uses = {
  microsoft: [
    { name: 'Email', sub: 'Read and sort your email, and draft replies. Asks before sending.' },
    calendar,
    { name: 'Morning briefing', sub: 'Include today’s email and events in your briefing.' },
  ],
  google: [calendar, { name: 'Morning briefing', sub: 'Include today’s events in your briefing.' }],
}

const emailAddon = (
  <Link className="underline" to="/addons">
    Get the Email add-on
  </Link>
)

/** ConnectAccount is ConnectGoogle, and the same for Microsoft: one sign-in through Accounts (N1). */
export function ConnectAccount({ provider }: { provider: 'google' | 'microsoft' }) {
  const { activeHouseholdId: hh, state } = useAuth()
  const qc = useQueryClient()
  const list = useAccounts()
  const signIn = useAccountSignIn(hh, () => void qc.invalidateQueries({ queryKey: ['accounts', hh] }))
  const name = provider === 'google' ? 'Google' : 'Microsoft'
  const a: Account | undefined = list.data?.find((x) => x.provider === provider)
  const google = provider === 'google'

  let action: ReactNode
  if (list.isError) {
    action = <ErrorState title="Couldn't check your sign-in" message={errorMessage(list.error, 'Check your connection and try again.')} onRetry={() => list.refetch()} />
  } else if (!a) {
    action = <SkeletonList rows={1} label="Checking your sign-in" />
  } else if (a.signed_in && !a.needs_more) {
    action = (
      <>
        <Alert tone="success" title={`${name} is connected`}>
          {a.email ? `Signed in as ${a.email}.` : 'You’re signed in.'} {usedFor(a) && `${usedFor(a)}. `}
          {a.package_scopes?.length ? (
            google ? 'Jarvis can now help with your calendar.' : 'Jarvis can now help with your email and calendar.'
          ) : (
            <>
              {google ? 'Jarvis needs the Calendar add-on to help with it.' : 'Jarvis needs the Email and Calendar add-ons to help with them.'}{' '}
              <Link className="underline" to="/addons">
                Get them in Add-ons
              </Link>
            </>
          )}
        </Alert>
        <Link className={buttonStyles({ variant: 'primary' })} to="/">
          Done
        </Link>
      </>
    )
  } else if (!a.ready) {
    action = (
      <Alert tone="warning" title={`Signing in with ${name} isn’t set up yet`}>
        {state.user?.is_superuser ? (
          <>
            It needs your own app’s details first.{' '}
            <Link className="underline" to="/accounts?advanced=accounts">
              Set it up in Accounts
            </Link>
          </>
        ) : (
          'Ask whoever set up Jarvis to finish setting it up.'
        )}
      </Alert>
    )
  } else {
    action = (
      <>
        <p className="text-small text-text-muted">
          {a.needs_more ? 'An add-on needs a little more access, so sign in once more. ' : ''}
          {name} will ask you to approve. Jarvis never sees your {name} password.
        </p>
        <Button variant="primary" onClick={() => void signIn(provider)}>
          Continue with {name}
        </Button>
        {usedFor(a) && <p className="text-small text-text-muted">{usedFor(a)}</p>}
      </>
    )
  }

  return (
    <div className="mx-auto max-w-3xl space-y-4">
      <PageHeader title={`Connect ${name}`} description="What Jarvis can help with once you sign in." actions={back} />
      <Card flush>
        <List label="What Jarvis can help with">
          {uses[provider].map((u) => (
            <ListItem key={u.name} wrap title={u.name} description={u.sub} />
          ))}
        </List>
      </Card>
      <p className="text-small text-text-muted">
        These come from the {google ? 'Calendar add-on' : 'Email and Calendar add-ons'}.{' '}
        <Link className="underline" to="/addons">
          See add-ons
        </Link>
      </p>
      {google &&
        (a?.gmail_connected ? (
          <p className="text-small text-text-muted">Gmail is connected for the Email add-on.</p>
        ) : (
          <section aria-label="Gmail" className="flex flex-wrap items-center gap-3 rounded-card border border-border p-4">
            <p className="min-w-0 flex-1 basis-60 text-small text-text-muted">
              Gmail is one more step: Google asks you to approve reading and sending your mail for the Email add-on.
              {!a?.gmail_connectable && <> {emailAddon}</>}
            </p>
            <ConnectGmailButton size="sm" />
          </section>
        ))}
      <div className="space-y-3">{action}</div>
    </div>
  )
}

/**
 * FinishOnPhone ends the app-password screens: the password goes in the phone app, never here.
 * The code signs a phone in as the caller, so it exists only while its dialog is open.
 */
function FinishOnPhone() {
  const [showCode, setShowCode] = useState(false)
  return (
    <section aria-labelledby="finish-on-phone" className="flex flex-col items-start gap-4 rounded-card border border-border p-4 sm:flex-row sm:items-center">
      <div className="min-w-0 flex-1 space-y-1">
        <h2 id="finish-on-phone" className="text-body font-semibold text-text">
          Finish on your phone
        </h2>
        <p className="text-small text-text-muted">
          To keep it safe, the password only goes in the Jarvis app on your phone. Show a code to scan with your phone’s camera, then open
          Connect your inbox and calendar in the app.
        </p>
      </div>
      <Button className="shrink-0" onClick={() => setShowCode(true)}>
        Show code
      </Button>
      <Dialog
        open={showCode}
        onClose={() => setShowCode(false)}
        title="Finish on your phone"
        description="Scan this with your phone’s camera. It opens the Jarvis app already signed in."
      >
        <div className="flex justify-center">{showCode && <PhoneSignInQR />}</div>
      </Dialog>
    </section>
  )
}

const appleSteps = [
  'Open Apple’s page below and sign in.',
  'Choose “App-Specific Passwords”, then “+”, and name it Jarvis.',
  'Copy the password Apple shows, then paste it in the Jarvis app on your phone.',
]

const external = (href: string, label: string) => (
  <a className={buttonStyles({})} href={href} target="_blank" rel="noreferrer">
    {label}
    <ExternalLink size={16} aria-hidden />
  </a>
)

/** ConnectApple: Apple's app-specific password, with the steps. */
export function ConnectApple() {
  return (
    <div className="mx-auto max-w-3xl space-y-4">
      <PageHeader title="Connect iCloud" description="Apple asks for a special password just for Jarvis. It takes about a minute." actions={back} />
      <Card>
        <ol className="space-y-3">
          {appleSteps.map((s, i) => (
            <li key={s} className="flex gap-3 text-body text-text">
              <Mark>{i + 1}</Mark>
              <span className="pt-1.5">{s}</span>
            </li>
          ))}
        </ol>
      </Card>
      {external('https://account.apple.com/account/manage', 'Open Apple’s page')}
      <FinishOnPhone />
    </div>
  )
}

function Found({ s }: { s: MailSettings }) {
  const name = s.provider_name || s.domain
  if (s.provider === 'google') {
    return (
      <Alert tone="info" title={`That’s a ${name} address`}>
        Sign in with Google for your calendar, then choose Connect Gmail for your mail.{' '}
        <Link className="underline" to="/connect/google">
          Connect Google
        </Link>
      </Alert>
    )
  }
  if (s.provider) {
    return (
      <Alert tone="info" title={`That’s a ${name} address`}>
        It connects with one sign-in.{' '}
        <Link className="underline" to={`/connect/${s.provider}`}>
          Use {name} instead
        </Link>
      </Alert>
    )
  }
  if (!s.found) {
    return (
      <>
        <Alert tone="warning" title={`Jarvis couldn’t find the settings for ${s.domain}`}>
          You can type them in the Jarvis app on your phone. Your email provider’s help pages list them.
        </Alert>
        <FinishOnPhone />
      </>
    )
  }
  const secure = (v: string) => (v === 'ssl' ? 'Secure connection (SSL)' : 'Secure connection (STARTTLS)')
  return (
    <>
      <Alert tone="success" title={`Found ${name}’s settings`}>
        {s.needs_app_password ? (
          <>
            {name} needs an app password.{' '}
            {s.help_url ? (
              <a className="underline" href={s.help_url} target="_blank" rel="noreferrer">
                Show me how
              </a>
            ) : (
              'Make one in your account’s security settings.'
            )}
          </>
        ) : (
          'Use your email password. If it is refused, make an app password in your account’s security settings.'
        )}
      </Alert>
      <FinishOnPhone />
      <ScreenAdvanced screens={[]}>
        <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-small">
          <dt className="text-text-muted">Incoming server (IMAP)</dt>
          <dd className="break-all text-text">
            {s.imap_host}:{s.imap_port} · {secure(s.imap_security)}
          </dd>
          <dt className="text-text-muted">Outgoing server (SMTP)</dt>
          <dd className="break-all text-text">
            {s.smtp_host}:{s.smtp_port} · {secure(s.smtp_security)}
          </dd>
        </dl>
        <p className="mt-2 text-small text-text-muted">Filled in for you. You can change them in the phone app.</p>
      </ScreenAdvanced>
    </>
  )
}

/** ConnectOther: an address finds its mail servers (N9); the password goes in on the phone. */
export function ConnectOther() {
  const { activeHouseholdId: hh } = useAuth()
  const [address, setAddress] = useState('')
  const [asked, setAsked] = useState('')
  const found = useQuery({ queryKey: ['mail-settings', hh, asked], queryFn: () => lookupMailSettings(hh, asked), enabled: asked !== '', retry: false, staleTime: Infinity })

  return (
    <div className="mx-auto max-w-3xl space-y-4">
      <PageHeader title="Connect your inbox" description="Type your email address and Jarvis finds the right settings." actions={back} />
      <Card>
        <form
          className="flex flex-wrap items-end gap-2"
          onSubmit={(e) => {
            e.preventDefault()
            setAsked(address.trim())
          }}
        >
          <Input wrapperClassName="min-w-0 flex-1 basis-60" type="email" autoComplete="email" label="Email" value={address} onChange={(e) => setAddress(e.target.value)} required />
          <Button type="submit" variant="primary" loading={found.isFetching} aria-describedby="find-settings-sends">
            Find settings
          </Button>
        </form>
        <p id="find-settings-sends" className="mt-3 text-small text-text-muted">
          If Jarvis doesn’t already know the settings, it sends only the part after the @ to Mozilla’s public list and your email provider.
        </p>
      </Card>
      {found.isError && <Alert tone="danger">{errorMessage(found.error, 'Couldn’t look that address up. Try again.')}</Alert>}
      {found.data && <Found s={found.data} />}
    </div>
  )
}
