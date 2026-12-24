import { beforeEach, describe, expect, it, vi } from 'vitest'
import { act, fireEvent, render, screen, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { AuthProvider } from '@/auth/AuthContext'
import type { InboxItem } from '@/api/inbox'
import InboxPage from './InboxPage'
import InboxItemPage from './InboxItemPage'
import { useUnreadCount } from '@/hooks/useInbox'

/** The sidebar's unread badge, as Sidebar.tsx reads it. */
function Badge() {
  const unread = useUnreadCount()
  return <output data-testid="badge">{unread.data ?? ''}</output>
}

const api = vi.hoisted(() => ({
  listInbox: vi.fn(),
  getInboxItem: vi.fn(),
  markRead: vi.fn(),
  deleteItem: vi.fn(),
  bulkRead: vi.fn(),
  bulkDelete: vi.fn(),
  sendNodeAction: vi.fn(),
  unreadCount: vi.fn(),
  fetchAttachment: vi.fn(),
}))
vi.mock('@/api/inbox', async (orig) => ({ ...(await orig<typeof import('@/api/inbox')>()), ...api }))
vi.mock('@/api/chat', async (orig) => ({ ...(await orig<typeof import('@/api/chat')>()), sendNodeAction: api.sendNodeAction }))
vi.mock('@/api/auth', async (orig) => ({ ...(await orig<typeof import('@/api/auth')>()), listHouseholds: vi.fn().mockResolvedValue([]) }))

const it1 = (over: Partial<InboxItem> = {}): InboxItem => ({
  id: 'r1',
  user_id: 7,
  household_id: 'h1',
  title: 'Best coffee beans',
  summary: 'A short summary',
  body: '## Findings\n\n- **Ethiopia** <script>alert(1)</script>',
  category: 'deep_research',
  source_service: 'cc',
  metadata: { sources: [{ title: 'Roast mag', url: 'https://roast.example/a' }], elapsed_seconds: 42, pages_scraped: 5, pages_attempted: 6 },
  is_read: false,
  created_at: '2026-10-13T10:00:00',
  ...over,
})

function LiveStub() {
  const s = useLocation().state as { handOff?: string } | null
  return <p>live view: {s?.handOff}</p>
}

function renderAt(path: string) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={qc}>
      <AuthProvider>
        <MemoryRouter initialEntries={[path]}>
          <Badge />
          <Routes>
            <Route path="/inbox" element={<InboxPage />} />
            <Route path="/inbox/:id" element={<InboxItemPage />} />
            <Route path="/tasks/errand/:id/live" element={<LiveStub />} />
          </Routes>
        </MemoryRouter>
      </AuthProvider>
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  localStorage.clear()
  vi.clearAllMocks()
  localStorage.setItem('jarvis-admin:access_token', 'a.e30.s')
  localStorage.setItem('jarvis-admin:refresh_token', 'r')
  localStorage.setItem('jarvis-admin:user', JSON.stringify({ id: 7, email: 'm@example.com', is_superuser: false }))
  api.markRead.mockResolvedValue(undefined)
  api.unreadCount.mockResolvedValue(0)
  api.bulkRead.mockResolvedValue(undefined)
  api.bulkDelete.mockResolvedValue(undefined)
})

describe('InboxPage (list)', () => {
  it('lists items with unread marks and links to each', async () => {
    api.listInbox.mockResolvedValue([it1(), it1({ id: 'r2', title: 'Old note', is_read: true, category: 'notice' })])
    renderAt('/inbox')
    expect(await screen.findByText('Best coffee beans')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /Best coffee beans/ })).toHaveAttribute('href', '/inbox/r1')
    expect(screen.getAllByLabelText('Unread')).toHaveLength(1)
    expect(screen.getByText('deep research')).toBeInTheDocument()
    expect(screen.getByText('Everything Jarvis told you, in one place.')).toBeInTheDocument()
  })

  it('selects items and marks them read or deletes them in bulk', async () => {
    api.listInbox.mockResolvedValue([it1(), it1({ id: 'r2', title: 'Second' })])
    renderAt('/inbox')
    await screen.findByText('Second')
    fireEvent.click(screen.getByRole('button', { name: /Select/ }))
    fireEvent.click(screen.getByLabelText('Select Second'))
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: /Mark read/ }))
    })
    expect(api.bulkRead).toHaveBeenCalledWith(['r2'])
    fireEvent.click(screen.getByRole('button', { name: /Select/ }))
    fireEvent.click(screen.getByRole('button', { name: 'All' }))
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: /Delete/ }))
    })
    expect(api.bulkDelete).toHaveBeenCalledWith(['r1', 'r2'])
  })

  it('has an empty state', async () => {
    api.listInbox.mockResolvedValue([])
    renderAt('/inbox')
    expect(await screen.findByText(/Nothing here yet/)).toBeInTheDocument()
  })

  it('marks an unread confirmation as waiting for an answer', async () => {
    const actions = [{ button_text: 'Send', button_action: 'send_click', button_type: 'primary' }]
    api.listInbox.mockResolvedValue([
      it1({ id: 'c1', title: 'Send it?', category: 'confirmation', metadata: { node_id: 'n1', command_name: 'email', actions } }),
      it1({ id: 'c2', title: 'Sent', category: 'confirmation', is_read: true, metadata: { node_id: 'n1', command_name: 'email', actions } }),
      it1(),
    ])
    renderAt('/inbox')
    await screen.findByText('Send it?')
    expect(within(screen.getByRole('link', { name: /Send it\?/ })).getByText('Needs your answer')).toBeInTheDocument()
    expect(screen.getAllByText('Needs your answer')).toHaveLength(1)
  })

  it('says what failed and loads again on Try again', async () => {
    api.listInbox.mockRejectedValueOnce(new Error('boom')).mockResolvedValue([it1()])
    renderAt('/inbox')
    expect(await screen.findByText("Couldn't load your inbox")).toBeInTheDocument()
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
    })
    expect(await screen.findByText('Best coffee beans')).toBeInTheDocument()
  })
})

