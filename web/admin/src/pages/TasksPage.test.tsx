import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import TasksPage from './TasksPage'
import type { Task } from '@/api/tasks'

const api = vi.hoisted(() => ({ listTasks: vi.fn(), stopTask: vi.fn() }))
vi.mock('@/api/tasks', async (orig) => ({ ...(await orig<typeof import('@/api/tasks')>()), ...api }))
vi.mock('@/hooks/useAuth', () => ({ useAuth: () => ({ activeHouseholdId: 'h1' }) }))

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
const coffee = task({
  id: 'sch_1',
  kind: 'schedule',
  title: 'Look up coffee bean deals',
  status: 'scheduled',
  detail: 'Every Monday at 9:00 AM · Next: Mon Dec 14, 9 AM',
  edit_prompt: 'Change my scheduled errand "Look up coffee bean deals" (every Monday at 9:00 AM, id sch_1): ',
})
const plan = task({ id: 'p1', kind: 'plan', title: 'Book a table', status: 'waiting', detail: 'A plan waiting for you to approve' })
const kettle = task({ id: 'wt_1', kind: 'watch', title: 'Kettle price', status: 'active', detail: 'Watching, checks hourly', edit_prompt: 'Change my watch "Kettle price" (id wt_1): ' })
const old = task({ id: 'w9', title: 'Compare phone plans', status: 'done', detail: 'Done', can_stop: false })

function ChatDraft() {
  return <p>draft: {(useLocation().state as { draft?: string } | null)?.draft}</p>
}

function LiveTitle() {
  const st = useLocation().state as { title?: string; handOff?: string } | null
  return <p>live: {[st?.title, st?.handOff].filter(Boolean).join(' / ')}</p>
}

