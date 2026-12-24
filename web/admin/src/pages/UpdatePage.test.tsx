import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import { apiClient } from '@/api/client'
import { updateStatus, type UpdateInfo } from '@/api/update'
import { resetFeatures } from '@/lib/features'
import UpdateBanner from '@/components/dashboard/UpdateBanner'
import type { DoctorReport } from '@/api/doctor'
import UpdatePage from './UpdatePage'

vi.mock('@/hooks/useAuth', () => ({ useAuth: () => ({ state: { user: { id: 1, is_superuser: true } } }) }))

vi.mock('sonner', () => ({
  toast: Object.assign(vi.fn(), { success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn(), loading: vi.fn() }),
}))

function info(over: Partial<UpdateInfo>): UpdateInfo {
  return {
    updates_enabled: true,
    checked: true,
    reason: null,
    checked_at: '2026-10-07T12:00:00Z',
    current_version: 'v0.1.0',
    latest_version: 'v0.1.0',
    update_available: false,
    up_to_date: false,
    prerelease: false,
    release_url: null,
    release_notes: null,
    published_at: null,
    platform: 'linux-amd64',
    asset: null,
    checksums_url: null,
    install_command: null,
    install_hint: 'Download the release, verify it against SHA256SUMS and replace the binary.',
    ...over,
  }
}

let current: UpdateInfo
let applyStatus: unknown
const get = vi.spyOn(apiClient, 'get')
const post = vi.spyOn(apiClient, 'post')
const put = vi.spyOn(apiClient, 'put')

let doctor: DoctorReport

function renderPage(withBanner = false, at = '/admin/update') {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={[at]}>
        {withBanner && <UpdateBanner />}
        <UpdatePage />
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  resetFeatures()
  applyStatus = { job: null, pending: null, last: null, can_apply: true }
  doctor = { status: 'ok', ran_at: '', checks: [{ name: 'listening', status: 'ok', detail: 'jarvisd answers on all 5 TCP ports' }] }
  get.mockImplementation(async (url: string) => {
    if (url === '/api/doctor') return { data: doctor }
    if (url === '/api/settings/') return { data: settingsData }
    if (url === '/api/update') return { data: current }
    if (url === '/api/update/apply') {
      if (applyStatus instanceof Error) throw applyStatus
      return { data: applyStatus }
    }
    if (url === '/api/system/info') return { data: { started_at: 't0', version: 'v0.1.0' } }
    throw new Error(`unexpected GET ${url}`)
  })
})

