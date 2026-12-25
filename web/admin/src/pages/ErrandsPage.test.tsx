import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import ErrandsPage from './ErrandsPage'
import type { Task } from '@/api/tasks'

const api = vi.hoisted(() => ({ listTasks: vi.fn(), stopTask: vi.fn() }))
vi.mock('@/api/tasks', async (orig) => ({ ...(await orig<typeof import('@/api/tasks')>()), ...api }))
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

const task = (t: Partial<Task>): Task => ({
  id: 'x',
  kind: 'errand',
  title: 'x',
  status: 'active',
  detail: '',
  next_at: null,
  updated_at: '2026-12-10T15:00:00Z',
  user_id: 7,
  owner: '',
  can_stop: true,
  ...t,
})
const boots = task({ id: 'wf_1', title: 'Rain boots', detail: 'Reading reviews now', live: true })
const haircut = task({ id: 'p1', kind: 'plan', title: 'Book a haircut', status: 'waiting', detail: 'Found Saturday 10 am at Main St Barbers. Book it?' })
const coffee = task({ id: 'sch_1', kind: 'schedule', title: 'Look up coffee bean deals', status: 'scheduled' })

function Shows({ what }: { what: string }) {
  const st = useLocation().state as { draft?: string; title?: string } | null
  return <p>{what}: {st?.draft ?? st?.title}</p>
}

function renderPage() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={['/errands']}>
        <Routes>
          <Route path="/errands" element={<ErrandsPage />} />
          <Route path="/chat" element={<Shows what="chat" />} />
          <Route path="/tasks/errand/:id/live" element={<Shows what="live" />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

describe('ErrandsPage', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    auth.superuser = false
  })

  it("lists errands and plans only: what's waiting on you first, then what's running", async () => {
    api.listTasks.mockResolvedValue({ tasks: [boots, haircut, coffee], can_see_household: false })
    renderPage()
    expect(screen.getByRole('heading', { level: 1, name: 'Errands' })).toBeInTheDocument()
    expect(await screen.findByText('Waiting on you: Book a haircut')).toBeInTheDocument()
    expect(screen.getByText('Found Saturday 10 am at Main St Barbers. Book it?')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Review: Book a haircut' })).toHaveAttribute('href', '/chat')
    expect(within(screen.getByRole('region', { name: 'Now' })).getByText('Rain boots')).toBeInTheDocument()
    // A repeating errand is a job (Jobs page), not listed here.
    expect(screen.queryByText('Look up coffee bean deals')).not.toBeInTheDocument()
    expect(api.listTasks).toHaveBeenCalledWith('h1', 'mine')
  })

  it("Take over opens the errand's live view", async () => {
    api.listTasks.mockResolvedValue({ tasks: [boots], can_see_household: false })
    renderPage()
    fireEvent.click(await screen.findByRole('button', { name: 'Take over: Rain boots' }))
    expect(await screen.findByText('live: Rain boots')).toBeInTheDocument()
  })

  it('Stop asks first, Keep it leaves it, confirming stops it', async () => {
    api.listTasks.mockResolvedValue({ tasks: [boots], can_see_household: false })
    api.stopTask.mockResolvedValue({ message: 'Stopped.' })
    renderPage()
    fireEvent.click(await screen.findByRole('button', { name: 'Stop: Rain boots' }))
    let dialog = screen.getByRole('dialog')
    expect(dialog).toHaveTextContent('Stop this errand?')
    fireEvent.click(within(dialog).getByRole('button', { name: 'Keep it' }))
    expect(api.stopTask).not.toHaveBeenCalled()

    fireEvent.click(screen.getByRole('button', { name: 'Stop: Rain boots' }))
    dialog = screen.getByRole('dialog')
    api.listTasks.mockResolvedValue({ tasks: [], can_see_household: false })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Stop errand' }))
    expect(await screen.findByText('No errands right now')).toBeInTheDocument()
    expect(api.stopTask).toHaveBeenCalledWith('h1', 'errand', 'wf_1')
  })

  it('the box sends Jarvis on an errand through chat', async () => {
    api.listTasks.mockResolvedValue({ tasks: [], can_see_household: false })
    renderPage()
    expect(await screen.findByText('No errands right now')).toBeInTheDocument()
    fireEvent.change(screen.getByLabelText('Send Jarvis on an errand'), { target: { value: 'find rain boots in size 11' } })
    fireEvent.click(screen.getByRole('button', { name: 'Go' }))
    expect(await screen.findByText('chat: Errand: find rain boots in size 11')).toBeInTheDocument()
  })

  it("an admin's Household tab lists another member's errands with their name, and Watch opens the live view", async () => {
    const mine = { tasks: [], can_see_household: true }
    const theirs = task({ id: 'wf_9', title: 'Renew the library books', owner: 'Sam', live: true, watched_by: ['Alex'] })
    const theirPlan = task({ id: 'p9', kind: 'plan', title: 'Order printer ink', status: 'waiting', owner: 'Sam', detail: 'Found it for $24. Order it?' })
    api.listTasks.mockImplementation((_hh: string, scope: string) =>
      Promise.resolve(scope === 'household' ? { tasks: [theirs, theirPlan], can_see_household: true } : mine),
    )
    renderPage()
    fireEvent.click(await screen.findByRole('tab', { name: 'Household' }))
    expect(api.listTasks).toHaveBeenCalledWith('h1', 'household')
    const now = await screen.findByRole('region', { name: 'Now' })
    expect(within(now).getByText('Renew the library books')).toBeInTheDocument()
    expect(within(now).getByText('for Sam')).toBeInTheDocument()
    expect(within(now).getByText('Alex watching')).toBeInTheDocument()
    // Someone else's plan waits on them, and is approved in their chat, not this admin's.
    expect(screen.getByText('Waiting on Sam: Order printer ink')).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: 'Review: Order printer ink' })).not.toBeInTheDocument()
    fireEvent.click(within(now).getByRole('button', { name: 'Watch: Renew the library books' }))
    expect(await screen.findByText('live: Renew the library books')).toBeInTheDocument()
  })

  it('a member gets no Advanced fold', async () => {
    api.listTasks.mockResolvedValue({ tasks: [], can_see_household: false })
    renderPage()
    await screen.findByText('No errands right now')
    expect(screen.queryByText('Advanced')).not.toBeInTheDocument()
  })

  it("an admin's Advanced lists the errand settings in place", async () => {
    auth.superuser = true
    settingOn('errands.browser_timeout', 'errands')
    api.listTasks.mockResolvedValue({ tasks: [], can_see_household: false })
    renderPage()
    const fold = await screen.findByTestId('advanced-errands')
    expect(await within(fold).findByText('Command center', { exact: false })).toBeInTheDocument()
  })
})
