import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom'
import { startOwnSignIn, type OwnSignIn } from '@/lib/addonOAuth'
import AddonSignInPage from './AddonSignInPage'

const api = vi.hoisted(() => ({ saveAddonValues: vi.fn() }))
const nodes = vi.hoisted(() => ({ getNodeLiveness: vi.fn() }))
vi.mock('@/api/addonSetup', async (orig) => ({ ...(await orig<typeof import('@/api/addonSetup')>()), ...api }))
vi.mock('@/api/nodes', async (orig) => ({ ...(await orig<typeof import('@/api/nodes')>()), ...nodes }))
vi.mock('@/hooks/useAuth', () => ({ useAuth: () => ({ state: { user: { id: 7 } } }) }))

const spotify: OwnSignIn = {
  type: 'oauth', provider: 'spotify', friendly_name: 'Spotify', client_id: 'spot-id', keys: ['access_token', 'refresh_token'],
  authorize_url: 'https://accounts.spotify.com/authorize', exchange_url: 'https://accounts.spotify.com/api/token', supports_pkce: true, browser: true, signed_in: false,
}

function Landed() {
  return <p>landed {JSON.stringify(useLocation().state)}</p>
}

function renderAt(search: string) {
  render(
    <MemoryRouter initialEntries={[`/addon-sign-in?${search}`]}>
      <Routes>
        <Route path="/addon-sign-in" element={<AddonSignInPage />} />
        <Route path="/addons/:node/:package" element={<Landed />} />
      </Routes>
    </MemoryRouter>,
  )
}

beforeEach(() => {
  sessionStorage.clear()
  vi.resetAllMocks()
  nodes.getNodeLiveness.mockResolvedValue([{ node_id: 'pc1', public_key: 'KEY' }])
  api.saveAddonValues.mockResolvedValue('r9')
})
afterEach(() => vi.unstubAllGlobals())

describe('AddonSignInPage', () => {
  it('exchanges the code, seals the tokens to the computer as a sign-in, and goes back to check', async () => {
    const state = new URL(startOwnSignIn(spotify, { nodeId: 'pc1', pkg: 'spotify' }, 'http://jarvis.local')).searchParams.get('state')!
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({ access_token: 'at', refresh_token: 'rt', expires_in: 3600 }))))
    renderAt(`code=c1&state=${state}`)
    expect(await screen.findByText(/landed/)).toHaveTextContent('{"signedIn":{"requestId":"r9","name":"Spotify"}}')
    expect(api.saveAddonValues).toHaveBeenCalledWith({ nodeId: 'pc1', publicKey: 'KEY' }, 'spotify', 7, { access_token: 'at', refresh_token: 'rt', expires_in: '3600' }, expect.any(Number), 'spotify')
  })

  it('says what went wrong and links back to the add-on', async () => {
    const state = new URL(startOwnSignIn(spotify, { nodeId: 'pc1', pkg: 'spotify' }, 'http://jarvis.local')).searchParams.get('state')!
    renderAt(`error=access_denied&state=${state}`)
    expect(await screen.findByText('You didn’t allow it, so nothing changed.')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Back to the add-on' })).toHaveAttribute('href', '/addons/pc1/spotify')
    expect(api.saveAddonValues).not.toHaveBeenCalled()
  })
})