describe('updates honesty rule (I1)', () => {
  it('derives the verdict from checked/up_to_date, never from update_available alone', () => {
    expect(updateStatus(info({ updates_enabled: false, checked: false }))).toBe('disabled')
    expect(updateStatus(info({ checked: false, reason: 'GitHub unreachable' }))).toBe('unchecked')
    expect(updateStatus(info({ up_to_date: true }))).toBe('up_to_date')
    expect(updateStatus(info({ update_available: true, latest_version: 'v0.2.0' }))).toBe('available')
    // A dev build: checked, but neither available nor up to date.
    expect(updateStatus(info({ reason: 'dev build' }))).toBe('unknown')
  })

  it('with checks off it says so and never claims up to date', async () => {
    current = info({ updates_enabled: false, checked: false, reason: 'Update checks are off', latest_version: null })
    renderPage(true)
    expect(await screen.findByText('Update checks are off')).toBeInTheDocument()
    expect(screen.queryByText(/up to date/i)).toBeNull()
    expect(screen.queryByRole('button', { name: /Check now/ })).toBeNull()
  })

  it('a failed check shows the reason, not up to date', async () => {
    current = info({ checked: false, reason: 'GitHub answered 503' })
    renderPage()
    expect(await screen.findByText("Couldn't check for updates")).toBeInTheDocument()
    expect(screen.getByText('GitHub answered 503')).toBeInTheDocument()
    expect(screen.queryByText(/up to date/i)).toBeNull()
  })

  it('a dev build has no verdict', async () => {
    current = info({ current_version: 'dev', reason: 'dev builds are not compared with releases', latest_version: 'v0.2.0' })
    renderPage()
    expect(await screen.findByText('No verdict for this build')).toBeInTheDocument()
    expect(screen.queryByText(/up to date/i)).toBeNull()
  })

  it('only a real comparable check says up to date', async () => {
    current = info({ up_to_date: true })
    renderPage()
    expect(await screen.findByText('Jarvis Automation is up to date')).toBeInTheDocument()
  })

  it('toggles the opt-in through PUT /api/update/settings', async () => {
    current = info({ updates_enabled: false, checked: false })
    put.mockResolvedValue({ data: info({ updates_enabled: true, checked: false, reason: 'not checked yet' }) })
    post.mockRejectedValue(new Error('GitHub unreachable'))
    renderPage()
    fireEvent.click(await screen.findByRole('switch', { name: 'Check for updates' }))
    await waitFor(() => expect(put).toHaveBeenCalledWith('/api/update/settings', { enabled: true }))
    // Turning checks on checks at once (A10b): no "Couldn't check … Not checked yet" in between.
    await waitFor(() => expect(post).toHaveBeenCalledWith('/api/update/check'))
    expect(await screen.findByText("Couldn't check for updates")).toBeInTheDocument()
  })

  it('turning checks on shows the verdict without pressing Check now', async () => {
    current = info({ updates_enabled: false, checked: false })
    put.mockResolvedValue({ data: info({ updates_enabled: true, checked: false, reason: 'Not checked yet.' }) })
    post.mockResolvedValue({ data: info({ up_to_date: true }) })
    renderPage()
    fireEvent.click(await screen.findByRole('switch', { name: 'Check for updates' }))
    expect(await screen.findByText('Jarvis Automation is up to date')).toBeInTheDocument()
  })

  it('turning checks off does not check', async () => {
    current = info({ up_to_date: true })
    put.mockResolvedValue({ data: info({ updates_enabled: false, checked: false }) })
    renderPage()
    fireEvent.click(await screen.findByRole('switch', { name: 'Check for updates' }))
    await waitFor(() => expect(put).toHaveBeenCalledWith('/api/update/settings', { enabled: false }))
    expect(post).not.toHaveBeenCalled()
  })

  it('up to date on a pre-release says so (A10b)', async () => {
    current = info({ up_to_date: true, current_version: 'v0.1.0-rc1', latest_version: 'v0.1.0-rc1', prerelease: true })
    renderPage()
    expect(await screen.findByText('Jarvis Automation is up to date')).toBeInTheDocument()
    expect(screen.getByText(/v0\.1\.0-rc1 is the latest pre-release/)).toBeInTheDocument()
  })
})

describe('update apply (AD5, feature-detected)', () => {
  it('shows the command, and hides Update now once the route answers 404', async () => {
    current = info({ update_available: true, latest_version: 'v0.2.0', install_command: 'curl -fsSLo install.sh https://x/install.sh && sh install.sh' })
    vi.spyOn(window, 'confirm').mockReturnValue(true)
    post.mockRejectedValue(
      Object.assign(new Error('404'), { isAxiosError: true, response: { status: 404, data: { detail: 'Not found' } } }),
    )
    renderPage(true)
    // Both the dashboard banner and the page say so.
    expect(await screen.findByText('jarvisd v0.2.0 is available')).toBeInTheDocument()
    expect(screen.getByText('Jarvis Automation v0.2.0 is available')).toBeInTheDocument()
    expect(screen.getByText('curl -fsSLo install.sh https://x/install.sh && sh install.sh')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: /Update now/ }))
    await waitFor(() => expect(post).toHaveBeenCalledWith('/api/update/apply', { version: 'v0.2.0' }))
    await waitFor(() => expect(screen.queryByRole('button', { name: /Update now/ })).toBeNull())
  })

  it('a 409 shows what to run instead', async () => {
    current = info({ update_available: true, latest_version: 'v0.2.0' })
    vi.spyOn(window, 'confirm').mockReturnValue(true)
    post.mockRejectedValue(
      Object.assign(new Error('409'), {
        isAxiosError: true,
        response: { status: 409, data: { detail: 'jarvisd is not supervised', command: 'sudo systemctl restart jarvisd' } },
      }),
    )
    renderPage()
    fireEvent.click(await screen.findByRole('button', { name: /Update now/ }))
    expect(await screen.findByText('jarvisd is not supervised')).toBeInTheDocument()
    expect(screen.getByText('sudo systemctl restart jarvisd')).toBeInTheDocument()
  })
})

