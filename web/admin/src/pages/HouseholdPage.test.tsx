import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import HouseholdPage from './HouseholdPage'

const api = vi.hoisted(() => ({
  listMembers: vi.fn(), renameHousehold: vi.fn(), leaveHousehold: vi.fn(), joinHousehold: vi.fn(),
  getHouseholdSettings: vi.fn(), putHouseholdSetting: vi.fn(), getPersonaPresets: vi.fn(), getHouseholdTimezone: vi.fn(), listSignalAutomations: vi.fn(), getCheckin: vi.fn(),
  listHouseRules: vi.fn(), addHouseRule: vi.fn(), deleteHouseRule: vi.fn(),
}))
vi.mock('@/api/household', async (orig) => ({ ...(await orig<typeof import('@/api/household')>()), ...api }))
const settingsApi = vi.hoisted(() => ({ getAllSettings: vi.fn(), updateSetting: vi.fn() }))
vi.mock('@/api/settings', async (orig) => ({ ...(await orig<typeof import('@/api/settings')>()), ...settingsApi }))
const auth = vi.hoisted(() => ({
  superuser: false,
  role: 'admin', households: [] as { id: string; name: string; role: string }[], reloadHouseholds: vi.fn(), switchHousehold: vi.fn(),
}))
vi.mock('@/hooks/useAuth', () => ({
  useAuth: () => ({ activeHouseholdId: 'h1', households: auth.households, state: { user: { id: 7, is_superuser: auth.superuser } }, reloadHouseholds: auth.reloadHouseholds, switchHousehold: auth.switchHousehold }),
}))

const members = [
  { user_id: 7, username: 'sam', display_name: 'Sam', email: 'sam@example.com', role: 'admin', created_at: '' },
  { user_id: 8, username: 'kim', display_name: null, email: 'kim@example.com', role: 'member', created_at: '' },
]

function renderPage(at = '/household') {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[at]}>
        <HouseholdPage />
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

