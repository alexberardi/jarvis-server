import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Check, Copy, KeyRound, Plus, Trash2 } from 'lucide-react'
import { toast } from 'sonner'
import { createMCPToken, listMCPTokens, mcpURL, revokeMCPToken, type MCPToken, type NewMCPToken } from '@/api/mcpTokens'
import { Alert, Button, Card, Dialog, EmptyState, ErrorState, Input, PageHeader, Select, SkeletonList } from '@/components/ui'
import { useAuth } from '@/hooks/useAuth'
import { errorMessage } from '@/lib/errors'
import { formatServerTime, timeAgo } from '@/lib/time'

const expiryOptions = [
  { value: '0', label: 'Never' },
  { value: '30', label: 'In 30 days' },
  { value: '90', label: 'In 90 days' },
]

/**
 * AccessTokensPage lets another assistant (Claude Code, Cursor, Claude Desktop) use Jarvis as an
 * MCP server (SKILLS-AND-MCP-SERVER.md M3): a token acts as the caller in this household, with
 * their tools and connectors, until it expires or is revoked.
 */
export default function AccessTokensPage() {
  const { activeHouseholdId: hh } = useAuth()
  const qc = useQueryClient()
  const key = ['mcp-tokens', hh]
  const list = useQuery({ queryKey: key, queryFn: () => listMCPTokens(hh), retry: false })
  const [creating, setCreating] = useState(false)
  const [created, setCreated] = useState<NewMCPToken | null>(null)
  const [revoking, setRevoking] = useState<MCPToken | null>(null)
  const [busy, setBusy] = useState(false)

  async function revoke() {
    if (!revoking) return
    setBusy(true)
    try {
      await revokeMCPToken(hh, revoking.id)
      await qc.invalidateQueries({ queryKey: key })
      toast(`${revoking.name} revoked`)
      setRevoking(null)
    } catch (err) {
      toast.error(errorMessage(err, 'Could not revoke it'))
    } finally {
      setBusy(false)
    }
  }

  const items = list.data ?? []
  return (
    <div className="mx-auto max-w-3xl">
      <PageHeader
        title="Access tokens"
        description="Let another assistant, such as Claude Code, Cursor or Claude Desktop, use Jarvis. A token acts as you in this household, with your tools and connectors."
        actions={
          <Button size="sm" variant="primary" icon={<Plus size={16} aria-hidden />} onClick={() => setCreating(true)}>
            New token
          </Button>
        }
      />
      <Card className="mb-4">
        <CopyField label="Jarvis's MCP address" value={mcpURL()} hint="Add it to the assistant as a streamable HTTP server, with a token as its bearer key." />
      </Card>
      {list.isError ? (
        <Card flush>
          <ErrorState title="Couldn't load your tokens" message={errorMessage(list.error, 'Check your connection and try again.')} onRetry={() => list.refetch()} />
        </Card>
      ) : list.isLoading ? (
        <Card flush>
          <SkeletonList rows={2} label="Loading tokens" />
        </Card>
      ) : items.length === 0 ? (
        <Card flush>
          <EmptyState
            icon={<KeyRound size={20} />}
            title="No tokens yet"
            description="Make one for each app or computer, so you can revoke one without the others."
          />
        </Card>
      ) : (
        <Card flush>
          <ul className="divide-y divide-border" aria-label="Your tokens">
            {items.map((t) => (
              <li key={t.id} className="flex items-start gap-3 px-4 py-3">
                <div className="min-w-0 flex-1">
                  <p className="text-body font-semibold break-words text-text">{t.name}</p>
                  <p className="text-small text-text-muted">
                    {t.last_used_at ? `Last used ${timeAgo(t.last_used_at)}` : 'Never used'} ·{' '}
                    {t.expires_at ? `Expires ${formatServerTime(t.expires_at, { dateStyle: 'medium' })}` : 'Never expires'}
                  </p>
                </div>
                <Button size="sm" variant="ghost" icon={<Trash2 size={16} aria-hidden />} aria-label={`Revoke ${t.name}`} onClick={() => setRevoking(t)}>
                  Revoke
                </Button>
              </li>
            ))}
          </ul>
        </Card>
      )}

      {creating && (
        <CreateDialog
          hh={hh}
          onClose={() => setCreating(false)}
          onCreated={(t) => {
            setCreating(false)
            setCreated(t)
            void qc.invalidateQueries({ queryKey: key })
          }}
        />
      )}
      {created && <CreatedDialog token={created} onClose={() => setCreated(null)} />}

      <Dialog
        open={revoking !== null}
        onClose={() => !busy && setRevoking(null)}
        dismissible={!busy}
        title={revoking ? `Revoke ${revoking.name}?` : undefined}
        description="Anything using it stops working right away."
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
    </div>
  )
}

