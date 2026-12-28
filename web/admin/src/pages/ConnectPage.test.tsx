import { beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import type { ReactNode } from 'react'
import { ConnectAccount, ConnectApple, ConnectOther, ConnectPick } from './ConnectPage'

const createSigninCode = vi.hoisted(() => vi.fn())
const api = vi.hoisted(() => ({ listAccounts: vi.fn(), accountSignIn: vi.fn(), lookupMailSettings: vi.fn() }))
vi.mock('@/api/accounts', async (orig) => ({ ...(await orig<typeof import('@/api/accounts')>()), ...api }))
vi.mock('@/api/auth', async (orig) => ({ ...(await orig<typeof import('@/api/auth')>()), createSigninCode }))
const auth = vi.hoisted(() => ({ superuser: false }))
vi.mock('@/hooks/useAuth', () => ({
  useAuth: () => ({ activeHouseholdId: 'h1', households: [{ id: 'h1', name: 'Home', role: 'member' }], state: { user: { id: 7, is_superuser: auth.superuser } } }),
}))

const acct = (over: Record<string, unknown>) => ({ provider: 'google', label: 'Google', ready: true, signed_in: false, email: '', scopes: [], needs_more: false, callback_url: '', package_scopes: [], ...over })
const mail = (over: Record<string, unknown>) => ({
  domain: 'yahoo.com', found: true, provider: '', provider_name: 'Yahoo Mail', imap_host: 'imap.mail.yahoo.com', imap_port: 993, imap_security: 'ssl',
  smtp_host: 'smtp.mail.yahoo.com', smtp_port: 465, smtp_security: 'ssl', needs_app_password: true, help_url: 'https://help.yahoo.com/kb/SLN15241.html', ...over,
})

function renderAt(node: ReactNode) {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter>{node}</MemoryRouter>
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  auth.superuser = false
  createSigninCode.mockResolvedValue({ code: 'c', expires_at: new Date(Date.now() + 3e5).toISOString(), url: 'jarvis://signin', qr_svg: '<svg/>' })
  api.listAccounts.mockResolvedValue([acct({}), acct({ provider: 'microsoft', label: 'Microsoft' })])
})

describe('ConnectPick', () => {
  it('offers the four places an inbox can be, and says which one is connected', async () => {
    api.listAccounts.mockResolvedValue([acct({ signed_in: true, email: 'sam@gmail.com' }), acct({ provider: 'microsoft', label: 'Microsoft' })])
    renderAt(<ConnectPick />)
    expect(screen.getByRole('heading', { name: 'Connect your inbox and calendar', level: 1 })).toBeInTheDocument()
    const list = screen.getByRole('list', { name: 'Where your inbox is' })
    expect(within(list).getByRole('link', { name: /Apple iCloud/ })).toHaveAttribute('href', '/connect/apple')
    expect(within(list).getByRole('link', { name: /Microsoft.*Outlook, Hotmail and Microsoft 365/ })).toHaveAttribute('href', '/connect/microsoft')
    expect(within(list).getByRole('link', { name: /Something else/ })).toHaveAttribute('href', '/connect/other')
    expect(await within(list).findByRole('link', { name: /Google.*Connected as sam@gmail.com/ })).toHaveAttribute('href', '/connect/google')
  })

  it('sends Gmail to Google, where Gmail is its own Connect Gmail step', () => {
    renderAt(<ConnectPick />)
    const list = screen.getByRole('list', { name: 'Where your inbox is' })
    expect(within(list).getByRole('link', { name: /Google/ })).toHaveAccessibleName(/Google\s*Gmail and Google Calendar$/)
    expect(screen.queryByText(/One sign-in connects your inbox/)).toBeNull()
    expect(screen.getByText(/Google connects your calendar, and Gmail when you choose Connect Gmail/)).toBeInTheDocument()
  })
})

