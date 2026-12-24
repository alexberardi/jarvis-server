import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { AxiosError, type AxiosResponse } from 'axios'
import { MemoryRouter } from 'react-router-dom'
import ConnectorsPage from './ConnectorsPage'

const api = vi.hoisted(() => ({
  listConnectors: vi.fn(),
  addConnector: vi.fn(),
  removeConnector: vi.fn(),
  refreshConnector: vi.fn(),
  switchConnectorTool: vi.fn(),
  connectorSignIn: vi.fn(),
}))
vi.mock('@/api/connectors', async (orig) => ({ ...(await orig<typeof import('@/api/connectors')>()), ...api }))
vi.mock('@/hooks/useAuth', () => ({ useAuth: () => ({ activeHouseholdId: 'h1', households: [{ id: 'h1', name: 'Home', role: 'member' }], state: { user: { id: 7 } } }) }))
vi.mock('@/api/mcpTokens', async (orig) => ({ ...(await orig<typeof import('@/api/mcpTokens')>()), listMCPTokens: vi.fn().mockResolvedValue([]) }))

const conn = (over: Record<string, unknown>) => ({
  id: 'cn_1',
  name: 'Notes',
  url: 'http://127.0.0.1:9000/mcp',
  auth: 'none',
  has_key: false,
  signed_in: true,
  tools: [
    { name: 'list_notes', description: 'Lists notes.', read_only: true, on: true, checkin: false, checkin_ok: true },
    { name: 'add_note', description: 'Adds a note.', read_only: false, on: true, checkin: false, checkin_ok: false },
  ],
  last_error: '',
  created_at: '2026-12-15T10:00:00Z',
  ...over,
})

