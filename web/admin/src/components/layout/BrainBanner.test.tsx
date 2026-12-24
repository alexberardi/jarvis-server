import { beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import * as authApi from '@/api/auth'
import type { BrainProblem, SetupState } from '@/api/auth'
import BrainBanner from './BrainBanner'

vi.mock('@/api/auth', async (orig) => ({ ...(await orig<typeof import('@/api/auth')>()), getSetupState: vi.fn() }))

const auth = vi.mocked(authApi)

function state(brain_problem?: BrainProblem): SetupState {
  return { needs_superuser: false, setup_token_required: false, version: 'v1', superuser: true, brain_problem }
}

function renderBanner() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={qc}>
      <MemoryRouter>
        <BrainBanner />
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

beforeEach(() => vi.clearAllMocks())

describe('brain-down banner (N7)', () => {
  it('says why in plain words and offers credit and a different brain', async () => {
    auth.getSetupState.mockResolvedValue(
      state({
        kind: 'credit',
        provider: 'Claude',
        company: 'Anthropic',
        billing_url: 'https://platform.claude.com/settings/billing',
        reason: 'Claude says your key has run out of credit, or is refusing requests for now.',
        since: '2026-12-24T09:12:00Z',
      }),
    )
    renderBanner()
    expect(await screen.findByRole('alert')).toHaveTextContent("Jarvis can't think right now")
    expect(screen.getByText(/Claude says your key has run out of credit/)).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Add credit at Anthropic' })).toHaveAttribute(
      'href',
      'https://platform.claude.com/settings/billing',
    )
    expect(screen.getByRole('link', { name: 'Use a different brain' })).toHaveAttribute('href', '/admin/brain')
  })

  it('offers no credit link for a revoked key', async () => {
    auth.getSetupState.mockResolvedValue(
      state({ kind: 'key', provider: 'Claude', company: 'Anthropic', billing_url: 'https://b', reason: "Claude stopped accepting Jarvis's key.", since: '' }),
    )
    renderBanner()
    expect(await screen.findByRole('link', { name: 'Use a different brain' })).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: /Add credit/ })).not.toBeInTheDocument()
  })

  it('shows nothing while the brain answers', async () => {
    auth.getSetupState.mockResolvedValue(state())
    renderBanner()
    await waitFor(() => expect(auth.getSetupState).toHaveBeenCalled())
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })
})
