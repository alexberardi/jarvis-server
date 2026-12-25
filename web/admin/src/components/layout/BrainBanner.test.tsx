import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import * as authApi from '@/api/auth'
import type { BrainProblem, SetupJob, SetupState } from '@/api/auth'
import * as llm from '@/api/llm'
import BrainBanner from './BrainBanner'

vi.mock('@/api/auth', async (orig) => ({ ...(await orig<typeof import('@/api/auth')>()), getSetupState: vi.fn() }))
vi.mock('@/api/llm', async (orig) => ({
  ...(await orig<typeof import('@/api/llm')>()),
  getCatalog: vi.fn(),
  getLabels: vi.fn(),
  putLabels: vi.fn(),
  startInstall: vi.fn(),
}))

const auth = vi.mocked(authApi)
const api = vi.mocked(llm)

function state(brain_problem?: BrainProblem, extra: Partial<SetupState> = {}): SetupState {
  return { needs_superuser: false, setup_token_required: false, version: 'v1', superuser: true, brain_problem, ...extra }
}

const credit: BrainProblem = { kind: 'credit', provider: 'Claude', company: 'Anthropic', billing_url: 'https://b', reason: 'Claude ran out.', since: '' }
const fit = { verdict: 'fits', needed_mb: 1, context: 0, kv_estimated: false }
function catalog(installed: boolean) {
  const e = { id: 'qwen3-4b', display: 'Qwen3 4B', kind: 'llm', file: 'q', size: 1, sha256: '', fit, installed }
  return { models: [e], recommended: { live: 'qwen3-4b' } } as unknown as llm.CatalogResponse
}
function labels(liveEngine: string, switch_back?: string): llm.LabelsResponse {
  const cfg = (c: Partial<llm.LabelConfig>) => c as llm.LabelConfig
  return {
    labels: [
      { label: 'live', state: 'remote', config: cfg({ engine: liveEngine, remote_url: 'https://api.anthropic.com', model: 'qwen3-4b' }) },
      { label: 'background', state: 'remote', config: cfg({ engine: 'remote', remote_url: 'https://api.anthropic.com' }) },
    ],
    voice: [], engines: [], proposal: {}, recommend: {}, warnings: null, switch_back,
  }
}

function renderBanner() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={qc}>
      <MemoryRouter>
        <BrainBanner />
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

beforeEach(() => vi.clearAllMocks())

describe('brain-down banner (N7)', () => {
  it('says why in plain words and offers credit and a different brain', async () => {
    auth.getSetupState.mockResolvedValue(
      state({
        kind: 'credit',
        provider: 'Claude',
        company: 'Anthropic',
        billing_url: 'https://platform.claude.com/settings/billing',
        reason: 'Claude says your key has run out of credit, or is refusing requests for now.',
        since: '2026-12-24T09:12:00Z',
      }),
    )
    renderBanner()
    expect(await screen.findByRole('alert')).toHaveTextContent("Jarvis can't think right now")
    expect(screen.getByText(/Claude says your key has run out of credit/)).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Add credit at Anthropic' })).toHaveAttribute(
      'href',
      'https://platform.claude.com/settings/billing',
    )
    expect(screen.getByRole('link', { name: 'Use a different brain' })).toHaveAttribute('href', '/admin/brain')
  })

  it('offers no credit link for a revoked key', async () => {
    auth.getSetupState.mockResolvedValue(
      state({ kind: 'key', provider: 'Claude', company: 'Anthropic', billing_url: 'https://b', reason: "Claude stopped accepting Jarvis's key.", since: '' }),
    )
    renderBanner()
    expect(await screen.findByRole('link', { name: 'Use a different brain' })).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: /Add credit/ })).not.toBeInTheDocument()
  })

  it('shows nothing while the brain answers', async () => {
    auth.getSetupState.mockResolvedValue(state())
    renderBanner()
    await waitFor(() => expect(auth.getSetupState).toHaveBeenCalled())
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('switches live to the downloaded local model for now, remembering background', async () => {
    auth.getSetupState.mockResolvedValue(state(credit))
    api.getCatalog.mockResolvedValue(catalog(true))
    api.getLabels.mockResolvedValue(labels('remote'))
    api.putLabels.mockResolvedValue(labels('local', 'remote'))
    renderBanner()
    expect(await screen.findByText(/can still turn on lights, set timers and play music/)).toBeInTheDocument()
    const btn = await screen.findByRole('button', { name: 'Switch to this computer for now' })
    await waitFor(() => expect(btn).toBeEnabled())
    fireEvent.click(btn)
    await waitFor(() =>
      expect(api.putLabels).toHaveBeenCalledWith({
        live: { engine: 'local', model: 'qwen3-4b', switch_back: 'remote' },
        background: { engine: 'shared' },
      }),
    )
    expect(api.startInstall).not.toHaveBeenCalled()
  })

  it('downloads the local model when none is there, and marks the switch for now', async () => {
    auth.getSetupState.mockResolvedValue(state(credit))
    api.getCatalog.mockResolvedValue(catalog(false))
    api.getLabels.mockResolvedValue(labels('remote'))
    api.startInstall.mockResolvedValue({ install: { id: 1 } as llm.Install, existing: false })
    api.putLabels.mockResolvedValue(labels('remote', 'remote'))
    renderBanner()
    const btn = await screen.findByRole('button', { name: 'Switch to this computer for now' })
    await waitFor(() => expect(btn).toBeEnabled())
    fireEvent.click(btn)
    await waitFor(() => expect(api.putLabels).toHaveBeenCalledWith({ live: { switch_back: 'remote' }, background: { engine: 'shared' } }))
    expect(api.startInstall).toHaveBeenCalledWith(expect.objectContaining({ catalog_id: 'qwen3-4b', assign: ['live'] }))
  })

  it('shows the download progress instead of the button while it downloads', async () => {
    const job = {
      job: 'llm', label: 'live', labels: ['live'], required: true, state: 'downloading', label_state: 'remote',
      install: { id: 1, model_id: 'qwen3-4b', state: 'running', phase: 'model', bytes_done: 40, bytes_total: 100 },
    } as SetupJob
    auth.getSetupState.mockResolvedValue(state(credit, { brain_switch_back: 'remote', jobs: [job] }))
    renderBanner()
    expect(await screen.findByRole('progressbar', { name: "Downloading this computer's brain" })).toHaveAttribute('aria-valuenow', '40')
    expect(screen.queryByRole('button', { name: 'Switch to this computer for now' })).not.toBeInTheDocument()
  })

  it('offers the cloud brain back once live runs here', async () => {
    auth.getSetupState.mockResolvedValue(state(undefined, { brain_switch_back: 'remote' }))
    api.getLabels.mockResolvedValue(labels('local', 'remote'))
    api.putLabels.mockResolvedValue(labels('remote'))
    renderBanner()
    expect(await screen.findByText('Jarvis is thinking on this computer for now')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Switch back to Claude' }))
    await waitFor(() => expect(api.putLabels).toHaveBeenCalledWith({ live: { engine: 'remote' }, background: { engine: 'remote' } }))
  })
})
