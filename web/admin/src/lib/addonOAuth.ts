import { sha256 } from '@noble/hashes/sha2.js'
import { utf8ToBytes } from '@noble/hashes/utils.js'
import { randomId } from './hpke'

/*
 * An add-on's own sign-in (docs/SETUP-PARITY.md A15, build item 4): the browser does the OAuth
 * authorization-code flow with PKCE against the add-on's provider (Spotify, say), then seals the
 * token response to the add-on's computer, so jarvisd never holds those tokens. The verifier stays
 * in this tab's sessionStorage. SHA-256 is plain JavaScript: WebCrypto is missing on http://.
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
  extra_exchange_params?: Record<string, string>
  send_redirect_uri_in_exchange?: boolean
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
  clientId: string
  keys: string[]
  exchangeUrl: string
  redirect: string
  sendRedirect: boolean
  extra: Record<string, string>
  verifier: string
}

const b64url = (b: Uint8Array) => btoa(Array.from(b, (x) => String.fromCharCode(x)).join('')).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')

/** startOwnSignIn remembers the flow in this tab and returns the provider's sign-in page. */
export function startOwnSignIn(s: OwnSignIn, to: { nodeId: string; pkg: string }, origin: string): string {
  if (!s.browser || !s.authorize_url || !s.exchange_url) throw new Error(`${s.friendly_name} can only be signed in to from the Jarvis phone app.`)
  const verifier = b64url(crypto.getRandomValues(new Uint8Array(32)))
  const state = randomId()
  const redirect = ownSignInRedirect(origin)
  const pending: Pending = {
    ...to,
    provider: s.provider,
    friendly: s.friendly_name,
    clientId: s.client_id,
    keys: s.keys,
    exchangeUrl: s.exchange_url,
    redirect,
    sendRedirect: s.send_redirect_uri_in_exchange !== false,
    extra: s.extra_exchange_params ?? {},
    verifier,
  }
  sessionStorage.setItem(KEY + state, JSON.stringify(pending))
  const url = new URL(s.authorize_url)
  const q = url.searchParams
  for (const [k, v] of Object.entries(s.extra_authorize_params ?? {})) q.set(k, v)
  q.set('response_type', 'code')
  q.set('client_id', s.client_id)
  q.set('redirect_uri', redirect)
  if (s.scopes?.length) q.set('scope', s.scopes.join(' '))
  q.set('state', state)
  q.set('code_challenge', b64url(sha256(utf8ToBytes(verifier))))
  q.set('code_challenge_method', 'S256')
  return url.toString()
}

/** peekOwnSignIn is which add-on page a sign-in in this tab came from, without using it up. */
export function peekOwnSignIn(state: string): { nodeId: string; pkg: string; friendly: string } | null {
  const raw = sessionStorage.getItem(KEY + state)
  if (!raw) return null
  const p = JSON.parse(raw) as Pending
  return { nodeId: p.nodeId, pkg: p.pkg, friendly: p.friendly }
}

/** A finished sign-in: the token values to seal to the add-on's computer. */
export interface OwnSignInDone {
  nodeId: string
  pkg: string
  provider: string
  values: Record<string, string>
}

/** finishOwnSignIn exchanges the code the provider sent back, from this browser, once. */
export async function finishOwnSignIn(params: URLSearchParams, fetcher: typeof fetch = fetch): Promise<OwnSignInDone> {
  const state = params.get('state') ?? ''
  const raw = sessionStorage.getItem(KEY + state)
  sessionStorage.removeItem(KEY + state)
  if (params.get('error')) {
    const why = params.get('error_description')
    throw new Error(params.get('error') === 'access_denied' ? 'You didn’t allow it, so nothing changed.' : `The sign-in didn’t finish${why ? `: ${why}` : '.'}`)
  }
  if (!raw || !params.get('code')) throw new Error('This sign-in isn’t one this browser started, or it was already used. Start again from the add-on’s page.')
  const p = JSON.parse(raw) as Pending
  const form = new URLSearchParams({ ...p.extra, grant_type: 'authorization_code', code: params.get('code')!, client_id: p.clientId, code_verifier: p.verifier })
  if (p.sendRedirect) form.set('redirect_uri', p.redirect)
  let res: Response
  try {
    res = await fetcher(p.exchangeUrl, { method: 'POST', headers: { 'Content-Type': 'application/x-www-form-urlencoded', Accept: 'application/json' }, body: form.toString() })
  } catch {
    throw new Error(`${p.friendly} didn’t answer this browser. Its sign-in may only work from the Jarvis phone app.`)
  }
  const body = (await res.json().catch(() => ({}))) as Record<string, unknown>
  if (!res.ok || typeof body.access_token !== 'string') {
    throw new Error(String(body.error_description || body.error || `${p.friendly} refused the sign-in (${res.status}).`))
  }
  const values: Record<string, string> = {}
  for (const k of [...p.keys, 'expires_in']) if (body[k] !== undefined && body[k] !== null && body[k] !== '') values[k] = String(body[k])
  return { nodeId: p.nodeId, pkg: p.pkg, provider: p.provider, values }
}
