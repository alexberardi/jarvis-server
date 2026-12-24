import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import AddDevicePage from './AddDevicePage'
import { parseLANAddress } from '@/lib/lan'

const api = vi.hoisted(() => ({ listLANDevices: vi.fn() }))
const auth = vi.hoisted(() => ({ activeHouseholdId: 'h1', state: { user: { id: 1, is_superuser: true } } }))
vi.mock('@/api/devices', async (orig) => ({ ...(await orig<typeof import('@/api/devices')>()), ...api }))
vi.mock('@/hooks/useAuth', () => ({ useAuth: () => auth }))

const ha = { kind: 'home_assistant', name: 'Home', address: '192.168.1.10', port: 8123, service: '_home-assistant._tcp' }
const tv = { kind: 'tv', name: 'Living room TV', address: '192.168.1.30', port: 8009, service: '_googlecast._tcp' }

beforeEach(() => {
  vi.clearAllMocks()
  auth.state.user.is_superuser = true
  api.listLANDevices.mockResolvedValue({ devices: [ha, tv] })
})

function view() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={qc}><MemoryRouter><AddDevicePage /></MemoryRouter></QueryClientProvider>)
}

describe('parseLANAddress', () => {
  it('takes home addresses and .local names, with a port', () => {
    expect(parseLANAddress(' 192.168.1.20 ')).toEqual({ host: '192.168.1.20', port: undefined })
    expect(parseLANAddress('10.0.0.5:554')).toEqual({ host: '10.0.0.5', port: 554 })
    expect(parseLANAddress('172.20.1.1')).not.toBeNull()
    expect(parseLANAddress('Doorbell.local')).toEqual({ host: 'doorbell.local', port: undefined })
  })
  it('refuses anything outside the home', () => {
    for (const bad of ['8.8.8.8', '172.32.0.1', 'example.com', 'http://192.168.1.2', '192.168.1.300', '192.168.1.2:70000', '', 'a b.local']) {
      expect(parseLANAddress(bad), bad).toBeNull()
    }
  })
})

it('lists what it found by name and kind, with addresses only under Advanced', async () => {
  view()
  expect(await screen.findByRole('checkbox', { name: 'Add Home' })).toBeVisible()
  const list = within(screen.getByRole('list', { name: 'Found on your Wi-Fi' }))
  expect(list.getByText('Home Assistant')).toBeVisible()
  expect(list.getByText('TV')).toBeVisible()
  expect(screen.getByText(/192\.168\.1\.10:8123/)).not.toBeVisible()
})

it('ticks a find and a device added by hand, then offers each kind its add-on', async () => {
  view()
  fireEvent.click(await screen.findByRole('checkbox', { name: 'Add Home' }))
  fireEvent.change(screen.getByLabelText('Address'), { target: { value: 'example.com' } })
  fireEvent.click(screen.getByRole('button', { name: 'Add to the list' }))
  expect(screen.getByText(/Type an address in your home/)).toBeVisible()
  fireEvent.change(screen.getByLabelText('Address'), { target: { value: '192.168.1.40:554' } })
  fireEvent.change(screen.getByLabelText('What is it'), { target: { value: 'camera' } })
  fireEvent.click(screen.getByRole('button', { name: 'Add to the list' }))
  expect(screen.getByRole('checkbox', { name: 'Add Camera you added' })).toBeChecked()
  fireEvent.click(screen.getByRole('button', { name: 'Continue (2)' }))
  expect(screen.getByRole('heading', { name: 'Get their add-ons' })).toBeVisible()
  const links = screen.getAllByRole('link', { name: 'Find its add-on' }).map((a) => a.getAttribute('href'))
  expect(links).toEqual(['/admin/store?q=Home%20Assistant', '/admin/store?q=Camera'])
})

it('sends a member to their admin and a found speaker to its setup', async () => {
  auth.state.user.is_superuser = false
  api.listLANDevices.mockResolvedValue({ devices: [ha, { kind: 'speaker', name: 'Jarvis setup', address: '192.168.1.50', port: 8080, service: '_jarvis-setup._tcp' }] })
  view()
  fireEvent.click(await screen.findByRole('checkbox', { name: 'Add Home' }))
  fireEvent.click(screen.getByRole('checkbox', { name: 'Add Jarvis setup' }))
  fireEvent.click(screen.getByRole('button', { name: 'Continue (2)' }))
  expect(screen.getByText('Ask your household admin to install its add-on.')).toBeVisible()
  expect(screen.getByRole('link', { name: 'Set it up' })).toHaveAttribute('href', '/devices/add/speaker?address=192.168.1.50&port=8080&name=Jarvis+setup')
  expect(screen.queryByRole('link', { name: 'Find its add-on' })).toBeNull()
})

it('says so in a sentence when nothing is found, with the reason under Advanced', async () => {
  api.listLANDevices.mockResolvedValue({ devices: [], error: 'no multicast interface' })
  view()
  expect(await screen.findByText('Nothing found on your Wi-Fi')).toBeVisible()
  expect(screen.getByText(/needs host networking/)).not.toBeVisible()
  expect(screen.getByRole('button', { name: 'Continue' })).toBeDisabled()
})