describe('InboxItemPage (detail)', () => {
  it('renders the body as markdown without raw HTML, the sources, and marks it read', async () => {
    api.getInboxItem.mockResolvedValue(it1())
    renderAt('/inbox/r1')
    expect(await screen.findByRole('heading', { name: 'Findings' })).toBeInTheDocument()
    expect(screen.getByText('Ethiopia').tagName).toBe('STRONG')
    expect(document.querySelector('script')).toBeNull()
    const src = screen.getByRole('link', { name: /Roast mag/ })
    expect(src).toHaveAttribute('href', 'https://roast.example/a')
    expect(src).toHaveAttribute('rel', expect.stringContaining('noopener'))
    // How it was researched and its kind are under Advanced, closed.
    const research = screen.getByText('42s · 5/6 pages read')
    expect(research.closest('details')).not.toHaveAttribute('open')
    expect(screen.getByText('deep_research').closest('details')).toBe(research.closest('details'))
    expect(api.markRead).toHaveBeenCalledWith('r1')
  })

  it('refreshes the unread badge when opening the item read it on the server', async () => {
    // GET /inbox/{id} marks the item read itself (legacy parity), so it arrives already read.
    api.unreadCount.mockResolvedValueOnce(2).mockResolvedValue(1)
    api.getInboxItem.mockResolvedValue(it1({ is_read: true }))
    renderAt('/inbox/r1')
    expect(await screen.findByRole('heading', { name: 'Best coffee beans' })).toBeInTheDocument()
    await vi.waitFor(() => expect(screen.getByTestId('badge')).toHaveTextContent('1'))
  })

  it('shows image attachments and plays video ones, fetched with the session', async () => {
    const urls: string[] = []
    URL.createObjectURL = vi.fn(() => {
      urls.push(`blob:att-${urls.length + 1}`)
      return urls[urls.length - 1]
    })
    URL.revokeObjectURL = vi.fn()
    api.getInboxItem.mockResolvedValue(
      it1({
        is_read: true,
        attachments: [
          { id: 'a1', mime: 'image/png', size: 10, width: 640, height: 480, duration_ms: null },
          { id: 'a2', mime: 'video/mp4', size: 20, width: null, height: null, duration_ms: null },
          { id: 'a3', mime: 'image/webp', size: 30, width: null, height: null, duration_ms: null },
        ],
      }),
    )
    api.fetchAttachment.mockImplementation((_item: string, id: string) =>
      id === 'a3' ? Promise.reject(new Error('404')) : Promise.resolve(new Blob([id])),
    )
    renderAt('/inbox/r1')
    const img = await screen.findByRole('img', { name: 'Attachment 1' })
    expect(img).toHaveAttribute('src', expect.stringMatching(/^blob:/))
    expect(img).toHaveAttribute('width', '640')
    const video = screen.getByLabelText('Attachment 2')
    expect(video.tagName).toBe('VIDEO')
    expect(video).toHaveAttribute('controls')
    expect(video).toHaveAttribute('src', expect.stringMatching(/^blob:/))
    expect(await screen.findByText('Could not load attachment 3.')).toBeInTheDocument()
    expect(api.fetchAttachment).toHaveBeenCalledWith('r1', 'a1')
    expect(api.fetchAttachment).toHaveBeenCalledWith('r1', 'a2')
  })

  it('offers a file attachment to save under its name, loading it only when asked', async () => {
    URL.createObjectURL = vi.fn(() => 'blob:file')
    URL.revokeObjectURL = vi.fn()
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    api.getInboxItem.mockResolvedValue(
      it1({
        is_read: true,
        attachments: [
          { id: 'f1', mime: 'application/pdf', size: 2048, width: null, height: null, duration_ms: null, name: 'October statement.pdf' },
          {
            id: 'f2',
            mime: 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet',
            size: 100,
            width: null,
            height: null,
            duration_ms: null,
          },
        ],
      }),
    )
    api.fetchAttachment.mockResolvedValue(new Blob(['%PDF']))
    renderAt('/inbox/r1')
    expect(await screen.findByText('October statement.pdf')).toBeInTheDocument()
    expect(screen.getByText('PDF · 2.0 KB')).toBeInTheDocument()
    expect(screen.getByText('Attachment 2.xlsx')).toBeInTheDocument()
    expect(api.fetchAttachment).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: 'Download October statement.pdf' }))
    await vi.waitFor(() => expect(click).toHaveBeenCalled())
    expect(api.fetchAttachment).toHaveBeenCalledWith('r1', 'f1')
    expect((click.mock.contexts[0] as HTMLAnchorElement).download).toBe('October statement.pdf')
    click.mockRestore()
  })

  it('opens the live view of an errand paused in Jarvis’s own browser', async () => {
    api.getInboxItem.mockResolvedValue(
      it1({ is_read: true, metadata: { live_view: true, workflow_id: 'wf_1', hand_off: 'shop.example wants you to sign in' } }),
    )
    renderAt('/inbox/r1')
    fireEvent.click(await screen.findByRole('button', { name: 'Watch' }))
    expect(await screen.findByText('live view: shop.example wants you to sign in')).toBeInTheDocument()
  })

  it('offers no live view for other items', async () => {
    api.getInboxItem.mockResolvedValue(it1({ is_read: true, metadata: { workflow_id: 'wf_1' } }))
    renderAt('/inbox/r1')
    await screen.findByRole('heading', { name: 'Findings' })
    expect(screen.queryByRole('button', { name: 'Watch' })).toBeNull()
  })

  it('has no attachments section for an item without any', async () => {
    api.getInboxItem.mockResolvedValue(it1({ is_read: true }))
    renderAt('/inbox/r1')
    await screen.findByRole('heading', { name: 'Findings' })
    expect(screen.queryByRole('region', { name: 'Attachments' })).toBeNull()
    expect(api.fetchAttachment).not.toHaveBeenCalled()
  })

  it("runs a confirmation's button on its node", async () => {
    api.getInboxItem.mockResolvedValue(
      it1({
        category: 'confirmation',
        is_read: true,
        metadata: { node_id: 'n1', command_name: 'send_email', draft: 'hi', actions: [{ button_text: 'Send', button_action: 'send', button_type: 'primary' }] },
      }),
    )
    api.sendNodeAction.mockResolvedValue({ status: 'completed', success: true })
    renderAt('/inbox/r1')
    const box = await screen.findByRole('button', { name: 'Send' })
    await act(async () => {
      fireEvent.click(box)
    })
    expect(api.sendNodeAction).toHaveBeenCalledWith('n1', { command_name: 'send_email', action_name: 'send', context: { draft: 'hi' } })
    expect(within(document.body).getByText('Done!')).toBeInTheDocument()
    expect(api.markRead).not.toHaveBeenCalled()
  })

  it('shows a fired watch and what an autorun did, with why it was allowed', async () => {
    api.getInboxItem.mockResolvedValueOnce(
      it1({
        id: 'w1',
        title: 'Price dropped',
        body: '',
        summary: '',
        category: 'watch',
        is_read: true,
        metadata: { card_type: 'watch_alert', looking_for: 'Under $400', value: '$379', previous: '$429', source_url: 'https://shop.example/ps5', source_label: 'Northwind Games', state: 'active' },
      }),
    )
    renderAt('/inbox/w1')
    const watch = await screen.findByTestId('watch-card')
    expect(within(watch).getByText('$429 → $379')).toBeInTheDocument()
    expect(within(watch).getByRole('link', { name: /Open Northwind Games/ })).toHaveAttribute('href', 'https://shop.example/ps5')
  })

  it('shows an autorun card: state, steps and rules', async () => {
    api.getInboxItem.mockResolvedValueOnce(
      it1({
        id: 'a1',
        title: 'Ran on its own',
        category: 'autonomy_ran',
        is_read: true,
        metadata: {
          card_type: 'autonomy_ran',
          state: 'done',
          source: { kind: 'automation', label: 'Morning lights' },
          steps: [{ label: 'Turn on the kitchen lights', command: 'control_device', status: 'ok', result: 'On' }],
          rules: [{ tool: 'control_device', effect: 'allow', scope: 'household', note: 'lights are fine', reason: '', rule_id: 3 }],
        },
      }),
    )
    renderAt('/inbox/a1')
    const card = await screen.findByTestId('ran-card')
    expect(within(card).getByText('Done')).toBeInTheDocument()
    expect(within(card).getByText('From: Automation · Morning lights')).toBeInTheDocument()
    expect(within(card).getByText('Turn on the kitchen lights')).toBeInTheDocument()
    expect(within(card).getByText('Household rule')).toBeInTheDocument()
  })
})
