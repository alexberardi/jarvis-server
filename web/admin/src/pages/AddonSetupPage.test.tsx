import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import type { AddonSetupOk, SetupField } from '@/api/addonSetup'
import AddonSetupPage from './AddonSetupPage'

const api = vi.hoisted(() => ({ getAddonSetup: vi.fn(), checkAddon: vi.fn(), saveAddonValues: vi.fn(), requestUninstall: vi.fn(), pollUninstall: vi.fn() }))
const accounts = vi.hoisted(() => ({ listAccounts: vi.fn(), accountSignIn: vi.fn(), accountSignOut: vi.fn() }))
const nodes = vi.hoisted(() => ({ getNodeLiveness: vi.fn() }))
const household = vi.hoisted(() => ({ listMembers: vi.fn() }))
const auth = vi.hoisted(() => ({ superuser: false }))
vi.mock('@/api/addonSetup', async (orig) => ({ ...(await orig<typeof import('@/api/addonSetup')>()), ...api }))
vi.mock('@/api/accounts', async (orig) => ({ ...(await orig<typeof import('@/api/accounts')>()), ...accounts }))
vi.mock('@/api/nodes', async (orig) => ({ ...(await orig<typeof import('@/api/nodes')>()), ...nodes }))
vi.mock('@/api/household', async (orig) => ({ ...(await orig<typeof import('@/api/household')>()), ...household }))
vi.mock('@/hooks/useAuth', () => ({
  useAuth: () => ({ activeHouseholdId: 'h1', households: [{ id: 'h1', name: 'Home', role: 'member' }], state: { user: { id: 7, is_superuser: auth.superuser } } }),
}))

const pc = { node_id: 'pc1', node_kind: 'desktop', room: 'office', name: 'Office PC', household_id: 'h1', online: true, last_seen: null, last_seen_version: null, is_busy: false, public_key: 'KEY', key_fingerprint: 'copy gossip cereal alter' }
const field = (key: string, over: Partial<SetupField> = {}): SetupField => ({ key, scope: 'user', description: '', value_type: 'string', required: false, is_sensitive: false, is_set: false, ...over })
const provider = (over: Partial<SetupField> = {}) =>
  field('EMAIL_PROVIDER', { friendly_name: 'Provider', enum_values: ['gmail', 'yahoo', 'imap'], presets: { yahoo: { IMAP_HOST: 'imap.mail.yahoo.com' } }, ...over })
const host = (over: Partial<SetupField> = {}) => field('IMAP_HOST', { show_when: { EMAIL_PROVIDER: ['yahoo', 'imap'] }, ...over })
const password = (over: Partial<SetupField> = {}) =>
  field('IMAP_PASSWORD', { friendly_name: 'Mail password', description: 'An app password', is_sensitive: true, required: true, show_when: { EMAIL_PROVIDER: ['yahoo', 'imap'] }, ...over })
const setup = (over: Partial<AddonSetupOk> = {}): AddonSetupOk => ({
  ok: true, name: 'email', title: 'Email', fields: [provider(), host(), password()], sign_ins: [], setup_guide: '**Yahoo** needs an app password.', example: 'check my email', ...over,
})
const google = (over: Record<string, unknown> = {}) => ({ provider: 'google', label: 'Google', ready: true, signed_in: false, email: '', scopes: [], package_scopes: [], needs_more: false, callback_url: '', public: false, ...over })

function renderPage(pkg = 'email', state?: unknown) {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[{ pathname: `/addons/pc1/${pkg}`, state }]}>
        <Routes>
          <Route path="/addons" element={<h1>Add-ons list</h1>} />
          <Route path="/addons/:node/:package" element={<AddonSetupPage />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  )
}
const save = () => fireEvent.click(screen.getByRole('button', { name: 'Save' }))

beforeEach(() => {
  vi.resetAllMocks()
  auth.superuser = false
  nodes.getNodeLiveness.mockResolvedValue([pc])
  api.getAddonSetup.mockResolvedValue(setup())
  api.saveAddonValues.mockResolvedValue('r1')
  api.checkAddon.mockResolvedValue({ ok: true, state: 'ready' })
  accounts.listAccounts.mockResolvedValue([google()])
})

