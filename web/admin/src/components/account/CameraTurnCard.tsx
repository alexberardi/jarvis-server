import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import { getHouseholdSettings, putHouseholdSetting } from '@/api/household'
import { Button, Card, CardHeader, Input } from '@/components/ui'
import { errorMessage } from '@/lib/errors'

const settingsKey = (hh: string) => ['household-settings', hh]
const URL_KEY = 'cameras.turn_url'
const USER_KEY = 'cameras.turn_username'
const PASS_KEY = 'cameras.turn_credential'
const SECRET_KEY = 'cameras.turn_secret'

const str = (v: unknown) => (typeof v === 'string' ? v : '')
/** A secret reads back masked when set, null when not. */
const isSet = (v: unknown) => typeof v === 'string' && v !== ''

/**
 * CameraTurnCard is the household's TURN server for watching cameras away from home
 * (docs/cc/camera-webrtc.md D3, W8). With a shared secret every live view gets its own login that
 * expires; a username and password are for TURN servers without one. Household admins only.
 */
export default function CameraTurnCard({ hh }: { hh: string }) {
  const qc = useQueryClient()
  const settings = useQuery({ queryKey: settingsKey(hh), queryFn: () => getHouseholdSettings(hh) })
  const saved = { url: str(settings.data?.[URL_KEY]), user: str(settings.data?.[USER_KEY]) }
  const [url, setUrl] = useState<string | null>(null)
  const [user, setUser] = useState<string | null>(null)
  const [secret, setSecret] = useState('')
  const [pass, setPass] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState<'save' | 'remove' | null>(null)
  const urlValue = url ?? saved.url
  const userValue = user ?? saved.user
  const secretSet = isSet(settings.data?.[SECRET_KEY])
  const passSet = isSet(settings.data?.[PASS_KEY])
  const changed = urlValue.trim() !== saved.url || userValue.trim() !== saved.user || secret !== '' || pass !== ''

  async function write(values: [string, string][], done: string, kind: 'save' | 'remove') {
    setBusy(kind)
    setError('')
    try {
      for (const [k, v] of values) await putHouseholdSetting(hh, k, v)
      await qc.invalidateQueries({ queryKey: settingsKey(hh) })
      setUrl(null)
      setUser(null)
      setSecret('')
      setPass('')
      toast.success(done)
    } catch (err) {
      setError(errorMessage(err, 'Could not save the TURN server'))
    } finally {
      setBusy(null)
    }
  }

  function save() {
    const values: [string, string][] = [] // the URL first: the server checks it
    if (urlValue.trim() !== saved.url) values.push([URL_KEY, urlValue.trim()])
    if (userValue.trim() !== saved.user) values.push([USER_KEY, userValue.trim()])
    if (secret) values.push([SECRET_KEY, secret])
    if (pass) values.push([PASS_KEY, pass])
    void write(values, 'TURN server saved', 'save')
  }

  return (
    <Card as="section" aria-labelledby="household-turn" className="space-y-4">
      <CardHeader
        id="household-turn"
        title="Cameras away from home"
        description="Live view and talking work on your home network. To use them away from home, add a TURN server, such as coturn. Without one, the app shows cameras a few seconds behind and you can't talk."
      />
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          save()
        }}
      >
        <Input
          label="TURN server"
          placeholder="e.g. turn:turn.example.com:3478"
          autoComplete="off"
          spellCheck={false}
          value={urlValue}
          error={error || undefined}
          onChange={(e) => setUrl(e.target.value)}
        />
        <Input
          label="Shared secret"
          type="password"
          autoComplete="new-password"
          hint={`coturn's static-auth-secret. Each live view then gets its own login, valid for a day.${secretSet ? ' Saved; type a new one to replace it.' : ''}`}
          placeholder={secretSet ? '••••••••' : undefined}
          value={secret}
          onChange={(e) => setSecret(e.target.value)}
        />
        <details className="group space-y-4 text-small">
          <summary className="cursor-pointer text-text-muted">TURN server without a shared secret</summary>
          <div className="mt-4 space-y-4">
            <Input label="Username" autoComplete="off" spellCheck={false} value={userValue} onChange={(e) => setUser(e.target.value)} />
            <Input
              label="Password"
              type="password"
              autoComplete="new-password"
              hint={`Every device that opens a live view can read this password.${passSet ? ' Saved; type a new one to replace it.' : ''}`}
              placeholder={passSet ? '••••••••' : undefined}
              value={pass}
              onChange={(e) => setPass(e.target.value)}
            />
          </div>
        </details>
        <div className="flex flex-wrap gap-2">
          <Button type="submit" loading={busy === 'save'} disabled={!changed || busy !== null}>
            Save
          </Button>
          {saved.url && (
            <Button
              type="button"
              variant="secondary"
              loading={busy === 'remove'}
              disabled={busy !== null}
              onClick={() => void write([[URL_KEY, ''], [USER_KEY, ''], [PASS_KEY, ''], [SECRET_KEY, '']], 'TURN server removed', 'remove')}
            >
              Remove
            </Button>
          )}
        </div>
      </form>
    </Card>
  )
}
