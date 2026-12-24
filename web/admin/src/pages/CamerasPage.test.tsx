import { beforeEach, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import CamerasPage from './CamerasPage'

const api = vi.hoisted(() => ({ listCameras: vi.fn() }))
const faces = vi.hoisted(() => ({ getFaces: vi.fn(), facesKey: (hh: string) => ['faces', hh] }))
const settings = vi.hoisted(() => ({ getAllSettings: vi.fn() }))
const auth = vi.hoisted(() => ({ role: 'admin', superuser: true }))
vi.mock('@/api/cameras', () => api)
vi.mock('@/api/faces', () => faces)
vi.mock('@/api/settings', async (orig) => ({ ...(await orig<typeof import('@/api/settings')>()), getAllSettings: settings.getAllSettings }))
vi.mock('@/hooks/useAuth', () => ({
  useAuth: () => ({ activeHouseholdId: 'h1', households: [{ id: 'h1', role: auth.role }], state: { user: { id: 1, is_superuser: auth.superuser } } }),
}))

const porch = { device_id: 'cam1', name: 'Front door', room_name: 'Porch', is_streaming: false }
const retention = { key: 'cameras.retention_days', value: 7, value_type: 'int', description: 'Days kept', category: 'cameras', screen: 'cameras' }
const turn = { key: 'cameras.turn_url', value: 'turn:relay.example:3478', value_type: 'string', description: 'TURN server', category: 'cameras', screen: 'cameras' }

beforeEach(() => {
  vi.clearAllMocks()
  auth.role = 'admin'
  auth.superuser = true
  api.listCameras.mockResolvedValue([porch])
  faces.getFaces.mockResolvedValue({ enabled: false })
  settings.getAllSettings.mockResolvedValue({
    services: [{ service_name: 'cc', success: true, error: null, latency_ms: 1, settings: [retention, turn] }],
    total_services: 1,
    successful_services: 1,
    failed_services: 0,
  })
})

function renderPage() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={qc}>
      <MemoryRouter>
        <CamerasPage />
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

it('lists each camera to watch live and says what Jarvis does in plain words', async () => {
  renderPage()
  expect(screen.getByRole('heading', { level: 1, name: 'Cameras' })).toBeInTheDocument()
  const tiles = await screen.findByRole('list', { name: 'Your cameras' })
  expect(within(tiles).getByRole('link', { name: /Front door/ })).toHaveAttribute('href', '/devices/cam1/live')
  const summary = screen.getByRole('region', { name: 'What Jarvis does with your cameras' })
  expect(within(summary).getByText('Tell me when')).toBeInTheDocument()
  expect(await within(summary).findByText(/^Off\. Jarvis can learn faces/)).toBeInTheDocument()
  expect(within(summary).getByRole('link', { name: 'Set up: Recognise family and friends' })).toHaveAttribute('href', '/household#household-faces')
  expect(await within(summary).findByText('Keep video for 7 days, on this computer only')).toBeInTheDocument()
})

it('keeps the zones and the camera settings in a closed Advanced, opened by Change', async () => {
  renderPage()
  const zones = await screen.findByRole('link', { name: 'Front door' })
  expect(zones).toHaveAttribute('href', '/devices/cam1/areas')
  const fold = zones.closest('details')!
  expect(fold).not.toHaveAttribute('open')
  // The cameras' settings (the cc module's, here) are in the same fold.
  const service = await screen.findByRole('button', { expanded: false, name: /cc/ })
  expect(service.closest('details')).toBe(fold)
  // Nothing technical outside Advanced.
  expect(screen.getByRole('region', { name: 'What Jarvis does with your cameras' })).not.toHaveTextContent(/turn:|cameras\./)
  fireEvent.click(await screen.findByRole('button', { name: 'Change: Keep video' }))
  expect(fold).toHaveAttribute('open')
})

it('a member sees the cameras without the zones, the settings or Change', async () => {
  auth.role = 'member'
  auth.superuser = false
  renderPage()
  expect(await screen.findByRole('link', { name: /Front door/ })).toHaveAttribute('href', '/devices/cam1/live')
  expect(screen.getByText('Keep video on this computer only')).toBeInTheDocument()
  expect(screen.queryByText('Advanced')).toBeNull()
  expect(screen.queryByRole('link', { name: 'Change: Tell me when' })).toBeNull()
  expect(settings.getAllSettings).not.toHaveBeenCalled()
})

it('with no cameras, says how to add one', async () => {
  api.listCameras.mockResolvedValue([])
  renderPage()
  expect(await screen.findByRole('heading', { name: 'No cameras yet' })).toBeInTheDocument()
})
