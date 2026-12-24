import { beforeEach, expect, it, vi } from 'vitest'
import { fireEvent, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import SmartHomePage from './SmartHomePage'

const api = vi.hoisted(() => ({
  getDeviceConfig: vi.fn(), updateDeviceConfig: vi.fn(), requestDeviceJob: vi.fn(),
  listDeviceRooms: vi.fn(), createRoom: vi.fn(), importDevices: vi.fn(),
}))
const auth = vi.hoisted(() => ({ activeHouseholdId: 'h1', state: { user: { id: 1, is_superuser: true } } }))
vi.mock('@/api/devices', async (orig) => ({ ...(await orig<typeof import('@/api/devices')>()), ...api }))
vi.mock('@/hooks/useAuth', () => ({ useAuth: () => auth }))

const ha = { kind: 'home_assistant', name: 'Home', address: '192.168.1.10', port: 8123, service: '_home-assistant._tcp' }
const hue = { kind: 'hue', name: 'Hue bridge', address: '192.168.1.11', port: 80, service: '_hue._tcp' }
const found = (id: string, extra = {}) => ({ entity_id: id, name: id, domain: id.split('.')[0], protocol: null, already_registered: false, existing_device_id: null, ...extra })

beforeEach(() => {
  vi.clearAllMocks()
  auth.state.user.is_superuser = true
  api.getDeviceConfig.mockResolvedValue({ device_manager: 'jarvis_direct', primary_node_id: 'n1', use_external_devices: false, nodes: [{ node_id: 'n1', name: 'Kitchen', room: null, online: true }] })
  api.updateDeviceConfig.mockResolvedValue({ device_manager: 'home_assistant' })
  api.listDeviceRooms.mockResolvedValue([{ id: 'r1', name: 'kitchen' }])
  api.createRoom.mockResolvedValue({ id: 'r2', name: 'Den' })
  api.importDevices.mockResolvedValue({ created: 2, updated: 0 })
  api.requestDeviceJob.mockResolvedValue({ status: 'completed', error_message: null, devices: [
    found('light.ceiling', { area: 'Kitchen' }), found('switch.coffee', { area: 'Den' }), found('light.old', { already_registered: true }), found('fan.loose'), found('camera.front'),
  ] })
})

function view(state: unknown = { found: [ha, hue] }) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={qc}><MemoryRouter initialEntries={[{ pathname: '/devices/add/smart-home', state }]}>
    <Routes>
      <Route path="/devices/add/smart-home" element={<SmartHomePage />} />
      <Route path="/devices/add/smart-home/rooms" element={<p>rooms board</p>} />
    </Routes>
  </MemoryRouter></QueryClientProvider>)
}

it('switches to Home Assistant, then scans, then imports each device into its room, then shows the rooms', async () => {
  view()
  expect(await screen.findByRole('checkbox', { name: 'Control Home' })).toBeChecked()
  expect(screen.getByText(/192\.168\.1\.10:8123/)).not.toBeVisible()
  fireEvent.click(await screen.findByRole('button', { name: 'Continue' }))
  expect(await screen.findByText('rooms board')).toBeVisible()

  expect(api.updateDeviceConfig).toHaveBeenCalledWith('h1', { device_manager: 'home_assistant' }, expect.any(AbortSignal))
  expect(api.requestDeviceJob).toHaveBeenCalledWith('n1', 'device-scan', expect.any(AbortSignal))
  const order = [api.updateDeviceConfig, api.requestDeviceJob, api.importDevices].map((f) => f.mock.invocationCallOrder[0])
  expect(order).toEqual([...order].sort((a, b) => a - b))
  expect(api.createRoom).toHaveBeenCalledTimes(1)
  expect(api.createRoom).toHaveBeenCalledWith('h1', { name: 'Den', parent_room_id: null })
  const [, node, devices] = api.importDevices.mock.calls[0]
  expect(node).toBe('n1')
  expect(devices.map((d: { entity_id: string; room_id: string | null }) => [d.entity_id, d.room_id])).toEqual([
    ['light.ceiling', 'r1'], ['switch.coffee', 'r2'], ['fan.loose', null],
  ])
})

it('leaves the device manager alone when Home Assistant is unticked', async () => {
  view()
  fireEvent.click(await screen.findByRole('checkbox', { name: 'Control Home' }))
  fireEvent.click(await screen.findByRole('button', { name: 'Continue' }))
  expect(await screen.findByText('rooms board')).toBeVisible()
  expect(api.updateDeviceConfig).not.toHaveBeenCalled()
  expect(api.importDevices).toHaveBeenCalled()
})

it('tells a member to ask their admin when switching to Home Assistant is refused, and does not scan', async () => {
  api.updateDeviceConfig.mockRejectedValue(Object.assign(new Error('x'), { isAxiosError: true, response: { status: 403, data: { detail: 'User has member role, requires admin or higher' } } }))
  view()
  await screen.findByRole('checkbox', { name: 'Control Home' })
  fireEvent.click(screen.getByRole('button', { name: 'Continue' }))
  expect(await screen.findByText(/Only a household admin can let Home Assistant control your home/)).toBeVisible()
  expect(screen.getByText(/requires admin or higher/)).not.toBeVisible()
  expect(api.requestDeviceJob).not.toHaveBeenCalled()
})

it('points to the add-ons when the scan finds nothing', async () => {
  api.requestDeviceJob.mockResolvedValue({ status: 'completed', error_message: null, devices: [] })
  view()
  await screen.findByRole('checkbox', { name: 'Control Home' })
  fireEvent.click(screen.getByRole('button', { name: 'Continue' }))
  expect(await screen.findByText(/didn't find anything to control yet/)).toBeVisible()
  expect(screen.getAllByRole('link', { name: 'Find its add-on' }).map((a) => a.getAttribute('href'))).toEqual(['/admin/store?q=Home%20Assistant', '/admin/store?q=Hue'])
  expect(api.importDevices).not.toHaveBeenCalled()
})

it('sends you to Add to your home when nothing was picked', async () => {
  view(null)
  expect(screen.getByText('Nothing picked yet')).toBeVisible()
  expect(screen.getByRole('link', { name: 'Add to your home' })).toHaveAttribute('href', '/devices/add')
})
