import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { Toaster } from 'sonner'
import RoutinesPage from './RoutinesPage'

const api = vi.hoisted(() => ({ listBoards: vi.fn(), saveBoard: vi.fn(), listRoutines: vi.fn(), runRoutineNow: vi.fn(), deleteRoutine: vi.fn(), getDeviceConfig: vi.fn(), listChatNodes: vi.fn() }))
vi.mock('@/api/routines', async (orig) => ({ ...(await orig<typeof import('@/api/routines')>()), listRoutines: api.listRoutines, runRoutineNow: api.runRoutineNow, deleteRoutine: api.deleteRoutine }))
vi.mock('@/api/devices', async (orig) => ({ ...(await orig<typeof import('@/api/devices')>()), getDeviceConfig: api.getDeviceConfig }))
vi.mock('@/api/chat', async (orig) => ({ ...(await orig<typeof import('@/api/chat')>()), listChatNodes: api.listChatNodes }))
vi.mock('@/api/boards', async (orig) => ({ ...(await orig<typeof import('@/api/boards')>()), listBoards: api.listBoards, saveBoard: api.saveBoard }))
const auth = vi.hoisted(() => ({ superuser: false }))
const settings = vi.hoisted(() => ({ getAllSettings: vi.fn() }))
vi.mock('@/api/settings', async (orig) => ({ ...(await orig<typeof import('@/api/settings')>()), getAllSettings: settings.getAllSettings }))
const settingOn = (key: string, screen: string) =>
  settings.getAllSettings.mockResolvedValue({
    services: [{ service_name: 'cc', display_name: 'Command center', success: true, error: null, latency_ms: 1,
      settings: [{ key, value: 1, value_type: 'int', description: key, category: screen, screen }] }],
    total_services: 1, successful_services: 1, failed_services: 0,
  })
vi.mock('@/hooks/useAuth', () => ({ useAuth: () => ({ activeHouseholdId: 'h1', state: { user: { is_superuser: auth.superuser } } }) }))

const morning = {
  id: 'r1', mode: 'advanced', name: 'Good morning', trigger_phrases: ['good morning', 'morning'],
  steps: [{ command: 'get_weather', label: 'get_weather', args: [] }, { command: 'control_device', label: 'lights', args: [] }],
  response_instruction: '', response_length: 'short',
  schedule: { type: 'cron', cron: '0 7 * * 1,2,3,4,5', timezone: 'America/New_York', enabled: true, target_node_id: 'kitchen' },
}
const lights = { id: 'r2', mode: 'simple', utterance: 'lights on', name: 'Lights', trigger_phrases: ['lights'], steps: [], response_instruction: '', response_length: 'short', schedule: null }

function ChatDraft() {
  return <p>draft: {(useLocation().state as { draft?: string } | null)?.draft}</p>
}

function renderPage() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={['/routines']}>
        <Routes>
          <Route path="/routines" element={<RoutinesPage />} />
          <Route path="/chat" element={<ChatDraft />} />
        </Routes>
        <Toaster />
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

