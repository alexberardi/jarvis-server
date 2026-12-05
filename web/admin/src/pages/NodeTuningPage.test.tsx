import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import type { AdapterJob, AdapterState } from '@/api/adapters'
import { modelName, spent } from '@/lib/tuning'
import NodeTuningPage from './NodeTuningPage'

const api = vi.hoisted(() => ({
  getAdapter: vi.fn(),
  estimateAdapterJob: vi.fn(),
  startAdapterJob: vi.fn(),
  cancelAdapterJob: vi.fn(),
  activateAdapterJob: vi.fn(),
  removeAdapter: vi.fn(),
}))
const household = vi.hoisted(() => ({ putHouseholdSetting: vi.fn() }))
vi.mock('@/api/adapters', () => api)
vi.mock('@/api/household', () => household)
vi.mock('@/api/chat', () => ({ listChatNodes: vi.fn().mockResolvedValue([{ node_id: 'n1', name: 'Kitchen', room: 'kitchen' }]) }))
vi.mock('@/hooks/useAuth', () => ({ useAuth: () => ({ activeHouseholdId: 'h1' }) }))

const job = (over: Partial<AdapterJob>): AdapterJob => ({
  id: 'j1',
  status: 'done',
  step: 'adapter score',
  catalog_id: 'qwen3-4b',
  base_sha256: 'sha',
  cap_usd: 1.01,
  usd_per_hour: 0.6,
  has_adapter: true,
  active: false,
  created_at: '2026-12-03T04:15:00.000Z',
  finished_at: '2026-12-03T05:15:00.000Z',
  ...over,
})

const state = (over: Partial<AdapterState>): AdapterState => ({
  live: { catalog_id: 'qwen3-4b', base_sha256: 'sha', trainable: true },
  token_set: true,
  active: null,
  jobs: [],
  proven_models: ['qwen3-4b'],
  ...over,
})

function renderPage() {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={['/nodes/n1/tuning']}>
        <Routes>
          <Route path="/nodes/:id/tuning" element={<NodeTuningPage />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

describe('node tuning', () => {
  beforeEach(() => vi.clearAllMocks())

  it('names models and costs', () => {
    expect(modelName('qwen3-4b')).toBe('Qwen3 4B')
    expect(spent(job({}))).toBeCloseTo(0.6)
    expect(spent(job({ finished_at: undefined }), Date.parse('2026-12-03T04:45:00.000Z'))).toBeCloseTo(0.3)
  })

  it('says why a model that is not on the tested list cannot be trained', async () => {
    api.getAdapter.mockResolvedValue(state({ live: { catalog_id: 'gemma-4-26b-a4b', base_sha256: 'x', trainable: false } }))
    renderPage()
    expect(await screen.findByText(/Gemma 4 26B A4B isn’t one yet/)).toBeInTheDocument()
    expect(screen.getByText(/Tested models: Qwen3 4B/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Estimate the cost' })).toBeNull()
  })

  it('asks for the RunPod key first and saves it as a household setting', async () => {
    api.getAdapter.mockResolvedValue(state({ token_set: false }))
    household.putHouseholdSetting.mockResolvedValue(undefined)
    renderPage()
    fireEvent.change(await screen.findByLabelText('RunPod API key'), { target: { value: ' rpa_key ' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save key' }))
    await waitFor(() => expect(household.putHouseholdSetting).toHaveBeenCalledWith('h1', 'finetune.runpod_token', 'rpa_key'))
  })

  it('starts a job with the estimate and a spending limit no lower than it', async () => {
    api.getAdapter.mockResolvedValue(state({}))
    api.estimateAdapterJob.mockResolvedValue({
      estimate: { minutes: 69, usd: 0.68, cap_usd: 1.01, gpu: 'NVIDIA A40', usd_per_hour: 0.59 },
      catalog_id: 'qwen3-4b',
      tools: 19,
    })
    api.startAdapterJob.mockResolvedValue(undefined)
    renderPage()
    fireEvent.click(await screen.findByRole('button', { name: 'Estimate the cost' }))
    expect(await screen.findByText(/definitions of the node’s 19 commands/)).toBeInTheDocument()
    const limit = screen.getByLabelText('Spending limit (US dollars)')
    expect(limit).toHaveValue('1.01')
    fireEvent.change(limit, { target: { value: '0.5' } })
    expect(screen.getByText('At least the estimate, $0.68.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Start training' })).toBeDisabled()
    fireEvent.change(limit, { target: { value: '2' } })
    fireEvent.click(screen.getByRole('button', { name: 'Start training' }))
    await waitFor(() => expect(api.startAdapterJob).toHaveBeenCalledWith('h1', 'n1', 2))
  })

  it('shows a running job’s step and stops it after a confirmation', async () => {
    api.getAdapter.mockResolvedValue(state({ jobs: [job({ status: 'running', step: 'teacher answers', finished_at: undefined, has_adapter: false })] }))
    api.cancelAdapterJob.mockResolvedValue(undefined)
    renderPage()
    expect(await screen.findByText('Writing example answers')).toBeInTheDocument()
    expect(screen.getByText(/Step 6 of 8/)).toBeInTheDocument()
    expect(screen.getByText(/stops at \$1\.01/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Estimate the cost' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Stop' }))
    fireEvent.click(screen.getByRole('button', { name: 'Stop training' }))
    await waitFor(() => expect(api.cancelAdapterJob).toHaveBeenCalledWith('h1', 'n1', 'j1'))
  })

  it('lists results, switches the node to a finished job and back', async () => {
    const report = {
      scenarios: 76,
      base: { passed: 184, runs: 228, median_turn_seconds: 0.6 },
      adapter: { passed: 210, runs: 228, median_turn_seconds: 0.68 },
      regressions: [{ name: 'act_on_items: finish the list', base: '2/3', adapter: '0/3' }],
      improved: 10,
    }
    api.getAdapter.mockResolvedValue(
      state({
        jobs: [
          job({ report }),
          job({ id: 'j0', status: 'failed', error: 'The pod stopped: it reached the spending limit.', has_adapter: false }),
        ],
      }),
    )
    api.activateAdapterJob.mockResolvedValue(undefined)
    renderPage()
    expect(await screen.findByText(/10 requests better, 1 worse/)).toBeInTheDocument()
    expect(screen.getByText('The pod stopped: it reached the spending limit.')).toBeInTheDocument()
    expect(screen.getByText('1 request got worse')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Use this one' }))
    await waitFor(() => expect(api.activateAdapterJob).toHaveBeenCalledWith('h1', 'n1', 'j1'))
  })

  it('offers no switch to an adapter trained for another model, and says the active one needs training', async () => {
    api.getAdapter.mockResolvedValue(
      state({ active: { base_sha256: 'old', needs_retraining: true }, jobs: [job({ base_sha256: 'old', active: true })] }),
    )
    api.removeAdapter.mockResolvedValue(undefined)
    renderPage()
    expect(await screen.findByText('Needs training again')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Use this one' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Use the model as it is' }))
    await waitFor(() => expect(api.removeAdapter).toHaveBeenCalledWith('h1', 'n1'))
  })
})