describe('HouseholdPage', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    auth.superuser = false
    auth.households = [{ id: 'h1', name: 'Home', role: 'admin' }]
    api.listMembers.mockResolvedValue(members)
    api.getPersonaPresets.mockResolvedValue({ presets: [], default_preset_id: '', default_text: '', max_chars: 2000 })
    api.getHouseholdTimezone.mockResolvedValue({ timezone: 'UTC', source: 'default', node_timezone: '' })
    api.listSignalAutomations.mockResolvedValue([])
    api.getCheckin.mockResolvedValue({ sources: [], start_hour: 7, end_hour: 22 })
    api.getHouseholdSettings.mockResolvedValue({})
    api.listHouseRules.mockResolvedValue([])
    for (const f of [api.renameHousehold, api.leaveHousehold, auth.reloadHouseholds, auth.switchHousehold]) f.mockResolvedValue(undefined)
  })

  it('an admin renames the household; its people and invites are on People', async () => {
    renderPage()
    const name = screen.getByLabelText('Household name')
    fireEvent.change(name, { target: { value: 'The Avery House' } })
    fireEvent.click(within(screen.getByRole('region', { name: 'Name' })).getByRole('button', { name: 'Save' }))
    await vi.waitFor(() => expect(api.renameHousehold).toHaveBeenCalledWith('h1', 'The Avery House'))
    expect(auth.reloadHouseholds).toHaveBeenCalled()
    expect(screen.queryByRole('list', { name: 'Members' })).toBeNull()
    expect(screen.queryByRole('region', { name: 'Invites' })).toBeNull()
  })

  it('a member gets no controls, and can’t leave an only household', async () => {
    auth.households = [{ id: 'h1', name: 'Home', role: 'member' }]
    renderPage()
    expect(await screen.findByRole('heading', { name: 'Your home' })).toBeInTheDocument()
    expect(screen.queryByRole('region', { name: 'Name' })).toBeNull()
    expect(screen.queryByRole('region', { name: 'Leave this household' })).toBeNull()
    expect(screen.queryByRole('region', { name: 'Cameras away from home' })).toBeNull()
  })

  it('an admin sets the TURN server with a shared secret, which never reads back', async () => {
    api.getHouseholdSettings.mockResolvedValue({ 'cameras.turn_url': null, 'cameras.turn_secret': null })
    api.putHouseholdSetting.mockResolvedValue(undefined)
    renderPage()
    const card = await screen.findByRole('region', { name: 'Cameras away from home' })
    const save = within(card).getByRole('button', { name: 'Save' })
    expect(save).toBeDisabled()
    fireEvent.change(within(card).getByLabelText('TURN server'), { target: { value: ' turn:turn.example.com:3478 ' } })
    fireEvent.change(within(card).getByLabelText('Shared secret'), { target: { value: 's3cret' } })
    api.getHouseholdSettings.mockResolvedValue({ 'cameras.turn_url': 'turn:turn.example.com:3478', 'cameras.turn_secret': '********' })
    fireEvent.click(save)
    await within(card).findByRole('button', { name: 'Remove' })
    expect(api.putHouseholdSetting.mock.calls).toEqual([
      ['h1', 'cameras.turn_url', 'turn:turn.example.com:3478'],
      ['h1', 'cameras.turn_secret', 's3cret'],
    ])
    expect(within(card).getByLabelText('Shared secret')).toHaveValue('')
    expect(within(card).getByText(/Saved; type a new one/)).toBeInTheDocument()

    api.putHouseholdSetting.mockRejectedValueOnce(Object.assign(new Error('x'), { isAxiosError: true, response: { status: 400, data: { detail: 'expected a turn: or turns: URL' } } }))
    fireEvent.change(within(card).getByLabelText('TURN server'), { target: { value: 'https://x' } })
    fireEvent.click(save)
    expect(await within(card).findByText(/expected a turn: or turns: URL/)).toBeInTheDocument()
  })

  it('joins another household with a code and switches to it; a bad code says why', async () => {
    api.joinHousehold.mockRejectedValueOnce(Object.assign(new Error('x'), { isAxiosError: true, response: { status: 404, data: { detail: 'Invite code not found' } } }))
    api.joinHousehold.mockResolvedValueOnce({ household_id: 'h9', household_name: 'Grandma’s', role: 'member' })
    renderPage()
    const join = screen.getByRole('region', { name: 'Join a household' })
    fireEvent.change(within(join).getByLabelText('Invite code'), { target: { value: 'NOPE' } })
    fireEvent.click(within(join).getByRole('button', { name: 'Join' }))
    expect(await within(join).findByText('Invite code not found')).toBeInTheDocument()
    fireEvent.change(within(join).getByLabelText('Invite code'), { target: { value: ' WXYZ-1234 ' } })
    fireEvent.click(within(join).getByRole('button', { name: 'Join' }))
    await vi.waitFor(() => expect(auth.switchHousehold).toHaveBeenCalledWith('h9'))
    expect(api.joinHousehold).toHaveBeenLastCalledWith('WXYZ-1234')
  })

  it('with two households, leaving switches to the other one', async () => {
    auth.households = [{ id: 'h1', name: 'Home', role: 'member' }, { id: 'h2', name: 'Cabin', role: 'admin' }]
    renderPage()
    fireEvent.click(screen.getByRole('button', { name: 'Leave Home' }))
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Leave' }))
    await vi.waitFor(() => expect(auth.switchHousehold).toHaveBeenCalledWith('h2'))
    expect(api.leaveHousehold).toHaveBeenCalledWith('h1')
  })

  it('is Your home: house rules and notifications, each with its own Advanced; privacy switches live on Privacy', async () => {
    renderPage()
    expect(screen.getByRole('heading', { name: 'Your home', level: 1 })).toBeInTheDocument()
    const rules = screen.getByRole('region', { name: 'House rules' })
    expect(within(rules).getByRole('switch', { name: 'Goals' })).toBeInTheDocument()
    expect(within(rules).getByRole('switch', { name: 'Suggested actions' })).toBeInTheDocument()
    expect(within(rules).getByRole('button', { name: 'Add a rule' })).toBeInTheDocument()
    expect(screen.queryByRole('switch', { name: 'Memory' })).toBeNull()
    expect(screen.queryByRole('switch', { name: 'Web search' })).toBeNull()
    expect(within(screen.getByRole('region', { name: 'Notifications' })).getByText(/Only the person who set up Jarvis/)).toBeInTheDocument()
    // The free-text instructions moved under the house rules' own Advanced.
    const advanced = screen.getByTestId('advanced-home.rules')
    expect(within(advanced).getByLabelText('Instructions for working on its own')).toBeInTheDocument()
  })

  it('a superuser holds back less urgent alerts for this household and finds a setting under its Advanced', async () => {
    auth.superuser = true
    const row = (key: string, screen: string, value: unknown) => ({
      key, screen, value, category: 'attention', value_type: 'bool', description: 'About it', from_db: false, is_secret: false, requires_reload: false,
      household_scoped: true, household_values: [{ household_id: 'h1', household_name: 'Home', value: true }],
    })
    settingsApi.getAllSettings.mockResolvedValue({
      services: [{ service_name: 'cc', display_name: 'Command center', success: true, error: null, latency_ms: 1,
        settings: [row('attention.enabled', 'home.notifications', false), row('attention.quiet_hours', 'home.notifications', '22:00-07:00'), row('goals.max_active', 'home.rules', 5)] }],
      total_services: 1, successful_services: 1, failed_services: 0,
    })
    settingsApi.updateSetting.mockResolvedValue({})
    renderPage('/household?advanced=home.notifications&q=attention.quiet_hours#notifications')
    const sw = await screen.findByRole('switch', { name: 'Hold back less urgent alerts' })
    expect(sw).toBeChecked() // the household's own value, not the default
    fireEvent.click(sw)
    await vi.waitFor(() => expect(settingsApi.updateSetting).toHaveBeenCalledWith('cc', 'attention.enabled', false, 'h1'))

    const notifications = screen.getByTestId('advanced-home.notifications')
    expect(notifications).toHaveAttribute('open')
    expect(within(notifications).getByText('attention.quiet_hours')).toBeInTheDocument()
    expect(within(notifications).queryByText('attention.enabled')).toBeNull()
    expect(screen.getByTestId('advanced-home.rules')).not.toHaveAttribute('open')
  })
})
