import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import BoardPage from './BoardPage'

const api = vi.hoisted(() => ({
  listBoards: vi.fn(), saveBoard: vi.fn(), deleteBoard: vi.fn(), checkBoard: vi.fn(), boardDocument: vi.fn(), draftBoard: vi.fn(),
  getDeviceConfig: vi.fn(), listDevices: vi.fn(), listDeviceRooms: vi.fn(), getDeviceState: vi.fn(), controlDevice: vi.fn(),
  listRoutines: vi.fn(), runRoutineNow: vi.fn(),
}))
vi.mock('@/api/boards', async (orig) => ({ ...(await orig<typeof import('@/api/boards')>()), listBoards: api.listBoards, saveBoard: api.saveBoard, deleteBoard: api.deleteBoard, checkBoard: api.checkBoard, boardDocument: api.boardDocument, draftBoard: api.draftBoard }))
vi.mock('@/api/devices', async (orig) => ({ ...(await orig<typeof import('@/api/devices')>()),
  getDeviceConfig: api.getDeviceConfig, listDevices: api.listDevices, listDeviceRooms: api.listDeviceRooms, getDeviceState: api.getDeviceState, controlDevice: api.controlDevice }))
vi.mock('@/api/routines', async (orig) => ({ ...(await orig<typeof import('@/api/routines')>()), listRoutines: api.listRoutines, runRoutineNow: api.runRoutineNow }))
vi.mock('@/hooks/useAuth', () => ({ useAuth: () => ({ activeHouseholdId: 'h1', state: { user: { id: 7 } } }) }))

const device = (id: string, name: string, domain: string) => ({ id, name, domain, household_id: 'h1', room_id: 'k', room_name: 'Kitchen', is_controllable: true, supported_actions: null, source: 'direct', entity_id: id, protocol: null })
const board = (over: object) => ({ id: 'b1', kind: 'custom', name: 'Evening', visibility: 'private', owner_user_id: 7, can_edit: true, updated_at: '', tiles: [], ...over })
const fav = board({ id: 'favorites', kind: 'favorites', name: 'Favorites' })
const evening = board({ tiles: [
  { type: 'heading', size: 'full', text: 'Downstairs' },
  { type: 'device', size: 'small', ref: 'lamp' },
  { type: 'routine', size: 'wide', ref: 'r1' },
  { type: 'device', size: 'small', ref: 'gone' },
] })

