import { isAxiosError } from 'axios'
import { useEffect, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Check, ChevronDown, Copy, LogIn, Plug, Plus, RefreshCw, Trash2 } from 'lucide-react'
import { toast } from 'sonner'
import {
  addConnector,
  connectorSignIn,
  listConnectors,
  refreshConnector,
  removeConnector,
  switchConnectorTool,
  type Connector,
} from '@/api/connectors'
import AccessTokens, { McpAddress, SectionHeader } from '@/components/connectors/AccessTokens'
import ScreenAdvanced from '@/components/settings/ScreenAdvanced'
import { useScrollToHash } from '@/hooks/useScrollToHash'
import { Alert, Badge, Button, Card, Dialog, EmptyState, ErrorState, Input, PageHeader, SkeletonList, Switch } from '@/components/ui'
import { useAuth } from '@/hooks/useAuth'
import { errorMessage } from '@/lib/errors'
import { cn } from '@/lib/utils'

const needsSignIn = (c: Connector) => c.auth === 'oauth' && !c.signed_in

/**
 * ConnectorsPage is Use Jarvis in other apps (docs/SIMPLE-SETUP.md): the caller's MCP servers (ALWAYS-ON.md G7): add one by its address, sign in
 * when it asks, switch its tools on or off. Only the member who adds a connector can use it. Below them, the access tokens that let another
 * assistant use Jarvis; Jarvis's MCP address is under Advanced.
 */
export default function ConnectorsPage() {
  const { activeHouseholdId: hh } = useAuth()
  const qc = useQueryClient()
  useScrollToHash() // /access-tokens lands on #access-tokens
  const key = ['connectors', hh]
  const list = useQuery({ queryKey: key, queryFn: () => listConnectors(hh), retry: false })
  const [adding, setAdding] = useState(false)
  const [removing, setRemoving] = useState<Connector | null>(null)
  const [busy, setBusy] = useState(false)
  // A connector whose server needs a client id entered by hand, and where its sign-in comes back.
  const [needsClient, setNeedsClient] = useState<{ connector: Connector; callback: string } | null>(null)
  const watch = useRef<number | undefined>(undefined)
  useEffect(() => () => window.clearInterval(watch.current), [])

  const reload = () => qc.invalidateQueries({ queryKey: key })

  // The window opens in the click itself (a window opened after an await is blocked) and is
  // sent to the provider once jarvisd answers. The sign-in ends on jarvisd's own page; the
  // list reloads when that window closes or this tab gets focus back.
  // A server that can't register Jarvis asks for a client id: the dialog below, then this again.
  async function signIn(c: Connector, client?: { client_id: string; client_secret?: string }) {
    const win = window.open('', '_blank')
    if (!win) {
      toast.error('Your browser blocked the sign-in window. Allow pop-ups for Jarvis and try again.')
      return
    }
    win.opener = null
    try {
      win.location.href = await connectorSignIn(hh, c.id, client)
    } catch (err) {
      win.close()
      const body = isAxiosError(err) ? (err.response?.data as { code?: string; callback_url?: string } | undefined) : undefined
      if (body?.code === 'connector_no_registration' && body.callback_url) {
        setNeedsClient({ connector: c, callback: body.callback_url })
        return
      }
      toast.error(errorMessage(err, 'Could not start the sign-in'))
      return
    }
    setNeedsClient(null)
    window.clearInterval(watch.current)
    watch.current = window.setInterval(() => {
      if (win.closed) {
        window.clearInterval(watch.current)
        void reload()
      }
    }, 1000)
  }

  async function remove() {
    if (!removing) return
    setBusy(true)
    try {
      await removeConnector(hh, removing.id)
      await reload()
      toast(`${removing.name} removed`)
      setRemoving(null)
    } catch (err) {
      toast.error(errorMessage(err, 'Could not remove it'))
    } finally {
      setBusy(false)
    }
  }

  const items = list.data?.connectors ?? []
  return (
    <div className="mx-auto max-w-3xl space-y-6">
      <PageHeader title="Use Jarvis in other apps" description="Let Jarvis use your other apps for you, and let other assistants use Jarvis." />
      <section aria-labelledby="connectors-title" className="space-y-3">
        <SectionHeader
          id="connectors-title"
          title="Apps Jarvis uses"
          description="Tools from apps you add, such as your notes, tasks or calendar. Only you can use the ones you add."
          action={
            <Button size="sm" variant="primary" icon={<Plus size={16} aria-hidden />} onClick={() => setAdding(true)}>
              Add connector
            </Button>
          }
        />
        {list.data?.model_warning && (
          <Alert tone="warning" title="Many tools for a small model">
            {list.data.model_warning}
          </Alert>
        )}
        {list.isError ? (
          <Card flush>
            <ErrorState title="Couldn't load connectors" message={errorMessage(list.error, 'Check your connection and try again.')} onRetry={() => list.refetch()} />
          </Card>
        ) : list.isLoading ? (
          <Card flush>
            <SkeletonList rows={2} label="Loading connectors" />
          </Card>
        ) : items.length === 0 ? (
          <Card flush>
            <EmptyState
              icon={<Plug size={20} />}
              title="No connectors yet"
              description="Add an MCP server by its address, such as one for your notes, tasks or calendar. Jarvis can then use its tools in chat, voice and errands."
            />
          </Card>
        ) : (
          <ul className="space-y-3" aria-label="Your connectors">
            {items.map((c) => (
              <ConnectorCard key={c.id} hh={hh} connector={c} onSignIn={() => void signIn(c)} onRemove={() => setRemoving(c)} />
            ))}
          </ul>
        )}
      </section>
      <AccessTokens />
      <ScreenAdvanced screens={[]}>
        <McpAddress />
      </ScreenAdvanced>

      {adding && <AddDialog hh={hh} onClose={() => setAdding(false)} />}
      {needsClient && (
        <ClientDialog
          name={needsClient.connector.name}
          callback={needsClient.callback}
          onClose={() => setNeedsClient(null)}
          onSignIn={(client) => void signIn(needsClient.connector, client)}
        />
      )}

      <Dialog
        open={removing !== null}
        onClose={() => !busy && setRemoving(null)}
        dismissible={!busy}
        title={removing ? `Remove ${removing.name}?` : undefined}
        description="Jarvis stops using its tools and forgets its key or sign-in."
        footer={
          <>
            <Button disabled={busy} onClick={() => setRemoving(null)}>
              Keep it
            </Button>
            <Button variant="danger" loading={busy} onClick={() => void remove()}>
              Remove
            </Button>
          </>
        }
      />
    </div>
  )
}

