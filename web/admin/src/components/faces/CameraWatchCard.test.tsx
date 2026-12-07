import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import CameraWatchCard from './CameraWatchCard'

const cams = vi.hoisted(() => ({ getPorch: vi.fn(), putPorch: vi.fn() }))
const faces = vi.hoisted(() => ({ getFaces: vi.fn() }))
vi.mock('@/api/cameras', async (orig) => ({ ...(await orig<typeof import('@/api/cameras')>()), ...cams }))
vi.mock('@/api/faces', async (orig) => ({ ...(await orig<typeof import('@/api/faces')>()), ...faces }))

const AREAS = [{ name: 'Path', points: [[0, 0], [1, 0], [1, 1]] }]

function renderCard(canEdit = true) {
  render(
    <MemoryRouter>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <CameraWatchCard hh="h1" device="cam1" canEdit={canEdit} />
      </QueryClientProvider>
    </MemoryRouter>,
  )
}

describe('camera watch card', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    cams.getPorch.mockResolvedValue({ enabled: true, areas: AREAS, faces: false, ready: false })
    cams.putPorch.mockImplementation(async (_h, _d, c) => c)
  })

  it('turns faces on and sends the camera’s areas back unchanged', async () => {
    faces.getFaces.mockResolvedValue({ enabled: true })
    renderCard()
    const sw = await screen.findByRole('switch', { name: /Recognise faces/ })
    await vi.waitFor(() => expect(sw).toBeEnabled())
    fireEvent.click(sw)
    await vi.waitFor(() => expect(cams.putPorch).toHaveBeenCalledWith('h1', 'cam1', { enabled: true, areas: AREAS, faces: true, ready: false }))
  })

  it('keeps the stream ready, explaining what it costs', async () => {
    faces.getFaces.mockResolvedValue({ enabled: true })
    renderCard()
    const sw = await screen.findByRole('switch', { name: /Keep the stream ready/ })
    expect(screen.getByText(/crosses your network all the time/)).toBeInTheDocument()
    await vi.waitFor(() => expect(sw).toBeEnabled())
    fireEvent.click(sw)
    await vi.waitFor(() => expect(cams.putPorch).toHaveBeenCalledWith('h1', 'cam1', { enabled: true, areas: AREAS, faces: false, ready: true }))
  })

  it('members see the settings but can’t change them', async () => {
    faces.getFaces.mockResolvedValue({ enabled: true })
    cams.getPorch.mockResolvedValue({ enabled: true, areas: AREAS, faces: true, ready: true })
    renderCard(false)
    const ready = await screen.findByRole('switch', { name: /Keep the stream ready/ })
    expect(ready).toBeChecked()
    for (const sw of screen.getAllByRole('switch')) expect(sw).toBeDisabled()
    expect(screen.getByText('Only household admins can change these.')).toBeInTheDocument()
  })

  it('faces can’t be turned on while the household has it off', async () => {
    faces.getFaces.mockResolvedValue({ enabled: false })
    renderCard()
    expect(await screen.findByText(/Turn on facial recognition for the household first/)).toBeInTheDocument()
    expect(screen.getByRole('switch', { name: /Recognise faces/ })).toBeDisabled()
  })
})
