import { beforeEach, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import SpeakerPage from './SpeakerPage'

const chat = vi.hoisted(() => ({ listChatNodes: vi.fn() }))
const cfg = vi.hoisted(() => ({ getNodeConfig: vi.fn(), saveNodeConfig: vi.fn() }))
const nodes = vi.hoisted(() => ({ playTestSound: vi.fn() }))
vi.mock('@/api/chat', async (orig) => ({ ...(await orig<typeof import('@/api/chat')>()), ...chat }))
vi.mock('@/api/nodeConfig', () => cfg)
vi.mock('@/api/nodes', async (orig) => ({ ...(await orig<typeof import('@/api/nodes')>()), ...nodes }))
vi.mock('@/hooks/useAuth', () => ({ useAuth: () => ({ activeHouseholdId: 'h1', households: [{ id: 'h1', role: 'member' }], state: { user: { id: 1, is_superuser: false } } }) }))
// The technical card (Advanced) has its own tests.
vi.mock('./NodesPage', () => ({ NodeCard: () => <p>Node card</p> }))

const kitchen = { node_id: 'k1', room: 'Kitchen', household_id: 'h1', online: true, last_seen: null, last_seen_version: null, is_busy: false, name: 'Kitchen speaker' }

beforeEach(() => {
  vi.clearAllMocks()
  chat.listChatNodes.mockResolvedValue([kitchen])
  cfg.getNodeConfig.mockResolvedValue({ fields: [], values: { volume_percent: 40 } })
  cfg.saveNodeConfig.mockResolvedValue({ fields: [], values: { volume_percent: 60 } })
  nodes.playTestSound.mockResolvedValue(undefined)
})

function view(id = 'k1') {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={qc}><MemoryRouter initialEntries={[`/devices/speaker/${id}`]}>
    <Routes><Route path="/devices/speaker/:id" element={<SpeakerPage />} /></Routes>
  </MemoryRouter></QueryClientProvider>)
}

it('shows the speaker, sets its volume and plays the test sound', async () => {
  view()
  expect(await screen.findByRole('heading', { name: 'Kitchen speaker' })).toBeVisible()
  expect(screen.getByText('Working')).toBeVisible()
  expect(screen.getByText('Kitchen')).toBeVisible()
  expect(screen.getByRole('button', { name: 'Change' })).toBeVisible()
  const slider = await screen.findByRole('slider', { name: 'Volume' })
  expect(slider).toHaveValue('40')
  fireEvent.change(slider, { target: { value: '60' } })
  fireEvent.keyUp(slider)
  await waitFor(() => expect(cfg.saveNodeConfig).toHaveBeenCalledWith('k1', { volume_percent: 60 }))
  fireEvent.click(screen.getByRole('button', { name: 'Test sound' }))
  await waitFor(() => expect(nodes.playTestSound).toHaveBeenCalledWith('k1'))
})

it('says an offline speaker is offline and does not ask it anything', async () => {
  chat.listChatNodes.mockResolvedValue([{ ...kitchen, online: false, last_seen: '2026-12-24T09:12:00Z' }])
  view()
  expect(await screen.findByText(/^Offline since/)).toBeVisible()
  expect(screen.getByRole('button', { name: 'Test sound' })).toBeDisabled()
  expect(screen.queryByRole('slider')).not.toBeInTheDocument()
  expect(cfg.getNodeConfig).not.toHaveBeenCalled()
})

it('says when the speaker is not in this home', async () => {
  view('elsewhere')
  expect(await screen.findByText('Speaker not found')).toBeVisible()
})
