import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { AxiosError, type AxiosResponse } from 'axios'
import { MemoryRouter } from 'react-router-dom'
import type { AggregatedSettingsResponse } from '@/types/settings'
import { plainScopes } from '@/lib/scopes'
import AccountsPage from './AccountsPage'

const api = vi.hoisted(() => ({
  listAccounts: vi.fn(), accountSignIn: vi.fn(), accountSignOut: vi.fn(), accountSetHome: vi.fn(), getPendingAccount: vi.fn(), confirmAccount: vi.fn(), cancelAccount: vi.fn(),
}))
vi.mock('@/api/accounts', async (orig) => ({ ...(await orig<typeof import('@/api/accounts')>()), ...api }))
const settings = vi.hoisted(() => ({ getAllSettings: vi.fn(), updateSetting: vi.fn() }))
vi.mock('@/api/settings', async (orig) => ({ ...(await orig<typeof import('@/api/settings')>()), ...settings }))
const household = vi.hoisted(() => ({ putHouseholdSetting: vi.fn() }))
vi.mock('@/api/household', async (orig) => ({ ...(await orig<typeof import('@/api/household')>()), ...household }))
const store = vi.hoisted(() => ({ browseStore: vi.fn() }))
vi.mock('@/api/store', async (orig) => ({ ...(await orig<typeof import('@/api/store')>()), ...store }))
vi.mock('@/components/store/InstallDialog', () => ({ default: ({ names, label }: { names: string[]; label: string }) => <div role="dialog">install {label} {names.join()}</div> }))
const toast = vi.hoisted(() => Object.assign(vi.fn(), { error: vi.fn(), success: vi.fn() }))
vi.mock('@/components/ui', async (orig) => ({ ...(await orig<typeof import('@/components/ui')>()), toast }))
const auth = vi.hoisted(() => ({ superuser: false, role: 'member' }))
vi.mock('@/hooks/useAuth', () => ({
  useAuth: () => ({ activeHouseholdId: 'h1', households: [{ id: 'h1', name: 'Home', role: auth.role }], state: { user: { id: 7, is_superuser: auth.superuser } } }),
}))

const acct = (over: Record<string, unknown>) => ({
  provider: 'google', label: 'Google', ready: true, signed_in: false, email: '', scopes: [], needs_more: false,
  callback_url: 'https://jarvis.example/cc/api/v0/accounts/oauth/callback', public: false, home_account: false, home: false, home_set: false, package_scopes: [], ...over,
})

const row = (key: string) => ({ key, screen: 'accounts', value: '', category: 'oauth', value_type: 'string', description: 'An OAuth address', from_db: false, is_secret: false, requires_reload: false })
const allSettings = {
  services: [{ service_name: 'cc', display_name: 'Command center', success: true, error: null, latency_ms: 1, settings: [row('oauth.relay_url'), row('oauth.external_url')] }],
  total_services: 1, successful_services: 1, failed_services: 0,
} as unknown as AggregatedSettingsResponse

function renderPage(at = '/accounts') {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[at]}>
        <AccountsPage />
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

const rowOf = async (name: string) => (await screen.findByText(name)).closest('li') as HTMLElement

describe('plainScopes', () => {
  it('names what a sign-in grants in plain words, leaving out who signed in', () => {
    expect(plainScopes(['openid', 'email', 'https://www.googleapis.com/auth/gmail.readonly', 'https://www.googleapis.com/auth/calendar'])).toBe('email, calendar')
    expect(plainScopes(['openid', 'offline_access', 'Mail.Read', 'Files.Read', 'https://example.com/odd'])).toBe('email, files, more')
    expect(plainScopes(['openid', 'email'])).toBe('')
  })
})