describe('RoutinesPage', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    auth.superuser = false
    api.listRoutines.mockResolvedValue([morning, lights])
    api.listBoards.mockResolvedValue({ boards: [{ id: 'favorites', kind: 'favorites', name: 'Favorites', visibility: 'private', tiles: [] }], last_board_id: 'favorites' })
    api.getDeviceConfig.mockResolvedValue({ primary_node_id: 'kitchen', use_external_devices: false, nodes: [
      { node_id: 'kitchen', name: null, room: 'Kitchen', online: true },
      { node_id: 'office', name: 'Office PC', room: null, online: true },
    ] })
    api.listChatNodes.mockResolvedValue([{ node_id: 'kitchen', capabilities: { simple_routines: true } }, { node_id: 'office', capabilities: {} }])
  })

  it('stars a routine into Favorites', async () => {
    api.saveBoard.mockResolvedValue({ id: 'favorites', kind: 'favorites', name: 'Favorites', visibility: 'private', tiles: [{ type: 'routine', size: 'small', ref: 'r1' }] })
    renderPage()
    const star = await screen.findByRole('button', { name: 'Add Good morning to Favorites' })
    await waitFor(() => expect(star).toBeEnabled())
    fireEvent.click(star)
    await waitFor(() => expect(api.saveBoard).toHaveBeenCalledWith('h1', 'favorites', { name: 'Favorites', visibility: 'private', tiles: [{ type: 'routine', size: 'small', ref: 'r1' }] }))
    expect(await screen.findByRole('button', { name: 'Remove Good morning from Favorites' })).toHaveAttribute('aria-pressed', 'true')
  })

  it('lists routines as their phrases or schedule, then what they do', async () => {
    api.listRoutines.mockResolvedValue([morning, lights, { ...lights, id: 'r3', name: 'Hourly', trigger_phrases: [], schedule: { type: 'interval', interval_seconds: 3600, timezone: 'UTC', enabled: true } }])
    renderPage()
    expect(await screen.findByRole('link', { name: 'Good morning' })).toHaveAttribute('href', '/routines/r1')
    expect(screen.getByText(/^“good morning” or “morning” or Weekdays at 7:00 AM · 2 steps$/)).toBeInTheDocument()
    expect(screen.getByText('“lights” · lights on')).toBeInTheDocument()
    expect(screen.getByText('Every hour · lights on')).toBeInTheDocument()
    expect(screen.queryByText(/cron|interval/i)).not.toBeInTheDocument()
  })

  it('says what routines are; the box drafts one in chat; the step editor is under a closed Advanced', async () => {
    renderPage()
    expect(screen.getByRole('heading', { level: 1, name: 'Routines' })).toBeInTheDocument()
    expect(screen.getByText('Several things at once, from one phrase or at a set time.')).toBeInTheDocument()
    fireEvent.change(screen.getByLabelText('Describe a routine'), { target: { value: 'movie time dims the lamps' } })
    fireEvent.click(screen.getByRole('button', { name: 'Make it' }))
    expect((await screen.findByText(/^draft:/)).textContent).toBe('draft: Make a routine: movie time dims the lamps')
  })

  it('Advanced holds the step editor, and the settings for an admin', async () => {
    renderPage()
    const fold = screen.getByTestId('advanced-routines')
    expect(fold).not.toHaveAttribute('open')
    expect(within(fold).getByRole('link', { name: 'New routine', hidden: true })).toHaveAttribute('href', '/routines/new')
    expect(settings.getAllSettings).not.toHaveBeenCalled()
  })

  it("an admin's Advanced lists the routines settings in place", async () => {
    auth.superuser = true
    settingOn('routines.max_steps', 'routines')
    renderPage()
    const fold = screen.getByTestId('advanced-routines')
    expect(await within(fold).findByText('Command center', { exact: false })).toBeInTheDocument()
  })

  it('runs a Simple routine on the only node that can, and an Advanced one where you pick', async () => {
    api.runRoutineNow.mockResolvedValue({ success: true, status: 'success', message: 'Lights are on.' })
    renderPage()
    fireEvent.click(await screen.findByRole('button', { name: 'Run now: Lights' }))
    expect(await screen.findByText('Lights are on.')).toBeInTheDocument()
    expect(api.runRoutineNow).toHaveBeenCalledWith('h1', 'r2', 'kitchen')

    fireEvent.click(screen.getByRole('button', { name: 'Run now: Good morning' }))
    const dialog = await screen.findByRole('dialog')
    fireEvent.change(within(dialog).getByLabelText('Run on'), { target: { value: 'office' } })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Run now' }))
    await vi.waitFor(() => expect(api.runRoutineNow).toHaveBeenLastCalledWith('h1', 'r1', 'office'))
  })

  it('a node that did not answer says so', async () => {
    api.listRoutines.mockResolvedValue([lights])
    api.runRoutineNow.mockResolvedValue({ success: false, status: 'timeout', message: null })
    renderPage()
    fireEvent.click(await screen.findByRole('button', { name: 'Run now: Lights' }))
    expect(await screen.findByText('The node did not answer. Some steps may have run.')).toBeInTheDocument()
  })

  it('Delete asks first', async () => {
    api.deleteRoutine.mockResolvedValue(undefined)
    renderPage()
    fireEvent.click(await screen.findByRole('button', { name: 'Delete Lights' }))
    const dialog = screen.getByRole('dialog')
    fireEvent.click(within(dialog).getByRole('button', { name: 'Delete routine' }))
    await vi.waitFor(() => expect(api.deleteRoutine).toHaveBeenCalledWith('h1', 'r2'))
  })
})
