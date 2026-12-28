import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import * as authApi from '@/api/auth'
import type { SetupJob } from '@/api/auth'
import * as llm from '@/api/llm'
import type { CatalogEntry, Label } from '@/api/llm'
import * as brainApi from '@/api/brain'
import * as settingsApi from '@/api/settings'
import * as ttsApi from '@/api/tts'
import BrainPage from './BrainPage'

vi.mock('sonner', () => ({
  toast: Object.assign(vi.fn(), { success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() }),
}))
// The voice prompt editor has its own tests and needs a signed-in household.
vi.mock('@/components/models/PromptEditorCard', () => ({ default: () => null }))
// The Speech section has its own tests (SpeechCard.test.tsx) and its own settings queries.
vi.mock('@/components/models/SpeechCard', () => ({ default: () => null }))
vi.mock('@/api/auth', async (orig) => ({ ...(await orig<typeof import('@/api/auth')>()), getSetupState: vi.fn() }))
vi.mock('@/api/llm', async (orig) => ({
  ...(await orig<typeof import('@/api/llm')>()),
  getCatalog: vi.fn(),
  getLabels: vi.fn(),
  listInstalls: vi.fn(),
  listInstalled: vi.fn(),
  getHardware: vi.fn(),
  getPromptProvider: vi.fn(),
  hfTokenIsSet: vi.fn(),
  putLabels: vi.fn(),
}))
vi.mock('@/api/brain', () => ({ getBrainProviders: vi.fn(), checkBrain: vi.fn(), getBrainEstimate: vi.fn() }))
vi.mock('@/api/settings', async (orig) => ({ ...(await orig<typeof import('@/api/settings')>()), getAllSettings: vi.fn(), updateSetting: vi.fn() }))
vi.mock('@/api/tts', async (orig) => ({ ...(await orig<typeof import('@/api/tts')>()), getVoices: vi.fn() }))
vi.mock('@/hooks/useAuth', () => ({ useAuth: () => ({ state: { user: { id: 1, is_superuser: true } } }) }))

const auth = vi.mocked(authApi)
const api = vi.mocked(llm)
const brain = vi.mocked(brainApi)
const sets = vi.mocked(settingsApi)
const tts = vi.mocked(ttsApi)

const fit = { verdict: 'fits', needed_mb: 1, context: 0, kv_estimated: false }
const entry = (id: string, kind: string): CatalogEntry => ({ id, display: id, kind, file: id, size: 1, sha256: '', fit, installed: false })

const LABEL: Record<string, Label> = { llm: 'live', stt: 'stt', voice: 'tts', speaker: 'speaker', memory: 'embeddings' }
const STATES: Record<string, string> = { llm: 'ready', stt: 'missing', voice: 'downloading', speaker: 'missing', memory: 'ready' }
const jobs: SetupJob[] = Object.keys(LABEL).map((j) => ({
  job: j,
  label: LABEL[j],
  labels: [LABEL[j]],
  required: ['llm', 'stt', 'voice'].includes(j),
  state: STATES[j],
  label_state: 'x',
}))

const setting = (key: string, value: unknown) => ({
  key,
  value,
  value_type: 'bool' as const,
  category: 'x',
  description: null,
  requires_reload: false,
  is_secret: false,
  env_fallback: null,
  from_db: true,
  options: null,
})

const labelConfig = (c: Partial<llm.LabelConfig>) => c as llm.LabelConfig
const labelsResponse: llm.LabelsResponse = {
  labels: [
    { label: 'live', state: 'remote', config: labelConfig({ engine: 'remote', remote_url: 'https://api.anthropic.com', model: '' }) },
    { label: 'background', state: 'remote', config: labelConfig({ engine: 'remote', shared_with: 'live', remote_url: 'https://api.anthropic.com' }) },
    { label: 'stt', state: 'not_configured', config: labelConfig({ engine: 'local', model: '' }) },
  ],
  voice: [],
  engines: [],
  proposal: {},
  recommend: {},
  warnings: null,
}

