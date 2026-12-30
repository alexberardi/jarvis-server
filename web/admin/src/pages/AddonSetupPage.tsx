import { useEffect, useRef, useState, type ReactNode, type SyntheticEvent } from 'react'
import { keepPreviousData, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useLocation, useNavigate, useParams } from 'react-router-dom'
import { ArrowLeft, ChevronRight } from 'lucide-react'
import { listAccounts } from '@/api/accounts'
import { checkAddon, getAddonSetup, saveAddonValues, type AddonCheckOk, type AddonSetupOk, type SealedValues, type SetupField } from '@/api/addonSetup'
import { getNodeLiveness, isConnected, type NodeLiveness } from '@/api/nodes'
import { ChoiceField, SecretField } from '@/components/addons/AddonFields'
import AddonOwnSignInRow, { ClientIdSteps } from '@/components/addons/AddonOwnSignInRow'
import AddonSignInRow from '@/components/addons/AddonSignInRow'
import UninstallAddon from '@/components/addons/UninstallAddon'
import Markdown from '@/components/chat/Markdown'
import { Alert, Button, buttonStyles, Card, CardHeader, ErrorState, PageHeader, SkeletonList, Spinner, toast } from '@/components/ui'
import { useAccountSignIn } from '@/hooks/useAccountSignIn'
import { useAuth } from '@/hooks/useAuth'
import { DASHBOARD, startOwnSignIn } from '@/lib/addonOAuth'
import { isGmail, missing, pick, signInState, toSave, usesSignIn, visibleFields, type Edits } from '@/lib/addonSetup'
import { nodeLabel } from '@/lib/chatNode'
import { errorMessage } from '@/lib/errors'
import type { AddonSignedIn } from './AddonSignInPage'

/** A link here can fill in fields (Connect's mail servers). Never a password: it stays in the browser's history. */
export interface AddonSetupState {
  prefill?: Record<string, string>
}

const back = (
  <Link className={buttonStyles({ variant: 'ghost' })} to="/addons">
    <ArrowLeft size={16} aria-hidden />
    Add-ons
  </Link>
)

const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms))

/** How long a change waits for its device, and how often it is asked again. */
const APPLY_TRIES = 5
const APPLY_EVERY_MS = 2_000

/**
 * AddonSetupPage is an add-on's Secrets page (docs/SETUP-PARITY.md, build item 3): sign in, type its
 * passwords, make its choices, Save, and a real check before it says the add-on is ready.
 */
export default function AddonSetupPage() {
  const { node: nodeId = '', package: pkg = '' } = useParams()
  const nodes = useQuery({
    queryKey: ['node-liveness'],
    queryFn: getNodeLiveness,
    refetchInterval: (q) => (isConnected(q.state.data?.find((n) => n.node_id === nodeId)) ? 30_000 : 3_000),
    retry: false,
  })
  const node = nodes.data?.find((n) => n.node_id === nodeId)

  if (!node) {
    return (
      <div className="mx-auto max-w-3xl">
        <PageHeader title="Add-on" actions={back} />
        {nodes.isLoading ? (
          <SkeletonList rows={3} label="Loading the add-on" />
        ) : nodes.isError ? (
          <ErrorState title="Couldn't load your devices" message={errorMessage(nodes.error, 'The server did not answer.')} onRetry={() => void nodes.refetch()} />
        ) : (
          <ErrorState title="This device isn't in your home" message="It may have been removed. Your add-ons are listed under Add-ons." />
        )}
      </div>
    )
  }
  return <AddonSetup key={`${nodeId}/${pkg}`} node={node} pkg={pkg} />
}

type Outcome = AddonCheckOk | { ok: false; error: string }