function ConnectorCard({ hh, connector: c, onSignIn, onRemove }: { hh: string; connector: Connector; onSignIn: () => void; onRemove: () => void }) {
  const qc = useQueryClient()
  const [open, setOpen] = useState(false)
  const [refreshing, setRefreshing] = useState(false)
  const [switching, setSwitching] = useState<string | null>(null)
  const on = c.tools.filter((t) => t.on).length
  const toolsId = `connector-${c.id}-tools`

  async function refresh() {
    setRefreshing(true)
    try {
      const got = await refreshConnector(hh, c.id)
      await qc.invalidateQueries({ queryKey: ['connectors', hh] })
      if (got.last_error) toast.error(`Couldn't list ${c.name}'s tools: ${got.last_error}`)
      else toast(`${c.name}: ${got.tools.length} tools`)
    } catch (err) {
      toast.error(errorMessage(err, 'Could not refresh it'))
    } finally {
      setRefreshing(false)
    }
  }

  async function toggle(name: string, change: { on: boolean } | { checkin: boolean }) {
    setSwitching(name)
    try {
      await switchConnectorTool(hh, c.id, name, change)
      await qc.invalidateQueries({ queryKey: ['connectors', hh] })
    } catch (err) {
      toast.error(errorMessage(err, 'Could not switch it'))
    } finally {
      setSwitching(null)
    }
  }

  return (
    <li>
      <Card as="article" aria-label={c.name} flush className="overflow-hidden">
        <div className="flex flex-wrap items-start gap-3 px-4 py-3">
          <div className="min-w-0 flex-1">
            <h2 className="text-body font-semibold text-text">{c.name}</h2>
            <p className="text-small break-all text-text-muted">{c.url}</p>
            <p className="mt-1.5 flex flex-wrap gap-1.5">
              {needsSignIn(c) ? (
                <Badge tone="warning">Needs sign-in</Badge>
              ) : c.auth === 'oauth' ? (
                <Badge tone="success">Signed in</Badge>
              ) : c.auth === 'key' ? (
                <Badge>API key</Badge>
              ) : (
                <Badge>No sign-in</Badge>
              )}
              {!needsSignIn(c) && <Badge>{c.tools.length === 0 ? 'No tools' : `${on} of ${c.tools.length} tools on`}</Badge>}
            </p>
          </div>
          <div className="flex shrink-0 gap-1">
            {needsSignIn(c) && (
              <Button size="sm" variant="primary" icon={<LogIn size={16} aria-hidden />} onClick={onSignIn}>
                Sign in
              </Button>
            )}
            {!needsSignIn(c) && (
              <Button size="icon" variant="ghost" aria-label={`Refresh ${c.name}'s tools`} loading={refreshing} onClick={() => void refresh()}>
                <RefreshCw size={16} aria-hidden />
              </Button>
            )}
            <Button size="icon" variant="ghost" aria-label={`Remove ${c.name}`} onClick={onRemove}>
              <Trash2 size={16} aria-hidden />
            </Button>
          </div>
        </div>
        {c.last_error && (
          <div className="px-4 pb-3">
            <Alert tone="danger" title="Couldn't reach it last time">
              <span className="break-words">{c.last_error}</span>
              {c.auth === 'oauth' && c.signed_in && (
                <Button size="sm" className="mt-2" icon={<LogIn size={16} aria-hidden />} onClick={onSignIn}>
                  Sign in again
                </Button>
              )}
            </Alert>
          </div>
        )}
        {c.tools.length > 0 && (
          <div className="border-t border-border">
            <button
              type="button"
              aria-expanded={open}
              aria-controls={toolsId}
              onClick={() => setOpen(!open)}
              className="flex w-full items-center justify-between gap-2 px-4 py-2.5 text-left text-small font-medium text-text-muted hover:bg-surface-alt hover:text-text focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-primary"
            >
              {open ? 'Hide tools' : 'Show tools'}
              <ChevronDown size={16} aria-hidden className={cn('transition-transform duration-(--duration-menu) ease-out motion-reduce:transition-none', open && 'rotate-180')} />
            </button>
            {open && (
              <ul id={toolsId} className="divide-y divide-border border-t border-border">
                {c.tools.map((t) => (
                  <li key={t.name} className="space-y-3 px-4 py-3">
                    <Switch
                      checked={t.on}
                      disabled={switching === t.name}
                      onCheckedChange={(v) => void toggle(t.name, { on: v })}
                      label={
                        <span className="inline-flex flex-wrap items-center gap-1.5">
                          <span className="break-all">{t.name}</span>
                          {t.read_only && <Badge>Read-only</Badge>}
                        </span>
                      }
                      description={t.description || undefined}
                    />
                    {t.checkin_ok && (
                      <Switch
                        className="pl-12"
                        checked={t.checkin}
                        disabled={switching === t.name}
                        onCheckedChange={(v) => void toggle(t.name, { checkin: v })}
                        label="Use in check-in"
                        description="Every hour, your check-in reads it and tells you what changed. Turn on Connectors in your check-in too."
                      />
                    )}
                  </li>
                ))}
              </ul>
            )}
          </div>
        )}
      </Card>
    </li>
  )
}

