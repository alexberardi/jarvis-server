import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import { AuthProvider } from '@/auth/AuthContext'
import type { ChatEvent, ChatTurnRequest } from '@/api/chat'
import SayHiStep from './SayHiStep'

const api = vi.hoisted(() => ({
  listChatNodes: vi.fn(),
  getPrimaryNodeId: vi.fn(),
  getThisDevice: vi.fn(),
  getChatCapabilities: vi.fn(),
  getNodeTools: vi.fn(),
  warmupChat: vi.fn(),
  streamChat: vi.fn(),
}))
vi.mock('@/api/chat', async (orig) => ({ ...(await orig<typeof import('@/api/chat')>()), ...api }))
vi.mock('@/api/auth', async (orig) => ({
  ...(await orig<typeof import('@/api/auth')>()),
  listHouseholds: vi.fn().mockResolvedValue([]),
  createSigninCode: vi.fn().mockResolvedValue({
    code: 'c',
    expires_at: new Date(Date.now() + 300_000).toISOString(),
    url: 'jarvis://signin?code=c',
    qr_svg: '<svg xmlns="http://www.w3.org/2000/svg"></svg>',
  }),
}))
vi.mock('@/api/settings', () => ({ getAllSettings: vi.fn().mockResolvedValue({ services: [] }), updateSetting: vi.fn() }))
vi.mock('@/api/llm', async (orig) => ({
  ...(await orig<typeof import('@/api/llm')>()),
  getLabels: vi.fn().mockResolvedValue({ labels: [] }),
}))

function jwt(household: string): string {
  const b64 = (o: object) => btoa(JSON.stringify(o)).replace(/=+$/, '')
  return `${b64({ alg: 'none' })}.${b64({ sub: '7', household_id: household })}.sig`
}

function renderStep() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={qc}>
      <AuthProvider>
        <MemoryRouter>
          <SayHiStep onFinish={() => {}} onBack={() => {}} />
        </MemoryRouter>
      </AuthProvider>
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  vi.clearAllMocks()
  localStorage.setItem('jarvis-admin:access_token', jwt('h1'))
  localStorage.setItem('jarvis-admin:refresh_token', 'r')
  localStorage.setItem('jarvis-admin:user', JSON.stringify({ id: 7, email: 'm@example.com', username: 'emm', display_name: 'Emma', is_superuser: false }))
  api.listChatNodes.mockResolvedValue([
    { node_id: 'office', room: 'office', household_id: 'h1', online: true, last_seen: null, last_seen_version: null, is_busy: false },
  ])
  api.getPrimaryNodeId.mockResolvedValue('office')
  api.getThisDevice.mockResolvedValue({ node_id: null, reason: 'no_match' })
  api.getChatCapabilities.mockResolvedValue({ images: false, max_images: 4, max_image_bytes: 2 << 20 })
  api.getNodeTools.mockResolvedValue({ client_tools: [], available_commands: [] })
  api.warmupChat.mockResolvedValue({ conversation_id: 'warm-1' })
})

describe('SayHiStep', () => {
  it('asks Jarvis through the household device and shows the reply; Send waits for text and for the answer', async () => {
    let answer: () => void = () => {}
    api.streamChat.mockImplementation(
      (_req: ChatTurnRequest, onEvent: (e: ChatEvent) => void) =>
        new Promise<void>((resolve) => {
          answer = () => {
            onEvent({ type: 'done', full_text: 'Sunny and 18 degrees.', conversation_id: 'c-1' })
            resolve()
          }
        }),
    )
    renderStep()
    const box = await screen.findByLabelText('Say something to Jarvis')
    const sendBtn = screen.getByRole('button', { name: 'Send' })
    await waitFor(() => expect(api.warmupChat).toHaveBeenCalled())
    expect(sendBtn).toBeDisabled() // no text yet

    fireEvent.change(box, { target: { value: "  What's the weather?  " } })
    expect(sendBtn).not.toBeDisabled()
    fireEvent.click(sendBtn)

    await waitFor(() => expect(api.streamChat).toHaveBeenCalledTimes(1))
    expect(api.streamChat.mock.calls[0][0]).toMatchObject({ message: "What's the weather?", node_id: 'office', household_id: 'h1' })
    expect(screen.getByText("What's the weather?")).toBeInTheDocument()
    expect(box).toHaveValue('')

    // Busy: a new question can be typed but not sent until Jarvis answers.
    fireEvent.change(box, { target: { value: 'And tomorrow?' } })
    expect(sendBtn).toBeDisabled()
    fireEvent.submit(box.closest('form')!)
    expect(api.streamChat).toHaveBeenCalledTimes(1)

    answer()
    expect(await screen.findByText('Sunny and 18 degrees.')).toBeInTheDocument()
    await waitFor(() => expect(sendBtn).not.toBeDisabled())
  })

  it("shows the phone's sign-in QR in place of the placeholder", async () => {
    renderStep()
    const qr = await screen.findByRole('img', { name: 'Sign-in code for the Jarvis app' })
    expect(qr.getAttribute('src')).toContain('data:image/svg+xml')
    expect(screen.getByText(/Scan this with your phone's camera/)).toBeInTheDocument()
    expect(screen.queryByText(/Soon you'll scan/)).not.toBeInTheDocument()
  })
})
