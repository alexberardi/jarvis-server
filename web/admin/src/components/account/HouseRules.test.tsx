import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import HouseRules, { HouseRulesAdvanced } from './HouseRules'

const api = vi.hoisted(() => ({ listHouseRules: vi.fn(), addHouseRule: vi.fn(), deleteHouseRule: vi.fn(), listMembers: vi.fn() }))
vi.mock('@/api/household', async (orig) => ({ ...(await orig<typeof import('@/api/household')>()), ...api }))

const thermostat = {
  id: 'hr_1', text: "Riley can't change the thermostat.", person_id: 9, person_name: 'Riley', enforced: true,
  reading: "Riley: can't change the thermostat's temperature or mode.", limit: { tools: ['control_device'], actions: ['set_temperature', 'set_mode'] },
}
const polite = { id: 'hr_2', text: 'Be polite.', person_id: null, person_name: null, enforced: false, reading: "It's about how Jarvis talks. Jarvis can't check this one before acting, so it's guidance only.", limit: null }

function renderIt(ui: React.ReactNode) {
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>{ui}</QueryClientProvider>)
}

describe('HouseRules', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    api.listHouseRules.mockResolvedValue([thermostat, polite])
    api.listMembers.mockResolvedValue([{ user_id: 9, username: 'riley', display_name: 'Riley', email: '', role: 'child', created_at: '' }])
    api.addHouseRule.mockResolvedValue(thermostat)
    api.deleteHouseRule.mockResolvedValue(undefined)
  })

  it('shows each rule with how Jarvis read it', async () => {
    renderIt(<HouseRules hh="h1" canEdit={false} />)
    const list = await screen.findByRole('list', { name: 'Rules' })
    expect(within(list).getByText("Riley can't change the thermostat.")).toBeInTheDocument()
    expect(within(list).getByText("Riley: can't change the thermostat's temperature or mode.")).toBeInTheDocument()
    expect(within(list).getByText(/guidance only/)).toBeInTheDocument()
    // A member reads them only.
    expect(screen.queryByRole('button', { name: 'Add a rule' })).toBeNull()
    expect(screen.queryByRole('button', { name: /Remove/ })).toBeNull()
  })

  it('an admin adds a rule for one person and removes one', async () => {
    renderIt(<HouseRules hh="h1" canEdit />)
    fireEvent.click(await screen.findByRole('button', { name: 'Add a rule' }))
    fireEvent.change(screen.getByLabelText('Rule'), { target: { value: "Riley can't change the thermostat." } })
    await screen.findByRole('option', { name: 'Riley' })
    fireEvent.change(screen.getByLabelText("Who it's for"), { target: { value: '9' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save rule' }))
    await vi.waitFor(() => expect(api.addHouseRule).toHaveBeenCalledWith('h1', "Riley can't change the thermostat.", 9))
    await vi.waitFor(() => expect(screen.queryByLabelText('Rule')).toBeNull())

    fireEvent.click(screen.getByRole('button', { name: 'Remove “Be polite.”' }))
    await vi.waitFor(() => expect(api.deleteHouseRule).toHaveBeenCalledWith('h1', 'hr_2'))
  })

  it('puts the technical reading under Advanced', async () => {
    renderIt(<HouseRulesAdvanced hh="h1" />)
    expect(await screen.findByText('person: 9 · tools: control_device · actions: set_temperature, set_mode')).toBeInTheDocument()
    expect(screen.getByText(/guidance only: auto-review reads it/)).toBeInTheDocument()
  })
})