function AddDialog({ hh, onClose }: { hh: string; onClose: () => void }) {
  const qc = useQueryClient()
  const [name, setName] = useState('')
  const [url, setURL] = useState('')
  const [key, setKey] = useState('')
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const ready = name.trim() !== '' && url.trim() !== ''

  async function save() {
    setSaving(true)
    setError('')
    try {
      const c = await addConnector(hh, { name: name.trim(), url: url.trim(), key: key.trim() || undefined })
      await qc.invalidateQueries({ queryKey: ['connectors', hh] })
      toast.success(needsSignIn(c) ? `${c.name} added. Sign in to finish.` : `${c.name} added with ${c.tools.length} tools`)
      onClose()
    } catch (err) {
      setError(errorMessage(err, 'Could not add it'))
      setSaving(false)
    }
  }

  return (
    <Dialog
      open
      onClose={() => !saving && onClose()}
      dismissible={!saving}
      title="Add a connector"
      description="Jarvis connects to the server and lists its tools. Every tool starts on; switch off any you don't want."
      footer={
        <>
          <Button disabled={saving} onClick={onClose}>
            Cancel
          </Button>
          <Button variant="primary" type="submit" form="connector-form" loading={saving} disabled={!ready}>
            Add
          </Button>
        </>
      }
    >
      <form
        id="connector-form"
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          if (ready) void save()
        }}
      >
        <Input label="Name" maxLength={60} value={name} placeholder="e.g. Notes" onChange={(e) => setName(e.target.value)} />
        <Input
          label="Address"
          type="url"
          inputMode="url"
          autoComplete="off"
          spellCheck={false}
          value={url}
          placeholder="https://notes.example.com/mcp"
          hint="The server's MCP address. One on this network or this computer works too."
          onChange={(e) => setURL(e.target.value)}
        />
        <Input
          label="API key (optional)"
          type="password"
          autoComplete="off"
          value={key}
          hint="Only for a server that wants a fixed key. Leave it empty when the server has a sign-in: you sign in after adding it."
          onChange={(e) => setKey(e.target.value)}
        />
        {error && <Alert tone="danger">{error}</Alert>}
      </form>
    </Dialog>
  )
}

