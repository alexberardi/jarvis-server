import { beforeEach, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import SmartHomeRoomsPage from './SmartHomeRoomsPage'

const api = vi.hoisted(() => ({ listDevices: vi.fn(), listDeviceRooms: vi.fn(), updateDevice: vi.fn() }))
vi.mock('@/api/devices', async (orig) => ({ ...(await orig<typeof import('@/api/devices')>()), ...api }))
vi.mock('@/hooks/useAuth', () => ({ useAuth: () => ({ activeHouseholdId: 'h1' }) }))

const dev = (id: string, name: string, room_id: string | null) => ({ id, name, room_id, entity_id: `e.${id}`, domain: 'light' })

beforeEach(() => {
  vi.clearAllMocks()
  api.listDeviceRooms.mockResolvedValue([{ id: 'r1', name: 'Kitchen' }, { id: 'r2', name: 'Bedroom' }])
  api.listDevices.mockResolvedValue([dev('d1', 'Ceiling light', 'r1'), dev('d2', 'Coffee plug', null), dev('d3', 'Old lamp', 'r2')])
  api.updateDevice.mockResolvedValue({})
})

function view(state: unknown = { entityIds: ['e.d1', 'e.d2'] }) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={qc}><MemoryRouter initialEntries={[{ pathname: '/devices/add/smart-home/rooms', state }]}><SmartHomeRoomsPage /></MemoryRouter></QueryClientProvider>)
}

it('groups what was just brought in by room, with the ones without a room on their own', async () => {
  view()
  const kitchen = within(await screen.findByRole('region', { name: 'Kitchen' }))
  expect(kitchen.getByRole('button', { name: 'Move Ceiling light' })).toBeVisible()
  expect(within(screen.getByRole('region', { name: 'Without a room' })).getByText('1 without a room')).toBeVisible()
  expect(screen.queryByText('Old lamp')).toBeNull()
  expect(screen.queryByRole('region', { name: 'Bedroom' })).toBeNull()
  expect(screen.getByText('"Turn off the kitchen lights"')).toBeVisible()
  expect(screen.getByRole('link', { name: 'Looks good' })).toHaveAttribute('href', '/devices')
})

it('moves a device to another room with PATCH devices/{id}', async () => {
  view()
  fireEvent.click(await screen.findByRole('button', { name: 'Move Coffee plug' }))
  fireEvent.change(screen.getByLabelText('Room'), { target: { value: 'r1' } })
  fireEvent.click(screen.getByRole('button', { name: 'Move' }))
  await waitFor(() => expect(api.updateDevice).toHaveBeenCalledWith('h1', 'd2', { name: 'Coffee plug', room_id: 'r1' }, expect.any(AbortSignal)))
  await waitFor(() => expect(api.listDevices).toHaveBeenCalledTimes(2))
})

it('shows every device when opened on its own', async () => {
  view(null)
  expect(await screen.findByRole('region', { name: 'Bedroom' })).toBeVisible()
})
