import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { AxiosError, type AxiosResponse } from 'axios'
import type { NodeLiveness } from '@/api/nodes'
import { offlineSince } from '@/lib/time'
import NodeFixPage from './NodeFixPage'

const api = vi.hoisted(() => ({ listChatNodes: vi.fn(), sendProblemReport: vi.fn() }))
vi.mock('@/api/chat', () => ({ listChatNodes: api.listChatNodes }))
vi.mock('@/api/nodes', async (orig) => ({ ...(await orig<typeof import('@/api/nodes')>()), sendProblemReport: api.sendProblemReport }))
vi.mock('@/hooks/useAuth', () => ({ useAuth: () => ({ activeHouseholdId: 'h1' }) }))

const node = (over: Partial<NodeLiveness> = {}): NodeLiveness => ({
  node_id: 'pi',
  room: 'Kitchen',
  household_id: 'h1',
  online: false,
  last_seen: '2026-12-24T09:12:00Z',
  last_seen_version: null,
  is_busy: false,
  name: null,
  ...over,
})

function renderPage() {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={['/nodes/pi/fix']}>
        <Routes>
          <Route path="/nodes/:id/fix" element={<NodeFixPage />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

describe('Help me fix it', () => {
  beforeEach(() => vi.clearAllMocks())

  it('walks the checks and sends the report to the admins', async () => {
    api.listChatNodes.mockResolvedValue([node()])
    api.sendProblemReport.mockResolvedValue(['Sam', 'Alex'])
    renderPage()
    expect(await screen.findByRole('heading', { name: 'The Kitchen speaker is offline' })).toBeInTheDocument()
    expect(screen.getByText(/It stopped answering at .+\. Let’s check a few things\./)).toBeInTheDocument()
    expect(screen.getByText('Your Jarvis computer is on and working.')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'No, it’s dark' }))
    expect(screen.getByText(/Check that it’s plugged in/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Yes' }))
    expect(screen.getByRole('button', { name: 'Yes' })).toHaveAttribute('aria-pressed', 'true')
    expect(screen.getByText(/unplug it for 10 seconds/)).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Send a report to whoever set up Jarvis' }))
    expect(await screen.findByText('Sent to Sam and Alex.')).toBeInTheDocument()
    expect(api.sendProblemReport).toHaveBeenCalledWith('pi', true)
  })

  it('says why a report was refused', async () => {
    api.listChatNodes.mockResolvedValue([node({ name: 'Bedroom' })])
    api.sendProblemReport.mockRejectedValue(
      new AxiosError('429', '429', undefined, undefined, {
        status: 429,
        data: { detail: 'You already sent a report about this device in the last hour' },
      } as AxiosResponse),
    )
    renderPage()
    expect(await screen.findByRole('heading', { name: 'Bedroom is offline' })).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Send a report to whoever set up Jarvis' }))
    expect(await screen.findByText('You already sent a report about this device in the last hour')).toBeInTheDocument()
    expect(api.sendProblemReport).toHaveBeenCalledWith('pi', null)
  })

  it('says when the device is back', async () => {
    api.listChatNodes.mockResolvedValue([node({ online: true })])
    renderPage()
    expect(await screen.findByRole('heading', { name: 'The Kitchen speaker is back online' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /Send a report/ })).not.toBeInTheDocument()
  })

  it('says a device of another home is not here', async () => {
    api.listChatNodes.mockResolvedValue([node({ node_id: 'other' })])
    renderPage()
    expect(await screen.findByText('This device isn’t in your home')).toBeInTheDocument()
  })

  it('gives the day too when it was not today', () => {
    const now = new Date('2026-12-24T12:00:00Z')
    expect(offlineSince('2026-12-24T09:12:00Z', now)).not.toMatch(/Dec/)
    expect(offlineSince('2026-12-20T09:12:00Z', now)).toMatch(/Dec/)
  })
})