/**
 * ClientDialog asks for the client id (and secret) of an app the member creates on the
 * provider's site, for a server that doesn't let Jarvis register itself. Sign in opens the
 * provider's window in the click, as the card's button does.
 */
function ClientDialog({
  name,
  callback,
  onClose,
  onSignIn,
}: {
  name: string
  callback: string
  onClose: () => void
  onSignIn: (client: { client_id: string; client_secret?: string }) => void
}) {
  const [id, setID] = useState('')
  const [secret, setSecret] = useState('')
  const [copied, setCopied] = useState(false)
  const ready = id.trim() !== ''
  async function copy() {
    try {
      await navigator.clipboard.writeText(callback)
      setCopied(true)
    } catch {
      toast.error('Could not copy; select the address instead')
    }
  }

  return (
    <Dialog
      open
      onClose={onClose}
      title={`Sign in to ${name}`}
      description="This server doesn't let Jarvis register itself. Create an app (an OAuth client) on its site, then enter its client ID here."
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" type="submit" form="connector-client-form" disabled={!ready}>
            Sign in
          </Button>
        </>
      }
    >
      <form
        id="connector-client-form"
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          if (ready) onSignIn({ client_id: id.trim(), client_secret: secret.trim() || undefined })
        }}
      >
        <div className="space-y-1.5">
          <p className="text-small font-medium text-text">Callback address</p>
          <div className="flex items-start gap-2 rounded-control bg-surface-alt px-3 py-2">
            <code className="min-w-0 flex-1 font-mono text-small break-all text-text select-all">{callback}</code>
            <Button size="sm" icon={copied ? <Check size={14} aria-hidden /> : <Copy size={14} aria-hidden />} onClick={() => void copy()}>
              {copied ? 'Copied' : 'Copy'}
            </Button>
          </div>
          <p className="text-small text-text-muted">Give the app this address as its redirect or callback URL.</p>
        </div>
        <Input label="Client ID" autoComplete="off" spellCheck={false} value={id} onChange={(e) => setID(e.target.value)} />
        <Input
          label="Client secret (optional)"
          type="password"
          autoComplete="off"
          value={secret}
          hint="Only if the site gave the app one."
          onChange={(e) => setSecret(e.target.value)}
        />
      </form>
    </Dialog>
  )
}