function renderBoard(id = 'b1', state?: object) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={[{ pathname: `/boards/${id}`, state }]}>
        <Routes>
          <Route path="/boards/:id" element={<BoardPage />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

describe('BoardPage', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    api.listBoards.mockResolvedValue({ boards: [fav, evening], last_board_id: 'favorites' })
    api.getDeviceConfig.mockResolvedValue({ primary_node_id: 'n1', use_external_devices: false, nodes: [] })
    api.listDevices.mockResolvedValue([device('lamp', 'Lamp', 'light'), device('door', 'Front door', 'lock')])
    api.listDeviceRooms.mockResolvedValue([{ id: 'k', name: 'Kitchen' }])
    api.listRoutines.mockResolvedValue([{ id: 'r1', name: 'Good night' }])
    api.getDeviceState.mockResolvedValue({ state: { state: 'off' }, ui_hints: null, error: null })
    api.saveBoard.mockImplementation(async (_hh, id, body) => ({ ...(id === 'favorites' ? fav : evening), ...body }))
  })

  it('shows each tile and toggles a light with a click', async () => {
    api.controlDevice.mockResolvedValue({ success: true, error: null })
    renderBoard()
    expect(await screen.findByRole('heading', { name: 'Downstairs' })).toBeInTheDocument()
    expect(await screen.findByRole('button', { name: 'Run Good night' })).toBeInTheDocument()
    fireEvent.click(await screen.findByRole('button', { name: 'Lamp, Off' }))
    await waitFor(() => expect(api.controlDevice).toHaveBeenCalledWith('h1', 'lamp', 'turn_on', undefined, expect.anything()))
  })

  it("shows a package tile as not available yet, never as Removed", async () => {
    api.listBoards.mockResolvedValue({ boards: [fav, board({ tiles: [{ type: 'package', size: 'wide', ref: 'weather.forecast', params: { location: 'Boston' } }] })], last_board_id: 'b1' })
    renderBoard()
    expect(await screen.findByText('weather.forecast')).toBeInTheDocument()
    expect(screen.getByText('Not available yet')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Removed. Remove this tile' })).not.toBeInTheDocument()
  })

  it('removes a tile whose device is gone, for an editor', async () => {
    renderBoard()
    fireEvent.click(await screen.findByRole('button', { name: 'Removed. Remove this tile' }))
    await waitFor(() => expect(api.saveBoard).toHaveBeenCalledWith('h1', 'b1', { name: 'Evening', visibility: 'private', tiles: evening.tiles.slice(0, 3) }))
  })

  it('arranges: moves a tile by select-then-target, resizes, shares, and saves on Done', async () => {
    renderBoard()
    await screen.findByRole('button', { name: 'Lamp, Off' })
    fireEvent.click(screen.getByRole('button', { name: 'Arrange' }))
    fireEvent.click(screen.getByRole('button', { name: 'Move Good night' }))
    fireEvent.click(screen.getByRole('button', { name: 'Move here, to Downstairs' }))
    fireEvent.click(screen.getByRole('button', { name: 'Resize Lamp' }))
    fireEvent.click(screen.getByRole('button', { name: 'Only me' }))
    fireEvent.click(screen.getByRole('button', { name: 'Done' }))
    await waitFor(() => expect(api.saveBoard).toHaveBeenCalledWith('h1', 'b1', {
      name: 'Evening', visibility: 'household', tiles: [
        { type: 'routine', size: 'wide', ref: 'r1' },
        { type: 'heading', size: 'full', text: 'Downstairs' },
        { type: 'device', size: 'wide', ref: 'lamp' },
        { type: 'device', size: 'small', ref: 'gone' },
      ],
    }))
    expect(await screen.findByRole('button', { name: 'Arrange' })).toBeInTheDocument()
  })

  it('Cancel discards changes; on a board just made it deletes it', async () => {
    renderBoard()
    await screen.findByRole('button', { name: 'Lamp, Off' })
    fireEvent.click(screen.getByRole('button', { name: 'Arrange' }))
    fireEvent.click(screen.getByRole('button', { name: 'Remove Lamp' }))
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(await screen.findByRole('button', { name: 'Lamp, Off' })).toBeInTheDocument()
    expect(api.saveBoard).not.toHaveBeenCalled()
    expect(api.deleteBoard).not.toHaveBeenCalled()
  })

  it('a new board opens in Arrange and Cancel deletes it', async () => {
    api.listBoards.mockResolvedValue({ boards: [fav, board({})], last_board_id: 'favorites' })
    renderBoard('b1', { arrange: true, isNew: true })
    expect(await screen.findByText('This board is empty')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(api.deleteBoard).toHaveBeenCalledWith('h1', 'b1'))
  })

  it('adds a tile from the Add tile list', async () => {
    renderBoard()
    fireEvent.click(await screen.findByRole('button', { name: 'Arrange' }))
    fireEvent.click(screen.getByRole('button', { name: 'Add tile' }))
    const dialog = await screen.findByRole('dialog')
    fireEvent.click(within(dialog).getByRole('button', { name: 'Device' }))
    fireEvent.click(await within(dialog).findByRole('button', { name: /Front door/ }))
    fireEvent.click(screen.getByRole('button', { name: 'Done' }))
    await waitFor(() => expect(api.saveBoard.mock.calls[0][2].tiles.at(-1)).toEqual({ type: 'device', size: 'small', ref: 'door' }))
  })

  it('Favorites offers no rename, sharing or resize', async () => {
    api.listBoards.mockResolvedValue({ boards: [board({ ...fav, tiles: [{ type: 'device', size: 'small', ref: 'lamp' }] }), board({ id: 'b2', name: 'Shared', can_edit: false, visibility: 'household' })], last_board_id: 'favorites' })
    renderBoard('favorites')
    await screen.findByRole('button', { name: 'Lamp, Off' })
    fireEvent.click(screen.getByRole('button', { name: 'Arrange' }))
    expect(screen.queryByRole('button', { name: 'Rename' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Build' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Resize Lamp' })).toBeNull()
    expect(screen.getByRole('button', { name: 'Remove Lamp' })).toBeInTheDocument()
  })

  it('a household board you cannot edit has no Arrange', async () => {
    api.listBoards.mockResolvedValue({ boards: [fav, board({ id: 'b2', name: 'Shared', can_edit: false, visibility: 'household', tiles: [{ type: 'device', size: 'small', ref: 'lamp' }] })], last_board_id: 'favorites' })
    renderBoard('b2')
    expect(await screen.findByRole('button', { name: 'Lamp, Off' })).toBeInTheDocument()
    expect(screen.getByText('Shared with the household.')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Arrange' })).toBeNull()
  })

  it('edits a board as JSON: the server checks it, the preview follows, and Save saves the checked board', async () => {
    const doc = { name: 'Evening', visibility: 'private', tiles: [{ device: 'Lamp' }] }
    api.boardDocument.mockResolvedValue(doc)
    const checked = { name: 'Evening', visibility: 'private', tiles: [{ type: 'device', size: 'wide', ref: 'lamp' }] }
    api.checkBoard.mockResolvedValue({ ok: true, board: checked, errors: [], resolved: [] })
    renderBoard()
    await screen.findByRole('button', { name: 'Lamp, Off' })
    fireEvent.click(screen.getByRole('button', { name: 'Build' }))
    expect(await screen.findByText(/"device": "Lamp"/)).toBeInTheDocument()
    await waitFor(() => expect(api.checkBoard).toHaveBeenCalledWith('h1', doc), { timeout: 3000 })
    expect(await screen.findByText('No problems: 1 tiles, ready to save.')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(api.saveBoard).toHaveBeenCalledWith('h1', 'b1', checked))
    expect(await screen.findByRole('button', { name: 'Build' })).toBeInTheDocument()
  })

  it('asks Jarvis for a draft: it sends the editor’s board, the draft replaces the text, and Save saves it', async () => {
    const doc = { name: 'Evening', visibility: 'private', tiles: [{ device: 'Lamp' }] }
    api.boardDocument.mockResolvedValue(doc)
    const drafted = { name: 'Evening', visibility: 'private', tiles: [{ heading: 'Downstairs' }, { device: 'Lamp' }] }
    const checked = { name: 'Evening', visibility: 'private', tiles: [{ type: 'heading', size: 'full', text: 'Downstairs' }, { type: 'device', size: 'wide', ref: 'lamp' }] }
    api.checkBoard.mockResolvedValue({ ok: true, board: checked, errors: [], resolved: [] })
    api.draftBoard.mockResolvedValue({ reply: 'Put the lamp under a Downstairs heading.', document: drafted, check: { ok: true, board: checked, errors: [], resolved: [] } })
    renderBoard()
    await screen.findByRole('button', { name: 'Lamp, Off' })
    fireEvent.click(screen.getByRole('button', { name: 'Build' }))
    await screen.findByText(/"device": "Lamp"/)
    fireEvent.change(screen.getByLabelText('Ask Jarvis'), { target: { value: 'add a Downstairs heading' } })
    fireEvent.click(screen.getByRole('button', { name: 'Send' }))
    expect(await screen.findByText('Put the lamp under a Downstairs heading.')).toBeInTheDocument()
    expect(api.draftBoard).toHaveBeenCalledWith('h1', [{ role: 'user', content: 'add a Downstairs heading' }], doc, expect.any(AbortSignal))
    // The editor now holds the draft: its check is of the drafted board.
    await waitFor(() => expect(api.checkBoard).toHaveBeenLastCalledWith('h1', drafted), { timeout: 3000 })
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(api.saveBoard).toHaveBeenCalledWith('h1', 'b1', checked))
  })

  it('keeps Save off while the check finds problems', async () => {
    api.boardDocument.mockResolvedValue({ name: 'Evening', tiles: [{ device: 'Lampp' }] })
    api.checkBoard.mockResolvedValue({ ok: false, board: null, errors: [{ path: ['tiles', 0, 'device'], message: 'no device called "Lampp" (did you mean Lamp?)' }], resolved: [] })
    renderBoard()
    await screen.findByRole('button', { name: 'Lamp, Off' })
    fireEvent.click(screen.getByRole('button', { name: 'Build' }))
    expect(await screen.findByText('1 problem, underlined in the text.', undefined, { timeout: 3000 })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(await screen.findByRole('button', { name: 'Arrange' })).toBeInTheDocument()
    expect(api.saveBoard).not.toHaveBeenCalled()
  })

  it('says when the board does not exist', async () => {
    renderBoard('nope')
    expect(await screen.findByText('Board not found')).toBeInTheDocument()
  })
})