function AddonSetup({ node, pkg }: { node: NodeLiveness; pkg: string }) {
  const { state, households } = useAuth()
  const user = state.user
  const hh = node.household_id ?? ''
  const nodeName = nodeLabel(node)
  const online = isConnected(node)
  const qc = useQueryClient()
  const navigate = useNavigate()
  const located = useLocation().state as (AddonSetupState & Partial<AddonSignedIn>) | null
  const prefill = located?.prefill ?? {}
  const superuser = Boolean(user?.is_superuser)
  const role = households.find((h) => h.id === hh)?.role
  /** A household admin or owner, or a superuser (the computer refuses anyone else's household-wide write). */
  const admin = superuser || role === 'admin' || role === 'owner'
  /** Household-wide settings (Spotify's client ID) are an admin's; each person sets their own. */
  const forMe = (f: SetupField) => admin || f.scope === 'user'

  const [edits, setEdits] = useState<Edits>(prefill)
  // The choices other fields follow, sent so those show before anything is saved. Never a secret.
  const [draft, setDraft] = useState<Record<string, string>>(prefill)
  const [errors, setErrors] = useState<string[]>([])
  const [busy, setBusy] = useState(false)
  const [outcome, setOutcome] = useState<Outcome | null>(null)

  const setupQ = useQuery({
    queryKey: ['addon-setup', node.node_id, pkg, draft],
    queryFn: () => getAddonSetup(node.node_id, pkg, draft),
    enabled: online,
    placeholderData: keepPreviousData,
    // Just installed or just back online: it answers a moment later.
    refetchInterval: (q) => (q.state.data && !q.state.data.ok ? 5_000 : false),
    refetchOnWindowFocus: false,
    retry: false,
  })
  const setup = setupQ.data?.ok ? setupQ.data : undefined
  const hasShared = Boolean(setup?.sign_ins.length)
  const own = setup?.own_sign_ins ?? []
  // An add-on declares its own sign-in only once its client ID is set (Spotify): until then, say who sets it.
  const unset = (setup?.fields ?? []).flatMap((f) => (DASHBOARD[f.key] && !own.some((o) => o.provider === DASHBOARD[f.key].provider) ? [DASHBOARD[f.key]] : []))
  const hasSignIns = hasShared || own.length > 0 || unset.length > 0
  const accounts = useQuery({ queryKey: ['accounts', hh], queryFn: () => listAccounts(hh), enabled: hasShared, retry: false })

  /** seal saves values on the device, or throws. */
  async function seal(values: SealedValues): Promise<string> {
    if (!node.public_key) throw new Error(`${nodeName} can’t take settings from here yet. Update Jarvis on it, then try again.`)
    if (!user) throw new Error('Sign in to Jarvis again.')
    return saveAddonValues({ nodeId: node.node_id, publicKey: node.public_key }, pkg, user.id, values)
  }

  /** check asks until the device has the change (it may be fetching it), then says how the add-on did. */
  async function check(requestId?: string): Promise<Outcome> {
    for (let i = 1; ; i++) {
      const r = await checkAddon(node.node_id, pkg, requestId)
      if (!r.ok || r.state !== 'waiting' || i === APPLY_TRIES) return r
      await wait(APPLY_EVERY_MS)
    }
  }

  /** run saves values (or checks the write `sealed` names) and says how the add-on did. */
  async function run(values: SealedValues, sealed?: string) {
    setBusy(true)
    setOutcome(null)
    try {
      const requestId = sealed ?? (Object.keys(values).length > 0 ? await seal(values) : undefined)
      const r = await check(requestId)
      setOutcome(r)
      if (r.ok && r.state !== 'refused' && r.state !== 'waiting') {
        // Saved, so the page reads it back from the device before it lets go of what was typed.
        await qc.fetchQuery({ queryKey: ['addon-setup', node.node_id, pkg, {}], queryFn: () => getAddonSetup(node.node_id, pkg, {}), staleTime: 0 })
        const rest = <T,>(m: Record<string, T>) => Object.fromEntries(Object.entries(m).filter(([k]) => !(k in values)))
        setEdits(rest)
        setDraft(rest)
        void qc.invalidateQueries({ queryKey: ['household', hh, 'setup-checklist'] })
      }
    } catch (err) {
      setOutcome({ ok: false, error: errorMessage(err, 'Could not save. Try again.') })
    } finally {
      setBusy(false)
      // A saved setting can change what the page offers (a client ID brings its Connect button).
      if (Object.keys(values).length > 0) void setupQ.refetch()
    }
  }

  async function afterSignIn() {
    const list = await accounts.refetch()
    void setupQ.refetch()
    const providers = setup?.sign_ins.map((s) => s.provider) ?? []
    // Signed in just now, so say whether that was all it needed.
    if (setup && list.data?.some((a) => providers.includes(a.provider) && signInState(pkg, a) === 'connected') && Object.keys(toSave(setup.fields, edits)).length === 0) void run({})
  }
  const signIn = useAccountSignIn(hh, () => void afterSignIn())

  // Back from the add-on's own sign-in (AddonSignInPage): check it, once.
  const signedIn = located?.signedIn
  const checkedSignIn = useRef(false)
  useEffect(() => {
    if (!signedIn || !online || checkedSignIn.current) return
    checkedSignIn.current = true
    toast(`Signed in to ${signedIn.name}`)
    void run({}, signedIn.requestId)
    navigate('.', { replace: true, state: null }) // a reload doesn't check it again
    // eslint-disable-next-line react-hooks/exhaustive-deps -- once, when the device is online
  }, [signedIn, online])

  /** connect picks this sign-in in the add-on's settings first: only then does it ask for its permissions. */
  function connect(s: AddonSetupOk, provider: string) {
    const setting = s.sign_ins.find((x) => x.provider === provider)?.setting
    const field = setting && s.fields.find((f) => f.key === setting.key)
    const gmail = isGmail(pkg, provider)
    const before =
      setting && field && field.value !== setting.value
        ? async () => {
            const r = await check(await seal({ [setting.key]: setting.value }))
            if (!r.ok) throw new Error(r.error)
            if (r.state === 'refused' || r.state === 'waiting') throw new Error(r.message || `${nodeName} hasn’t taken the change yet. Try again.`)
            const asks = async () => {
              const a = (await listAccounts(hh)).find((x) => x.provider === provider)
              return Boolean(gmail ? a?.gmail_connectable : a?.package_scopes.some((x) => x.package === pkg))
            }
            // The device tells jarvisd what the add-on now asks for. Without it, the sign-in still goes ahead.
            for (let i = 0; i < 7 && !(await asks()); i++) await wait(APPLY_EVERY_MS)
            setEdits((e) => ({ ...e, [setting.key]: setting.value }))
            setDraft((d) => ({ ...d, [setting.key]: setting.value }))
          }
        : undefined
    void signIn(provider, gmail ? 'email' : undefined, before)
  }

  const edit = (key: string, value: string | null) => {
    setOutcome(null)
    setErrors((e) => e.filter((k) => k !== key))
    setEdits((e) => {
      if (value !== '' || setup?.fields.find((f) => f.key === key)?.is_sensitive !== true) return { ...e, [key]: value }
      // An emptied password field means "leave it", not "remove it".
      const rest = { ...e }
      delete rest[key]
      return rest
    })
  }
  const choose = (f: SetupField, value: string) => {
    const changes = pick(f, value)
    setOutcome(null)
    setErrors([])
    setEdits((e) => ({ ...e, ...changes }))
    setDraft((d) => ({ ...d, ...changes }))
  }

  function onSave(e: SyntheticEvent) {
    e.preventDefault()
    if (!setup) return
    const lacking = missing(setup.fields, edits).filter((k) => setup.fields.some((f) => f.key === k && forMe(f)))
    setErrors(lacking)
    if (lacking.length > 0) {
      toast.error('Fill in what’s missing first.')
      return
    }
    void run(toSave(setup.fields, edits))
  }

  const title = setup?.title || pkg
  let body: ReactNode
  if (!online) {
    body = (
      <Card>
        <p role="status" className="flex items-center gap-3 text-body text-text">
          <Spinner />
          Waiting for {nodeName} to come online
        </p>
        <p className="mt-2 text-small text-text-muted">Turn it on and check that it is on your network. This page carries on by itself.</p>
      </Card>
    )
  } else if (setupQ.isError) {
    body = <ErrorState title="Couldn't load this add-on" message={errorMessage(setupQ.error, 'The server did not answer.')} onRetry={() => void setupQ.refetch()} />
  } else if (setupQ.data && !setupQ.data.ok) {
    body = (
      <ErrorState
        title={setupQ.data.code === 'no_answer' ? `${nodeName} didn't answer` : `${pkg} isn't ready on ${nodeName}`}
        message={setupQ.data.error}
        onRetry={() => void setupQ.refetch()}
      />
    )
  } else if (!setup) {
    body = <SkeletonList rows={4} label="Loading the add-on" />
  } else {
    const visible = visibleFields(setup.fields, edits)
    const shown = visible.filter(forMe)
    const adminOnly = visible.length - shown.length
    const secrets = shown.filter((f) => f.is_sensitive)
    const choices = shown.filter((f) => !f.is_sensitive)
    const guide = typeof setup.setup_guide === 'string' ? setup.setup_guide.trim() : ''
    const field = (f: SetupField) => ({ field: f, edits, disabled: busy, onEdit: edit, error: errors.includes(f.key) ? 'This is needed.' : undefined })
    body = (
      <form onSubmit={onSave} className="space-y-4" noValidate>
        {hasSignIns && (
          <Card as="section" aria-labelledby="addon-sign-in">
            <CardHeader id="addon-sign-in" title="Sign in" />
            {own.length + unset.length > 0 && (
              <ul className="divide-y divide-border">
                {own.map((o) => (
                  <AddonOwnSignInRow
                    key={o.provider}
                    signIn={o}
                    nodeName={nodeName}
                    admin={admin}
                    disabled={busy || !node.public_key}
                    redirect={setup.sign_in_redirect}
                    onSignIn={() => {
                      try {
                        window.location.assign(startOwnSignIn(o, { nodeId: node.node_id, pkg }, window.location.origin, setup.sign_in_redirect))
                      } catch (err) {
                        toast.error(errorMessage(err, 'Could not start the sign-in'))
                      }
                    }}
                  />
                ))}
                {unset.map((d) => (
                  <li key={d.provider} className="py-3 first:pt-0 last:pb-0">
                    <p className="text-subheading text-text">{d.name}</p>
                    <p className="text-small break-words text-text-muted">
                      {admin
                        ? `Put the ${d.name} client ID in below first (the steps are beside it), then sign in here.`
                        : `An admin has to set up ${d.name} for this home before you can sign in.`}
                    </p>
                  </li>
                ))}
              </ul>
            )}
            {!hasShared ? null : accounts.isError ? (
              <ErrorState className="py-2" title="Couldn't check your sign-ins" message={errorMessage(accounts.error, 'The server did not answer.')} onRetry={() => void accounts.refetch()} />
            ) : !accounts.data ? (
              <SkeletonList rows={1} label="Checking your sign-ins" />
            ) : (
              <ul className="divide-y divide-border">
                {setup.sign_ins.flatMap((s) => {
                  const account = accounts.data.find((a) => a.provider === s.provider)
                  if (!account) return []
                  return (
                    <AddonSignInRow
                      key={s.provider}
                      householdId={hh}
                      pkg={pkg}
                      title={title}
                      account={account}
                      used={usesSignIn(setup, s.provider, edits, accounts.data.filter((x) => x.signed_in).map((x) => x.provider))}
                      superuser={superuser}
                      disabled={busy}
                      onConnect={() => connect(setup, s.provider)}
                      onUse={() => {
                        const f = setup.fields.find((x) => x.key === s.setting?.key)
                        if (f && s.setting) choose(f, s.setting.value)
                      }}
                      onSignedOut={() => {
                        setOutcome(null)
                        void accounts.refetch()
                      }}
                    />
                  )
                })}
              </ul>
            )}
          </Card>
        )}
        {secrets.length > 0 && (
          <Card as="section" aria-labelledby="addon-passwords">
            <CardHeader id="addon-passwords" title="Passwords and keys" />
            {guide && (
              <details className="group mb-4">
                <summary className="flex min-h-11 cursor-pointer list-none items-center gap-2 text-body text-text [&::-webkit-details-marker]:hidden">
                  <ChevronRight size={16} aria-hidden className="shrink-0 text-text-muted transition-transform duration-(--duration-hover) group-open:rotate-90 motion-reduce:transition-none" />
                  Where to get these
                </summary>
                <div className="max-w-prose pb-2 text-body text-text">
                  <Markdown>{guide}</Markdown>
                </div>
              </details>
            )}
            <div className="space-y-4">
              {secrets.map((f) => (
                <div key={f.key} className="space-y-1">
                  <SecretField {...field(f)} />
                  {admin && <ClientIdSteps fieldKey={f.key} redirect={setup.sign_in_redirect} />}
                </div>
              ))}
            </div>
          </Card>
        )}
        {choices.length > 0 && (
          <Card as="section" aria-labelledby="addon-choices">
            <CardHeader id="addon-choices" title="Choices" />
            <div className="space-y-4">
              {choices.map((f) => (
                <div key={f.key} className="space-y-1">
                  <ChoiceField {...field(f)} onPick={choose} householdId={hh} />
                  {admin && <ClientIdSteps fieldKey={f.key} redirect={setup.sign_in_redirect} />}
                </div>
              ))}
            </div>
          </Card>
        )}
        {adminOnly > 0 && <p className="text-small text-text-muted">An admin sets up the rest of {title} for the whole home.</p>}
        {!hasSignIns && shown.length === 0 && adminOnly === 0 && <Alert title="Nothing to fill in">{title} works without a sign-in, a password or a choice.</Alert>}
        <OutcomeNote outcome={outcome} title={title} example={setup.example} nodeName={nodeName} busy={busy} onAgain={() => void run({})} />
        <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
          <Button type="submit" variant="primary" loading={busy} disabled={setupQ.isPlaceholderData}>
            Save
          </Button>
          <p role="status" className="min-w-0 flex-1 basis-60 text-small text-text-muted">
            {busy ? `Saving on ${nodeName} and trying ${title}…` : node.key_fingerprint ? `Only ${nodeName} can open what you save. Its key: ${node.key_fingerprint}.` : ''}
          </p>
        </div>
      </form>
    )
  }

  return (
    <div className="mx-auto max-w-3xl space-y-4">
      <PageHeader title={title} description={`Set up ${title}. Jarvis keeps these on ${nodeName} only.`} actions={back} />
      {body}
      {user?.is_superuser && (
        <UninstallAddon
          nodeId={node.node_id}
          nodeName={nodeName}
          pkg={pkg}
          title={title}
          signIns={(setup?.sign_ins ?? []).flatMap((s) => accounts.data?.filter((a) => a.provider === s.provider && a.signed_in).map((a) => a.label) ?? [])}
          online={online}
          onDone={() => {
            void qc.invalidateQueries({ queryKey: ['installed-addons'] })
            qc.removeQueries({ queryKey: ['addon-setup', node.node_id, pkg] })
            toast.success(`${title} is uninstalled from ${nodeName}`)
            navigate('/addons', { replace: true })
          }}
        />
      )}
    </div>
  )
}

