import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom'
import SkillsPage from './SkillsPage'

const api = vi.hoisted(() => ({
  listSkills: vi.fn(),
  updateSkill: vi.fn(),
  deleteSkill: vi.fn(),
  reviseSkill: vi.fn(),
  trySkill: vi.fn(),
}))
vi.mock('@/api/skills', async (orig) => ({ ...(await orig<typeof import('@/api/skills')>()), ...api }))
vi.mock('@/hooks/useAuth', () => ({ useAuth: () => ({ activeHouseholdId: 'h1', households: [{ id: 'h1', name: 'Home', role: 'member' }] }) }))

const skill = (over: Record<string, unknown>) => ({
  id: 'sk_1',
  name: 'Weekly groceries',
  aliases: [],
  when_to_use: 'Ordering the weekly groceries',
  examples: ['do the groceries', 'order the weekly shop'],
  instructions: '1. Read my shopping list.\n2. Order it from FreshCo.',
  missing: [],
  visibility: 'private',
  may_send: false,
  saved: true,
  owner_user_id: 7,
  mine: true,
  can_edit: true,
  created_at: '2026-12-23T10:00:00Z',
  updated_at: '2026-12-23T10:00:00Z',
  ...over,
})

function ChatDraft() {
  return <p>draft: {(useLocation().state as { draft?: string } | null)?.draft}</p>
}

function renderPage() {
  render(
    <MemoryRouter initialEntries={['/skills']}>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <Routes>
          <Route path="/skills" element={<SkillsPage />} />
          <Route path="/chat" element={<ChatDraft />} />
        </Routes>
      </QueryClientProvider>
    </MemoryRouter>,
  )
}

describe('SkillsPage', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    api.listSkills.mockResolvedValue({
      skills: [skill({}), skill({ id: 'sk_2', name: 'Bin night', mine: false, can_edit: false, visibility: 'household', owner_name: 'Jordan' })],
      drafts: [skill({ id: 'sk_3', name: 'Inbox zero', saved: false })],
    })
    api.updateSkill.mockResolvedValue(skill({}))
    api.trySkill.mockResolvedValue({ request: 'do the groceries', message: 'Trying “Weekly groceries”.' })
  })

  it("is what you've taught Jarvis; the box drafts a skill in chat", async () => {
    renderPage()
    expect(screen.getByRole('heading', { level: 1, name: 'Things you’ve taught Jarvis' })).toBeInTheDocument()
    fireEvent.change(screen.getByLabelText('Teach Jarvis something'), { target: { value: 'sort my grocery list by aisle' } })
    fireEvent.click(screen.getByRole('button', { name: 'Teach' }))
    expect((await screen.findByText(/^draft:/)).textContent).toBe('draft: Make a skill: sort my grocery list by aisle')
  })

  it('lists my skills, shared ones and drafts; shares, tries and saves', async () => {
    renderPage()
    const mine = await screen.findByRole('article', { name: 'Weekly groceries' })
    expect(within(mine).getByText('Yours')).toBeInTheDocument()
    // Instructions, phrases, sharing and "may send" are under the skill's closed Advanced fold.
    const fold = within(mine).getByText('Instructions text, trigger phrases, sharing, what it may send', { exact: false }).closest('details')!
    expect(fold).not.toHaveAttribute('open')
    fireEvent.click(within(fold).getByText('Advanced'))
    expect(fold).toHaveAttribute('open')
    expect(within(mine).getByText('“do the groceries”')).toBeInTheDocument()
    fireEvent.click(within(mine).getByRole('switch', { name: /Share with the family/ }))
    await vi.waitFor(() => expect(api.updateSkill).toHaveBeenCalledWith('h1', 'sk_1', { visibility: 'household' }))
    const send = within(mine).getByRole('switch', { name: /May send to others/ })
    await vi.waitFor(() => expect(send).toBeEnabled())
    fireEvent.click(send)
    await vi.waitFor(() => expect(api.updateSkill).toHaveBeenCalledWith('h1', 'sk_1', { may_send: true }))
    fireEvent.click(within(mine).getByRole('button', { name: 'Try it' }))
    await vi.waitFor(() => expect(api.trySkill).toHaveBeenCalledWith('h1', 'sk_1'))

    const shared = screen.getByRole('article', { name: 'Bin night' })
    expect(within(shared).getByText('Shared with the family by Jordan')).toBeInTheDocument()
    expect(within(shared).queryByRole('button', { name: /Edit/ })).not.toBeInTheDocument()
    expect(within(shared).queryByRole('switch', { hidden: true })).not.toBeInTheDocument()

    const draft = screen.getByRole('article', { name: 'Inbox zero' })
    expect(within(draft).getByText('Draft')).toBeInTheDocument()
    fireEvent.click(within(draft).getByRole('button', { name: 'Save' }))
    await vi.waitFor(() => expect(api.updateSkill).toHaveBeenCalledWith('h1', 'sk_3', { saved: true }))
  })

  it('edits by describing the change, then saves', async () => {
    api.reviseSkill.mockResolvedValue(skill({ instructions: '1. Read my list.\n2. Order it.\n3. Text me.' }))
    renderPage()
    const mine = await screen.findByRole('article', { name: 'Weekly groceries' })
    fireEvent.click(within(mine).getByRole('button', { name: 'Edit Weekly groceries' }))
    const dialog = await screen.findByRole('dialog')
    fireEvent.change(within(dialog).getByLabelText('Describe the change'), { target: { value: 'text me when done' } })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Rewrite' }))
    await vi.waitFor(() => expect(within(dialog).getByLabelText('Instructions')).toHaveValue('1. Read my list.\n2. Order it.\n3. Text me.'))
    fireEvent.click(within(dialog).getByRole('button', { name: 'Save changes' }))
    await vi.waitFor(() =>
      expect(api.updateSkill).toHaveBeenCalledWith('h1', 'sk_1', {
        name: 'Weekly groceries',
        when_to_use: 'Ordering the weekly groceries',
        examples: ['do the groceries', 'order the weekly shop'],
        instructions: '1. Read my list.\n2. Order it.\n3. Text me.',
      }),
    )
  })

  it("can't save or try a draft that needs a missing tool, and links to Connectors", async () => {
    api.listSkills.mockResolvedValue({
      skills: [],
      drafts: [skill({ saved: false, missing: [{ what: 'an email connector', why: 'step 2 sends the email' }] })],
    })
    renderPage()
    const draft = await screen.findByRole('article', { name: 'Weekly groceries' })
    expect(within(draft).getByRole('button', { name: 'Save' })).toBeDisabled()
    expect(within(draft).getByRole('button', { name: 'Try it' })).toBeDisabled()
    expect(within(draft).getByRole('link', { name: /Connectors page/ })).toHaveAttribute('href', '/connectors')
  })

  it('says how to make one when there are none', async () => {
    api.listSkills.mockResolvedValue({ skills: [], drafts: [] })
    renderPage()
    expect(await screen.findByText('No skills yet')).toBeInTheDocument()
  })
})