function renderPage(url = '/admin/brain') {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={[url]}>
        <BrainPage />
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  auth.getSetupState.mockResolvedValue({
    needs_superuser: false,
    setup_token_required: false,
    version: 'v1',
    superuser: true,
    jobs,
  })
  api.getCatalog.mockResolvedValue({
    models: [entry('qwen3-4b', 'llm'), entry('whisper-base.en', 'stt'), entry('kokoro', 'tts'), entry('eres2net', 'speaker')],
    recommended: { live: 'qwen3-4b', stt: 'whisper-base.en', speaker: 'eres2net' },
    hardware: { os: 'linux', arch: 'amd64', devices: [], sources: [], flavour: 'cpu', detected_at: '' },
    residents: null,
  })
  api.getLabels.mockResolvedValue(labelsResponse)
  api.putLabels.mockResolvedValue(labelsResponse)
  brain.getBrainProviders.mockResolvedValue({
    providers: [{ id: 'claude', name: 'Claude', url: 'https://api.anthropic.com', api: 'anthropic', model: 'claude-sonnet-5-5', background_model: 'claude-haiku-5-5', context: 1000, key_url: 'https://platform.claude.com/settings/keys' }],
    day: { questions: 10, errands: 1, skills: 3 },
    prices_as_of: '2026-12-24',
  })
  brain.getBrainEstimate.mockResolvedValue({ day: { questions: 10, errands: 1, skills: 3 }, known: true, monthly_usd: 12.4 })
  sets.getAllSettings.mockResolvedValue({
    services: [
      { service_name: 'cc', success: true, error: null, latency_ms: null, settings: [setting('memory.enabled', true)] },
      { service_name: 'stt', success: true, error: null, latency_ms: null, settings: [setting('voice.recognition_enabled', false)] },
    ],
    total_services: 2,
    successful_services: 2,
    failed_services: 0,
  })
  sets.updateSetting.mockResolvedValue({ service_name: 'cc', success: true, key: 'memory.enabled', requires_reload: false, message: null, error: null })
  tts.getVoices.mockResolvedValue({ provider: 'kokoro', voices: ['bf_emma'], current: 'bf_emma', default: 'bf_emma', setting: 'tts/tts.kokoro_voice', free_text: false })
  api.listInstalls.mockResolvedValue([])
  api.listInstalled.mockResolvedValue({ models: [], disk_bytes: 0, dir: '/m' })
  api.getHardware.mockRejectedValue(new Error('no'))
  api.getPromptProvider.mockResolvedValue({
    value: '',
    derived: '',
    effective: '',
    source: '',
    valid: false,
    options: [],
    tool_calling: { value: 'auto', detected: '', effective: 'text', source: 'default' },
    thinking_switch: { value: 'auto', detected: '', effective: 'none', source: 'default' },
  })
  api.hfTokenIsSet.mockResolvedValue(false)
})

