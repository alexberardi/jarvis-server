import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import type { AggregatedSettingsResponse } from '@/types/settings'
import PrivacyPage from './PrivacyPage'

const api = vi.hoisted(() => ({ getAllSettings: vi.fn(), updateSetting: vi.fn() }))
vi.mock('@/api/settings', async (orig) => ({ ...(await orig<typeof import('@/api/settings')>()), ...api }))
const household = vi.hoisted(() => ({ getHouseholdSettings: vi.fn(), putHouseholdSetting: vi.fn() }))
vi.mock('@/api/household', async (orig) => ({ ...(await orig<typeof import('@/api/household')>()), ...household }))
const auth = vi.hoisted(() => ({ superuser: true }))
vi.mock('@/hooks/useAuth', () => ({
  useAuth: () => ({
    activeHouseholdId: 'h1',
    households: [{ id: 'h1', name: 'Home', role: 'admin' }],
    state: { user: { id: 1, is_superuser: auth.superuser } },
  }),
}))

const row = (key: string, screen: string, value: unknown = false) => ({
  key, screen, value, category: 'x', value_type: 'bool', description: 'About it', from_db: false, is_secret: false, requires_reload: false,
})
const data = {
  services: [
    { service_name: 'cc', display_name: 'Command center', success: true, error: null, latency_ms: 1,
      settings: [row('web_scraping.allow_external', 'privacy'), row('goals.enabled', 'home.rules'), row('oauth.relay_url', 'accounts', '')] },
    { service_name: 'notifications', display_name: 'Notifications', success: true, error: null, latency_ms: 1,
      settings: [row('relay.url', 'privacy', '')] },
  ],
  total_services: 2, successful_services: 2, failed_services: 0,
} as unknown as AggregatedSettingsResponse

function renderPage(at = '/privacy') {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[at]}>
        <PrivacyPage />
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

describe('PrivacyPage', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    auth.superuser = true
    api.getAllSettings.mockResolvedValue(data)
    api.updateSetting.mockResolvedValue({})
    household.getHouseholdSettings.mockResolvedValue({ 'web_search.enabled': false })
    household.putHouseholdSetting.mockResolvedValue(undefined)
  })

  it('says what it is for, with plain switches for what Jarvis remembers and shares', async () => {
    renderPage()
    expect(screen.getByText('What Jarvis remembers about your home, and what it sends outside it.')).toBeInTheDocument()
    const remembers = screen.getByRole('region', { name: 'What Jarvis remembers' })
    expect(within(remembers).getByRole('switch', { name: 'Memory' })).toBeInTheDocument()
    expect(within(remembers).getByRole('switch', { name: 'Learn from conversations' })).toBeInTheDocument()
    const shares = screen.getByRole('region', { name: 'What Jarvis shares' })
    const web = within(shares).getByRole('switch', { name: 'Web search' })
    expect(within(shares).getByRole('switch', { name: 'Pantry' })).toBeInTheDocument()
    await vi.waitFor(() => expect(web).toBeEnabled())
    fireEvent.click(web)
    await vi.waitFor(() => expect(household.putHouseholdSetting).toHaveBeenCalledWith('h1', 'web_search.enabled', true))
  })

  it('turns phone notifications on through the push relay', async () => {
    renderPage()
    fireEvent.click(await screen.findByRole('switch', { name: 'Notifications on phones' }))
    await vi.waitFor(() => expect(api.updateSetting).toHaveBeenCalledWith('notifications', 'relay.url', 'https://relay.jarvisautomation.io'))
    expect(screen.queryByText(/relay\.jarvisautomation\.io/)).toBeNull() // no address outside Advanced
  })

  it('turns Google and Microsoft sign-in on through the relay', async () => {
    renderPage()
    fireEvent.click(await screen.findByRole('switch', { name: 'Sign in with Google and Microsoft' }))
    await vi.waitFor(() => expect(api.updateSetting).toHaveBeenCalledWith('cc', 'oauth.relay_url', 'https://relay.jarvisautomation.io'))
    expect(api.updateSetting).not.toHaveBeenCalledWith('notifications', 'relay.url', expect.anything())
  })

  it("keeps Advanced folded, with only Privacy's settings", async () => {
    renderPage()
    const advanced = screen.getByTestId('advanced-privacy')
    expect(advanced).not.toHaveAttribute('open')
    expect(await within(advanced).findByText('Command center')).toBeInTheDocument()
    fireEvent.click(within(advanced).getByRole('button', { name: /Command center/ }))
    expect(within(advanced).getByText('web_scraping.allow_external')).toBeInTheDocument()
    expect(within(advanced).queryByText('goals.enabled')).toBeNull()
  })

  it('a settings search hit opens Advanced on that setting', async () => {
    renderPage('/privacy?advanced=privacy&q=relay.url')
    const advanced = screen.getByTestId('advanced-privacy')
    expect(advanced).toHaveAttribute('open')
    expect(await within(advanced).findByText('relay.url')).toBeInTheDocument()
    expect(within(advanced).queryByText('Command center')).toBeNull()
  })

  it('a household admin who is not the superuser gets the switches but no push switch or settings', async () => {
    auth.superuser = false
    renderPage()
    expect(await screen.findByRole('switch', { name: 'Web search' })).toBeInTheDocument()
    expect(screen.queryByRole('switch', { name: 'Notifications on phones' })).toBeNull()
    expect(screen.queryByRole('switch', { name: 'Sign in with Google and Microsoft' })).toBeNull()
    expect(screen.queryByTestId('advanced-privacy')).toBeNull()
    expect(api.getAllSettings).not.toHaveBeenCalled()
  })
})
