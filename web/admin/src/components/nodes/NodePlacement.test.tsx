import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { apiClient } from '@/api/client'
import NodePlacement from './NodePlacement'

const get = vi.spyOn(apiClient, 'get')
const patch = vi.spyOn(apiClient, 'patch')

function renderIt(rooms: { id: string; name: string }[]) {
  get.mockImplementation(async (url: string) => {
    if (url.endsWith('/households/hh1/rooms')) return { data: rooms }
    throw new Error(`unexpected GET ${url}`)
  })
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={qc}>
      <NodePlacement nodeId="desk" householdId="hh1" name="omarchy" room="desktop" />
    </QueryClientProvider>,
  )
  fireEvent.click(screen.getByRole('button', { name: 'Rename or move' }))
}

beforeEach(() => {
  vi.clearAllMocks()
  patch.mockResolvedValue({ data: {} })
})

describe('NodePlacement', () => {
  it('moves the node into one of the household rooms and renames it', async () => {
    renderIt([{ id: 'r1', name: 'Office' }])
    const save = screen.getByRole('button', { name: 'Save' })
    expect(save).toBeDisabled()
    fireEvent.change(await screen.findByRole('combobox', { name: 'Room' }), { target: { value: 'Office' } })
    fireEvent.change(screen.getByLabelText('Name'), { target: { value: 'Work laptop' } })
    fireEvent.click(save)
    await waitFor(() => expect(patch).toHaveBeenCalledWith('/api/cc/api/v0/nodes/desk', { name: 'Work laptop', room: 'Office' }))
  })

  it('sends only what changed, and takes a typed room when the household has none', async () => {
    renderIt([])
    fireEvent.change(await screen.findByRole('textbox', { name: 'Room' }), { target: { value: 'Study' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(patch).toHaveBeenCalledWith('/api/cc/api/v0/nodes/desk', { room: 'Study' }))
  })
})