/** OutcomeNote is what Save found. "Ready" is only ever said after a check that passed. */
function OutcomeNote({ outcome, title, example, nodeName, busy, onAgain }: { outcome: Outcome | null; title: string; example?: string; nodeName: string; busy: boolean; onAgain: () => void }) {
  if (!outcome || busy) return null
  if (!outcome.ok) return <Alert tone="danger" title="That didn’t work">{outcome.error}</Alert>
  switch (outcome.state) {
    case 'ready':
      return (
        <Alert tone="success" title={`${title} is ready.`}>
          {example ? `Try: “${example}”.` : undefined}
        </Alert>
      )
    case 'failed':
      return (
        <Alert tone="danger" title={`${title} isn’t working yet.`}>
          {outcome.message && <p>{outcome.message}</p>}
          <p>Your changes are saved. Fix what it says, or check again.</p>
          <Button size="sm" className="mt-2" onClick={onAgain}>
            Check again
          </Button>
        </Alert>
      )
    case 'refused':
      return (
        <Alert tone="danger" title="Nothing was saved">
          {outcome.message || `${nodeName} refused the change.`}
        </Alert>
      )
    case 'waiting':
      return <Alert tone="warning" title={`${nodeName} hasn’t taken the change yet`}>It takes it when it is back. Press Save to try again now.</Alert>
    default:
      return <Alert title="Saved">Jarvis can’t check {title} by itself. Ask it for something to see that it works.</Alert>
  }
}
