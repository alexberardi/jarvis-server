import { beforeEach, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import CameraAreasPage from './CameraAreasPage'

const api = vi.hoisted(() => ({ listCameras: vi.fn(), getPorch: vi.fn(), putPorch: vi.fn() }))
const auth = vi.hoisted(() => ({ role: 'admin' }))
vi.mock('@/api/cameras', () => api)
vi.mock('@/hooks/useAuth', () => ({ useAuth: () => ({ activeHouseholdId: 'h1', households: [{ id: 'h1', role: auth.role }] }) }))

const PATH = { id: 'path', kind: 'path', points: [[0.1, 0.1], [0.5, 0.1], [0.5, 0.5], [0.1, 0.5]] }
beforeEach(() => {
  vi.clearAllMocks()
  auth.role = 'admin'
  api.listCameras.mockResolvedValue([{ device_id: 'c1', name: 'Front door', room_name: null, is_streaming: false }])
  api.getPorch.mockResolvedValue({ enabled: true, areas: [PATH], faces: true })
  api.putPorch.mockImplementation(async (_h, _d, cfg) => ({ ...cfg, faces: true }))
})

function view(state?: object) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={qc}><MemoryRouter initialEntries={[{ pathname: '/devices/c1/areas', state }]}>
    <Routes><Route path="/devices/:id/areas" element={<CameraAreasPage />} /></Routes>
  </MemoryRouter></QueryClientProvider>)
}

/** picture is the drawing surface, laid out 400x300 at the page's corner. */
function picture() {
  const el = screen.getByRole('application')
  el.getBoundingClientRect = () => ({ left: 0, top: 0, width: 400, height: 300, right: 400, bottom: 300, x: 0, y: 0, toJSON: () => ({}) })
  return el
}

it('draws a bin area, warns without a porch or path area and saves without touching faces', async () => {
  view()
  expect(await screen.findByRole('heading', { name: 'Detection zones' })).toBeVisible()
  expect(screen.getByText(/No picture from the camera/)).toBeVisible()
  fireEvent.click(screen.getByRole('button', { name: 'Delete the Path area' }))
  fireEvent.change(screen.getByLabelText('New area'), { target: { value: 'bin' } })
  fireEvent.click(screen.getByRole('button', { name: 'Add area' }))
  const finish = screen.getByRole('button', { name: 'Finish area' })
  expect(finish).toBeDisabled()
  for (const [x, y] of [[40, 30], [200, 30], [200, 150]]) fireEvent.click(picture(), { clientX: x, clientY: y })
  fireEvent.click(finish)

  expect(screen.getByText('No porch or path area')).toBeVisible()
  fireEvent.click(screen.getByRole('button', { name: 'Save areas' }))
  await vi.waitFor(() => expect(api.putPorch).toHaveBeenCalledWith('h1', 'c1', {
    enabled: true,
    areas: [{ id: 'bin', kind: 'bin', points: [[0.1, 0.1], [0.5, 0.1], [0.5, 0.5]] }],
  }))
  expect(api.putPorch.mock.calls[0][2]).not.toHaveProperty('faces')
})

it('turns Record clips on for an area and saves it; off leaves no flag', async () => {
  view()
  const rec = await screen.findByRole('switch', { name: 'Record clips in the Path area' })
  expect(rec).toHaveAttribute('aria-checked', 'false')
  fireEvent.click(rec)
  expect(rec).toHaveAttribute('aria-checked', 'true')
  fireEvent.click(screen.getByRole('button', { name: 'Save areas' }))
  await vi.waitFor(() => expect(api.putPorch).toHaveBeenCalledWith('h1', 'c1', { enabled: true, areas: [{ ...PATH, record: true }] }))
  fireEvent.click(await screen.findByRole('switch', { name: 'Record clips in the Path area' }))
  expect(screen.getByRole('button', { name: 'Save areas' })).toBeEnabled()
  fireEvent.click(screen.getByRole('button', { name: 'Save areas' }))
  await vi.waitFor(() => expect(api.putPorch).toHaveBeenLastCalledWith('h1', 'c1', { enabled: true, areas: [PATH] }))
})

it('moves a point with the arrow keys, removes one and keeps at least three', async () => {
  view()
  fireEvent.click(await screen.findByRole('button', { name: /^Path/ }))
  const second = screen.getByRole('button', { name: 'Path area, point 2 of 4' })
  fireEvent.keyDown(second, { key: 'ArrowDown', shiftKey: true })
  fireEvent.keyDown(second, { key: 'Delete' })
  expect(screen.getAllByRole('button', { name: /Path area, point/ })).toHaveLength(3)
  fireEvent.keyDown(screen.getByRole('button', { name: 'Path area, point 1 of 3' }), { key: 'Delete' })
  expect(screen.getAllByRole('button', { name: /Path area, point/ })).toHaveLength(3)

  fireEvent.click(screen.getByRole('button', { name: 'Save areas' }))
  await vi.waitFor(() => expect(api.putPorch).toHaveBeenCalled())
  expect(api.putPorch.mock.calls[0][2].areas).toEqual([{ id: 'path', kind: 'path', points: [[0.1, 0.1], [0.5, 0.5], [0.1, 0.5]] }])
})

it("shows the server's refusal and keeps the drawing", async () => {
  api.putPorch.mockRejectedValue(new Error('Invalid areas: area 0: kind must be one of [porch path]'))
  view()
  fireEvent.click(await screen.findByRole('button', { name: /^Path/ }))
  fireEvent.keyDown(screen.getByRole('button', { name: 'Path area, point 1 of 4' }), { key: 'ArrowRight' })
  fireEvent.click(screen.getByRole('button', { name: 'Save areas' }))
  expect(await screen.findByText(/kind must be one of/)).toBeVisible()
  expect(screen.getByRole('button', { name: 'Save areas' })).toBeEnabled()
})

it('cancelling a new area leaves nothing to save', async () => {
  view()
  fireEvent.click(await screen.findByRole('button', { name: 'Add area' }))
  fireEvent.click(picture(), { clientX: 10, clientY: 10 })
  fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(screen.getByRole('button', { name: 'Save areas' })).toBeDisabled()
})

it('draws on the frozen frame from the live view', async () => {
  view({ frame: 'data:image/jpeg;base64,AAAA' })
  expect(await screen.findByAltText('A frozen frame from the camera')).toHaveAttribute('src', 'data:image/jpeg;base64,AAAA')
})

it('shows members the areas read-only', async () => {
  auth.role = 'member'
  view()
  const list = await screen.findByRole('region', { name: "This camera's areas" })
  expect(within(list).getByText('Path')).toBeVisible()
  fireEvent.click(within(list).getByRole('button', { name: /^Path/ }))
  expect(screen.queryByRole('button', { name: /area, point/ })).toBeNull()
  expect(screen.queryByRole('button', { name: 'Add area' })).toBeNull()
  expect(screen.queryByRole('button', { name: 'Save areas' })).toBeNull()
})
