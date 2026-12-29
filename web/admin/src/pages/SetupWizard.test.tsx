import { beforeEach, describe, expect, it, vi } from 'vitest'
import { AxiosError, type InternalAxiosRequestConfig } from 'axios'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { AuthProvider } from '@/auth/AuthContext'
import { clearSetupToken, setSetupToken } from '@/auth/setupToken'
import * as authApi from '@/api/auth'
import * as doctorApi from '@/api/doctor'
import * as llm from '@/api/llm'
import * as settingsApi from '@/api/settings'
import * as brainApi from '@/api/brain'
import * as chatApi from '@/api/chat'
import * as householdApi from '@/api/household'
import * as nodesApi from '@/api/nodes'
import type { CatalogEntry, CatalogResponse, LabelStatus, LabelConfig } from '@/api/llm'
import type { SettingResponse } from '@/types/settings'
import { STEP_STORAGE_KEY } from '@/components/wizard/steps'
import SetupWizard from './SetupWizard'

vi.mock('sonner', () => ({
  toast: Object.assign(vi.fn(), { success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() }),
}))
vi.mock('@/api/auth', async (orig) => ({
  ...(await orig<typeof import('@/api/auth')>()),
  setup: vi.fn(),
  getSetupState: vi.fn(),
  listHouseholds: vi.fn(),
}))
vi.mock('@/api/doctor', () => ({ getDoctor: vi.fn() }))
vi.mock('@/api/system', () => ({ getSystemInfo: vi.fn().mockResolvedValue({ listeners: [{ name: 'config', port: 7700, served: true }] }) }))
vi.mock('@/api/settings', () => ({ getAllSettings: vi.fn(), updateSetting: vi.fn() }))
vi.mock('@/api/llm', async (orig) => ({
  ...(await orig<typeof import('@/api/llm')>()),
  getLabels: vi.fn(),
  putLabels: vi.fn(),
  getCatalog: vi.fn(),
  listInstalls: vi.fn(),
  startInstall: vi.fn(),
  fetchEngine: vi.fn(),
  getPromptProvider: vi.fn(),
  hfTokenIsSet: vi.fn(),
}))
vi.mock('@/api/brain', () => ({ getBrainProviders: vi.fn(), checkBrain: vi.fn(), getBrainEstimate: vi.fn() }))
vi.mock('@/api/household', async (orig) => ({
  ...(await orig<typeof import('@/api/household')>()),
  getHouseholdSettings: vi.fn(),
  putHouseholdSetting: vi.fn(),
  renameHousehold: vi.fn(),
}))
vi.mock('@/api/nodes', async (orig) => ({
  ...(await orig<typeof import('@/api/nodes')>()),
  getNodeLiveness: vi.fn(),
  getPairings: vi.fn(),
}))
vi.mock('@/api/devices', () => ({ listDeviceRooms: vi.fn().mockResolvedValue([]) }))
vi.mock('@/api/chat', async (orig) => ({
  ...(await orig<typeof import('@/api/chat')>()),
  listChatNodes: vi.fn(),
  getPrimaryNodeId: vi.fn().mockResolvedValue(''),
  getThisDevice: vi.fn().mockResolvedValue({ node_id: '' }),
  getChatCapabilities: vi.fn().mockResolvedValue({ images: false }),
}))

const auth = vi.mocked(authApi)
const api = vi.mocked(llm)
const settings = vi.mocked(settingsApi)
const brain = vi.mocked(brainApi)
const household = vi.mocked(householdApi)

/** A token naming household hh1, as jarvis-auth's do. */
const TOKEN = `x.${btoa(JSON.stringify({ household_id: 'hh1' }))}.y`

function label(name: string): LabelStatus {
  return {
    label: name,
    state: 'not_configured',
    config: { gpu_backend: 'auto', gpu_devices: '', gpu_layers: 999 } as LabelConfig,
  }
}