function renderPage() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={['/tasks']}>
        <Routes>
          <Route path="/tasks" element={<TasksPage />} />
          <Route path="/chat" element={<ChatDraft />} />
          <Route path="/tasks/errand/:id/live" element={<LiveTitle />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

describe('TasksPage', () => {
  beforeEach(() => vi.clearAllMocks())

  it('is the jobs Jarvis does on its own; its box drafts a job in chat', async () => {
    api.listTasks.mockResolvedValue({ tasks: [], can_see_household: false })
    renderPage()
    expect(screen.getByRole('heading', { level: 1, name: 'Jobs Jarvis does on its own' })).toBeInTheDocument()
    const start = screen.getByRole('button', { name: 'Start' })
    expect(start).toBeDisabled()
    fireEvent.change(screen.getByLabelText('Give Jarvis a job'), { target: { value: 'tell me when the kettle is on sale' } })
    fireEvent.click(start)
    expect((await screen.findByText(/^draft:/)).textContent).toBe('draft: Keep an eye on this for me: tell me when the kettle is on sale')
  })

  it("opens the live view of an errand a goal started, and shows which admin is watching", async () => {
    const goal = task({ id: 'gl_1', kind: 'goal', title: 'New kettle' })
    const shop = task({ id: 'wf_1', title: 'Find a kettle', goal_id: 'gl_1', live: true, watched_by: ['Carl'], hand_off: 'shop.example.com wants you to sign in' })
    api.listTasks.mockResolvedValue({ tasks: [goal, shop], can_see_household: false })
    renderPage()
    expect(await screen.findByText('Carl watching')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Watch: Find a kettle' }))
    expect(await screen.findByText('live: Find a kettle / shop.example.com wants you to sign in')).toBeInTheDocument()
  })

  it('groups jobs into Now, Scheduled and Done, with no household switch for a member', async () => {
    const finished = task({ id: 'sch_2', kind: 'schedule', title: 'Compare phone plans', status: 'done', detail: 'Done', can_stop: false })
    api.listTasks.mockResolvedValue({ tasks: [plan, kettle, coffee, old, finished], can_see_household: false })
    renderPage()
    const now = await screen.findByRole('region', { name: 'Now' })
    expect(within(now).getByText('Kettle price')).toBeInTheDocument()
    expect(within(screen.getByRole('region', { name: 'Scheduled' })).getByText('Look up coffee bean deals')).toBeInTheDocument()
    const done = screen.getByRole('region', { name: 'Done this week' })
    expect(within(done).getByText('Compare phone plans')).toBeInTheDocument()
    expect(within(done).queryByRole('button', { name: /Stop/ })).not.toBeInTheDocument()
    // Errands and plans are the Errands page's.
    expect(screen.queryByText('Book a table')).not.toBeInTheDocument()
    expect(screen.getAllByText('Compare phone plans')).toHaveLength(1)
    expect(screen.queryByRole('tab')).not.toBeInTheDocument()
    expect(api.listTasks).toHaveBeenCalledWith('h1', 'mine')
  })

  it("Edit opens Chat with the task's message", async () => {
    api.listTasks.mockResolvedValue({ tasks: [coffee], can_see_household: false })
    renderPage()
    fireEvent.click(await screen.findByRole('button', { name: 'Edit: Look up coffee bean deals' }))
    expect((await screen.findByText(/^draft:/)).textContent).toBe(`draft: ${coffee.edit_prompt}`)
  })

  it('Stop asks first, Keep it leaves it, and confirming stops it with the server message', async () => {
    api.listTasks.mockResolvedValue({ tasks: [kettle], can_see_household: false })
    api.stopTask.mockResolvedValue({ message: 'Stopped watching.' })
    renderPage()
    fireEvent.click(await screen.findByRole('button', { name: 'Stop: Kettle price' }))
    let dialog = screen.getByRole('dialog')
    expect(dialog).toHaveTextContent('Stop this watch?')
    fireEvent.click(within(dialog).getByRole('button', { name: 'Keep it' }))
    expect(api.stopTask).not.toHaveBeenCalled()

    fireEvent.click(screen.getByRole('button', { name: 'Stop: Kettle price' }))
    dialog = screen.getByRole('dialog')
    api.listTasks.mockResolvedValue({ tasks: [], can_see_household: false })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Stop watching' }))
    expect(await screen.findByText('Nothing on the go')).toBeInTheDocument()
    expect(api.stopTask).toHaveBeenCalledWith('h1', 'watch', 'wt_1')
  })

  it("a standing task's Stop says its approval goes too", async () => {
    const news = task({ id: 'sch_9', kind: 'schedule', title: 'AI news', standing: true, detail: 'Every day at 7:00 AM · Runs on its own' })
    api.listTasks.mockResolvedValue({ tasks: [news], can_see_household: false })
    renderPage()
    fireEvent.click(await screen.findByRole('button', { name: 'Stop: AI news' }))
    expect(screen.getByRole('dialog')).toHaveTextContent('what you approved for it is forgotten')
  })

  it('a goal is a row with its own Stop confirm', async () => {
    const minivan = task({
      id: 'gl_1',
      kind: 'goal',
      title: 'Used minivan',
      detail: "Working on it. What's your budget?",
      edit_prompt: 'Change my goal "Used minivan" (id gl_1): ',
    })
    api.listTasks.mockResolvedValue({ tasks: [minivan], can_see_household: false })
    api.stopTask.mockResolvedValue({ message: "Stopped. Jarvis won't work on it any more." })
    renderPage()
    expect(await screen.findByText("Working on it. What's your budget?")).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Stop: Used minivan' }))
    const dialog = screen.getByRole('dialog')
    expect(dialog).toHaveTextContent('Stop this goal?')
    fireEvent.click(within(dialog).getByRole('button', { name: 'Stop goal' }))
    await vi.waitFor(() => expect(api.stopTask).toHaveBeenCalledWith('h1', 'goal', 'gl_1'))
  })

  it("lists a goal's errands, plans and watches under it, and its timeline behind a toggle", async () => {
    const minivan = task({
      id: 'gl_1',
      kind: 'goal',
      title: 'Used minivan',
      detail: 'Working on it. Two minivans under budget.',
      timeline: [
        { at: '2026-12-12T15:00:00Z', kind: 'update', text: 'Two minivans under budget.' },
        { at: '2026-12-11T15:00:00Z', kind: 'member', text: 'about 25 thousand' },
      ],
    })
    const search = task({ id: 'p2', kind: 'plan', title: 'Search minivan listings', status: 'waiting', detail: 'A plan waiting for you to approve', goal_id: 'gl_1' })
    const fares = task({ id: 'wt_2', kind: 'watch', title: 'Sienna price', detail: 'Watching', goal_id: 'gl_1' })
    const orphan = task({ id: 'wt_3', kind: 'watch', title: 'Old goal watch', detail: 'Watching', goal_id: 'gl_gone' })
    api.listTasks.mockResolvedValue({ tasks: [search, minivan, fares, orphan, kettle], can_see_household: false })
    renderPage()
    const under = await screen.findByRole('list', { name: 'Started for Used minivan' })
    expect(within(under).getByText('Search minivan listings')).toBeInTheDocument()
    expect(within(under).getByText('Sienna price')).toBeInTheDocument()
    expect(within(under).getByRole('button', { name: 'Stop: Sienna price' })).toBeInTheDocument()
    // Each is listed once, under its goal; a child whose goal isn't listed stays a row of its own.
    expect(screen.getAllByText('Search minivan listings')).toHaveLength(1)
    expect(within(under).queryByText('Old goal watch')).not.toBeInTheDocument()
    expect(screen.getByText('Old goal watch')).toBeInTheDocument()
    // The plan waiting on the member flags its goal too.
    expect(screen.getAllByText('Needs you')).toHaveLength(2)

    const toggle = screen.getByRole('button', { name: 'Show timeline' })
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
    expect(screen.queryByRole('list', { name: 'Timeline of Used minivan' })).not.toBeInTheDocument()
    fireEvent.click(toggle)
    const tl = screen.getByRole('list', { name: 'Timeline of Used minivan' })
    expect(screen.getByRole('button', { name: 'Hide timeline' })).toHaveAttribute('aria-expanded', 'true')
    const lines = within(tl).getAllByRole('listitem')
    expect(lines[0]).toHaveTextContent('Jarvis told you')
    expect(lines[0]).toHaveTextContent('Two minivans under budget.')
    expect(lines[1]).toHaveTextContent('You said')
  })

  it("an admin switches to the household's tasks, each named with its owner", async () => {
    api.listTasks.mockImplementation(async (_hh: string, scope: string) =>
      scope === 'household'
        ? { tasks: [{ ...kettle, owner: 'Sam' }], can_see_household: true }
        : { tasks: [], can_see_household: true },
    )
    renderPage()
    expect(await screen.findByText('Nothing on the go')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('tab', { name: 'Household' }))
    expect(await screen.findByText('Watching, checks hourly · for Sam')).toBeInTheDocument()
    expect(api.listTasks).toHaveBeenCalledWith('h1', 'household')
  })
})