describe('AddonSetupPage', () => {
  it('saves what was typed and chosen in one write, checks it, and only then says ready', async () => {
    renderPage()
    expect(await screen.findByRole('heading', { name: 'Email', level: 1 })).toBeInTheDocument()
    expect(screen.getByText('Set up Email. Jarvis keeps these on Office PC only.')).toBeInTheDocument()
    expect(screen.getByText(/copy gossip cereal alter/)).toBeInTheDocument()
    // Parts it doesn't have aren't there; the password only shows for a provider that takes one.
    expect(screen.queryByRole('region', { name: 'Sign in' })).toBeNull()
    expect(screen.queryByRole('region', { name: 'Passwords and keys' })).toBeNull()

    fireEvent.change(screen.getByLabelText('Provider'), { target: { value: 'yahoo' } })
    // The choice's own fields are asked of the device before anything is saved, and its preset filled in.
    await waitFor(() => expect(api.getAddonSetup).toHaveBeenLastCalledWith('pc1', 'email', { EMAIL_PROVIDER: 'yahoo', IMAP_HOST: 'imap.mail.yahoo.com' }))
    expect(screen.getByLabelText('Imap host')).toHaveValue('imap.mail.yahoo.com')
    const box = screen.getByLabelText('Mail password')
    expect(box).toHaveAttribute('type', 'password')
    expect(box).toHaveAccessibleDescription('An app password. Only for you.')
    expect(screen.getByText('Where to get these')).toBeInTheDocument()

    await waitFor(() => expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled())
    save()
    expect(await screen.findByText('This is needed.')).toBeInTheDocument()
    expect(api.saveAddonValues).not.toHaveBeenCalled()

    let done = (_: unknown) => {}
    api.checkAddon.mockReturnValue(new Promise((r) => (done = r)))
    fireEvent.change(box, { target: { value: 'app-pass' } })
    save()
    await waitFor(() => expect(api.checkAddon).toHaveBeenCalledWith('pc1', 'email', 'r1'))
    expect(api.saveAddonValues).toHaveBeenCalledWith({ nodeId: 'pc1', publicKey: 'KEY' }, 'email', 7, { EMAIL_PROVIDER: 'yahoo', IMAP_HOST: 'imap.mail.yahoo.com', IMAP_PASSWORD: 'app-pass' })
    expect(screen.queryByText('Email is ready.')).toBeNull()
    api.getAddonSetup.mockResolvedValue(setup({ fields: [provider({ value: 'yahoo', is_set: true }), host({ value: 'imap.mail.yahoo.com', is_set: true }), password({ is_set: true })] }))
    done({ ok: true, state: 'ready' })
    expect(await screen.findByText('Email is ready.')).toBeInTheDocument()
    expect(screen.getByText('Try: “check my email”.')).toBeInTheDocument()
    // The saved password is Set, and gone from the page.
    const again = await screen.findByLabelText('Mail password (Set)')
    expect(again).toHaveValue('')
    expect(again).toHaveAttribute('placeholder', 'Type a new one to change it')
    // No password was ever in a request for the fields.
    expect(JSON.stringify(api.getAddonSetup.mock.calls)).not.toContain('app-pass')
  })

  it('says what is wrong when the check fails, keeps the page, and checks again', async () => {
    api.checkAddon.mockResolvedValue({ ok: true, state: 'failed', message: 'Yahoo refused the password' })
    renderPage()
    await screen.findByLabelText('Provider')
    save()
    expect(await screen.findByText('Email isn’t working yet.')).toBeInTheDocument()
    expect(screen.getByText('Yahoo refused the password')).toBeInTheDocument()
    expect(screen.getByText(/Your changes are saved/)).toBeInTheDocument()
    expect(screen.queryByText('Email is ready.')).toBeNull()
    api.checkAddon.mockResolvedValue({ ok: true, state: 'ready' })
    fireEvent.click(screen.getByRole('button', { name: 'Check again' }))
    expect(await screen.findByText('Email is ready.')).toBeInTheDocument()
    expect(api.saveAddonValues).not.toHaveBeenCalled()
  })

  it.each([
    ['unchecked', undefined, 'Saved', /can’t check Email by itself/],
    ['refused', 'choose one of the listed values', 'Nothing was saved', /choose one of the listed values/],
  ])('never claims ready when the check is %s', async (state, message, title, text) => {
    api.checkAddon.mockResolvedValue({ ok: true, state, message })
    renderPage()
    await screen.findByLabelText('Provider')
    save()
    expect(await screen.findByText(title)).toBeInTheDocument()
    expect(screen.getByText(text)).toBeInTheDocument()
    expect(screen.queryByText('Email is ready.')).toBeNull()
  })

  it('removes a saved password only when asked to', async () => {
    api.getAddonSetup.mockResolvedValue(setup({ fields: [password({ is_set: true, required: false, show_when: undefined })] }))
    renderPage()
    const box = await screen.findByLabelText('Mail password (Set)')
    fireEvent.change(box, { target: { value: 'x' } })
    fireEvent.change(box, { target: { value: '' } })
    save()
    await screen.findByText('Email is ready.')
    expect(api.saveAddonValues).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: 'Remove Mail password' }))
    save()
    await waitFor(() => expect(api.saveAddonValues).toHaveBeenCalledWith(expect.anything(), 'email', 7, { IMAP_PASSWORD: null }))
  })

  it('offers the real options, household members and switches as pickers', async () => {
    household.listMembers.mockResolvedValue([{ user_id: 8, username: 'kim', display_name: 'Kim' }])
    api.getAddonSetup.mockResolvedValue(
      setup({ fields: [field('CALENDAR', { value: 'gone', is_set: true, options: [{ value: 'c1', label: 'Family' }] }), field('NOTIFY', { value_type: 'user' }), field('DIGEST', { value_type: 'bool', value: 'true' })] }),
    )
    renderPage()
    const calendar = await screen.findByLabelText('Calendar')
    // A saved value the add-on no longer lists stays chosen.
    expect(within(calendar).getAllByRole('option').map((o) => o.textContent)).toEqual(['Not set', 'Family', 'gone'])
    expect(calendar).toHaveValue('gone')
    expect(await screen.findByRole('option', { name: 'Kim' })).toHaveValue('8')
    fireEvent.click(screen.getByRole('switch', { name: 'Digest' }))
    fireEvent.change(calendar, { target: { value: 'c1' } })
    await waitFor(() => expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled())
    save()
    await waitFor(() => expect(api.saveAddonValues).toHaveBeenCalledWith(expect.anything(), 'email', 7, { CALENDAR: 'c1', DIGEST: 'false' }))
  })

  it('connects Gmail: picks it in the settings first, then asks Google for Gmail', async () => {
    const win = { closed: false, close: vi.fn(), location: { href: '' }, opener: {} }
    vi.spyOn(window, 'open').mockReturnValue(win as unknown as Window)
    accounts.accountSignIn.mockResolvedValue('https://accounts.google.com/auth')
    accounts.listAccounts.mockResolvedValue([google({ gmail_connectable: true })])
    api.getAddonSetup.mockResolvedValue(setup({ sign_ins: [{ provider: 'google', setting: { key: 'EMAIL_PROVIDER', value: 'gmail' } }] }))
    renderPage()
    const part = await screen.findByRole('region', { name: 'Sign in' })
    fireEvent.click(await within(part).findByRole('button', { name: 'Connect Gmail' }))
    // The window opens in the click, before anything is awaited: a later one is blocked.
    expect(window.open).toHaveBeenCalledTimes(1)
    await waitFor(() => expect(win.location.href).toBe('https://accounts.google.com/auth'))
    expect(api.saveAddonValues).toHaveBeenCalledWith(expect.anything(), 'email', 7, { EMAIL_PROVIDER: 'gmail' })
    expect(accounts.accountSignIn).toHaveBeenCalledWith('h1', 'google', 'email')
    expect(api.saveAddonValues.mock.invocationCallOrder[0]).toBeLessThan(accounts.accountSignIn.mock.invocationCallOrder[0])

    // Done: the page says who, and tries it.
    accounts.listAccounts.mockResolvedValue([google({ signed_in: true, email: 'sam@gmail.com', gmail_connectable: true, gmail_connected: true })])
    win.closed = true
    expect(await screen.findByText('Email is ready.', {}, { timeout: 3000 })).toBeInTheDocument()
    expect(within(part).getByText('Connected as sam@gmail.com')).toBeInTheDocument()
  })

  it('asks for a sign-in again when this add-on needs more, not when another does', async () => {
    const more = { signed_in: true, email: 'sam@x.com', needs_more: true, scopes: ['cal'] }
    api.getAddonSetup.mockResolvedValue(setup({ title: 'Calendar', fields: [], sign_ins: [{ provider: 'google' }] }))
    accounts.listAccounts.mockResolvedValue([google({ ...more, package_scopes: [{ scope: 'cal.write', package: 'get_calendar_events' }] })])
    renderPage('get_calendar_events')
    expect(await screen.findByText('Sign in again: Calendar needs more access')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Sign in again' })).toBeInTheDocument()
    document.body.innerHTML = ''
    accounts.listAccounts.mockResolvedValue([google({ ...more, package_scopes: [{ scope: 'cal', package: 'get_calendar_events' }, { scope: 'other', package: 'drive' }] })])
    renderPage('get_calendar_events')
    expect(await screen.findByText('Connected as sam@x.com')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Sign out of Google' }))
    fireEvent.click(within(screen.getByRole('dialog', { name: 'Sign out of Google?' })).getByRole('button', { name: 'Sign out' }))
    await waitFor(() => expect(accounts.accountSignOut).toHaveBeenCalledWith('h1', 'google'))
  })

  it('starts from what Connect found', async () => {
    renderPage('email', { prefill: { EMAIL_PROVIDER: 'imap', IMAP_HOST: 'imap.posteo.de' } })
    expect(await screen.findByLabelText('Imap host')).toHaveValue('imap.posteo.de')
    expect(api.getAddonSetup).toHaveBeenCalledWith('pc1', 'email', { EMAIL_PROVIDER: 'imap', IMAP_HOST: 'imap.posteo.de' })
    expect(screen.getByLabelText('Mail password')).toHaveValue('')
  })

  it('waits for a device that is offline, and says when it has no key', async () => {
    nodes.getNodeLiveness.mockResolvedValue([{ ...pc, connected: false }])
    renderPage()
    expect(await screen.findByText('Waiting for Office PC to come online')).toBeInTheDocument()
    expect(api.getAddonSetup).not.toHaveBeenCalled()
    nodes.getNodeLiveness.mockResolvedValue([{ ...pc, public_key: null }])
    fireEvent.change(await screen.findByLabelText('Provider', {}, { timeout: 4500 }), { target: { value: 'gmail' } })
    await waitFor(() => expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled())
    save()
    expect(await screen.findByText(/Update Jarvis on it/)).toBeInTheDocument()
    expect(api.checkAddon).not.toHaveBeenCalled()
  }, 10_000)

  it('uninstalls with its settings, for a superuser only, and says the sign-in stays', async () => {
    renderPage()
    await screen.findByLabelText('Provider')
    expect(screen.queryByRole('button', { name: 'Uninstall' })).toBeNull()
    document.body.innerHTML = ''

    auth.superuser = true
    accounts.listAccounts.mockResolvedValue([google({ signed_in: true, email: 'sam@gmail.com', gmail_connected: true })])
    api.getAddonSetup.mockResolvedValue(setup({ sign_ins: [{ provider: 'google' }] }))
    api.requestUninstall.mockResolvedValue('u1')
    api.pollUninstall.mockResolvedValue({ status: 'failed', error_message: 'The device is busy' })
    renderPage()
    await screen.findByText('Connected as sam@gmail.com')
    fireEvent.click(screen.getByRole('button', { name: 'Uninstall' }))
    const dialog = screen.getByRole('dialog', { name: 'Uninstall Email?' })
    expect(dialog).toHaveTextContent('deletes its settings, passwords, keys and saved data on Office PC')
    expect(dialog).toHaveTextContent('Your Google sign-in stays; other add-ons use it.')
    expect(api.requestUninstall).not.toHaveBeenCalled()
    fireEvent.click(within(dialog).getByRole('button', { name: 'Uninstall' }))
    expect(await within(dialog).findByText('The device is busy')).toBeInTheDocument()
    api.requestUninstall.mockResolvedValue('u2')
    api.pollUninstall.mockResolvedValue({ status: 'completed', error_message: null })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Try again' }))
    expect(await screen.findByRole('heading', { name: 'Add-ons list' })).toBeInTheDocument()
    expect(api.requestUninstall).toHaveBeenCalledWith('pc1', 'email')
  })
})
