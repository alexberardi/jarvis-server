import { beforeEach, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import ServerBrowserCard from './ServerBrowserCard'

const api = vi.hoisted(() => ({ getServerBrowser: vi.fn(), setServerBrowser: vi.fn() }))
vi.mock('@/api/serverBrowser', () => api)
vi.mock('@/hooks/useAuth', () => ({ useAuth: () => ({ activeHouseholdId: 'h1' }) }))
const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }))
vi.mock('sonner', () => ({ toast }))

function renderCard() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={qc}>
      <ServerBrowserCard />
    </QueryClientProvider>,
  )
}

beforeEach(() => vi.clearAllMocks())

it('switches it off for my errands', async () => {
  api.getServerBrowser.mockResolvedValue({ household_on: true, use: true })
  api.setServerBrowser.mockResolvedValue(false)
  renderCard()
  const sw = await screen.findByRole('switch', { name: 'Use it for my errands' })
  expect(sw).toHaveAttribute('aria-checked', 'true')
  fireEvent.click(sw)
  await waitFor(() => expect(api.setServerBrowser).toHaveBeenCalledWith('h1', false))
  await waitFor(() => expect(sw).toHaveAttribute('aria-checked', 'false'))
  expect(toast.success).toHaveBeenCalledWith('Your errands use only your computers')
})

it('is hidden while the household has it off', async () => {
  api.getServerBrowser.mockResolvedValue({ household_on: false, use: true })
  const { container } = renderCard()
  await waitFor(() => expect(api.getServerBrowser).toHaveBeenCalledWith('h1'))
  expect(container).toBeEmptyDOMElement()
})