describe('last upgrade (#109)', () => {
  it('a rollback that restored the database says which writes were discarded', async () => {
    current = info({ up_to_date: true })
    const since = '2026-10-17T14:03:05Z'
    applyStatus = {
      job: null,
      pending: null,
      can_apply: true,
      last: {
        outcome: 'rolled_back',
        from_version: 'v0.1.0',
        to_version: 'v0.2.0',
        reason: 'health gate: no /health within 120s',
        db_restored: true,
        data_since: since,
        at: '2026-10-17T14:09:00Z',
      },
    }
    renderPage()
    expect(await screen.findByText(/The update to v0\.2\.0 was rolled back to v0\.1\.0/)).toBeInTheDocument()
    expect(screen.getByText(/health gate: no \/health within 120s/)).toBeInTheDocument()
    expect(
      screen.getByText(`Data written since ${new Date(since).toLocaleString()} was rolled back with the database.`, { exact: false }),
    ).toBeInTheDocument()
  })

  it('a rollback that kept the database says so', async () => {
    current = info({ up_to_date: true })
    applyStatus = {
      job: null,
      pending: null,
      can_apply: true,
      last: { outcome: 'rolled_back', from_version: 'v0.1.0', to_version: 'v0.2.0', reason: 'failed to start', at: '2026-10-17T14:09:00Z' },
    }
    renderPage()
    expect(await screen.findByText(/The update to v0\.2\.0 was rolled back/)).toBeInTheDocument()
    expect(screen.getByText(/The database was kept/)).toBeInTheDocument()
    expect(screen.queryByText(/Data written since/)).toBeNull()
  })

  it('shows nothing when there is no last upgrade or the route is missing (older jarvisd)', async () => {
    current = info({ up_to_date: true })
    applyStatus = Object.assign(new Error('404'), { isAxiosError: true, response: { status: 404, data: { detail: 'Not found' } } })
    renderPage()
    expect(await screen.findByText('Jarvis Automation is up to date')).toBeInTheDocument()
    await waitFor(() => expect(get).toHaveBeenCalledWith('/api/update/apply'))
    expect(screen.queryByTestId('last-upgrade')).toBeNull()
  })
})

const row = (key: string, screen: string) => ({
  key, screen, category: 'x', value: true, value_type: 'bool', description: 'About it', from_db: false, is_secret: false, requires_reload: false,
})
const settingsData = {
  services: [{ service_name: 'admin', display_name: 'Admin', success: true, error: null, latency_ms: 1,
    settings: [row('updates.enabled', 'updates'), row('memory.enabled', 'privacy')] }],
  total_services: 1, successful_services: 1, failed_services: 0,
}

describe('Updates and health (SIMPLE-SETUP)', () => {
  it('says the health in a sentence and keeps the checks, settings, logs and traces folded under Advanced', async () => {
    current = info({ up_to_date: true })
    renderPage()
    expect(screen.getByRole('heading', { name: 'Updates and health', level: 1 })).toBeInTheDocument()
    expect(await screen.findByText('Everything is working')).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: 'Show me how to fix it' })).toBeNull()
    const advanced = screen.getByTestId('advanced-updates')
    expect(advanced).not.toHaveAttribute('open')
    expect(within(advanced).getByRole('link', { name: 'Logs' })).toHaveAttribute('href', '/admin/logs')
    expect(within(advanced).getByRole('link', { name: 'Traces' })).toHaveAttribute('href', '/admin/traces')
    expect(await within(advanced).findByText('Admin')).toBeInTheDocument() // the updates settings, closed
  })

  it('a problem is a sentence and a button that unfolds the fix', async () => {
    current = info({ up_to_date: true })
    doctor = { status: 'fail', ran_at: '', checks: [{ name: 'firewall', status: 'fail', detail: 'ufw blocks 17700', fix: 'sudo ufw allow 17700' }] }
    renderPage()
    expect(await screen.findByText('Other devices may not reach Jarvis')).toBeInTheDocument()
    expect(screen.queryByText('sudo ufw allow 17700')).not.toBeVisible()
    fireEvent.click(screen.getByRole('link', { name: 'Show me how to fix it' }))
    await waitFor(() => expect(screen.getByTestId('advanced-updates')).toHaveAttribute('open'))
  })

  it('a settings search hit opens Advanced on just that setting', async () => {
    current = info({ up_to_date: true })
    renderPage(false, '/admin/update?advanced=updates&q=updates.enabled')
    const advanced = screen.getByTestId('advanced-updates')
    expect(advanced).toHaveAttribute('open')
    expect(await within(advanced).findByText('updates.enabled')).toBeInTheDocument()
    expect(within(advanced).queryByText('memory.enabled')).toBeNull()
  })
})