function renderPage() {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter>
        <ConnectorsPage />
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

describe('ConnectorsPage', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    api.listConnectors.mockResolvedValue({ connectors: [conn({})], model_warning: '' })
    api.switchConnectorTool.mockResolvedValue(conn({}))
  })

  it('lists a connector with its tools and switches one off', async () => {
    renderPage()
    const card = await screen.findByRole('article', { name: 'Notes' })
    expect(within(card).getByText('2 of 2 tools on')).toBeInTheDocument()
    expect(within(card).getByText('No sign-in')).toBeInTheDocument()
    fireEvent.click(within(card).getByRole('button', { name: 'Show tools' }))
    expect(within(card).getByText('Read-only')).toBeInTheDocument()
    fireEvent.click(within(card).getByRole('switch', { name: /add_note/ }))
    await vi.waitFor(() => expect(api.switchConnectorTool).toHaveBeenCalledWith('h1', 'cn_1', 'add_note', { on: false }))
    // Only the tool the check-in may call offers it.
    const checkins = within(card).getAllByRole('switch', { name: /Use in check-in/ })
    expect(checkins).toHaveLength(1)
    fireEvent.click(checkins[0])
    await vi.waitFor(() => expect(api.switchConnectorTool).toHaveBeenCalledWith('h1', 'cn_1', 'list_notes', { checkin: true }))
    expect(screen.queryByText('Many tools for a small model')).toBeNull()
  })

  it('shows the small-model warning from the server', async () => {
    api.listConnectors.mockResolvedValue({ connectors: [conn({})], model_warning: 'You have 14 connector tools on.' })
    renderPage()
    expect(await screen.findByText('You have 14 connector tools on.')).toBeInTheDocument()
    expect(screen.getByText('Many tools for a small model')).toBeInTheDocument()
  })

  it('adds a connector with a key and shows the server’s refusal', async () => {
    api.addConnector.mockRejectedValueOnce({ detail: "Couldn't reach the server or list its tools: 401" })
    renderPage()
    await screen.findByRole('article', { name: 'Notes' })
    fireEvent.click(screen.getByRole('button', { name: 'Add connector' }))
    const dialog = screen.getByRole('dialog')
    fireEvent.change(within(dialog).getByLabelText('Name'), { target: { value: 'Tasks' } })
    fireEvent.change(within(dialog).getByLabelText('Address'), { target: { value: ' http://10.0.0.5:8000/mcp ' } })
    fireEvent.change(within(dialog).getByLabelText('API key (optional)'), { target: { value: 'k1' } })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Add' }))
    expect(await within(dialog).findByText(/list its tools: 401/)).toBeInTheDocument()
    expect(api.addConnector).toHaveBeenCalledWith('h1', { name: 'Tasks', url: 'http://10.0.0.5:8000/mcp', key: 'k1' })
  })

  it('a connector waiting for its sign-in opens the provider in a new window', async () => {
    api.listConnectors.mockResolvedValue({ connectors: [conn({ auth: 'oauth', signed_in: false, tools: [] })], model_warning: '' })
    api.connectorSignIn.mockResolvedValue('https://auth.example/authorize?state=s')
    const win = { opener: {}, closed: false, close: vi.fn(), location: { href: '' } }
    const open = vi.spyOn(window, 'open').mockReturnValue(win as unknown as Window)
    renderPage()
    const card = await screen.findByRole('article', { name: 'Notes' })
    expect(within(card).getByText('Needs sign-in')).toBeInTheDocument()
    fireEvent.click(within(card).getByRole('button', { name: 'Sign in' }))
    await vi.waitFor(() => expect(win.location.href).toBe('https://auth.example/authorize?state=s'))
    expect(open).toHaveBeenCalledWith('', '_blank')
    expect(win.opener).toBeNull()
    open.mockRestore()
  })

  it('asks for a client id when the server cannot register Jarvis, then signs in with it', async () => {
    api.listConnectors.mockResolvedValue({ connectors: [conn({ auth: 'oauth', signed_in: false, tools: [] })], model_warning: '' })
    const callback = 'https://jarvis.example/api/v0/connectors/oauth/callback'
    api.connectorSignIn
      .mockRejectedValueOnce(
        new AxiosError('conflict', '409', undefined, undefined, {
          status: 409,
          data: { code: 'connector_no_registration', callback_url: callback, detail: 'no registration' },
        } as AxiosResponse),
      )
      .mockResolvedValueOnce('https://auth.example/authorize?state=s')
    const win = { opener: {}, closed: false, close: vi.fn(), location: { href: '' } }
    const open = vi.spyOn(window, 'open').mockReturnValue(win as unknown as Window)
    renderPage()
    fireEvent.click(within(await screen.findByRole('article', { name: 'Notes' })).getByRole('button', { name: 'Sign in' }))
    const dialog = await screen.findByRole('dialog', { name: 'Sign in to Notes' })
    expect(within(dialog).getByText(callback)).toBeInTheDocument()
    fireEvent.change(within(dialog).getByLabelText('Client ID'), { target: { value: ' cid-9 ' } })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Sign in' }))
    await vi.waitFor(() => expect(win.location.href).toBe('https://auth.example/authorize?state=s'))
    expect(api.connectorSignIn).toHaveBeenLastCalledWith('h1', 'cn_1', { client_id: 'cid-9', client_secret: undefined })
    await vi.waitFor(() => expect(screen.queryByRole('dialog', { name: 'Sign in to Notes' })).toBeNull())
    open.mockRestore()
  })

  it('says so when the browser blocks the sign-in window', async () => {
    api.listConnectors.mockResolvedValue({ connectors: [conn({ auth: 'oauth', signed_in: false, tools: [] })], model_warning: '' })
    const open = vi.spyOn(window, 'open').mockReturnValue(null)
    renderPage()
    fireEvent.click(within(await screen.findByRole('article', { name: 'Notes' })).getByRole('button', { name: 'Sign in' }))
    expect(api.connectorSignIn).not.toHaveBeenCalled()
    open.mockRestore()
  })

  it('is Use Jarvis in other apps: connectors, then access tokens, with the MCP address only under Advanced', async () => {
    api.listConnectors.mockResolvedValue({ connectors: [], model_warning: '' })
    renderPage()
    expect(screen.getByRole('heading', { name: 'Use Jarvis in other apps', level: 1 })).toBeInTheDocument()
    expect(screen.getByRole('region', { name: 'Apps Jarvis uses' })).toBeInTheDocument()
    expect(screen.getByRole('region', { name: 'Assistants that use Jarvis' })).toBeInTheDocument()
    expect(await screen.findByText('No tokens yet')).toBeInTheDocument()
    const advanced = screen.getByTestId('advanced-screen')
    expect(advanced).not.toHaveAttribute('open')
    expect(within(advanced).getByText(`${window.location.origin}/api/cc/api/v0/mcp`)).toBeInTheDocument()
  })
})