describe("Jarvis's brain page", () => {
  it('shows the brain card and the eight things Jarvis can do', async () => {
    renderPage()
    expect(await screen.findByRole('heading', { name: "Jarvis's brain" })).toBeInTheDocument()
    const card = screen.getByRole('region', { name: 'Brain' })
    expect(await within(card).findByText('Claude')).toBeInTheDocument()
    expect(within(card).getByTestId('brain-status')).toHaveTextContent('Key saved')
    for (const name of [
      'Talking and answering',
      'Working on its own',
      'Hearing you',
      'Speaking voice',
      'Knowing who is talking',
      'Remembering and searching',
      'Seeing pictures',
      'Watching cameras',
    ])
      expect(screen.getByTestId(`can-${name}`)).toBeInTheDocument()
    expect(screen.getByTestId('can-Talking and answering')).toHaveTextContent('Uses Claude')
    expect(screen.getByTestId('can-Working on its own')).toHaveTextContent('Uses Claude too')
    expect(screen.getByTestId('can-Hearing you')).toHaveTextContent('Not set up')
    expect(await screen.findByRole('switch', { name: 'Remembering and searching' })).toHaveAttribute('aria-checked', 'true')
  })

  it('a failed download reads as failed, with its error and Try again, not as Not set up', async () => {
    const failed = (j: SetupJob): SetupJob => ({
      ...j,
      state: 'failed',
      install: { id: 1, model_id: j.job, state: 'failed', phase: 'model', bytes_done: 0, bytes_total: 0, error: `${j.job}: checksum mismatch` },
    })
    auth.getSetupState.mockResolvedValue({
      needs_superuser: false,
      setup_token_required: false,
      version: 'v1',
      superuser: true,
      jobs: jobs.map((j) => (['voice', 'stt', 'speaker'].includes(j.job) ? failed(j) : j)),
    })
    renderPage()
    const voice = await screen.findByTestId('can-Speaking voice')
    await waitFor(() => expect(voice).toHaveTextContent('Download failed: voice: checksum mismatch'))
    expect(voice).not.toHaveTextContent('Not set up')
    expect(within(voice).getByRole('button', { name: 'Try again: Speaking voice' })).toBeInTheDocument()
    expect(screen.getByTestId('can-Hearing you')).toHaveTextContent('Download failed: stt: checksum mismatch')
    expect(screen.getByTestId('can-Knowing who is talking')).toHaveTextContent('Download failed: speaker: checksum mismatch')
  })

  it('shows a refusing cloud brain as the problem (N7)', async () => {
    const [live, ...rest] = labelsResponse.labels
    api.getLabels.mockResolvedValue({ ...labelsResponse, labels: [{ ...live, reason: "Claude stopped accepting Jarvis's key." }, ...rest] })
    renderPage()
    const card = await screen.findByRole('region', { name: 'Brain' })
    expect(await within(card).findByTestId('brain-status')).toHaveTextContent("Claude stopped accepting Jarvis's key.")
  })

  it('a switch writes the setting that turns the feature on or off', async () => {
    renderPage()
    fireEvent.click(await screen.findByRole('switch', { name: 'Remembering and searching' }))
    await vi.waitFor(() => expect(sets.updateSetting).toHaveBeenCalledWith('cc', 'memory.enabled', false, undefined))
  })

  it('keeps Advanced folded until asked, then shows its groups', async () => {
    renderPage()
    const toggle = await screen.findByRole('button', { name: /Advanced/ })
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
    expect(screen.queryByRole('button', { name: /Model library/ })).toBeNull()
    fireEvent.click(toggle)
    expect(await screen.findByRole('list', { name: 'Model jobs' })).toBeInTheDocument()
    for (const g of ['Models for each job', 'Model library', 'Downloaded models', 'Hardware', 'Engine settings', 'Prompts'])
      expect(screen.getByRole('button', { name: new RegExp(g) })).toBeInTheDocument()
  })

  it('opens Advanced on the old ?tab= group', async () => {
    renderPage('/admin/brain?tab=catalog')
    expect(await screen.findByTestId('catalog-qwen3-4b')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Advanced/ })).toHaveAttribute('aria-expanded', 'true')
    expect(screen.getByRole('button', { name: /Model library/ })).toHaveAttribute('aria-pressed', 'true')
  })

  it("a settings search hit (?advanced=brain&q=) opens Advanced on Every setting, narrowed to that key", async () => {
    sets.getAllSettings.mockResolvedValue({
      services: [{
        service_name: 'tts', display_name: 'Text to speech', success: true, error: null, latency_ms: null,
        settings: [{ ...setting('tts.speed', 1), screen: 'brain' }, { ...setting('tts.pitch', 1), screen: 'brain' }, { ...setting('memory.enabled', true), screen: 'privacy' }],
      }],
      total_services: 1, successful_services: 1, failed_services: 0,
    })
    renderPage('/admin/brain?advanced=brain&q=tts.speed')
    expect(await screen.findByText('tts.speed')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Advanced/ })).toHaveAttribute('aria-expanded', 'true')
    expect(screen.getByRole('button', { name: /Every setting/ })).toHaveAttribute('aria-pressed', 'true')
    expect(screen.queryByText('tts.pitch')).toBeNull()
    expect(screen.queryByText('memory.enabled')).toBeNull()
  })

  it("a job's Set up narrows the library to that job, and Show all widens it again", async () => {
    renderPage('/admin/brain?tab=jobs')
    fireEvent.click(await screen.findByRole('button', { name: 'Set up Speech-to-text' }))
    expect(await screen.findByText(/Showing models for/)).toHaveTextContent('Showing models for Speech-to-text')
    expect(screen.getByTestId('catalog-whisper-base.en')).toBeInTheDocument()
    expect(screen.queryByTestId('catalog-qwen3-4b')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: /Show all/ }))
    expect(await screen.findByTestId('catalog-qwen3-4b')).toBeInTheDocument()
  })

  it('opens filtered from the dashboard link (?job=)', async () => {
    renderPage('/admin/brain?job=speaker')
    expect(await screen.findByTestId('catalog-eres2net')).toBeInTheDocument()
    expect(screen.queryByTestId('catalog-whisper-base.en')).toBeNull()
  })

  it('Change picks a cloud card, checks the key and saves it to live and background', async () => {
    brain.checkBrain.mockResolvedValue({
      ok: true,
      url: 'https://api.anthropic.com',
      api: 'anthropic',
      models: [{ id: 'claude-sonnet-5-5', context: 1000 }, { id: 'claude-haiku-5-5', context: 1000 }],
      model: 'claude-sonnet-5-5',
      background_model: 'claude-haiku-5-5',
    })
    renderPage()
    fireEvent.click(await screen.findByRole('button', { name: 'Change' }))
    for (const c of ['Claude', 'ChatGPT', 'Gemini', 'On this computer', 'Another computer'])
      expect(screen.getByRole('button', { name: new RegExp(`^${c}`) })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /^Use Claude/ })).toBeDisabled()
    fireEvent.change(screen.getByLabelText('Paste your Claude key'), { target: { value: 'sk-ant-1' } })
    fireEvent.click(screen.getByRole('button', { name: 'Check key' }))
    expect(await screen.findByText('Key works.')).toBeInTheDocument()
    expect(brain.checkBrain).toHaveBeenCalledWith({ provider: 'claude', key: 'sk-ant-1' })
    expect(await screen.findByText('$12')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: /^Use Claude/ }))
    await vi.waitFor(() => expect(api.putLabels).toHaveBeenCalled())
    expect(api.putLabels.mock.calls[0][0]).toEqual({
      live: expect.objectContaining({ engine: 'remote', remote_url: 'https://api.anthropic.com', remote_model: 'claude-sonnet-5-5', remote_api_key: 'sk-ant-1' }),
      background: expect.objectContaining({ engine: 'remote', remote_model: 'claude-haiku-5-5', remote_api_key: 'sk-ant-1' }),
    })
  })

  it('Seeing pictures is a switch: remote_vision for a remote brain', async () => {
    renderPage()
    const sw = await screen.findByRole('switch', { name: 'Seeing pictures' })
    expect(sw).toHaveAttribute('aria-checked', 'false')
    fireEvent.click(sw)
    await vi.waitFor(() => expect(api.putLabels).toHaveBeenCalledWith({ live: { remote_vision: true } }))
  })

  it("Seeing pictures is a switch: mmproj 'none' turns it off for a local brain", async () => {
    const local = { ...labelsResponse, labels: [{ label: 'live' as const, state: 'running', config: labelConfig({ engine: 'local', model: 'qwen3-4b', mmproj: '' }) }] }
    api.getLabels.mockResolvedValue(local)
    renderPage()
    const sw = await screen.findByRole('switch', { name: 'Seeing pictures' })
    expect(sw).toHaveAttribute('aria-checked', 'true')
    fireEvent.click(sw)
    await vi.waitFor(() => expect(api.putLabels).toHaveBeenCalledWith({ live: { mmproj: 'none' } }))
  })

  it('Hearing you: off writes engine off, back on picks the local whisper model even next to a remote', async () => {
    const withStt = (engine: string) => ({
      ...labelsResponse,
      labels: [
        ...labelsResponse.labels.filter((l) => l.label !== 'stt'),
        { label: 'stt' as const, state: 'running', config: labelConfig({ engine, model: 'whisper-base.en', remote_url: 'https://stt.example', remote_model: 'w' }) },
      ],
    })
    api.getLabels.mockResolvedValue(withStt('remote'))
    renderPage()
    const sw = await screen.findByRole('switch', { name: 'Hearing you' })
    expect(sw).toHaveAttribute('aria-checked', 'true')
    fireEvent.click(sw)
    await vi.waitFor(() => expect(api.putLabels).toHaveBeenCalledWith({ stt: { engine: 'off' } }))
  })

  it('Hearing you back on writes the engine: local with a model, remote with only a remote', async () => {
    api.getLabels.mockResolvedValue({
      ...labelsResponse,
      labels: [...labelsResponse.labels.filter((l) => l.label !== 'stt'), { label: 'stt', state: 'off', config: labelConfig({ engine: 'off', model: 'whisper-base.en', remote_url: 'https://stt.example', remote_model: 'w' }) }],
    })
    renderPage()
    fireEvent.click(await screen.findByRole('switch', { name: 'Hearing you' }))
    await vi.waitFor(() => expect(api.putLabels).toHaveBeenCalledWith({ stt: { engine: 'local' } }))
  })

  it('Hearing you back on with only a remote service writes remote', async () => {
    api.getLabels.mockResolvedValue({
      ...labelsResponse,
      labels: [...labelsResponse.labels.filter((l) => l.label !== 'stt'), { label: 'stt', state: 'off', config: labelConfig({ engine: 'off', model: '', remote_url: 'https://stt.example', remote_model: 'w' }) }],
    })
    renderPage()
    fireEvent.click(await screen.findByRole('switch', { name: 'Hearing you' }))
    await vi.waitFor(() => expect(api.putLabels).toHaveBeenCalledWith({ stt: { engine: 'remote' } }))
  })

  it('the Jobs checklist offers Set up only where nothing is on the way', async () => {
    renderPage('/admin/brain?tab=jobs')
    const list = await screen.findByRole('list', { name: 'Model jobs' })
    expect(within(list).getByTestId('job-stt')).toHaveTextContent('Not set up')
    expect(within(list).getByTestId('job-voice')).toHaveTextContent('Downloading')
    expect(screen.getByRole('button', { name: 'Set up Speech-to-text' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Set up Voice recognition' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Set up Language model' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Set up Voice' })).toBeNull()
  })

  it('under a job filter, Install recommended narrows with it', async () => {
    renderPage('/admin/brain?tab=catalog&job=stt')
    expect(await screen.findByTestId('catalog-whisper-base.en')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Install recommended \(1\)/ })).toBeInTheDocument()
  })

  it('from ?job=speaker, Show all widens the library and keeps it selected', async () => {
    renderPage('/admin/brain?job=speaker')
    expect(await screen.findByTestId('catalog-eres2net')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: /Show all/ }))
    expect(await screen.findByTestId('catalog-whisper-base.en')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Model library/ })).toHaveAttribute('aria-pressed', 'true')
  })
})
