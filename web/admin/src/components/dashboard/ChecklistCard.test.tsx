import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import ChecklistCard from './ChecklistCard'

const hooks = vi.hoisted(() => ({ useNodeLiveness: vi.fn(), listMembers: vi.fn(), createSigninCode: vi.fn() }))
vi.mock('@/hooks/useNodes', () => ({ useNodeLiveness: hooks.useNodeLiveness }))
vi.mock('@/api/household', () => ({ listMembers: hooks.listMembers }))
vi.mock('@/api/auth', () => ({ createSigninCode: hooks.createSigninCode }))
vi.mock('@/hooks/useAuth', () => ({ useAuth: () => ({ state: { user: { id: 7 } }, activeHouseholdId: 'h1' }) }))

function renderCard() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={qc}>
      <MemoryRouter>
        <ChecklistCard />
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  localStorage.clear()
  vi.clearAllMocks()
  hooks.useNodeLiveness.mockReturnValue({
    data: [
      { node_id: 'k', household_id: 'h1', node_kind: null },
      { node_id: 'other', household_id: 'h2', node_kind: 'desktop' },
    ],
  })
  hooks.listMembers.mockResolvedValue([{ user_id: 7 }, { user_id: 8 }])
  hooks.createSigninCode.mockResolvedValue({
    code: 'c',
    expires_at: new Date(Date.now() + 300_000).toISOString(),
    url: 'jarvis://signin?code=c',
    qr_svg: '<svg xmlns="http://www.w3.org/2000/svg"></svg>',
  })
})

describe('ChecklistCard', () => {
  it("counts what this household has done; another household's computer doesn't count", async () => {
    renderCard()
    expect(screen.getByRole('heading', { name: 'Get more out of Jarvis' })).toBeInTheDocument()
    expect(await screen.findByText('2 of 6 done')).toBeInTheDocument() // the speaker and the family
    expect(screen.getByRole('link', { name: 'Install' })).toHaveAttribute('href', '/nodes')
    expect(screen.queryByRole('link', { name: 'Set up' })).not.toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Connect' })).toHaveAttribute('href', '/connectors')
  })

  it('opens the phone sign-in code from Show code', async () => {
    renderCard()
    fireEvent.click(screen.getByRole('button', { name: 'Show code' }))
    expect(await screen.findByRole('img', { name: 'Sign-in code for the Jarvis app' })).toBeInTheDocument()
    expect(hooks.createSigninCode).toHaveBeenCalledTimes(1)
  })

  it('hides for now, and stays hidden for this user after a reload', () => {
    const first = renderCard()
    fireEvent.click(screen.getByRole('button', { name: 'Hide for now' }))
    expect(screen.queryByText('Get more out of Jarvis')).not.toBeInTheDocument()
    first.unmount()
    renderCard()
    expect(screen.queryByText('Get more out of Jarvis')).not.toBeInTheDocument()
  })
})
