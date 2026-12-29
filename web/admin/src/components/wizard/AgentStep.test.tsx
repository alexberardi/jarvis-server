import { describe, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import AgentStep from './AgentStep'

vi.mock('@/api/nodes', async (orig) => ({
  ...(await orig<typeof import('@/api/nodes')>()),
  getNodeLiveness: vi.fn().mockResolvedValue([{ node_id: 'n1', node_kind: 'desktop', connected: true }]),
}))
vi.mock('@/components/addons/AgentDownload', () => ({ default: () => null }))
vi.mock('@/components/nodes/PendingPairings', () => ({ default: () => null }))

describe('AgentStep', () => {
  it('offers Next for a computer that was already online when the page opened (staging 12-29)', async () => {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <QueryClientProvider client={qc}>
        <MemoryRouter>
          <AgentStep onNext={() => {}} onBack={() => {}} />
        </MemoryRouter>
      </QueryClientProvider>,
    )
    expect(await screen.findByRole('button', { name: 'Next' })).toBeInTheDocument()
  })
})
