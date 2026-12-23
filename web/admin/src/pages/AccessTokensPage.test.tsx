import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import AccessTokensPage from './AccessTokensPage'

const api = vi.hoisted(() => ({
  listMCPTokens: vi.fn(),
  createMCPToken: vi.fn(),
  revokeMCPToken: vi.fn(),
}))
vi.mock('@/api/mcpTokens', async (orig) => ({ ...(await orig<typeof import('@/api/mcpTokens')>()), ...api }))
vi.mock('@/hooks/useAuth', () => ({ useAuth: () => ({ activeHouseholdId: 'h1', households: [{ id: 'h1', name: 'Home', role: 'member' }] }) }))

const tok = (over: Record<string, unknown>) => ({
  id: 'mt_1',
  name: 'Claude Code',
  created_at: '2026-12-20T10:00:00Z',
  expires_at: null,
  last_used_at: null,
  ...over,
})

function renderPage() {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <AccessTokensPage />
    </QueryClientProvider>,
  )
}

describe('AccessTokensPage', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    api.listMCPTokens.mockResolvedValue([tok({}), tok({ id: 'mt_2', name: 'Cursor', expires_at: '2027-03-01T00:00:00Z', last_used_at: '2026-12-20T10:00:00Z' })])
  })

  it('shows the address and lists tokens with their use and expiry', async () => {
    renderPage()
    const list = await screen.findByRole('list', { name: 'Your tokens' })
    expect(within(list).getByText(/Never used · Never expires/)).toBeInTheDocument()
    expect(within(list).getByText(/Last used .* · Expires/)).toBeInTheDocument()
    expect(screen.getByText(`${window.location.origin}/api/cc/api/v0/mcp`)).toBeInTheDocument()
  })

  it('makes a token with an expiry and shows it once', async () => {
    api.createMCPToken.mockResolvedValue({ ...tok({ id: 'mt_3', name: 'Laptop' }), token: 'jat_secret' })
    renderPage()
    fireEvent.click(await screen.findByRole('button', { name: 'New token' }))
    fireEvent.change(screen.getByLabelText('Name'), { target: { value: ' Laptop ' } })
    fireEvent.change(screen.getByLabelText('Expires'), { target: { value: '90' } })
    fireEvent.click(screen.getByRole('button', { name: 'Make token' }))
    await vi.waitFor(() => expect(api.createMCPToken).toHaveBeenCalledWith('h1', 'Laptop', 90))
    expect(await screen.findByText('Laptop is ready')).toBeInTheDocument()
    expect(screen.getByText('jat_secret')).toBeInTheDocument()
    expect(screen.getByText(/claude mcp add --transport http jarvis .*Bearer jat_secret/)).toBeInTheDocument()
  })

  it('revokes a token after confirming', async () => {
    api.revokeMCPToken.mockResolvedValue(undefined)
    renderPage()
    fireEvent.click(await screen.findByRole('button', { name: 'Revoke Cursor' }))
    fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Revoke' }))
    await vi.waitFor(() => expect(api.revokeMCPToken).toHaveBeenCalledWith('h1', 'mt_2'))
  })
})