describe('ConnectAccount', () => {
  it('signs in with the provider in a new window', async () => {
    const win = { closed: false, close: vi.fn(), location: { href: '' }, opener: {} }
    vi.spyOn(window, 'open').mockReturnValue(win as unknown as Window)
    api.accountSignIn.mockResolvedValue('https://login.microsoftonline.com/authorize')
    renderAt(<ConnectAccount provider="microsoft" />)
    expect(screen.getByRole('heading', { name: 'Connect Microsoft', level: 1 })).toBeInTheDocument()
    expect(screen.getByText('Morning briefing')).toBeInTheDocument()
    fireEvent.click(await screen.findByRole('button', { name: 'Continue with Microsoft' }))
    await vi.waitFor(() => expect(win.location.href).toBe('https://login.microsoftonline.com/authorize'))
    expect(api.accountSignIn).toHaveBeenCalledWith('h1', 'microsoft', undefined)
  })

  it('lists email for Microsoft, and the calendar for Google with Connect Gmail for the Email add-on', async () => {
    renderAt(<ConnectAccount provider="microsoft" />)
    expect(screen.getByText('Email')).toBeInTheDocument()
    expect(screen.queryByText(/Gmail/)).toBeNull()
    cleanup()
    renderAt(<ConnectAccount provider="google" />)
    expect(screen.queryByText('Email')).toBeNull()
    expect(screen.getByText('Calendar')).toBeInTheDocument()
    expect(screen.getByText(/Gmail is one more step/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Connect Gmail' })).toBeInTheDocument()
    expect(await screen.findByRole('link', { name: 'Get the Email add-on' })).toHaveAttribute('href', '/addons')
  })

  it('connects Gmail with the Email add-on’s permissions, and says when it is connected', async () => {
    const win = { closed: false, close: vi.fn(), location: { href: '' }, opener: {} }
    vi.spyOn(window, 'open').mockReturnValue(win as unknown as Window)
    api.accountSignIn.mockResolvedValue('https://accounts.google.com/o/oauth2/v2/auth?scope=gmail')
    api.listAccounts.mockResolvedValue([acct({ signed_in: true, gmail_connectable: true })])
    renderAt(<ConnectAccount provider="google" />)
    expect(await screen.findByText('Google is connected')).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: 'Get the Email add-on' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Connect Gmail' }))
    await vi.waitFor(() => expect(win.location.href).toBe('https://accounts.google.com/o/oauth2/v2/auth?scope=gmail'))
    expect(api.accountSignIn).toHaveBeenCalledWith('h1', 'google', 'email')
    cleanup()
    api.listAccounts.mockResolvedValue([acct({ signed_in: true, gmail_connectable: true, gmail_connected: true })])
    renderAt(<ConnectAccount provider="google" />)
    expect(await screen.findByText('Gmail is connected for the Email add-on.')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Connect Gmail' })).toBeNull()
  })

  it('says under Continue what the sign-in would be used for, and once connected what it is (item 254)', async () => {
    api.listAccounts.mockResolvedValue([acct({ provider: 'microsoft', label: 'Microsoft', used_for: ['Calendar', 'Email'] })])
    renderAt(<ConnectAccount provider="microsoft" />)
    await screen.findByRole('button', { name: 'Continue with Microsoft' })
    expect(screen.getByText('Used for: Calendar, Email')).toBeInTheDocument()
    cleanup()
    api.listAccounts.mockResolvedValue([acct({ signed_in: true, email: 'sam@gmail.com', used_for: ['Calendar'], package_scopes: [{ scope: 'c', package: 'calendar' }] })])
    renderAt(<ConnectAccount provider="google" />)
    expect(await screen.findByText(/Signed in as sam@gmail.com\. Used for: Calendar\./)).toBeInTheDocument()
  })

  it('says when it is connected', async () => {
    api.listAccounts.mockResolvedValue([acct({ signed_in: true, email: 'sam@gmail.com', package_scopes: [{ scope: 'https://mail.google.com/', package: 'email' }] })])
    renderAt(<ConnectAccount provider="google" />)
    expect(await screen.findByText('Google is connected')).toBeInTheDocument()
    expect(screen.getByText(/Signed in as sam@gmail.com/)).toBeInTheDocument()
    expect(screen.getByText(/can now help with your calendar\./)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Continue with Google' })).toBeNull()
  })

  it('does not promise email and calendar when no add-on asks for them', async () => {
    api.listAccounts.mockResolvedValue([acct({ signed_in: true, email: 'sam@gmail.com' })])
    renderAt(<ConnectAccount provider="google" />)
    expect(await screen.findByText('Google is connected')).toBeInTheDocument()
    expect(screen.queryByText(/can now help/)).toBeNull()
    expect(screen.getByText(/needs the Calendar add-on/)).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Get them in Add-ons' })).toHaveAttribute('href', '/addons')
  })

  it('tells a member to ask whoever set up Jarvis when sign-in is not set up', async () => {
    api.listAccounts.mockResolvedValue([acct({ ready: false })])
    renderAt(<ConnectAccount provider="google" />)
    expect(await screen.findByText(/Ask whoever set up Jarvis/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Continue with Google' })).toBeNull()
  })
})

describe('ConnectApple', () => {
  it('shows the steps and finishes on the phone, with no password field', async () => {
    renderAt(<ConnectApple />)
    expect(screen.getByRole('heading', { name: 'Connect iCloud', level: 1 })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /Open Apple’s page/ })).toHaveAttribute('href', 'https://account.apple.com/account/manage')
    expect(screen.getByRole('heading', { name: 'Finish on your phone' })).toBeInTheDocument()
    expect(document.querySelector('input[type=password]')).toBeNull()
  })

  it('makes a phone sign-in code only while its dialog is open', async () => {
    renderAt(<ConnectApple />)
    expect(screen.queryByAltText('Sign-in code for the Jarvis app')).toBeNull()
    expect(createSigninCode).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: 'Show code' }))
    const dialog = screen.getByRole('dialog', { name: 'Finish on your phone' })
    expect(await within(dialog).findByAltText('Sign-in code for the Jarvis app')).toBeInTheDocument()
    expect(createSigninCode).toHaveBeenCalledTimes(1)
    fireEvent.click(within(dialog).getByRole('button', { name: 'Close' }))
    expect(screen.queryByAltText('Sign-in code for the Jarvis app')).toBeNull()
  })
})

describe('ConnectOther', () => {
  const find = (address: string) => {
    fireEvent.change(screen.getByLabelText(/Email/), { target: { value: address } })
    fireEvent.click(screen.getByRole('button', { name: 'Find settings' }))
  }

  it('says before a lookup what is sent to Mozilla', () => {
    renderAt(<ConnectOther />)
    expect(screen.getByRole('button', { name: 'Find settings' })).toHaveAccessibleDescription(/only the part after the @.*Mozilla/)
    expect(api.lookupMailSettings).not.toHaveBeenCalled()
  })

  it('finds the settings from the address, says an app password is needed, and keeps the servers under Advanced', async () => {
    api.lookupMailSettings.mockResolvedValue(mail({}))
    renderAt(<ConnectOther />)
    find(' sam@yahoo.com ')
    expect(await screen.findByText('Found Yahoo Mail’s settings')).toBeInTheDocument()
    expect(api.lookupMailSettings).toHaveBeenCalledWith('h1', 'sam@yahoo.com')
    expect(screen.getByRole('link', { name: 'Show me how' })).toHaveAttribute('href', 'https://help.yahoo.com/kb/SLN15241.html')
    expect(screen.getByRole('heading', { name: 'Finish on your phone' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Show code' })).toBeInTheDocument()
    expect(createSigninCode).not.toHaveBeenCalled()
    const advanced = screen.getByText('Incoming server (IMAP)').closest('details')!
    expect(advanced).not.toHaveAttribute('open')
    expect(within(advanced).getByText(/imap\.mail\.yahoo\.com:993/)).toBeInTheDocument()
    expect(document.querySelector('input[type=password]')).toBeNull()
  })

  it('does not claim the sign-in password works when the server does not know', async () => {
    api.lookupMailSettings.mockResolvedValue(mail({ domain: 'posteo.de', provider_name: 'Posteo', needs_app_password: false, help_url: '' }))
    renderAt(<ConnectOther />)
    find('me@posteo.de')
    expect(await screen.findByText('Found Posteo’s settings')).toBeInTheDocument()
    expect(screen.getByText(/Use your email password\. If it is refused, make an app password in your account’s security settings\./)).toBeInTheDocument()
    expect(screen.queryByText(/password you sign in to your email with/)).toBeNull()
  })

  it('sends a Microsoft or Apple address to its own card', async () => {
    api.lookupMailSettings.mockResolvedValue(mail({ domain: 'outlook.com', provider: 'microsoft', provider_name: 'Microsoft' }))
    renderAt(<ConnectOther />)
    find('me@outlook.com')
    expect(await screen.findByRole('link', { name: 'Use Microsoft instead' })).toHaveAttribute('href', '/connect/microsoft')
    expect(screen.queryByRole('heading', { name: 'Finish on your phone' })).toBeNull()
  })

  it('sends a Google address to Google, for the calendar and then Connect Gmail', async () => {
    api.lookupMailSettings.mockResolvedValue(mail({ domain: 'school.edu', provider: 'google', provider_name: 'Google' }))
    renderAt(<ConnectOther />)
    find('me@school.edu')
    expect(await screen.findByText(/then choose Connect Gmail for your mail/)).toBeInTheDocument()
    expect(screen.queryByText(/connects with one sign-in/)).toBeNull()
    expect(screen.getByRole('link', { name: 'Connect Google' })).toHaveAttribute('href', '/connect/google')
    expect(screen.queryByRole('heading', { name: 'Finish on your phone' })).toBeNull()
  })

  it('says plainly when nothing was found', async () => {
    api.lookupMailSettings.mockResolvedValue(mail({ domain: 'tiny.example', found: false, provider_name: '' }))
    renderAt(<ConnectOther />)
    find('me@tiny.example')
    expect(await screen.findByText('Jarvis couldn’t find the settings for tiny.example')).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Finish on your phone' })).toBeInTheDocument()
  })
})
