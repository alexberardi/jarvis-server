import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import CheckinCard from './CheckinCard'

const api = vi.hoisted(() => ({ getCheckin: vi.fn(), putCheckin: vi.fn() }))
vi.mock('@/api/household', async (orig) => ({ ...(await orig<typeof import('@/api/household')>()), ...api }))

function renderCard() {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <CheckinCard hh="h1" />
    </QueryClientProvider>,
  )
}

describe('check-in card', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    api.getCheckin.mockResolvedValue({ sources: [], start_hour: 7, end_hour: 22 })
    api.putCheckin.mockImplementation(async (_h, c) => c)
  })

  it('is off until a source is switched on, then saves the sources and hours', async () => {
    renderCard()
    const email = await screen.findByRole('switch', { name: /Email/ })
    expect(email).not.toBeChecked()
    expect(screen.getByRole('switch', { name: /Calendar/ })).not.toBeChecked()
    const save = screen.getByRole('button', { name: 'Save' })
    expect(save).toBeDisabled()

    fireEvent.click(email)
    fireEvent.change(screen.getByLabelText('From'), { target: { value: '8' } })
    expect(save).toBeEnabled()
    fireEvent.click(save)
    await waitFor(() => expect(api.putCheckin).toHaveBeenCalledWith('h1', { sources: ['email'], start_hour: 8, end_hour: 22 }))
    await waitFor(() => expect(save).toBeDisabled())
  })

  it('keeps a source it does not show and refuses hours that end before they start', async () => {
    api.getCheckin.mockResolvedValue({ sources: ['event', 'tasks'], start_hour: 7, end_hour: 22 })
    renderCard()
    expect(await screen.findByRole('switch', { name: /Calendar/ })).toBeChecked()
    fireEvent.change(screen.getByLabelText('Until'), { target: { value: '6' } })
    expect(screen.getByText('Pick an end after the start')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()

    fireEvent.change(screen.getByLabelText('Until'), { target: { value: '23' } })
    fireEvent.click(screen.getByRole('switch', { name: /Email/ }))
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(api.putCheckin).toHaveBeenCalledWith('h1', { sources: ['event', 'tasks', 'email'], start_hour: 7, end_hour: 23 }),
    )
  })
})
