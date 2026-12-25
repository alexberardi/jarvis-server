import { readFileSync } from 'node:fs'
import path from 'node:path'
import { describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom'
import { getAllSettings } from '@/api/settings'
import type { AggregatedSettingsResponse } from '@/types/settings'
import SettingsHomePage from './SettingsHomePage'

vi.mock('@/api/settings', async (orig) => ({
  ...(await orig<typeof import('@/api/settings')>()),
  getAllSettings: vi.fn(),
}))

const setting = (key: string, category: string, screen: string, description: string) => ({
  key, category, screen, description, value: '', value_type: 'string', from_db: false, is_secret: false, requires_reload: false,
})

const data = {
  services: [
    {
      service_name: 'cc', display_name: 'Command center', success: true, error: null, latency_ms: 3,
      settings: [
        setting('relay.url', 'relay', 'privacy', 'Where push notifications are relayed'),
        setting('web_search.enabled', 'web_search', 'privacy', 'Let Jarvis search the web'),
        setting('setup.step', 'setup', 'none', 'The wizard step reached'),
        setting('attention.quiet_hours', 'attention', 'home.notifications', 'Quiet hours for push'),
        setting('phone.inbound.enabled', 'phone_calls', 'phone_line', 'Answer calls'),
        setting('oauth.external_url', 'oauth', 'accounts', 'Public base URL for sign-ins'),
      ],
    },
    {
      service_name: 'llm', display_name: 'Models', success: true, error: null, latency_ms: 3,
      settings: [setting('llm.live.ctx', 'engine.live', 'brain', 'Relayed context size')],
    },
  ],
  total_services: 2, successful_services: 2, failed_services: 0,
} as unknown as AggregatedSettingsResponse

function Where() {
  const l = useLocation()
  return <p data-testid="where">{l.pathname + l.search}</p>
}

function renderHome() {
  vi.mocked(getAllSettings).mockResolvedValue(data)
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={['/admin/settings']}>
        <Routes>
          <Route path="/admin/settings" element={<SettingsHomePage />} />
          <Route path="*" element={<Where />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

describe('SettingsHomePage', () => {
  it('shows the groups, each a link to its screen, and no keys', () => {
    renderHome()
    expect(screen.getByRole('heading', { name: 'Settings', level: 1 })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /Jarvis's brain/ })).toHaveAttribute('href', '/admin/brain')
    expect(screen.getByRole('link', { name: /People/ })).toHaveAttribute('href', '/people')
    expect(screen.getByRole('link', { name: /Privacy/ })).toHaveAttribute('href', '/privacy')
    expect(screen.getByRole('link', { name: /Your home/ })).toHaveAttribute('href', '/household')
    expect(screen.getByRole('link', { name: /Notifications/ })).toHaveAttribute('href', '/household#notifications')
    expect(screen.getByRole('link', { name: /Use Jarvis in other apps/ })).toHaveAttribute('href', '/connectors')
    expect(screen.getByRole('link', { name: /Accounts/ })).toHaveAttribute('href', '/accounts')
    expect(screen.getByRole('link', { name: /Updates and health/ })).toHaveAttribute('href', '/admin/update')
    expect(screen.queryByText(/relay\.url/)).toBeNull()
  })

  it('opens a hit on its screen with Advanced unfolded', async () => {
    renderHome()
    fireEvent.change(screen.getByLabelText('Search settings'), { target: { value: 'llm.live.ctx' } })
    expect(await screen.findByText('No settings match')).toBeInTheDocument() // a model-label key
    fireEvent.change(screen.getByLabelText('Search settings'), { target: { value: 'quiet' } })
    const results = await screen.findByRole('list', { name: 'Matching settings' })
    expect(within(results).getByRole('link', { name: /Quiet hours/ })).toHaveAttribute(
      'href',
      '/household?advanced=home.notifications&q=attention.quiet_hours#notifications',
    )
    fireEvent.change(screen.getByLabelText('Search settings'), { target: { value: 'phone.inbound' } })
    const phone = await screen.findByRole('list', { name: 'Matching settings' })
    expect(within(phone).getByRole('link')).toHaveAttribute('href', '/admin/phone?advanced=phone_line&q=phone.inbound.enabled')
  })

  it("opens a setting of every server screen on that screen's page, never a raw settings page", async () => {
    // The server's screens (settings.Screens): a new one needs a page here before it ships.
    const go = readFileSync(path.resolve(process.cwd(), '../../internal/platform/settings/screens.go'), 'utf8')
    const screens = [...go.matchAll(/^\s*Screen\w+\s*=\s*"([^"]+)"/gm)].map((m) => m[1]).filter((s) => s !== 'none')
    expect(screens.length).toBeGreaterThan(10)
    vi.mocked(getAllSettings).mockResolvedValue({
      ...data,
      services: [{ ...data.services[0], settings: screens.map((s) => setting(`probe.${s}`, 'probe', s, 'probe')) }],
    } as AggregatedSettingsResponse)
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <QueryClientProvider client={qc}>
        <MemoryRouter initialEntries={['/admin/settings']}>
          <SettingsHomePage />
        </MemoryRouter>
      </QueryClientProvider>,
    )
    fireEvent.change(screen.getByLabelText('Search settings'), { target: { value: 'probe.' } })
    const results = await screen.findByRole('list', { name: 'Matching settings' })
    const hrefs = within(results).getAllByRole('link').map((a) => a.getAttribute('href') ?? '')
    expect(hrefs).toHaveLength(screens.length)
    for (const s of screens) expect(hrefs).toContainEqual(expect.stringContaining(`?advanced=${encodeURIComponent(s)}&q=probe.`))
    expect(hrefs.filter((h) => h.startsWith('/admin/settings'))).toEqual([])
  })

  it('opens an OAuth setting hit on Accounts with Advanced unfolded', async () => {
    renderHome()
    fireEvent.change(screen.getByLabelText('Search settings'), { target: { value: 'oauth.external' } })
    const results = await screen.findByRole('list', { name: 'Matching settings' })
    expect(within(results).getByRole('link')).toHaveAttribute('href', '/accounts?advanced=accounts&q=oauth.external_url')
  })

  it('finds a setting by its key and names its screen', async () => {
    renderHome()
    fireEvent.change(screen.getByLabelText('Search settings'), { target: { value: 'relay.url' } })
    const results = await screen.findByRole('list', { name: 'Matching settings' })
    const hit = within(results).getByRole('link', { name: /Where push notifications are relayed/ })
    expect(hit).toHaveTextContent('Privacy')
    expect(within(results).getAllByRole('link')).toHaveLength(1)
    fireEvent.click(hit)
    expect(screen.getByTestId('where')).toHaveTextContent('/privacy?advanced=privacy&q=relay.url')
  })

  it('finds by a word from the description, leaving out internal and model-label settings', async () => {
    renderHome()
    fireEvent.change(screen.getByLabelText('Search settings'), { target: { value: 'relay' } })
    const results = await screen.findByRole('list', { name: 'Matching settings' })
    expect(within(results).getAllByRole('link')).toHaveLength(1) // not llm.live.ctx ("Relayed")
    fireEvent.change(screen.getByLabelText('Search settings'), { target: { value: 'wizard' } })
    expect(await screen.findByText('No settings match')).toBeInTheDocument()
  })

  it('finds by the screen name', async () => {
    renderHome()
    fireEvent.change(screen.getByLabelText('Search settings'), { target: { value: 'privacy' } })
    const results = await screen.findByRole('list', { name: 'Matching settings' })
    expect(within(results).getAllByRole('link')).toHaveLength(2)
  })
})
