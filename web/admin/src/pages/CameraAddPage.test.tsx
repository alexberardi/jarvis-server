import { beforeEach, expect, it, vi } from 'vitest'
import { fireEvent, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import CameraAddPage from './CameraAddPage'

const api = vi.hoisted(() => ({
  getDeviceConfig: vi.fn(), requestDeviceJob: vi.fn(), listDeviceRooms: vi.fn(), createRoom: vi.fn(), importDevices: vi.fn(), listDevices: vi.fn(),
}))
const auth = vi.hoisted(() => ({ activeHouseholdId: 'h1', state: { user: { id: 1, is_superuser: true } } }))
vi.mock('@/api/devices', async (orig) => ({ ...(await orig<typeof import('@/api/devices')>()), ...api }))
vi.mock('@/hooks/useAuth', () => ({ useAuth: () => auth }))

const camera = { kind: 'camera', name: 'Front door', address: '192.168.1.40', port: 554, service: '_rtsp._tcp' }
const found = (id: string, local_ip: string | null, extra = {}) => ({ entity_id: id, name: id, domain: id.split('.')[0], protocol: null, local_ip, already_registered: false, existing_device_id: null, ...extra })

beforeEach(() => {
  vi.clearAllMocks()
  api.getDeviceConfig.mockResolvedValue({ primary_node_id: 'n1', use_external_devices: false, nodes: [{ node_id: 'n1', name: 'Kitchen', room: null, online: true }] })
  api.listDeviceRooms.mockResolvedValue([])
  api.importDevices.mockResolvedValue({ created: 1, updated: 0 })
  api.requestDeviceJob.mockResolvedValue({ status: 'completed', error_message: null, devices: [
    found('camera.front', '192.168.1.40'), found('camera.garden', '192.168.1.41'), found('light.desk', '192.168.1.40'),
  ] })
  api.listDevices.mockResolvedValue([{ id: 'dev 1', entity_id: 'camera.front', domain: 'camera', name: 'Front door camera' }])
})

function view(state: unknown = { camera }) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={qc}><MemoryRouter initialEntries={[{ pathname: '/devices/add/camera', state }]}><CameraAddPage /></MemoryRouter></QueryClientProvider>)
}

it('adds the found camera at its address and leads to its live and alert pages', async () => {
  view()
  expect(screen.getByRole('heading', { name: 'Found a camera' })).toBeVisible()
  const add = screen.getByRole('button', { name: 'Add camera' })
  await vi.waitFor(() => expect(add).toBeEnabled())
  fireEvent.click(add)
  expect(await screen.findByText('Front door camera is in Jarvis')).toBeVisible()
  expect(api.importDevices.mock.calls[0][2].map((d: { entity_id: string }) => d.entity_id)).toEqual(['camera.front'])
  expect(screen.getByRole('link', { name: 'Watch it live' })).toHaveAttribute('href', '/devices/dev%201/live')
  expect(screen.getByRole('link', { name: 'Tell me when…' })).toHaveAttribute('href', '/devices/dev%201/areas')
})

it('takes a typed address, refuses one outside the home, and points to the add-on when no camera is found', async () => {
  api.requestDeviceJob.mockResolvedValue({ status: 'completed', error_message: null, devices: [found('light.desk', null)] })
  view(null)
  expect(screen.getByRole('heading', { name: 'Add a camera' })).toBeVisible()
  fireEvent.change(screen.getByLabelText("The camera's address"), { target: { value: '8.8.8.8' } })
  const add = screen.getByRole('button', { name: 'Add camera' })
  await vi.waitFor(() => expect(add).toBeEnabled())
  fireEvent.click(add)
  expect(screen.getByText(/Type an address in your home/)).toBeVisible()
  expect(api.requestDeviceJob).not.toHaveBeenCalled()
  fireEvent.change(screen.getByLabelText("The camera's address"), { target: { value: 'doorbell.local' } })
  fireEvent.click(add)
  expect(await screen.findByText(/can't see this camera yet/)).toBeVisible()
  expect(screen.getByRole('link', { name: 'Find its add-on' })).toHaveAttribute('href', '/admin/store?q=Camera')
  expect(api.importDevices).not.toHaveBeenCalled()
})
