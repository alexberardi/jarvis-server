import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import ChecklistCard from './ChecklistCard'

const hooks = vi.hoisted(() => ({ getSetupChecklist: vi.fn(), createSigninCode: vi.fn() }))
vi.mock('@/api/household', () => ({ getSetupChecklist: hooks.getSetupChecklist }))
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
  hooks.getSetupChecklist.mockResolvedValue({
    items: [
      { id: 'phone', state: 'todo' },
      { id: 'family', state: 'done', count: 2 },
      { id: 'inbox', state: 'todo' },
      { id: 'speaker', state: 'done' },
      { id: 'computer', state: 'todo' },
      { id: 'voice', state: 'todo' },
    ],
    done: 2,
    total: 6,
  })
  hooks.createSigninCode.mockResolvedValue({
    code: 'c',
    expires_at: new Date(Date.now() + 300_000).toISOString(),
    url: 'jarvis://signin?code=c',
    qr_svg: '<svg xmlns="http://www.w3.org/2000/svg"></svg>',
  })
})

describe('ChecklistCard', () => {
  it("shows jarvisd's checklist for the active household", async () => {
    renderCard()
    expect(await screen.findByRole('heading', { name: 'Get more out of Jarvis' })).toBeInTheDocument()
    expect(hooks.getSetupChecklist).toHaveBeenCalledWith('h1')
    expect(screen.getByText('2 of 6 done')).toBeInTheDocument() // the speaker and the family
    expect(screen.getByText('2 people in your home')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Install' })).toHaveAttribute('href', '/nodes')
    expect(screen.queryByRole('link', { name: 'Set up' })).not.toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Connect' })).toHaveAttribute('href', '/connect')
  })

  it('goes away once every step is done', async () => {
    hooks.getSetupChecklist.mockResolvedValue({ items: [{ id: 'phone', state: 'done' }], done: 1, total: 1 })
    renderCard()
    await waitFor(() => expect(hooks.getSetupChecklist).toHaveBeenCalled())
    expect(screen.queryByText('Get more out of Jarvis')).not.toBeInTheDocument()
  })

  it('opens the phone sign-in code from Show code', async () => {
    renderCard()
    fireEvent.click(await screen.findByRole('button', { name: 'Show code' }))
    expect(await screen.findByRole('img', { name: 'Sign-in code for the Jarvis app' })).toBeInTheDocument()
    expect(hooks.createSigninCode).toHaveBeenCalledTimes(1)
  })

  it('hides for now, and stays hidden for this user after a reload', async () => {
    const first = renderCard()
    fireEvent.click(await screen.findByRole('button', { name: 'Hide for now' }))
    expect(screen.queryByText('Get more out of Jarvis')).not.toBeInTheDocument()
    first.unmount()
    renderCard()
    expect(screen.queryByText('Get more out of Jarvis')).not.toBeInTheDocument()
  })
})
