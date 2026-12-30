import { beforeEach, describe, expect, it } from 'vitest'
import { sha256 } from '@noble/hashes/sha2.js'
import { utf8ToBytes } from '@noble/hashes/utils.js'
import { finishOwnSignIn, ownSignInRedirect, peekOwnSignIn, startOwnSignIn, type OwnSignIn } from './addonOAuth'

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
const b64url = (b: Uint8Array) => btoa(String.fromCharCode(...b)).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')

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
    expect(q.get('state')).toMatch(/^[0-9a-f]{32}$/)
    expect(peekOwnSignIn(q.get('state')!)).toEqual({ nodeId: 'n1', pkg: 'jukebox', friendly: 'Jukebox' })
    // The verifier stays in this tab, never in the URL; the challenge is its SHA-256.
    const verifier = JSON.parse(sessionStorage.getItem(`jarvis.addonSignIn.${q.get('state')}`)!).verifier as string
    expect(verifier).toMatch(/^[A-Za-z0-9_-]{43}$/)
    expect(url.toString()).not.toContain(verifier)
    expect(q.get('code_challenge')).toBe(b64url(sha256(utf8ToBytes(verifier))))
  })

  it('gives back the code with its verifier and redirect, once, to seal to the computer', () => {
    const state = new URL(startOwnSignIn(jukebox, to, 'http://jarvis.local:7700')).searchParams.get('state')!
    const done = finishOwnSignIn(new URLSearchParams({ code: 'c1', state }))
    expect(done.nodeId).toBe('n1')
    expect(done.pkg).toBe('jukebox')
    expect(done.provider).toBe('jukebox')
    expect(done.values.code).toBe('c1')
    expect(done.values.redirect_uri).toBe('http://jarvis.local:7700/addon-sign-in')
    expect(done.values.code_verifier).toMatch(/^[A-Za-z0-9_-]{43}$/)
    expect(() => finishOwnSignIn(new URLSearchParams({ code: 'c1', state }))).toThrow(/start again/i)
  })

  it('goes through the relay when the install has one: its bounce is the redirect, and the state names this page', () => {
    const relay = 'https://relay.example/oauth/bounce'
    const q = new URL(startOwnSignIn(jukebox, to, 'http://10.0.0.5:7710', relay)).searchParams
    expect(q.get('redirect_uri')).toBe(relay)
    const sent = JSON.parse(atob(q.get('state')!.replace(/-/g, '+').replace(/_/g, '/')))
    expect(sent.r).toBe('http://10.0.0.5:7710/addon-sign-in')
    expect(peekOwnSignIn(q.get('state')!)).toEqual({ nodeId: 'n1', pkg: 'jukebox', friendly: 'Jukebox' })
    // The relay sends the browser on with the state as it was sent; the exchange names the bounce.
    const done = finishOwnSignIn(new URLSearchParams({ code: 'c2', state: q.get('state')! }))
    expect(done.values.redirect_uri).toBe(relay)
    expect(done.values.code).toBe('c2')
  })

  it('says what went wrong: a refusal, or a state it never sent', () => {
    expect(() => finishOwnSignIn(new URLSearchParams({ error: 'access_denied', state: 'x' }))).toThrow(/didn’t allow/)
    expect(() => finishOwnSignIn(new URLSearchParams({ error: 'server_error', error_description: 'Try later', state: 'x' }))).toThrow('The sign-in didn’t finish: Try later')
    expect(() => finishOwnSignIn(new URLSearchParams({ code: 'c', state: 'nope' }))).toThrow(/start again/i)
  })

  it('refuses a provider only the phone can sign in to, and names the redirect an admin registers', () => {
    expect(() => startOwnSignIn({ ...jukebox, browser: false }, to, 'http://h')).toThrow(/phone app/)
    expect(ownSignInRedirect('https://jarvis.example')).toBe('https://jarvis.example/addon-sign-in')
  })
})