function setting(key: string, value: boolean | string): SettingResponse {
  return {
    key,
    value,
    value_type: 'bool',
    category: 'x',
    description: null,
    requires_reload: false,
    is_secret: false,
    env_fallback: null,
    from_db: false,
    options: null,
  }
}

const fit = { verdict: 'fits', needed_mb: 3000, context: 8192, kv_estimated: false }
function entry(id: string, kind: string, display: string, over: Partial<CatalogEntry> = {}): CatalogEntry {
  return { id, display, kind, file: id, size: 1 << 30, sha256: '', fit, installed: false, ...over }
}

const catalog: CatalogResponse = {
  models: [
    entry('qwen3-4b', 'llm', 'Qwen 3 4B'),
    entry('qwen3.5-9b', 'llm', 'Qwen 3.5 9B', { mmproj: 'qwen3.5-9b-mmproj' }),
    entry('qwen3.5-9b-mmproj', 'mmproj', 'projector'),
    entry('whisper-base.en', 'stt', 'Whisper base.en'),
    entry('whisper-small.en', 'stt', 'Whisper small.en'),
    entry('kokoro-multi-lang-v1_0', 'tts', 'Kokoro', { installed: true }),
    entry('eres2net-voxceleb-16k', 'speaker', 'ERes2Net'),
    entry('all-minilm-l6-v2', 'embedding', 'MiniLM'),
  ],
  recommended: {
    live: 'qwen3.5-9b',
    background: 'qwen3.5-9b',
    stt: 'whisper-small.en',
    tts: 'kokoro-multi-lang-v1_0',
    speaker: 'eres2net-voxceleb-16k',
    embeddings: 'all-minilm-l6-v2',
  },
  hardware: { os: 'linux', arch: 'amd64', devices: [], sources: [], flavour: 'cuda', detected_at: '' },
  residents: null,
}

type Job = authApi.SetupJob
const JOB_LABEL: Record<string, llm.Label> = { llm: 'live', stt: 'stt', voice: 'tts', speaker: 'speaker', memory: 'embeddings' }

/** jobs is the server's per-job checklist; every job missing unless given. */
function jobs(states: Record<string, string> = {}, over: Record<string, Partial<Job>> = {}): Job[] {
  return ['llm', 'stt', 'voice', 'speaker', 'memory'].map((j) => ({
    job: j,
    label: JOB_LABEL[j],
    labels: [JOB_LABEL[j]],
    required: ['llm', 'stt', 'voice'].includes(j),
    state: states[j] ?? 'missing',
    label_state: 'not_configured',
    ...over[j],
  }))
}

function signIn() {
  localStorage.setItem('jarvis-admin:access_token', TOKEN)
  localStorage.setItem('jarvis-admin:refresh_token', 'r')
  localStorage.setItem('jarvis-admin:user', JSON.stringify({ id: 1, email: 'op@example.com', is_superuser: true }))
}

const superState: authApi.SetupState = {
  needs_superuser: false,
  setup_token_required: false,
  version: 'v0.1.0',
  superuser: true,
  labels: { live: 'not_configured', stt: 'not_configured', tts: 'ready', speaker: 'ready' },
  live_ready: false,
  models_configured: false,
  hardware: {
    hardware: {
      os: 'linux',
      arch: 'amd64',
      devices: [{ backend: 'cuda', index: 0, id: 'CUDA0', name: 'RTX 3080 Ti', total_mb: 12288, free_mb: 11000 }],
      sources: [],
      flavour: 'cuda',
      detected_at: '',
    },
    proposal: { live: { gpu_backend: 'cuda', gpu_devices: '0' }, background: { gpu_backend: 'cuda', gpu_devices: '0' } },
    flavours: { 'llama-server': ['cpu', 'cuda', 'vulkan'], 'whisper-server': ['cpu', 'cuda'] },
  },
  prompt_provider: {
    value: '',
    derived: '',
    effective: '',
    source: '',
    valid: false,
    options: [],
    tool_calling: { value: 'auto', detected: '', effective: 'text', source: 'default' },
    thinking_switch: { value: 'auto', detected: '', effective: 'none', source: 'default' },
  },
  doctor: { status: 'ok', failing: [], ran_at: '' },
  jobs: jobs(),
}