function CopyField({ label, value, hint }: { label: string; value: string; hint?: string }) {
  const [copied, setCopied] = useState(false)
  async function copy() {
    try {
      await navigator.clipboard.writeText(value)
      setCopied(true)
    } catch {
      toast.error('Could not copy; select it instead')
    }
  }
  return (
    <div className="space-y-1.5">
      <p className="text-small font-medium text-text">{label}</p>
      <div className="flex items-start gap-2 rounded-control bg-surface-alt px-3 py-2">
        <code className="min-w-0 flex-1 font-mono text-small break-all text-text select-all">{value}</code>
        <Button size="sm" icon={copied ? <Check size={14} aria-hidden /> : <Copy size={14} aria-hidden />} aria-label={`Copy ${label}`} onClick={() => void copy()}>
          {copied ? 'Copied' : 'Copy'}
        </Button>
      </div>
      {hint && <p className="text-small text-text-muted">{hint}</p>}
    </div>
  )
}

function CreateDialog({ hh, onClose, onCreated }: { hh: string; onClose: () => void; onCreated: (t: NewMCPToken) => void }) {
  const [name, setName] = useState('')
  const [days, setDays] = useState('0')
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const ready = name.trim() !== ''

  async function save() {
    setSaving(true)
    setError('')
    try {
      onCreated(await createMCPToken(hh, name.trim(), Number(days) as 0 | 30 | 90))
    } catch (err) {
      setError(errorMessage(err, 'Could not make the token'))
      setSaving(false)
    }
  }

  return (
    <Dialog
      open
      onClose={() => !saving && onClose()}
      dismissible={!saving}
      title="New access token"
      description="Name it after where you'll use it, so you know which one to revoke."
      footer={
        <>
          <Button disabled={saving} onClick={onClose}>
            Cancel
          </Button>
          <Button variant="primary" type="submit" form="mcp-token-form" loading={saving} disabled={!ready}>
            Make token
          </Button>
        </>
      }
    >
      <form
        id="mcp-token-form"
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          if (ready) void save()
        }}
      >
        <Input label="Name" maxLength={60} value={name} placeholder="e.g. Claude Code on my laptop" onChange={(e) => setName(e.target.value)} />
        <Select label="Expires" options={expiryOptions} value={days} onValueChange={setDays} />
        {error && <Alert tone="danger">{error}</Alert>}
      </form>
    </Dialog>
  )
}

function CreatedDialog({ token: t, onClose }: { token: NewMCPToken; onClose: () => void }) {
  const command = `claude mcp add --transport http jarvis ${mcpURL()} --header "Authorization: Bearer ${t.token}"`
  return (
    <Dialog
      open
      onClose={onClose}
      title={`${t.name} is ready`}
      description="Copy the token now: Jarvis won't show it again."
      footer={
        <Button variant="primary" onClick={onClose}>
          Done
        </Button>
      }
    >
      <div className="space-y-4">
        <CopyField label="Token" value={t.token} />
        <CopyField label="For Claude Code" value={command} hint="Other assistants take the address and the token as an Authorization: Bearer header." />
        <Alert tone="warning">Anyone with this token can use Jarvis as you, without asking first. Keep it private.</Alert>
      </div>
    </Dialog>
  )
}
