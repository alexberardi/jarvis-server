import { beforeEach, describe, expect, it, vi } from 'vitest'
import { finishOwnSignIn, ownSignInRedirect, startOwnSignIn, type OwnSignIn } from './addonOAuth'

const jukebox: OwnSignIn = {
  type: 'oauth',
  provider: 'jukebox',
  friendly_name: 'Jukebox',
  client_id: 'jb-client',
  keys: ['access_token', 'refresh_token'],
  authorize_url: 'https://jukebox.example/authorize?x=1',
  exchange_url: 'https://jukebox.example/token',
  scopes: ['play', 'read'],
  extra_authorize_params: { show_dialog: 'true' },
  supports_pkce: true,
  browser: true,
  signed_in: false,
}
const to = { nodeId: 'n1', pkg: 'jukebox' }

describe('own sign-in (A15)', () => {
  beforeEach(() => sessionStorage.clear())

  it('asks the provider with PKCE (S256) and comes back to this page', () => {
    const url = new URL(startOwnSignIn(jukebox, to, 'http://jarvis.local:7700'))
    const q = url.searchParams
    expect(url.origin + url.pathname).toBe('https://jukebox.example/authorize')
    expect(q.get('x')).toBe('1')
    expect(q.get('response_type')).toBe('code')
    expect(q.get('client_id')).toBe('jb-client')
    expect(q.get('redirect_uri')).toBe('http://jarvis.local:7700/addon-sign-in')
    expect(q.get('scope')).toBe('play read')
    expect(q.get('show_dialog')).toBe('true')
    expect(q.get('code_challenge_method')).toBe('S256')
    expect(q.get('code_challenge')).toMatch(/^[A-Za-z0-9_-]{43}$/)
    expect(q.get('state')).toMatch(/^[0-9a-f]{32}$/)
    // The verifier stays in this tab, never in the URL.
    const kept = sessionStorage.getItem(`jarvis.addonSignIn.${q.get('state')}`)
    expect(kept).toContain('"verifier"')
    expect(url.toString()).not.toContain(JSON.parse(kept!).verifier)
  })

  it('exchanges the code from the browser and keeps only the declared keys and the expiry', async () => {
    const q = new URL(startOwnSignIn(jukebox, to, 'http://jarvis.local:7700')).searchParams
    const fetch = vi.fn().mockResolvedValue(new Response(JSON.stringify({ access_token: 'at', refresh_token: 'rt', expires_in: 3600, scope: 'play', token_type: 'Bearer' })))
    const done = await finishOwnSignIn(new URLSearchParams({ code: 'c1', state: q.get('state')! }), fetch)
    expect(done).toEqual({ nodeId: 'n1', pkg: 'jukebox', provider: 'jukebox', values: { access_token: 'at', refresh_token: 'rt', expires_in: '3600' } })
    const [url, init] = fetch.mock.calls[0]
    expect(url).toBe('https://jukebox.example/token')
    const body = new URLSearchParams(init.body)
    expect(body.get('grant_type')).toBe('authorization_code')
    expect(body.get('code')).toBe('c1')
    expect(body.get('client_id')).toBe('jb-client')
    expect(body.get('redirect_uri')).toBe('http://jarvis.local:7700/addon-sign-in')
    expect(body.get('code_verifier')).toMatch(/^[A-Za-z0-9_-]{43,128}$/)
    expect(body.has('client_secret')).toBe(false)
    // One use: the same state again is refused.
    await expect(finishOwnSignIn(new URLSearchParams({ code: 'c1', state: q.get('state')! }), fetch)).rejects.toThrow(/start again/i)
  })

  it('says what went wrong: a refusal, a state it never sent, a token endpoint that says no', async () => {
    await expect(finishOwnSignIn(new URLSearchParams({ error: 'access_denied', state: 'x' }), vi.fn())).rejects.toThrow(/didn’t allow/)
    await expect(finishOwnSignIn(new URLSearchParams({ code: 'c', state: 'nope' }), vi.fn())).rejects.toThrow(/start again/i)
    const q = new URL(startOwnSignIn(jukebox, to, 'http://h')).searchParams
    const fetch = vi.fn().mockResolvedValue(new Response(JSON.stringify({ error: 'invalid_grant', error_description: 'Invalid redirect URI' }), { status: 400 }))
    await expect(finishOwnSignIn(new URLSearchParams({ code: 'c', state: q.get('state')! }), fetch)).rejects.toThrow('Invalid redirect URI')
  })

  it('names the redirect an admin registers', () => {
    expect(ownSignInRedirect('https://jarvis.example')).toBe('https://jarvis.example/addon-sign-in')
  })
})
