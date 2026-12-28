import { beforeEach, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import ChatHistoryCard from './ChatHistoryCard'

const api = vi.hoisted(() => ({ getThread: vi.fn(), clearThread: vi.fn(), setThreadRetention: vi.fn() }))
vi.mock('@/api/thread', () => api)
vi.mock('@/hooks/useAuth', () => ({ useAuth: () => ({ activeHouseholdId: 'h1', state: { user: { id: 7 } } }) }))
const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }))
vi.mock('sonner', () => ({ toast }))

function renderCard() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const inval = vi.spyOn(qc, 'invalidateQueries')
  render(
    <QueryClientProvider client={qc}>
      <ChatHistoryCard />
    </QueryClientProvider>,
  )
  return inval
}

beforeEach(() => {
  vi.clearAllMocks()
  api.getThread.mockResolvedValue({ messages: [], retention_days: 90 })
})

it('shows how long the history is kept and changes it', async () => {
  renderCard()
  const keep = await screen.findByLabelText('Keep for')
  await waitFor(() => expect(keep).toHaveValue('90'))
  expect(api.getThread).toHaveBeenCalledWith('h1', undefined, 1)
  api.setThreadRetention.mockResolvedValue(30)
  fireEvent.change(keep, { target: { value: '30' } })
  await waitFor(() => expect(api.setThreadRetention).toHaveBeenCalledWith('h1', 30))
  await waitFor(() => expect(keep).toHaveValue('30'))
  expect(toast.success).toHaveBeenCalledWith('Kept for 30 days')
})

it('keeps a value set elsewhere as a choice', async () => {
  api.getThread.mockResolvedValue({ messages: [], retention_days: 45 })
  renderCard()
  await waitFor(() => expect(screen.getByLabelText('Keep for')).toHaveValue('45'))
  expect(screen.getByRole('option', { name: '45 days' })).toBeInTheDocument()
})

it('asks before clearing, then clears and refreshes the chat', async () => {
  api.clearThread.mockResolvedValue(undefined)
  sessionStorage.setItem('jarvis-admin:chat:7:h1', JSON.stringify({ nodeId: 'n', conversationId: 'c', messages: [] }))
  const inval = renderCard()
  fireEvent.click(screen.getByRole('button', { name: 'Clear history' }))
  const dialog = await screen.findByRole('dialog', { name: 'Clear your chat history?' })
  expect(api.clearThread).not.toHaveBeenCalled()
  fireEvent.click(within(dialog).getByRole('button', { name: 'Clear history' }))
  await waitFor(() => expect(api.clearThread).toHaveBeenCalledWith('h1'))
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  expect(inval).toHaveBeenCalledWith({ queryKey: ['conversations', 'h1'] })
  expect(sessionStorage.getItem('jarvis-admin:chat:7:h1')).toBeNull() // the tab's open chat goes too
  expect(toast.success).toHaveBeenCalledWith('Chat history cleared')
})

it('says so when the change fails', async () => {
  api.setThreadRetention.mockRejectedValue(new Error('boom'))
  renderCard()
  const keep = await screen.findByLabelText('Keep for')
  await waitFor(() => expect(keep).toHaveValue('90'))
  fireEvent.change(keep, { target: { value: '7' } })
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
  expect(keep).toHaveValue('90')
})
