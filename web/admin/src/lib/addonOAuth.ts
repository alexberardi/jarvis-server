import { sha256 } from '@noble/hashes/sha2.js'
import { utf8ToBytes } from '@noble/hashes/utils.js'
import { randomId } from './hpke'

/*
 * An add-on's own sign-in (docs/SETUP-PARITY.md A15, build item 4): the browser runs the OAuth
 * authorization-code flow with PKCE against the add-on's provider (Spotify, say), then seals the code,
 * its verifier and the redirect URI to the add-on's computer, which exchanges them at the provider's
 * token URL from its own package code. The tokens never reach this page or jarvisd, and the page needs
 * no connect-src beyond 'self'. The verifier stays in this tab's sessionStorage until then. SHA-256 is
 * plain JavaScript: WebCrypto is missing on http://.
 */

/** OwnSignIn is an add-on's own OAuth provider, as its computer describes it (no client secret). */
export interface OwnSignIn {
  type: string
  provider: string
  friendly_name: string
  client_id: string
  keys: string[]
  authorize_url?: string
  exchange_url?: string
  scopes?: string[]
  extra_authorize_params?: Record<string, string>
  supports_pkce?: boolean
  /** A browser can sign in (PKCE, full URLs, no secret); otherwise only the phone app can. */
  browser: boolean
  /** The person has a token of theirs on that computer. */
  signed_in: boolean
}

/** Where the provider sends the browser back: an admin registers it in the provider's app. */
export const ownSignInRedirect = (origin: string) => `${origin}/addon-sign-in`

const KEY = 'jarvis.addonSignIn.'

interface Pending {
  nodeId: string
  pkg: string
  provider: string
  friendly: string
  redirect: string
  verifier: string
}

const b64url = (b: Uint8Array) => btoa(Array.from(b, (x) => String.fromCharCode(x)).join('')).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')

/** startOwnSignIn remembers the flow in this tab and returns the provider's sign-in page. */
export function startOwnSignIn(s: OwnSignIn, to: { nodeId: string; pkg: string }, origin: string, relay?: string): string {
  if (!s.browser || !s.authorize_url) throw new Error(`${s.friendly_name} can only be signed in to from the Jarvis phone app.`)
  const verifier = b64url(crypto.getRandomValues(new Uint8Array(32)))
  const state = randomId()
  // Through the relay (relay: its https bounce) the state carries where it sends the browser on.
  const redirect = relay || ownSignInRedirect(origin)
  const sent = relay ? b64url(utf8ToBytes(JSON.stringify({ t: state, r: ownSignInRedirect(origin) }))) : state
  const pending: Pending = { ...to, provider: s.provider, friendly: s.friendly_name, redirect, verifier }
  sessionStorage.setItem(KEY + state, JSON.stringify(pending))
  const url = new URL(s.authorize_url)
  const q = url.searchParams
  for (const [k, v] of Object.entries(s.extra_authorize_params ?? {})) q.set(k, v)
  q.set('response_type', 'code')
  q.set('client_id', s.client_id)
  q.set('redirect_uri', redirect)
  if (s.scopes?.length) q.set('scope', s.scopes.join(' '))
  q.set('state', sent)
  q.set('code_challenge', b64url(sha256(utf8ToBytes(verifier))))
  q.set('code_challenge_method', 'S256')
  return url.toString()
}

/** ownState is this tab's key for a returned state: a relay state's "t", else the state itself. */
function ownState(state: string): string {
  try {
    const t = JSON.parse(atob(state.replace(/-/g, '+').replace(/_/g, '/')))?.t
    if (typeof t === 'string') return t
  } catch {
    // not a relay state
  }
  return state
}

/** peekOwnSignIn is which add-on page a sign-in in this tab came from, without using it up. */
export function peekOwnSignIn(state: string): { nodeId: string; pkg: string; friendly: string } | null {
  const raw = sessionStorage.getItem(KEY + ownState(state))
  if (!raw) return null
  const p = JSON.parse(raw) as Pending
  return { nodeId: p.nodeId, pkg: p.pkg, friendly: p.friendly }
}

/** A finished sign-in: what to seal to the add-on's computer, which exchanges it for the tokens. */
export interface OwnSignInDone {
  nodeId: string
  pkg: string
  provider: string
  values: { code: string; code_verifier: string; redirect_uri: string }
}

/** finishOwnSignIn reads what the provider sent back, once: a sign-in this tab started, or why not. */
export function finishOwnSignIn(params: URLSearchParams): OwnSignInDone {
  const state = ownState(params.get('state') ?? '')
  const raw = sessionStorage.getItem(KEY + state)
  sessionStorage.removeItem(KEY + state)
  if (params.get('error')) {
    const why = params.get('error_description')
    throw new Error(params.get('error') === 'access_denied' ? 'You didn’t allow it, so nothing changed.' : `The sign-in didn’t finish${why ? `: ${why}` : '.'}`)
  }
  const code = params.get('code')
  if (!raw || !code) throw new Error('This sign-in isn’t one this browser started, or it was already used. Start again from the add-on’s page.')
  const p = JSON.parse(raw) as Pending
  return { nodeId: p.nodeId, pkg: p.pkg, provider: p.provider, values: { code, code_verifier: p.verifier, redirect_uri: p.redirect } }
}

/**
 * What an admin does in a provider's developer dashboard, for the providers whose steps are known, by
 * the add-on's client ID setting. The add-on declares its sign-in only once that is set, so the steps
 * go beside the setting, not on the sign-in.
 */
export const DASHBOARD: Record<string, { provider: string; name: string; url: string; where: string; steps: string }> = {
  SPOTIFY_CLIENT_ID: {
    provider: 'spotify',
    name: 'Spotify',
    url: 'https://developer.spotify.com/dashboard',
    where: 'the Spotify developer dashboard',
    steps:
      'Create an app that uses the Web API, put its client ID in Spotify Client ID, and add the redirect URI. Spotify takes only an https:// address or http://127.0.0.1. Until Spotify approves the app, add each person’s Spotify email under User Management, up to 25.',
  },
}
