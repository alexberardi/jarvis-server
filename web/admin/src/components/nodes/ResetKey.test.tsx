import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { apiClient } from '@/api/client'
import ResetKey from './ResetKey'

const post = vi.spyOn(apiClient, 'post')

function renderIt(online = true) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={qc}>
      <ResetKey nodeId="desk" name="Office PC" online={online} />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  post.mockResolvedValue({ data: { ok: true } })
})

describe('ResetKey', () => {
  it('enables the reset only once the node name is typed, and sends it', async () => {
    renderIt()
    fireEvent.click(screen.getByRole('button', { name: 'Reset encryption key' }))
    const dialog = screen.getByRole('dialog', { name: 'Reset the encryption key for Office PC?' })
    expect(dialog).toHaveTextContent('loses access to this node’s settings')
    expect(dialog).toHaveTextContent('The next phone to open the node sets a new key.')
    const reset = screen.getByRole('button', { name: 'Reset key' })
    const field = screen.getByLabelText('Type Office PC to confirm')
    expect(reset).toBeDisabled()
    fireEvent.change(field, { target: { value: 'Office' } })
    expect(reset).toBeDisabled()
    fireEvent.change(field, { target: { value: ' office pc ' } })
    expect(reset).toBeEnabled()
    fireEvent.click(reset)
    await waitFor(() => expect(post).toHaveBeenCalledWith('/api/cc/api/v0/nodes/desk/k2/reset', { node_name: 'office pc' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  })

  it('shows what cc said when the node does not confirm', async () => {
    post.mockRejectedValue({
      isAxiosError: true,
      response: { status: 504, data: { detail: 'Node did not acknowledge the reset; it may be offline. Its key was not changed.' } },
    })
    renderIt()
    fireEvent.click(screen.getByRole('button', { name: 'Reset encryption key' }))
    fireEvent.change(screen.getByLabelText('Type Office PC to confirm'), { target: { value: 'Office PC' } })
    fireEvent.click(screen.getByRole('button', { name: 'Reset key' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Its key was not changed.')
    expect(screen.getByRole('dialog')).toBeInTheDocument()
  })

  it('is disabled while the node is offline', () => {
    renderIt(false)
    expect(screen.getByRole('button', { name: 'Reset encryption key' })).toBeDisabled()
  })
})