function renderWizard(needsSuperuser = true) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={qc}>
      <AuthProvider>
        <MemoryRouter initialEntries={['/setup']}>
          <Routes>
            <Route path="/setup" element={<SetupWizard needsSuperuser={needsSuperuser} />} />
            <Route path="/admin/dashboard" element={<p>dashboard page</p>} />
            <Route path="/" element={<p>home page</p>} />
            <Route path="/login" element={<p>login page</p>} />
          </Routes>
        </MemoryRouter>
      </AuthProvider>
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  sessionStorage.clear()
  clearSetupToken()
  let signedIn = false
  auth.getSetupState.mockImplementation(async () =>
    signedIn
      ? superState
      : { needs_superuser: true, setup_token_required: true, version: 'v0.1.0', superuser: false, setup_token_file: '/h/setup-token' },
  )
  auth.setup.mockImplementation(async () => {
    signedIn = true
    return {
      access_token: TOKEN,
      refresh_token: 'ref',
      token_type: 'bearer',
      user: { id: 1, email: 'op@example.com', is_superuser: true },
    }
  })
  vi.mocked(doctorApi.getDoctor).mockResolvedValue({
    status: 'warn',
    ran_at: '',
    checks: [
      { name: 'listener config :7700', status: 'ok', detail: 'answers' },
      { name: 'firewall 10.0.0.0/24', status: 'warn', detail: 'blocked', fix: 'sudo ufw allow from 10.0.0.0/24' },
    ],
  })
  api.getLabels.mockResolvedValue({
    labels: ['live', 'background', 'embeddings', 'stt'].map(label),
    voice: [],
    engines: [],
    proposal: { stt: { gpu_backend: 'cuda', gpu_devices: '0' } },
    recommend: {},
    warnings: null,
  })
  api.getCatalog.mockResolvedValue(catalog)
  api.listInstalls.mockResolvedValue([])
  let nextID = 1
  api.startInstall.mockImplementation(async (req) => ({
    install: {
      id: nextID++,
      model_id: req.catalog_id ?? '',
      assign: req.assign ?? [],
      state: 'queued',
      phase: '',
      bytes_total: 0,
      bytes_done: 0,
      created_at: '',
      updated_at: '',
    },
    existing: false,
  }))
  api.getPromptProvider.mockResolvedValue(superState.prompt_provider!)
  api.hfTokenIsSet.mockResolvedValue(false)
  auth.listHouseholds.mockResolvedValue([{ id: 'hh1', name: 'My Home', role: 'admin' }])
  household.getHouseholdSettings.mockResolvedValue({})
  household.putHouseholdSetting.mockResolvedValue()
  household.renameHousehold.mockResolvedValue()
  vi.mocked(chatApi.listChatNodes).mockResolvedValue([])
  vi.mocked(nodesApi.getNodeLiveness).mockResolvedValue([])
  vi.mocked(nodesApi.getPairings).mockResolvedValue({ waiting: 0, households: [{ id: 'hh1', name: 'My Home' }] } as nodesApi.PairingsView)
  brain.getBrainProviders.mockResolvedValue({
    providers: [
      { id: 'claude', name: 'Claude', url: 'https://api.anthropic.com', api: 'anthropic', model: 'claude-sonnet-5-5', background_model: 'claude-haiku-5-5', context: 200000, key_url: 'https://platform.claude.com/settings/keys' },
      { id: 'gemini', name: 'Gemini', url: 'https://generativelanguage.googleapis.com', api: 'openai', model: 'gemini-flash', background_model: 'gemini-flash-lite', context: 1000000, key_url: 'https://aistudio.google.com/apikey' },
    ],
    day: { questions: 10, errands: 1, skills: 3 },
    prices_as_of: '2026-12-24',
  })
  brain.checkBrain.mockResolvedValue({
    ok: true,
    url: 'https://api.anthropic.com',
    api: 'anthropic',
    models: [{ id: 'claude-haiku-5-5' }, { id: 'claude-sonnet-5-5' }],
    model: 'claude-sonnet-5-5',
    background_model: 'claude-haiku-5-5',
  })
  brain.getBrainEstimate.mockImplementation(async (_m, _b, day) => ({
    day: day ?? { questions: 10, errands: 1, skills: 3 },
    known: true,
    monthly_usd: (day?.questions ?? 10) * 1,
  }))
  settings.getAllSettings.mockResolvedValue({
    services: [
      {
        service_name: 'cc',
        success: true,
        error: null,
        latency_ms: 1,
        settings: [
          setting('web_search.enabled', false),
          setting('web_scraping.allow_external', false),
          setting('memory.enabled', true),
          setting('memory.extraction_enabled', true),
          setting('ambient_context.enabled', false),
          setting('pantry.enabled', false),
          setting('oauth.relay_url', ''),
        ],
      },
      { service_name: 'admin', success: true, error: null, latency_ms: 1, settings: [setting('updates.enabled', false)] },
    ],
    total_services: 2,
    successful_services: 2,
    failed_services: 0,
  })
  settings.updateSetting.mockResolvedValue({
    service_name: 'cc',
    success: true,
    key: 'web_search.enabled',
    requires_reload: false,
    message: null,
    error: null,
  })
})