describe('AccountsPage', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    auth.superuser = false
    auth.role = 'member'
    settings.getAllSettings.mockResolvedValue(allSettings)
    api.listAccounts.mockResolvedValue([
      acct({ signed_in: true, email: 'sam@gmail.com', scopes: ['openid', 'email', 'https://www.googleapis.com/auth/calendar'] }),
      acct({ provider: 'microsoft', label: 'Microsoft' }),
    ])
  })

  it('shows a signed-in account with what it grants, and signs out after asking', async () => {
    api.accountSignOut.mockResolvedValue(undefined)
    renderPage()
    expect(screen.getByText('Services Jarvis signs in to for you. Each person connects their own.')).toBeInTheDocument()
    const google = await rowOf('Google')
    expect(within(google).getByText('sam@gmail.com · calendar')).toBeInTheDocument()
    fireEvent.click(within(google).getByRole('button', { name: 'Sign out of Google' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Sign out' }))
    await waitFor(() => expect(api.accountSignOut).toHaveBeenCalledWith('h1', 'google'))
    expect(toast).toHaveBeenCalledWith('Signed out of Google')
  })

  it('says what each sign-in is used for, and before a sign-in what it would be (item 254)', async () => {
    api.listAccounts.mockResolvedValue([
      acct({ signed_in: true, email: 'sam@gmail.com', scopes: ['https://www.googleapis.com/auth/calendar'], used_for: ['Calendar'] }),
      acct({ provider: 'microsoft', label: 'Microsoft', used_for: ['Calendar', 'Email'] }),
    ])
    renderPage()
    expect(within(await rowOf('Google')).getByText('sam@gmail.com · Used for: Calendar')).toBeInTheDocument()
    expect(within(await rowOf('Microsoft')).getByText('Not signed in · Used for: Calendar, Email')).toBeInTheDocument()
  })

  it('signs in from a window opened in the click', async () => {
    const win = { opener: {}, location: { href: '' }, close: vi.fn(), closed: false }
    vi.spyOn(window, 'open').mockReturnValue(win as unknown as Window)
    api.accountSignIn.mockResolvedValue('https://accounts.google.com/o/oauth2/v2/auth?x=1')
    renderPage()
    const ms = await rowOf('Microsoft')
    expect(within(ms).getByText('Not signed in')).toBeInTheDocument()
    fireEvent.click(within(ms).getByRole('button', { name: 'Continue with Microsoft' }))
    await waitFor(() => expect(win.location.href).toBe('https://accounts.google.com/o/oauth2/v2/auth?x=1'))
    expect(api.accountSignIn).toHaveBeenCalledWith('h1', 'microsoft', undefined)
    expect(win.opener).toBeNull()
  })

  it('asks to sign in again when an add-on needs more access', async () => {
    api.listAccounts.mockResolvedValue([acct({ signed_in: true, email: 'sam@gmail.com', needs_more: true })])
    renderPage()
    const google = await rowOf('Google')
    expect(within(google).getByText('sam@gmail.com · an add-on needs more access')).toBeInTheDocument()
    expect(within(google).getByRole('button', { name: 'Sign in to Google again' })).toBeInTheDocument()
  })

  it('says Google sign-in is coming soon to a member, with no button', async () => {
    api.listAccounts.mockResolvedValue([acct({ ready: false })])
    renderPage()
    const google = await rowOf('Google')
    expect(within(google).getByText('Google sign-in is coming soon')).toBeInTheDocument()
    expect(within(google).queryByRole('button')).toBeNull()
    expect(screen.queryByTestId('advanced-accounts')).toBeNull() // a member has nothing under Advanced
  })

  it("never shows an admin a client ID form on the Google row: their own app is under Advanced, saved to the household's settings", async () => {
    auth.role = 'admin'
    household.putHouseholdSetting.mockResolvedValue(undefined)
    api.listAccounts.mockResolvedValue([acct({ ready: false }), acct({ provider: 'microsoft', label: 'Microsoft', ready: false })])
    renderPage()
    const google = await rowOf('Google')
    expect(within(google).getByText('Google sign-in is coming soon')).toBeInTheDocument()
    expect(within(google).queryByRole('button')).toBeNull()
    expect(within(await rowOf('Microsoft')).getByText('Microsoft sign-in is coming soon')).toBeInTheDocument()
    const adv = screen.getByTestId('advanced-accounts')
    expect(within(adv).getByText('https://jarvis.example/cc/api/v0/accounts/oauth/callback')).toBeInTheDocument()
    expect(within(adv).getByRole('button', { name: 'Use your own Microsoft app' })).toBeInTheDocument()
    fireEvent.click(within(adv).getByRole('button', { name: 'Use your own Google app' }))
    const dialog = await screen.findByRole('dialog', { name: 'Use your own Google app' })
    expect(within(dialog).getByRole('link', { name: /Google Cloud credentials/ })).toHaveAttribute('href', 'https://console.cloud.google.com/apis/credentials')
    expect(within(dialog).getByTestId('setup-redirect')).toHaveTextContent('https://jarvis.example/cc/api/v0/accounts/oauth/callback')
    const save = within(dialog).getByRole('button', { name: 'Save' })
    fireEvent.change(within(dialog).getByLabelText('Client ID'), { target: { value: ' fake-id ' } })
    expect(save).toBeDisabled() // Google needs the secret too
    fireEvent.change(within(dialog).getByLabelText('Client secret'), { target: { value: 'fake-secret' } })
    api.listAccounts.mockResolvedValue([acct({ ready: true })])
    fireEvent.click(save)
    await waitFor(() => expect(household.putHouseholdSetting).toHaveBeenCalledWith('h1', 'accounts.google.client_id', 'fake-id'))
    expect(household.putHouseholdSetting).toHaveBeenCalledWith('h1', 'accounts.google.client_secret', 'fake-secret')
    expect(settings.updateSetting).not.toHaveBeenCalled()
    expect(await within(await rowOf('Google')).findByRole('button', { name: 'Continue with Google' })).toBeInTheDocument()
    expect(screen.queryByRole('dialog', { name: 'Use your own Google app' })).toBeNull()
  })

  it('sets up Spotify with a client ID alone, through the admin settings API for a superuser who is not a household admin', async () => {
    auth.superuser = true
    settings.updateSetting.mockResolvedValue({})
    api.listAccounts.mockResolvedValue([acct({ provider: 'spotify', label: 'Spotify', public: true, ready: false })])
    renderPage()
    fireEvent.click(within(await rowOf('Spotify')).getByRole('button', { name: 'Set up Spotify sign-in' }))
    const dialog = await screen.findByRole('dialog', { name: 'Set up Spotify sign-in' })
    expect(within(dialog).queryByLabelText('Client secret')).toBeNull()
    fireEvent.change(within(dialog).getByLabelText('Client ID'), { target: { value: 'spot-id' } })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(settings.updateSetting).toHaveBeenCalledWith('cc', 'accounts.spotify.client_id', 'spot-id', 'h1'))
    expect(settings.updateSetting).toHaveBeenCalledTimes(1)
    expect(household.putHouseholdSetting).not.toHaveBeenCalled()
  })

  it('keeps the set-up dialog open with the error when saving fails', async () => {
    auth.role = 'admin'
    household.putHouseholdSetting.mockRejectedValue(new Error('nope'))
    api.listAccounts.mockResolvedValue([acct({ provider: 'microsoft', label: 'Microsoft', ready: false })])
    renderPage()
    fireEvent.click(await screen.findByRole('button', { name: 'Use your own Microsoft app' }))
    const dialog = await screen.findByRole('dialog', { name: 'Use your own Microsoft app' })
    fireEvent.change(within(dialog).getByLabelText('Client ID'), { target: { value: 'id' } })
    fireEvent.change(within(dialog).getByLabelText('Client secret'), { target: { value: 'secret' } })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(toast.error).toHaveBeenCalled())
    expect(screen.getByRole('dialog', { name: 'Use your own Microsoft app' })).toBeInTheDocument()
  })

  it('shows the 409 not-set-up answer and reloads the list', async () => {
    const win = { opener: {}, location: { href: '' }, close: vi.fn(), closed: false }
    vi.spyOn(window, 'open').mockReturnValue(win as unknown as Window)
    const detail = "Microsoft sign-in isn't set up yet. An admin can set it up under Accounts > Advanced."
    api.accountSignIn.mockRejectedValue(
      new AxiosError('conflict', '409', undefined, undefined, { status: 409, data: { detail, code: 'account_provider_not_set_up' } } as AxiosResponse),
    )
    renderPage()
    fireEvent.click(within(await rowOf('Microsoft')).getByRole('button', { name: 'Continue with Microsoft' }))
    await waitFor(() => expect(toast.error).toHaveBeenCalledWith(detail))
    expect(win.close).toHaveBeenCalled()
    await waitFor(() => expect(api.listAccounts).toHaveBeenCalledTimes(2))
  })

  it('links a finished sign-in only when the member confirms it', async () => {
    api.getPendingAccount.mockResolvedValue({ provider: 'google', label: 'Google', email: 'sam@gmail.com', user: 'sam@home.example', household: 'Home' })
    api.confirmAccount.mockResolvedValue(undefined)
    renderPage('/accounts?confirm=c1')
    expect(await screen.findByText('Link sam@gmail.com to sam@home.example in Home?')).toBeInTheDocument()
    expect(api.confirmAccount).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: 'Link' }))
    await waitFor(() => expect(api.confirmAccount).toHaveBeenCalledWith('h1', 'c1'))
    expect(toast).toHaveBeenCalledWith('Signed in with Google')
    await waitFor(() => expect(screen.queryByText(/^Link sam@gmail.com/)).toBeNull())
  })

  it('offers the add-ons that use the account just signed in, installed ones as On', async () => {
    auth.superuser = true
    api.getPendingAccount.mockResolvedValueOnce({ provider: 'microsoft', label: 'Microsoft', email: 'sam@outlook.com', user: 'sam@home.example', household: 'Home' })
    // once linked the sign-in is no longer waiting: a refetch of it would toast "expired"
    api.getPendingAccount.mockRejectedValue(new AxiosError('gone', '404', undefined, undefined, { status: 404, data: { code: 'not_found' } } as AxiosResponse))
    api.confirmAccount.mockResolvedValue(undefined)
    api.listAccounts.mockResolvedValue([
      acct({ provider: 'microsoft', label: 'Microsoft', signed_in: true, package_scopes: [{ scope: 'Mail.Read', package: 'get_email' }] }),
    ])
    const pkg = (command_name: string, display_name: string, sign_ins: { provider: string }[]) =>
      ({ command_name, display_name, description: `${display_name} things`, author: null, latest_version: '1.0.0', categories: [], verified: true, sign_ins })
    store.browseStore.mockResolvedValue([
      pkg('get_calendar_events', 'Calendar', [{ provider: 'microsoft' }, { provider: 'google' }]),
      pkg('get_email', 'Email', [{ provider: 'microsoft' }]),
      pkg('get_news', 'News', []), // a store that ignores ?provider=
    ])
    renderPage('/accounts?confirm=c1')
    fireEvent.click(await screen.findByRole('button', { name: 'Link' }))
    const offer = await screen.findByRole('list', { name: 'Use your Microsoft account with' })
    expect(store.browseStore).toHaveBeenCalledWith('h1', '', undefined, 'microsoft')
    expect(screen.getByText('Use your Microsoft account with:')).toBeInTheDocument()
    expect(within(offer).queryByText('News')).toBeNull()
    expect(within(within(offer).getByText('Email').closest('li')!).getByText('On')).toBeInTheDocument()
    fireEvent.click(within(offer).getByRole('button', { name: 'Install Calendar' }))
    expect(screen.getByText('install Calendar get_calendar_events')).toBeInTheDocument()
    expect(toast.error).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: 'Not now' }))
    expect(screen.queryByRole('list', { name: 'Use your Microsoft account with' })).toBeNull()
  })

  it('offers Connect Gmail for Email after a Google sign-in', async () => {
    auth.superuser = true
    api.getPendingAccount.mockResolvedValueOnce({ provider: 'google', label: 'Google', email: 'sam@gmail.com', user: 'sam@home.example', household: 'Home' })
    api.getPendingAccount.mockRejectedValue(new AxiosError('gone', '404', undefined, undefined, { status: 404, data: { code: 'not_found' } } as AxiosResponse))
    api.confirmAccount.mockResolvedValue(undefined)
    api.accountSignIn.mockResolvedValue('https://accounts.google.com/o/oauth2/v2/auth?scope=gmail')
    const win = { closed: false, close: vi.fn(), location: { href: '' }, opener: {} }
    vi.spyOn(window, 'open').mockReturnValue(win as unknown as Window)
    api.listAccounts.mockResolvedValue([
      acct({ provider: 'google', label: 'Google', signed_in: true, gmail_connectable: true,
        package_scopes: [{ scope: 'https://www.googleapis.com/auth/gmail.readonly', package: 'email' }] }),
    ])
    store.browseStore.mockResolvedValue([{ command_name: 'email', display_name: 'Email', description: '', author: null, latest_version: '1', categories: [], verified: true, sign_ins: [{ provider: 'google' }] }])
    renderPage('/accounts?confirm=c1')
    fireEvent.click(await screen.findByRole('button', { name: 'Link' }))
    const offer = await screen.findByRole('list', { name: 'Use your Google account with' })
    fireEvent.click(await within(offer).findByRole('button', { name: 'Connect Gmail' }))
    await waitFor(() => expect(win.location.href).toBe('https://accounts.google.com/o/oauth2/v2/auth?scope=gmail'))
    expect(api.accountSignIn).toHaveBeenCalledWith('h1', 'google', 'email')
  })

  it('offers a member nothing: the web Store is for superusers, members get it in the app', async () => {
    api.getPendingAccount.mockResolvedValue({ provider: 'google', label: 'Google', email: 'sam@gmail.com', user: 'sam@home.example', household: 'Home' })
    api.confirmAccount.mockResolvedValue(undefined)
    api.listAccounts.mockResolvedValue([acct({ provider: 'google', label: 'Google', signed_in: true })])
    store.browseStore.mockResolvedValue([{ command_name: 'c', display_name: 'Calendar', description: '', author: null, latest_version: '1', categories: [], verified: true, sign_ins: [{ provider: 'google' }] }])
    renderPage('/accounts?confirm=c1')
    fireEvent.click(await screen.findByRole('button', { name: 'Link' }))
    await waitFor(() => expect(api.confirmAccount).toHaveBeenCalled())
    await waitFor(() => expect(api.listAccounts).toHaveBeenCalledTimes(2))
    expect(screen.queryByText('Use your Google account with:')).toBeNull()
    expect(store.browseStore).not.toHaveBeenCalled()
  })

  it('offers nothing after a sign-in when the store cannot be read', async () => {
    auth.superuser = true
    api.getPendingAccount.mockResolvedValue({ provider: 'google', label: 'Google', email: 'sam@gmail.com', user: 'sam@home.example', household: 'Home' })
    api.confirmAccount.mockResolvedValue(undefined)
    store.browseStore.mockRejectedValue(new AxiosError('bad gateway', '502', undefined, undefined, { status: 502, data: {} } as AxiosResponse))
    renderPage('/accounts?confirm=c1')
    fireEvent.click(await screen.findByRole('button', { name: 'Link' }))
    await waitFor(() => expect(store.browseStore).toHaveBeenCalled())
    expect(screen.queryByText('Use your Google account with:')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Turn on Pantry' })).toBeNull()
    expect(toast.error).not.toHaveBeenCalled()
  })

  it('says the Pantry is off after a sign-in, and Turn on Pantry brings the offer', async () => {
    auth.superuser = true
    auth.role = 'admin'
    api.getPendingAccount.mockResolvedValue({ provider: 'google', label: 'Google', email: 'sam@gmail.com', user: 'sam@home.example', household: 'Home' })
    api.confirmAccount.mockResolvedValue(undefined)
    api.listAccounts.mockResolvedValue([acct({ provider: 'google', label: 'Google', signed_in: true })])
    household.putHouseholdSetting.mockResolvedValue(undefined)
    // Off until the household switch is written.
    store.browseStore.mockImplementation(async () => {
      if (household.putHouseholdSetting.mock.calls.length === 0)
        throw new AxiosError('forbidden', '403', undefined, undefined, { status: 403, data: { code: 'pantry_disabled' } } as AxiosResponse)
      return [{ command_name: 'c', display_name: 'Calendar', description: '', author: null, latest_version: '1', categories: [], verified: true, sign_ins: [{ provider: 'google' }] }]
    })
    renderPage('/accounts?confirm=c1')
    fireEvent.click(await screen.findByRole('button', { name: 'Link' }))
    expect(await screen.findByText(/The Pantry add-on store is off/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Turn on Pantry' }))
    await waitFor(() => expect(household.putHouseholdSetting).toHaveBeenCalledWith('h1', 'pantry.enabled', true))
    expect(await screen.findByText('Use your Google account with:')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Install Calendar' })).toBeInTheDocument()
  })

  it("turns on the Pantry through the admin settings API for a superuser who isn't a household admin", async () => {
    auth.superuser = true
    api.getPendingAccount.mockResolvedValue({ provider: 'google', label: 'Google', email: 'sam@gmail.com', user: 'sam@home.example', household: 'Home' })
    api.confirmAccount.mockResolvedValue(undefined)
    api.listAccounts.mockResolvedValue([acct({ provider: 'google', label: 'Google', signed_in: true })])
    settings.updateSetting.mockResolvedValue({})
    store.browseStore.mockImplementation(async () => {
      if (settings.updateSetting.mock.calls.length === 0)
        throw new AxiosError('forbidden', '403', undefined, undefined, { status: 403, data: { code: 'pantry_disabled' } } as AxiosResponse)
      return [{ command_name: 'c', display_name: 'Calendar', description: '', author: null, latest_version: '1', categories: [], verified: true, sign_ins: [{ provider: 'google' }] }]
    })
    renderPage('/accounts?confirm=c1')
    fireEvent.click(await screen.findByRole('button', { name: 'Link' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Turn on Pantry' }))
    await waitFor(() => expect(settings.updateSetting).toHaveBeenCalledWith('cc', 'pantry.enabled', true, 'h1'))
    expect(household.putHouseholdSetting).not.toHaveBeenCalled()
    expect(await screen.findByRole('button', { name: 'Install Calendar' })).toBeInTheDocument()
  })

  it('cancels a finished sign-in the member does not recognise', async () => {
    api.getPendingAccount.mockResolvedValue({ provider: 'google', label: 'Google', email: 'sam@gmail.com', user: 'sam@home.example', household: 'Home' })
    api.cancelAccount.mockResolvedValue(undefined)
    renderPage('/accounts?confirm=c1')
    fireEvent.click(await screen.findByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(api.cancelAccount).toHaveBeenCalledWith('h1', 'c1'))
    expect(api.confirmAccount).not.toHaveBeenCalled()
  })

  it("says so when the sign-in was someone else's", async () => {
    const detail = "Someone else started this sign-in, so it wasn't linked to you. Start your own from Accounts."
    api.getPendingAccount.mockRejectedValue(new AxiosError('forbidden', '403', undefined, undefined, { status: 403, data: { detail } } as AxiosResponse))
    renderPage('/accounts?confirm=c1')
    await waitFor(() => expect(toast.error).toHaveBeenCalledWith(detail))
    expect(screen.queryByRole('button', { name: 'Link' })).toBeNull()
  })

  it('folds the client IDs, relay URLs and redirect URL under Advanced for a superuser', async () => {
    auth.superuser = true
    api.listAccounts.mockResolvedValue([acct({ ready: false })])
    renderPage('/accounts?advanced=accounts')
    await rowOf('Google')
    const adv = await screen.findByTestId('advanced-accounts')
    expect(adv).toHaveAttribute('open')
    expect(within(adv).getByText('https://jarvis.example/cc/api/v0/accounts/oauth/callback')).toBeInTheDocument()
    fireEvent.click(await within(adv).findByRole('button', { name: /Command center/ }))
    expect(within(adv).getByText('oauth.relay_url')).toBeInTheDocument()
    expect(within(adv).getByText('oauth.external_url')).toBeInTheDocument()
  })

  const spotify = (over: Record<string, unknown>) =>
    acct({ provider: 'spotify', label: 'Spotify', public: true, home_account: true, callback_url: 'https://relay.example/oauth/bounce', ...over })

  it("tells a member without Spotify that speakers use the home's account, and Spotify's 25-person limit", async () => {
    api.listAccounts.mockResolvedValue([spotify({ home_set: true })])
    renderPage()
    const row = await rowOf('Spotify')
    expect(within(row).getByText("Not signed in · speakers use the home's account for you")).toBeInTheDocument()
    expect(within(row).getByRole('button', { name: 'Sign in to Spotify' })).toBeInTheDocument()
    expect(screen.getByText(/only the people your home has added to its Spotify app, up to 25/)).toBeInTheDocument()
    expect(within(row).queryByRole('button', { name: 'Use for the home' })).toBeNull()
  })

  it("lets an admin make their own Spotify the home's, and stop", async () => {
    auth.role = 'admin'
    api.accountSetHome.mockResolvedValue(undefined)
    api.listAccounts
      .mockResolvedValueOnce([spotify({ signed_in: true, email: 'Sam' })])
      .mockResolvedValue([spotify({ signed_in: true, email: 'Sam', home: true, home_set: true })])
    renderPage()
    let row = await rowOf('Spotify')
    expect(screen.queryByText(/up to 25/)).toBeNull() // signed in: Spotify let them in
    fireEvent.click(within(row).getByRole('button', { name: 'Use for the home' }))
    await waitFor(() => expect(api.accountSetHome).toHaveBeenCalledWith('h1', 'spotify', true))
    expect(toast).toHaveBeenCalledWith("Speakers now use your Spotify for anyone who hasn't signed in")

    await waitFor(async () => expect(within(await rowOf('Spotify')).getByText("Sam · the home's account")).toBeInTheDocument())
    row = await rowOf('Spotify')
    fireEvent.click(within(row).getByRole('button', { name: 'Stop using for the home' }))
    await waitFor(() => expect(api.accountSetHome).toHaveBeenCalledWith('h1', 'spotify', false))
  })

  it("shows a superuser Spotify's redirect URL and client ID under Advanced", async () => {
    auth.superuser = true
    api.listAccounts.mockResolvedValue([acct({}), spotify({ ready: false })])
    renderPage('/accounts?advanced=accounts')
    const adv = await screen.findByTestId('advanced-accounts')
    expect(await within(adv).findByText('https://relay.example/oauth/bounce')).toBeInTheDocument()
    expect(within(adv).getByText(/client ID here, no secret/)).toBeInTheDocument()
    expect(within(adv).getByText('https://jarvis.example/cc/api/v0/accounts/oauth/callback')).toBeInTheDocument()
  })
})
