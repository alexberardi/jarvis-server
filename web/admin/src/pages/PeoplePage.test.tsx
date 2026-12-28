import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import PeoplePage from './PeoplePage'

const api = vi.hoisted(() => ({
  listMembers: vi.fn(), setMemberRole: vi.fn(), removeMember: vi.fn(), listInvites: vi.fn(), createInvite: vi.fn(), revokeInvite: vi.fn(),
}))
vi.mock('@/api/household', async (orig) => ({ ...(await orig<typeof import('@/api/household')>()), ...api }))
const tokens = vi.hoisted(() => ({ listMCPTokens: vi.fn() }))
vi.mock('@/api/mcpTokens', async (orig) => ({ ...(await orig<typeof import('@/api/mcpTokens')>()), ...tokens }))
const settingsApi = vi.hoisted(() => ({ getAllSettings: vi.fn() }))
vi.mock('@/api/settings', async (orig) => ({ ...(await orig<typeof import('@/api/settings')>()), ...settingsApi }))
const auth = vi.hoisted(() => ({ superuser: false, households: [] as { id: string; name: string; role: string }[] }))
vi.mock('@/hooks/useAuth', () => ({
  useAuth: () => ({ activeHouseholdId: 'h1', households: auth.households, state: { user: { id: 7, is_superuser: auth.superuser } } }),
}))

const members = [
  { user_id: 7, username: 'sam', display_name: 'Sam', email: 'sam@example.com', role: 'admin', created_at: '' },
  { user_id: 8, username: 'kim', display_name: null, email: 'kim@example.com', role: 'member', created_at: '' },
  { user_id: 9, username: 'kai', display_name: 'Kai', email: 'kai@example.com', role: 'child', created_at: '' },
  { user_id: 10, username: 'pat', display_name: 'Pat', email: 'pat@example.com', role: 'guest', created_at: '', expires_at: '2099-01-02T12:00:00Z', scopes: ['lights', 'music'] },
]
const invite = { id: 3, code: 'ABCD-EFGH', default_role: 'member', max_uses: 1, use_count: 0, expires_at: '2099-01-01T00:00:00', revoked: false, created_at: '' }

