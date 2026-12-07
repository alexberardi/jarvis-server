import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { SetupJob, SetupState } from '@/api/auth'
import type { CatalogResponse } from '@/api/llm'
import CamerasStep from './CamerasStep'

vi.mock('sonner', () => ({ toast: Object.assign(vi.fn(), { success: vi.fn(), error: vi.fn(), info: vi.fn(), warning: vi.fn() }) }))
const llm = vi.hoisted(() => ({ getCatalog: vi.fn(), fetchEngine: vi.fn(), startInstall: vi.fn() }))
const auth = vi.hoisted(() => ({ getSetupState: vi.fn() }))
vi.mock('@/api/llm', async (orig) => ({ ...(await orig<typeof import('@/api/llm')>()), ...llm }))
vi.mock('@/api/auth', async (orig) => ({ ...(await orig<typeof import('@/api/auth')>()), ...auth }))

const catalog = {
  models: [{ id: 'yolox-tiny', kind: 'detector', display: 'YOLOX-tiny', fit: { verdict: 'in_binary' } }],
  recommended: { detector: 'yolox-tiny' },
} as unknown as CatalogResponse

function job(id: string, label: string, state: SetupJob['state']): SetupJob {
  return { job: id, label, labels: [label], required: false, state, label_state: 'not_configured' } as SetupJob
}

function setupState(cameras: SetupJob['state'], detection: SetupJob['state']) {
  auth.getSetupState.mockResolvedValue({
    superuser: true,
    jobs: [job('cameras', 'ffmpeg', cameras), job('detection', 'detector', detection)],
  } as unknown as SetupState)
}

function renderStep() {
  const onNext = vi.fn()
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={qc}>
      <CamerasStep onNext={onNext} onBack={vi.fn()} />
    </QueryClientProvider>,
  )
  return { onNext }
}

beforeEach(() => {
  vi.clearAllMocks()
  llm.getCatalog.mockResolvedValue(catalog)
  llm.fetchEngine.mockResolvedValue({ kind: 'ffmpeg', flavour: 'cpu', installed: false, job_id: 3 })
  llm.startInstall.mockResolvedValue({ install: { id: 9 }, existing: false })
})

describe('CamerasStep (porch-feed D5)', () => {
  it('skips without installing anything', async () => {
    setupState('missing', 'missing')
    const { onNext } = renderStep()
    expect(screen.queryByRole('checkbox', { name: /People and vehicle detection/ })).toBeNull()
    fireEvent.click(await screen.findByRole('button', { name: 'Skip for now' }))
    expect(onNext).toHaveBeenCalled()
    expect(llm.fetchEngine).not.toHaveBeenCalled()
    expect(llm.startInstall).not.toHaveBeenCalled()
  })

  it('monitoring alone installs ffmpeg only; detection is its own choice under it', async () => {
    setupState('missing', 'missing')
    const { onNext } = renderStep()
    fireEvent.click(await screen.findByRole('checkbox', { name: /Monitor my cameras/ }))
    fireEvent.click(screen.getByRole('button', { name: 'Install and continue' }))
    await waitFor(() => expect(onNext).toHaveBeenCalled())
    expect(llm.fetchEngine).toHaveBeenCalledWith('ffmpeg', 'cpu')
    expect(llm.startInstall).not.toHaveBeenCalled()
  })

  it('detection installs the recommended detector for the detector label; turning monitoring off clears it', async () => {
    setupState('missing', 'missing')
    const { onNext } = renderStep()
    fireEvent.click(await screen.findByRole('checkbox', { name: /Monitor my cameras/ }))
    const detect = screen.getByRole('checkbox', { name: /People and vehicle detection/ })
    fireEvent.click(detect)
    fireEvent.click(screen.getByRole('checkbox', { name: /Monitor my cameras/ }))
    expect(screen.queryByRole('checkbox', { name: /People and vehicle detection/ })).toBeNull()
    fireEvent.click(screen.getByRole('checkbox', { name: /Monitor my cameras/ }))
    expect(screen.getByRole('checkbox', { name: /People and vehicle detection/ })).not.toBeChecked()

    fireEvent.click(screen.getByRole('checkbox', { name: /People and vehicle detection/ }))
    const go = screen.getByRole('button', { name: 'Install and continue' })
    await waitFor(() => expect(go).toBeEnabled()) // once the catalog has loaded
    fireEvent.click(go)
    await waitFor(() => expect(onNext).toHaveBeenCalled())
    expect(llm.fetchEngine).toHaveBeenCalledWith('ffmpeg', 'cpu')
    expect(llm.startInstall).toHaveBeenCalledWith({ catalog_id: 'yolox-tiny', assign: ['detector'] })
  })

  it('shows downloads already under way as chosen, and installs nothing again', async () => {
    setupState('downloading', 'ready')
    const { onNext } = renderStep()
    expect(await screen.findByText(/Downloading\./)).toBeInTheDocument() // the setup state arrived
    const monitor = screen.getByRole('checkbox', { name: /Monitor my cameras/ })
    expect(monitor).toBeChecked()
    expect(monitor).toBeDisabled()
    expect(screen.getByRole('checkbox', { name: /People and vehicle detection/ })).toBeChecked()
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }))
    expect(onNext).toHaveBeenCalled()
    expect(llm.fetchEngine).not.toHaveBeenCalled()
    expect(llm.startInstall).not.toHaveBeenCalled()
  })

  it('stays on the step when ffmpeg cannot be installed', async () => {
    setupState('missing', 'missing')
    llm.fetchEngine.mockRejectedValue(new Error('no build for this platform'))
    const { onNext } = renderStep()
    fireEvent.click(await screen.findByRole('checkbox', { name: /Monitor my cameras/ }))
    fireEvent.click(screen.getByRole('button', { name: 'Install and continue' }))
    await waitFor(() => expect(llm.fetchEngine).toHaveBeenCalled())
    expect(onNext).not.toHaveBeenCalled()
  })
})
