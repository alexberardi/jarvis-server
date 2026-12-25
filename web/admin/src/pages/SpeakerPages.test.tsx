import { beforeEach, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import SpeakerFoundPage from './SpeakerFoundPage'
import SpeakerRoomPage from './SpeakerRoomPage'

const api = vi.hoisted(() => ({ getSpeaker: vi.fn(), provisionSpeaker: vi.fn(), waitForSpeaker: vi.fn(), listDeviceRooms: vi.fn(), createRoom: vi.fn() }))
const nodes = vi.hoisted(() => ({ updateNode: vi.fn() }))
const auth = vi.hoisted(() => ({ activeHouseholdId: 'h1', state: { user: { id: 1, is_superuser: false } } }))
vi.mock('@/api/devices', async (orig) => ({ ...(await orig<typeof import('@/api/devices')>()), ...api }))
vi.mock('@/api/nodes', async (orig) => ({ ...(await orig<typeof import('@/api/nodes')>()), ...nodes }))
vi.mock('@/hooks/useAuth', () => ({ useAuth: () => auth }))

beforeEach(() => {
  vi.clearAllMocks()
  api.getSpeaker.mockResolvedValue({
    info: { node_id: 'pi-abc', firmware_version: '1.2.3' },
    networks: [
      { ssid: 'MapleHome-5G', signal_strength: -60, security: 'WPA2' },
      { ssid: 'MapleHome', signal_strength: -70, security: 'WPA2' },
      { ssid: 'MapleHome', signal_strength: -40, security: 'WPA2' },
      { ssid: 'Cafe', signal_strength: -80, security: 'OPEN' },
    ],
  })
  api.provisionSpeaker.mockResolvedValue({ node_id: 'n1' })
  api.waitForSpeaker.mockResolvedValue('n1')
  api.listDeviceRooms.mockResolvedValue([{ id: 'r1', name: 'Kitchen' }, { id: 'r2', name: 'Office' }])
  api.createRoom.mockResolvedValue({ id: 'r3', name: 'Den' })
  nodes.updateNode.mockResolvedValue({})
})

function view(path: string) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={qc}><MemoryRouter initialEntries={[path]}><Routes>
    <Route path="/devices/add/speaker" element={<SpeakerFoundPage />} />
    <Route path="/devices/add/speaker/room" element={<SpeakerRoomPage />} />
    <Route path="/devices/speaker/:id" element={<h1>The speaker&apos;s page</h1>} />
  </Routes></MemoryRouter></QueryClientProvider>)
}

const found = '/devices/add/speaker?address=192.168.1.50&port=8080&name=Jarvis+setup'

it('offers the Wi-Fi the speaker sees, strongest first, with the address only under Advanced', async () => {
  view(found)
  const wifi = await screen.findByLabelText('Wi-Fi')
  expect([...(wifi as HTMLSelectElement).options].map((o) => o.value)).toEqual(['MapleHome', 'MapleHome-5G', 'Cafe'])
  expect(screen.getByText('Jarvis setup')).toBeVisible()
  expect(screen.getByText('192.168.1.50:8080')).not.toBeVisible()
  expect(api.getSpeaker).toHaveBeenCalledWith('h1', { address: '192.168.1.50', port: 8080 }, expect.anything())
  // An open network needs no password.
  fireEvent.change(wifi, { target: { value: 'Cafe' } })
  expect(screen.queryByLabelText('Wi-Fi password')).toBeNull()
})

it('connects the speaker, waits for it to join, then asks for its room', async () => {
  view(found)
  fireEvent.change(await screen.findByLabelText('Wi-Fi password'), { target: { value: 'hunter22' } })
  fireEvent.click(screen.getByRole('button', { name: 'Connect speaker' }))
  expect(await screen.findByRole('heading', { name: 'Where is it?' })).toBeVisible()
  expect(api.provisionSpeaker).toHaveBeenCalledWith('h1', { address: '192.168.1.50', port: 8080 }, { wifi_ssid: 'MapleHome', wifi_password: 'hunter22' })
  expect(api.waitForSpeaker.mock.calls[0].slice(0, 4)).toEqual(['h1', { address: '192.168.1.50', port: 8080 }, 'n1', 'MapleHome'])
})

it('says what went wrong in a sentence and lets you try again', async () => {
  api.waitForSpeaker.mockRejectedValueOnce(new Error("The speaker couldn't join MapleHome. Check the password, then try again."))
  view(found)
  fireEvent.click(await screen.findByRole('button', { name: 'Connect speaker' }))
  expect(await screen.findByText(/couldn't join MapleHome/)).toBeVisible()
  expect(screen.getByRole('button', { name: 'Connect speaker' })).toBeEnabled()
})

it('says so when the speaker is no longer on the Wi-Fi', async () => {
  api.getSpeaker.mockRejectedValue({ response: { status: 404 } })
  view(found)
  expect(await screen.findByText("That speaker isn't on your Wi-Fi any more")).toBeVisible()
  expect(screen.getByRole('link', { name: 'Look again' })).toHaveAttribute('href', '/devices/add')
})

it('puts the speaker in a room, named after it', async () => {
  view('/devices/add/speaker/room?node=n1')
  const done = screen.getByRole('button', { name: 'Done' })
  expect(done).toBeDisabled()
  fireEvent.click(await screen.findByRole('radio', { name: 'Office' }))
  fireEvent.click(done)
  expect(await screen.findByRole('heading', { name: "The speaker's page" })).toBeVisible()
  expect(nodes.updateNode).toHaveBeenCalledWith('n1', { room: 'Office', name: 'Office speaker' })
})

it('adds a new room and picks it', async () => {
  view('/devices/add/speaker/room?node=n1')
  fireEvent.click(await screen.findByRole('button', { name: 'New room' }))
  fireEvent.change(screen.getByLabelText('New room'), { target: { value: ' Den ' } })
  fireEvent.click(screen.getByRole('button', { name: 'Add room' }))
  await waitFor(() => expect(api.createRoom).toHaveBeenCalledWith('h1', { name: 'Den', parent_room_id: null }))
  fireEvent.click(screen.getByRole('button', { name: 'Done' }))
  await waitFor(() => expect(nodes.updateNode).toHaveBeenCalledWith('n1', { room: 'Den', name: 'Den speaker' }))
})