function renderPage() {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={['/people']}>
        <PeoplePage />
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

const row = async (name: string) => (await screen.findByRole('list', { name: 'Members' })).querySelector(`[data-member="${name}"]`) as HTMLElement

describe('PeoplePage', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    auth.superuser = false
    auth.households = [{ id: 'h1', name: 'Home', role: 'admin' }]
    api.listMembers.mockResolvedValue(members)
    api.listInvites.mockResolvedValue([invite, { ...invite, id: 4, code: 'OLD0-CODE', revoked: true }, { ...invite, id: 7, code: 'EXPI-RED0', expires_at: '2020-01-01T00:00:00' }])
    tokens.listMCPTokens.mockResolvedValue([])
    settingsApi.getAllSettings.mockResolvedValue({ services: [] })
    for (const f of [api.setMemberRole, api.removeMember, api.revokeInvite]) f.mockResolvedValue(undefined)
  })

  it('sums up each person in a line: an admin, a child, a guest with an end date and scopes', async () => {
    renderPage()
    expect(await row('Sam')).toHaveTextContent('Sam (you)Can change everything')
    expect(await row('Kai')).toHaveTextContent("Child · can't buy things or change settings")
    expect(await row('Pat')).toHaveTextContent(/Guest until Jan 2, 2099 · can use lights and music/)
    // Nobody edits their own role (auth refuses demoting yourself).
    expect(within(await row('Sam')).queryByRole('button')).toBeNull()
  })

  it('an admin makes someone a child', async () => {
    renderPage()
    fireEvent.click(within(await row('kim')).getByRole('button', { name: 'Edit kim' }))
    const dialog = screen.getByRole('dialog')
    fireEvent.change(within(dialog).getByLabelText('Role'), { target: { value: 'child' } })
    expect(within(dialog).queryByLabelText('Access ends')).toBeNull()
    fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
    await vi.waitFor(() => expect(api.setMemberRole).toHaveBeenCalledWith('h1', 8, 'child', undefined))
  })

  it('a guest needs an end date, and gets the picked scopes', async () => {
    renderPage()
    fireEvent.click(within(await row('kim')).getByRole('button', { name: 'Edit kim' }))
    const dialog = screen.getByRole('dialog')
    fireEvent.change(within(dialog).getByLabelText('Role'), { target: { value: 'guest' } })
    const save = within(dialog).getByRole('button', { name: 'Save' })
    expect(save).toBeDisabled()
    fireEvent.change(within(dialog).getByLabelText('Access ends'), { target: { value: '2099-03-04' } })
    fireEvent.click(within(dialog).getByLabelText('Lights'))
    fireEvent.click(within(dialog).getByLabelText('Timers')) // the server's tags (cc/policy/scope.go), not just lights and music
    fireEvent.click(save)
    await vi.waitFor(() => expect(api.setMemberRole).toHaveBeenCalledWith('h1', 8, 'guest', { expires_at: new Date('2099-03-04T23:59:59').toISOString(), scopes: ['lights', 'timers'] }))
  })

  it('editing a guest starts from their date and scopes; removing is in the edit flow', async () => {
    renderPage()
    fireEvent.click(within(await row('Pat')).getByRole('button', { name: 'Edit Pat' }))
    const dialog = screen.getByRole('dialog')
    expect(within(dialog).getByLabelText('Access ends')).toHaveValue('2099-01-02')
    expect(within(dialog).getByLabelText('Music')).toBeChecked()
    fireEvent.click(within(dialog).getByRole('button', { name: 'Remove Pat' }))
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Remove' }))
    await vi.waitFor(() => expect(api.removeMember).toHaveBeenCalledWith('h1', 10))
  })

  it('invites as a member or a child, never an admin or a guest; lists only open codes', async () => {
    api.createInvite.mockResolvedValue({ ...invite, id: 5, code: 'NEW1-CODE', default_role: 'child', url: 'jarvis://join?code=NEW1-CODE', qr_svg: '<svg/>' })
    renderPage()
    const invites = screen.getByRole('region', { name: 'Invite someone' })
    expect(await within(invites).findByText('ABCD-EFGH')).toBeInTheDocument()
    for (const gone of ['OLD0-CODE', 'EXPI-RED0']) expect(within(invites).queryByText(gone)).toBeNull()
    const joinsAs = within(invites).getByLabelText('Joins as')
    expect([...joinsAs.querySelectorAll('option')].map((o) => o.getAttribute('value'))).toEqual(['member', 'child', 'power_user'])
    fireEvent.change(joinsAs, { target: { value: 'child' } })
    fireEvent.click(within(invites).getByRole('button', { name: 'New invite code' }))
    expect(await within(invites).findByRole('status')).toHaveTextContent('NEW1-CODE')
    // The new code's QR, for the phone to scan; the listed codes have none.
    expect(within(invites).getByRole('img', { name: 'Invite code NEW1-CODE for the Jarvis app' })).toHaveAttribute('src', expect.stringContaining('%3Csvg'))
    expect(within(invites).getAllByRole('img')).toHaveLength(1)
    expect(api.createInvite).toHaveBeenCalledWith('h1', { default_role: 'child', expires_in_days: 7, max_uses: 1 })
    fireEvent.click(within(invites).getByRole('button', { name: 'Revoke ABCD-EFGH' }))
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Revoke' }))
    await vi.waitFor(() => expect(api.revokeInvite).toHaveBeenCalledWith('h1', 3))
  })

  it('a child sees the people but no controls or codes', async () => {
    auth.households = [{ id: 'h1', name: 'Home', role: 'child' }]
    renderPage()
    expect(await row('Kai')).toBeInTheDocument()
    expect(within(screen.getByRole('list', { name: 'Members' })).queryByRole('button')).toBeNull()
    expect(screen.queryByRole('region', { name: 'Invite someone' })).toBeNull()
    expect(api.listInvites).not.toHaveBeenCalled()
    expect(tokens.listMCPTokens).not.toHaveBeenCalled() // cc refuses a child tokens
  })

  it('Advanced holds each role’s permissions and access tokens; a superuser also gets every account', async () => {
    auth.superuser = true
    renderPage()
    const adv = screen.getByTestId('advanced-people')
    expect(within(adv).getByRole('heading', { name: 'What each role can do' })).toBeInTheDocument()
    expect(within(adv).getByText('Assistants that use Jarvis')).toBeInTheDocument()
    expect(within(adv).getByRole('link', { name: /Every account on this Jarvis/ })).toHaveAttribute('href', '/admin/users')
  })
})
