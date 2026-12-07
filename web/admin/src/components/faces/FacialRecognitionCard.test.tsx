import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, within } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import FacialRecognitionCard from './FacialRecognitionCard'

const api = vi.hoisted(() => ({
  getFaces: vi.fn(),
  putFaces: vi.fn(),
  listStrangers: vi.fn(),
  strangerFaces: vi.fn(),
  saveStranger: vi.fn(),
  ignoreStranger: vi.fn(),
  claimStranger: vi.fn(),
  splitFace: vi.fn(),
  facePicture: vi.fn(),
  addGuest: vi.fn(),
  removeGuest: vi.fn(),
  enrolMe: vi.fn(),
  forgetMe: vi.fn(),
}))
vi.mock('@/api/faces', async (orig) => ({ ...(await orig<typeof import('@/api/faces')>()), ...api }))

const OFF = { enabled: false, strangers: true, unreviewed_days: 30, accepted: null, models_installed: true, guests: [], my_faces: 0 }
const ON = { ...OFF, enabled: true, accepted: { by: 12, at: '2026-12-06T10:00:00Z', region: 'New Jersey, US' } }

function renderCard(isAdmin: boolean) {
  render(
    <MemoryRouter>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <FacialRecognitionCard hh="h1" isAdmin={isAdmin} />
      </QueryClientProvider>
    </MemoryRouter>,
  )
}

describe('facial recognition card', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    api.getFaces.mockResolvedValue(OFF)
    api.listStrangers.mockResolvedValue([])
    api.facePicture.mockRejectedValue(new Error('no picture'))
    api.putFaces.mockImplementation(async (_h, u) => ({ ...ON, ...u }))
  })

  it('turning it on the first time needs the warning accepted with a region', async () => {
    renderCard(true)
    fireEvent.click(await screen.findByRole('switch', { name: /Recognise faces/ }))
    expect(api.putFaces).not.toHaveBeenCalled()
    const dialog = await screen.findByRole('dialog', { name: 'Before you turn on facial recognition' })
    const turnOn = within(dialog).getByRole('button', { name: 'Turn on' })
    expect(turnOn).toBeDisabled()
    fireEvent.change(within(dialog).getByLabelText('Where is your household?'), { target: { value: ' New Jersey, US ' } })
    expect(turnOn).toBeDisabled() // not ticked yet
    fireEvent.click(within(dialog).getByRole('checkbox'))
    fireEvent.click(turnOn)
    await vi.waitFor(() =>
      expect(api.putFaces).toHaveBeenCalledWith('h1', { enabled: true, strangers: true, unreviewed_days: 30, accept_warning: true, region: 'New Jersey, US' }),
    )
  })

  it('once accepted, the switch saves straight away', async () => {
    api.getFaces.mockResolvedValue({ ...ON, enabled: false })
    renderCard(true)
    fireEvent.click(await screen.findByRole('switch', { name: /Recognise faces/ }))
    await vi.waitFor(() => expect(api.putFaces).toHaveBeenCalledWith('h1', { enabled: true, strangers: true, unreviewed_days: 30 }))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('a member sees no switches, but can add their own face and sees per-photo problems', async () => {
    api.getFaces.mockResolvedValue(ON)
    api.enrolMe.mockRejectedValue({ isAxiosError: true, response: { status: 422, data: { detail: 'No usable face', problems: { '2': 'turned away', '1': 'no face found' } } } })
    renderCard(false)
    expect(await screen.findByText('On for this household.')).toBeInTheDocument()
    expect(screen.queryByRole('switch')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Add a guest' })).not.toBeInTheDocument()
    const input = document.querySelector('input[type=file]') as HTMLInputElement
    fireEvent.change(input, { target: { files: [new File(['a'], 'a.jpg', { type: 'image/jpeg' }), new File(['b'], 'b.jpg', { type: 'image/jpeg' })] } })
    const alert = await screen.findByText("Some photos couldn't be used")
    const items = within(alert.closest('[role]') ?? alert.parentElement!).getAllByRole('listitem').map((li) => li.textContent)
    expect(items).toEqual(['Photo 1: no face found', 'Photo 2: Turned too far: face the camera a bit more'])
  })

  it('People you may know: a member says that’s me; only admins save or forget', async () => {
    api.getFaces.mockResolvedValue(ON)
    api.listStrangers.mockResolvedValue([{ id: 'g1', faces: 3, visits: 2, first_seen: '2026-12-01T10:00:00Z', last_seen: '2026-12-05T10:00:00Z', face_id: 7 }])
    api.claimStranger.mockResolvedValue(undefined)
    renderCard(false)
    const list = await screen.findByRole('list', { name: 'People you may know' })
    expect(within(list).getByText('Seen 2 times')).toBeInTheDocument()
    expect(within(list).queryByRole('button', { name: 'Save as guest' })).not.toBeInTheDocument()
    fireEvent.click(within(list).getByRole('button', { name: 'That’s me' }))
    await vi.waitFor(() => expect(api.claimStranger).toHaveBeenCalledWith('h1', 'g1'))
  })

  it('an admin saves a stranger as a guest by name', async () => {
    api.getFaces.mockResolvedValue(ON)
    api.listStrangers.mockResolvedValue([{ id: 'g1', faces: 1, visits: 1, first_seen: '2026-12-05T10:00:00Z', last_seen: '2026-12-05T10:00:00Z', face_id: 7 }])
    api.saveStranger.mockResolvedValue('guest-1')
    renderCard(true)
    fireEvent.click(await screen.findByRole('button', { name: 'Save as guest' }))
    const dialog = await screen.findByRole('dialog', { name: 'Save as a guest' })
    fireEvent.change(within(dialog).getByLabelText('Name'), { target: { value: ' Dana ' } })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
    await vi.waitFor(() => expect(api.saveStranger).toHaveBeenCalledWith('h1', 'g1', 'Dana'))
  })
})