async function fillYou(email = 'op@example.com') {
  fireEvent.change(await screen.findByLabelText('Your name'), { target: { value: 'Op' } })
  fireEvent.change(screen.getByLabelText('Email'), { target: { value: email } })
  fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'password123' } })
  fireEvent.click(screen.getByRole('button', { name: 'Next' }))
}

function atStep(step: string) {
  signIn()
  sessionStorage.setItem(STEP_STORAGE_KEY, step)
  auth.getSetupState.mockResolvedValue(superState)
}

describe('first run (S4)', () => {
  it('walks You → Jarvis\'s brain → Your home → What Jarvis can do → Get the Jarvis agent → Say hi and finishes', async () => {
    setSetupToken('tok')
    renderWizard()

    // You: name, email, password; the token came with the link.
    expect(await screen.findByRole('heading', { name: "Welcome. Let's set up Jarvis." })).toBeInTheDocument()
    expect(screen.queryByLabelText('Confirm password')).toBeNull()
    await fillYou()
    await waitFor(() => expect(auth.setup).toHaveBeenCalledWith('op@example.com', 'password123', 'Op', 'tok'))

    // Jarvis's brain: the five cards; skipped here, so nothing downloads.
    expect(await screen.findByRole('heading', { name: 'Where should Jarvis do its thinking?' })).toBeInTheDocument()
    expect(within(await screen.findByRole('group', { name: 'Where Jarvis does its thinking' })).getAllByRole('button')).toHaveLength(5)
    expect(sessionStorage.getItem(STEP_STORAGE_KEY)).toBe('brain')
    fireEvent.click(await screen.findByRole('button', { name: 'Skip for now' }))

    // Your home: the name it has, a town and the browser's time zone, saved to the household.
    expect(await screen.findByRole('heading', { name: 'Your home' })).toBeInTheDocument()
    expect(settings.updateSetting).toHaveBeenCalledWith('admin', 'setup.step', 'home')
    await waitFor(() => expect(screen.getByLabelText('What do you call your home?')).toHaveValue('My Home'))
    fireEvent.change(screen.getByLabelText('What do you call your home?'), { target: { value: 'The Op home' } })
    fireEvent.change(screen.getByLabelText('Town'), { target: { value: 'Springfield, IL' } })
    fireEvent.click(screen.getByRole('button', { name: 'Next' }))
    await waitFor(() => expect(household.renameHousehold).toHaveBeenCalledWith('hh1', 'The Op home'))
    expect(household.putHouseholdSetting).toHaveBeenCalledWith('hh1', 'household.location', 'Springfield, IL')
    const zone = Intl.DateTimeFormat().resolvedOptions().timeZone
    if (zone) expect(household.putHouseholdSetting).toHaveBeenCalledWith('hh1', 'household.timezone', zone)

    // What Jarvis can do (item 223): every switch starts on, web search and the reader proxy too;
    // Next writes only what changed, here with Learn from conversations turned off.
    expect(await screen.findByRole('heading', { name: 'What Jarvis can do' })).toBeInTheDocument()
    expect(settings.updateSetting).toHaveBeenCalledWith('admin', 'setup.step', 'can')
    expect(screen.getByRole('switch', { name: /Web search/ })).toBeChecked()
    expect(screen.getByRole('switch', { name: /Reading help for web pages/ })).toBeChecked()
    expect(screen.getByRole('switch', { name: /Add-on store \(Pantry\)/ })).toBeChecked()
    expect(screen.getByRole('switch', { name: /Sign in with Google and Microsoft/ })).toBeChecked()
    expect(screen.getByRole('switch', { name: /Check for updates/ })).toBeChecked()
    expect(screen.getByRole('switch', { name: /Knows what is going on/ })).toBeChecked()
    fireEvent.click(screen.getByRole('switch', { name: /Learn from conversations/ }))
    fireEvent.click(screen.getByRole('button', { name: 'Next' }))

    // Get the Jarvis agent: the download, the pairing form; Later moves on with nothing paired.
    expect(await screen.findByRole('heading', { name: 'Get the Jarvis agent' })).toBeInTheDocument()
    expect(settings.updateSetting).toHaveBeenCalledWith('admin', 'setup.step', 'agent')
    expect(screen.getByRole('button', { name: /^Download for / })).toBeInTheDocument()
    expect(await screen.findByLabelText('Code shown on the computer')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Later' }))

    // Say hi: no device yet says so with the way to add one; no privacy line any more.
    expect(await screen.findByRole('heading', { name: 'Say hi to Jarvis' })).toBeInTheDocument()
    for (const [svc, key, value] of [
      ['cc', 'web_search.enabled', true],
      ['cc', 'web_scraping.allow_external', true],
      ['cc', 'pantry.enabled', true],
      ['cc', 'ambient_context.enabled', true],
      ['cc', 'memory.extraction_enabled', false],
      ['admin', 'updates.enabled', true],
      ['cc', 'oauth.relay_url', 'https://relay.jarvisautomation.io'],
    ] as const)
      expect(settings.updateSetting).toHaveBeenCalledWith(svc, key, value)
    expect(settings.updateSetting).not.toHaveBeenCalledWith('cc', 'memory.enabled', expect.anything())
    expect(await screen.findByText(/none is added yet/)).toBeInTheDocument()
    expect(screen.getByText('Get Jarvis on your phone')).toBeInTheDocument()
    expect(screen.queryByText(/web search is/)).toBeNull()
    vi.mocked(settings.updateSetting).mockClear()
    fireEvent.click(screen.getByRole('button', { name: 'Go to Jarvis' }))

    // Finished for every tab and browser (A10 F9), and nothing was downloaded.
    expect(await screen.findByText('dashboard page')).toBeInTheDocument()
    expect(settings.updateSetting).toHaveBeenCalledWith('admin', 'setup.completed', true)
    // Finishing writes no privacy setting: What Jarvis can do asked.
    expect(settings.updateSetting).not.toHaveBeenCalledWith('cc', 'oauth.relay_url', expect.anything())
    expect(sessionStorage.getItem(STEP_STORAGE_KEY)).toBeNull()
    expect(api.startInstall).not.toHaveBeenCalled()
  })

  it('Get the Jarvis agent offers this computer\'s build and waits for a new computer to come online', async () => {
    vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('Mozilla/5.0 (Macintosh; Intel Mac OS X 14_0) AppleWebKit/605.1.15')
    const old = { node_id: 'n-old', room: 'office', household_id: 'hh1', online: true, last_seen: null, last_seen_version: null, is_busy: false, node_kind: 'desktop', name: 'Old PC' }
    const nodes = vi.mocked(nodesApi.getNodeLiveness)
    nodes.mockResolvedValue([old])
    atStep('agent')
    renderWizard(false)
    expect(await screen.findByRole('heading', { name: 'Get the Jarvis agent' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Download for macOS' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /Install guide/ })).toHaveAttribute('target', '_blank')
    // A desktop that was already there gets no "is online" line, but it is online: Next (staging 12-29).
    await waitFor(() => expect(nodes).toHaveBeenCalled())
    expect(screen.queryByText(/is online|come online/)).toBeNull()
    expect(await screen.findByRole('button', { name: 'Next' })).toBeInTheDocument()

    nodes.mockResolvedValue([old, { ...old, node_id: 'n-new', name: 'Studio Mac', connected: false }])
    expect(await screen.findByText('Waiting for Studio Mac to come online', {}, { timeout: 5000 })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Next' })).toBeNull()
    expect(screen.getByRole('button', { name: 'Later' })).toBeInTheDocument()

    nodes.mockResolvedValue([old, { ...old, node_id: 'n-new', name: 'Studio Mac' }])
    expect(await screen.findByText('Studio Mac is online.', {}, { timeout: 5000 })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Later' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Next' }))
    expect(await screen.findByRole('heading', { name: 'Say hi to Jarvis' })).toBeInTheDocument()
    vi.restoreAllMocks()
  }, 15_000)

  // A10 rehearsal: a refused setup (a .local email → 422) blanked the whole form and showed
  // nothing, because the wizard unmounted while the auth call was in flight.
  it('What Jarvis can do keeps a relay already set and a stored choice', async () => {
    const all = await settings.getAllSettings()
    const cc = all.services[0]
    settings.getAllSettings.mockResolvedValue({
      ...all,
      services: [
        {
          ...cc,
          settings: cc.settings.map((s) =>
            s.key === 'oauth.relay_url'
              ? { ...s, value: 'https://relay.example.lan', from_db: true }
              : s.key === 'pantry.enabled'
                ? { ...s, from_db: true }
                : s,
          ),
        },
        ...all.services.slice(1),
      ],
    })
    atStep('can')
    renderWizard()
    // The operator turned the Pantry off before: it stays off.
    expect(await screen.findByRole('switch', { name: /Add-on store \(Pantry\)/ })).not.toBeChecked()
    expect(screen.getByRole('switch', { name: /Sign in with Google and Microsoft/ })).toBeChecked()
    fireEvent.click(screen.getByRole('button', { name: 'Next' }))
    expect(await screen.findByRole('heading', { name: 'Get the Jarvis agent' })).toBeInTheDocument()
    expect(settings.updateSetting).not.toHaveBeenCalledWith('cc', 'oauth.relay_url', expect.anything())
    expect(settings.updateSetting).not.toHaveBeenCalledWith('cc', 'pantry.enabled', expect.anything())
  })

  it('keeps the You form and shows why setup was refused', async () => {
    setSetupToken('tok')
    auth.setup.mockRejectedValueOnce(
      new AxiosError('Request failed with status code 422', 'ERR_BAD_REQUEST', undefined, undefined, {
        status: 422,
        statusText: 'Unprocessable Entity',
        headers: {},
        config: {} as InternalAxiosRequestConfig,
        data: { detail: [{ type: 'value_error', loc: ['body', 'email'], msg: 'value is not a valid email address: a special-use or reserved name.' }] },
      }),
    )
    renderWizard()
    await fillYou('op@jarvis.local')
    expect(await screen.findByRole('alert')).toHaveTextContent(/special-use or reserved name/)
    expect(screen.getByLabelText('Email')).toHaveValue('op@jarvis.local')
    expect(screen.getByLabelText('Your name')).toHaveValue('Op')

    fireEvent.change(screen.getByLabelText('Email'), { target: { value: 'op@example.com' } })
    fireEvent.click(screen.getByRole('button', { name: 'Next' }))
    await waitFor(() => expect(auth.setup).toHaveBeenLastCalledWith('op@example.com', 'password123', 'Op', 'tok'))
    expect(await screen.findByRole('heading', { name: 'Where should Jarvis do its thinking?' })).toBeInTheDocument()
  })

  it('a cloud brain: key check, an editable day, Advanced, then voice and memory download in the background', async () => {
    atStep('brain')
    api.putLabels.mockResolvedValue({ labels: [], voice: [], engines: [], proposal: {}, recommend: {}, warnings: null })
    renderWizard(false)
    fireEvent.change(await screen.findByLabelText('Paste your Claude key'), { target: { value: 'sk-ant-1' } })
    fireEvent.click(screen.getByRole('button', { name: 'Check key' }))
    expect(await screen.findByText('Key works.')).toBeInTheDocument()
    expect(brain.checkBrain).toHaveBeenCalledWith({ provider: 'claude', key: 'sk-ant-1' })

    // The cost card prices the stated day; Change these edits it.
    expect(await screen.findByText('$10')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Change these' }))
    fireEvent.change(screen.getByLabelText('Questions a day'), { target: { value: '30' } })
    expect(await screen.findByText('$30')).toBeInTheDocument()
    expect(brain.getBrainEstimate).toHaveBeenLastCalledWith('claude-sonnet-5-5', 'claude-haiku-5-5', { questions: 30, errands: 1, skills: 3 })

    // The technical part is folded under Advanced.
    expect(screen.getByText('Advanced: models, address, context size')).toBeInTheDocument()
    expect(screen.getByText('Model for working on its own')).not.toBeVisible()

    fireEvent.click(screen.getByRole('button', { name: 'Use Claude' }))
    await waitFor(() => expect(api.putLabels).toHaveBeenCalled())
    expect(await screen.findByRole('heading', { name: 'Your home' })).toBeInTheDocument()
    await waitFor(() => expect(api.startInstall).toHaveBeenCalledWith({ catalog_id: 'all-minilm-l6-v2', assign: ['embeddings'] }))
    expect(api.startInstall).toHaveBeenCalledWith({ catalog_id: 'whisper-small.en', assign: ['stt'] })
    const assigned = api.startInstall.mock.calls.flatMap(([r]) => r.assign ?? [])
    expect(assigned).not.toContain('live')
    expect(assigned).not.toContain('speaker')
  })

  it('How to get a key: four steps, the provider key page in a new tab, and the note on paying', async () => {
    atStep('brain')
    renderWizard(false)
    fireEvent.click(await screen.findByRole('button', { name: 'How to get a key' }))
    const dialog = await screen.findByRole('dialog', { name: 'How to get a Claude key' })
    expect(within(dialog).getAllByRole('listitem')).toHaveLength(4)
    expect(within(dialog).getByText(/separate from a Claude.ai subscription/)).toBeInTheDocument()
    const open = await within(dialog).findByRole('link', { name: 'Open the Claude Console' })
    expect(open).toHaveAttribute('href', 'https://platform.claude.com/settings/keys')
    expect(open).toHaveAttribute('target', '_blank')
    expect(open.getAttribute('rel')).toContain('noopener')
    fireEvent.keyDown(dialog, { key: 'Escape' })
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())

    fireEvent.click(screen.getByRole('button', { name: /^Gemini/ }))
    fireEvent.click(screen.getByRole('button', { name: 'How to get a key' }))
    const gemini = await screen.findByRole('dialog', { name: 'How to get a Gemini key' })
    expect(within(gemini).getByText(/Google may use what you send/)).toBeInTheDocument()
    expect(within(gemini).getByRole('link', { name: 'Open Google AI Studio' })).toHaveAttribute('href', 'https://aistudio.google.com/apikey')
  })

  it('checks this computer silently: nothing on a warning, a sentence with a fix on a failure', async () => {
    atStep('brain')
    renderWizard(false)
    await screen.findByRole('heading', { name: 'Where should Jarvis do its thinking?' })
    expect(screen.queryByText(/may not reach Jarvis/)).toBeNull()
  })

  it('shows a failed check as a problem, its commands under Advanced', async () => {
    vi.mocked(doctorApi.getDoctor).mockResolvedValue({
      status: 'fail',
      ran_at: '',
      checks: [{ name: 'firewall 10.0.0.0/24', status: 'fail', detail: 'blocked', fix: 'sudo ufw allow from 10.0.0.0/24' }],
    })
    atStep('brain')
    renderWizard(false)
    expect(await screen.findByText('Phones and speakers may not reach Jarvis yet')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Check again' })).toBeInTheDocument()
    expect(screen.getByText('sudo ufw allow from 10.0.0.0/24')).not.toBeVisible()
  })

  it('shows a background download that failed plainly, with its error and a way to try again', async () => {
    const install = { id: 9, model_id: 'kokoro', state: 'failed', phase: 'model', bytes_done: 0, bytes_total: 0, error: 'checksum mismatch' }
    atStep('home')
    auth.getSetupState.mockResolvedValue({ ...superState, jobs: jobs({ llm: 'ready', voice: 'failed' }, { voice: { install } }) })
    renderWizard(false)
    expect(await screen.findByText("A download didn't finish")).toBeInTheDocument()
    expect(screen.getByText('Voice: Download failed: checksum mismatch')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: "Try again on Jarvis's brain page" })).toHaveAttribute('href', '/admin/brain?job=voice')
  })

  it('says nothing while the background downloads are fine', async () => {
    atStep('home')
    auth.getSetupState.mockResolvedValue({ ...superState, jobs: jobs({ llm: 'ready', voice: 'downloading' }) })
    renderWizard(false)
    expect(await screen.findByRole('heading', { name: 'Your home' })).toBeInTheDocument()
    expect(screen.queryByText("A download didn't finish")).toBeNull()
  })

  // A10 F9: another tab or browser resumes where the install is.
  it('resumes in a new tab from the server state', async () => {
    signIn()
    auth.getSetupState.mockResolvedValue({ ...superState, models_configured: true, setup_completed: false, setup_step: 'home' })
    renderWizard(false)
    expect(await screen.findByRole('heading', { name: 'Your home' })).toBeInTheDocument()
    const steps = within(screen.getByRole('list', { name: 'Setup steps' })).getAllByRole('button')
    // Done steps carry a tick instead of their number.
    expect(steps.map((b) => b.textContent)).toEqual(['You', "Jarvis's brain", '3Your home', '4What Jarvis can do', '5Get the Jarvis agent', '6Say hi'])
    expect(steps[0]).toBeDisabled()
    expect(steps[1]).toBeEnabled()
    expect(steps[2]).toHaveAttribute('aria-current', 'step')
    expect(steps[3]).toBeDisabled()
    expect(steps[4]).toBeDisabled()
    expect(steps[5]).toBeDisabled()
  })

  // Home then picks Chat or, while something needs the operator, the dashboard (HomeRedirect).
  it('forwards home once setup was finished', async () => {
    signIn()
    auth.getSetupState.mockResolvedValue({ ...superState, setup_completed: true, setup_step: '' })
    renderWizard(false)
    expect(await screen.findByText('home page')).toBeInTheDocument()
  })
})
