import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import TasksPage from './TasksPage'
import type { Task } from '@/api/tasks'

const api = vi.hoisted(() => ({ listTasks: vi.fn(), stopTask: vi.fn() }))
vi.mock('@/api/tasks', () => api)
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

function renderPage() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={['/tasks']}>
        <Routes>
          <Route path="/tasks" element={<TasksPage />} />
          <Route path="/chat" element={<ChatDraft />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

describe('TasksPage', () => {
  beforeEach(() => vi.clearAllMocks())

  it('groups tasks into Now, Scheduled and Done, with no household switch for a member', async () => {
    api.listTasks.mockResolvedValue({ tasks: [plan, kettle, coffee, old], can_see_household: false })
    renderPage()
    const now = await screen.findByRole('region', { name: 'Now' })
    expect(within(now).getByText('Book a table')).toBeInTheDocument()
    expect(within(now).getByText('Needs you')).toBeInTheDocument()
    expect(within(now).getByText('Kettle price')).toBeInTheDocument()
    expect(within(screen.getByRole('region', { name: 'Scheduled' })).getByText('Look up coffee bean deals')).toBeInTheDocument()
    const done = screen.getByRole('region', { name: 'Done this week' })
    expect(within(done).getByText('Compare phone plans')).toBeInTheDocument()
    expect(within(done).queryByRole('button', { name: /Stop/ })).not.toBeInTheDocument()
    // A plan is revised on its card, not here: no Edit.
    expect(screen.queryByRole('button', { name: 'Edit: Book a table' })).not.toBeInTheDocument()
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
