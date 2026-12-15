import { beforeEach, expect, it, vi } from 'vitest'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import LiveViewPage from './LiveViewPage'
import type { LiveEvent } from '@/api/live'

const api = vi.hoisted(() => ({ streamLive: vi.fn(), liveControl: vi.fn() }))
vi.mock('@/api/live', () => api)
const me = vi.hoisted(() => ({ id: 7 }))
vi.mock('@/hooks/useAuth', () => ({ useAuth: () => ({ activeHouseholdId: 'h1', state: { user: { id: me.id } } }) }))
const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }))
vi.mock('sonner', () => ({ toast }))

let emit: (e: LiveEvent) => void = () => {}
let finish: () => void = () => {}

function renderPage(handOff?: string) {
  render(
    <MemoryRouter initialEntries={[{ pathname: '/tasks/errand/wf_1/live', state: { title: 'Find a kettle', handOff } }]}>
      <Routes>
        <Route path="/tasks/errand/:id/live" element={<LiveViewPage />} />
      </Routes>
    </MemoryRouter>,
  )
}

const sam = { user_id: 7, name: 'Sam', admin: false }
const carl = { user_id: 9, name: 'Carl', admin: true }

beforeEach(() => {
  vi.clearAllMocks()
  me.id = 7
  api.liveControl.mockResolvedValue({})
  api.streamLive.mockImplementation((_hh: string, _id: string, onEvent: (e: LiveEvent) => void) => {
    emit = onEvent
    return new Promise<void>((resolve) => (finish = resolve))
  })
})

it('shows the page, which admin is watching, and lets the member take over and type', async () => {
  renderPage()
  expect(screen.getByText('Find a kettle')).toBeInTheDocument()
  expect(api.streamLive).toHaveBeenCalledWith('h1', 'wf_1', expect.any(Function), expect.any(AbortSignal))
  act(() => {
    emit({ kind: 'frame', jpeg: 'AAAA', width: 800, height: 600 })
    emit({ kind: 'state', watchers: [sam, carl], held_by: null })
  })
  expect(screen.getByText('Carl is watching')).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Take over' }))
  await waitFor(() => expect(api.liveControl).toHaveBeenCalledWith('h1', 'wf_1', { op: 'take_over' }))
  act(() => emit({ kind: 'state', watchers: [sam, carl], held_by: sam }))
  const page = screen.getByRole('img', { name: 'The page, under your control: click and type here' })
  fireEvent.keyDown(page, { key: 'a' })
  fireEvent.keyDown(page, { key: 'Enter' })
  fireEvent.keyDown(page, { key: 'c', ctrlKey: true })
  expect(api.liveControl).toHaveBeenCalledWith('h1', 'wf_1', { op: 'text', text: 'a' })
  expect(api.liveControl).toHaveBeenCalledWith('h1', 'wf_1', { op: 'key', key: 'Enter' })
  expect(api.liveControl).toHaveBeenCalledTimes(3)
  api.liveControl.mockResolvedValue({ resumed: true })
  fireEvent.click(screen.getByRole('button', { name: 'Hand back' }))
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith('Handed back. Jarvis carries on.'))
})

it("tells an admin the member can see them, and waits while someone else has it", async () => {
  me.id = 9
  renderPage()
  act(() => {
    emit({ kind: 'frame', jpeg: 'AAAA', width: 800, height: 600 })
    emit({ kind: 'state', watchers: [sam, carl], held_by: sam })
  })
  expect(screen.getByText('The errand’s owner can see you’re watching')).toBeInTheDocument()
  expect(screen.getByText('Sam has taken it over. Jarvis waits until they hand it back.')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Take over' })).toBeDisabled()
  fireEvent.keyDown(screen.getByRole('img'), { key: 'a' })
  expect(api.liveControl).not.toHaveBeenCalled()
})

it('says when the errand closed its page', async () => {
  renderPage()
  act(() => emit({ kind: 'end' }))
  expect(screen.getByText('The errand closed its page')).toBeInTheDocument()
  finish()
})

it('says what the errand waits for, until it is handed back', async () => {
  renderPage('shop.example.com wants you to sign in')
  act(() => {
    emit({ kind: 'frame', jpeg: 'AAAA', width: 800, height: 600 })
    emit({ kind: 'state', watchers: [sam], held_by: null })
  })
  const waiting = 'Paused: shop.example.com wants you to sign in. Take over, do it in the page, then hand it back and Jarvis carries on.'
  expect(screen.getByText(waiting)).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Take over' }))
  act(() => emit({ kind: 'state', watchers: [sam], held_by: sam }))
  api.liveControl.mockResolvedValue({ resumed: true })
  fireEvent.click(await screen.findByRole('button', { name: 'Hand back' }))
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith('Handed back. Jarvis carries on.'))
  act(() => emit({ kind: 'state', watchers: [sam], held_by: null }))
  expect(screen.queryByText(waiting)).not.toBeInTheDocument()
  expect(screen.getByText('Jarvis is working. Take over to use the page yourself: Jarvis pauses at its next step.')).toBeInTheDocument()
})
