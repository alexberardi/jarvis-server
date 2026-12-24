import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import BoardPage from './BoardPage'

const api = vi.hoisted(() => ({
  listBoards: vi.fn(), saveBoard: vi.fn(), deleteBoard: vi.fn(), checkBoard: vi.fn(), boardDocument: vi.fn(), draftBoard: vi.fn(),
  getDeviceConfig: vi.fn(), listDevices: vi.fn(), listDeviceRooms: vi.fn(), getDeviceState: vi.fn(), controlDevice: vi.fn(),
  listRoutines: vi.fn(), runRoutineNow: vi.fn(), getTileData: vi.fn(), sendCallback: vi.fn(), callbackStatus: vi.fn(),
  fetchAttachment: vi.fn(),
}))
vi.mock('@/api/inbox', async (orig) => ({ ...(await orig<typeof import('@/api/inbox')>()), fetchAttachment: api.fetchAttachment }))
vi.mock('@/api/boards', async (orig) => ({ ...(await orig<typeof import('@/api/boards')>()), listBoards: api.listBoards, saveBoard: api.saveBoard, deleteBoard: api.deleteBoard, checkBoard: api.checkBoard, boardDocument: api.boardDocument, draftBoard: api.draftBoard, getTileData: api.getTileData }))
vi.mock('@/api/callbacks', async (orig) => ({ ...(await orig<typeof import('@/api/callbacks')>()), sendCallback: api.sendCallback, callbackStatus: api.callbackStatus }))
vi.mock('@/api/devices', async (orig) => ({ ...(await orig<typeof import('@/api/devices')>()),
  getDeviceConfig: api.getDeviceConfig, listDevices: api.listDevices, listDeviceRooms: api.listDeviceRooms, getDeviceState: api.getDeviceState, controlDevice: api.controlDevice }))
vi.mock('@/api/routines', async (orig) => ({ ...(await orig<typeof import('@/api/routines')>()), listRoutines: api.listRoutines, runRoutineNow: api.runRoutineNow }))
// ECharts draws nothing in jsdom; the tile's label is what this page decides.
vi.mock('@/components/boards/ChartView', () => ({ default: ({ label }: { label: string }) => <div role="img" aria-label={label} /> }))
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

  it("shows the viewer's unread inbox items, each opening its item, and the high-priority filter", async () => {
    api.listBoards.mockResolvedValue({ boards: [fav, board({ tiles: [
      { type: 'inbox', size: 'wide' },
      { type: 'inbox', size: 'wide', priority: 'high' },
      { type: 'inbox', size: 'wide', title: 'Mail' },
    ] })], last_board_id: 'b1' })
    api.getTileData.mockResolvedValue([
      { index: 0, ref: 'inbox', state: 'ready', command: '', data: { shape: 'inbox', total: 5, items: [
        { id: 'a1', title: 'Garage door open', created_at: new Date().toISOString(), category: 'alert', high: true },
        { id: 'a2', title: 'Restock the pantry', created_at: new Date().toISOString(), category: 'interactive_list' },
      ] } },
      { index: 1, ref: 'inbox', state: 'ready', command: '', data: { shape: 'inbox', total: 0, items: [] } },
      { index: 2, ref: 'inbox', state: 'error', command: '', error: "The inbox couldn't be read" },
    ])
    renderBoard()
    const inbox = await screen.findByRole('group', { name: 'Inbox, 5 unread' })
    expect(within(inbox).getByRole('link', { name: /Restock the pantry/ })).toHaveAttribute('href', '/inbox/a2')
    expect(within(inbox).getByLabelText('High priority')).toBeInTheDocument()
    expect(within(inbox).getByRole('link', { name: 'and 3 more' })).toHaveAttribute('href', '/inbox')
    expect(within(screen.getByRole('group', { name: 'Alerts, 0 unread' })).getByText('No alerts')).toBeInTheDocument()
    expect(screen.getByRole('group', { name: 'Mail: not available' })).toHaveTextContent("The inbox couldn't be read")
  })

  it("shows a camera's last ring with its picture and visitor, opening the card, and an empty doorbell", async () => {
    api.fetchAttachment.mockResolvedValue(new Blob(['jpeg'], { type: 'image/jpeg' }))
    api.listDevices.mockResolvedValue([device('cam', 'Porch camera', 'camera'), device('cam2', 'Back camera', 'camera')])
    api.listBoards.mockResolvedValue({ boards: [fav, board({ tiles: [
      { type: 'doorbell', size: 'wide', ref: 'cam' },
      { type: 'doorbell', size: 'large', ref: 'cam2' },
    ] })], last_board_id: 'b1' })
    api.getTileData.mockResolvedValue([
      { index: 0, ref: 'cam', state: 'ready', command: '', data: { shape: 'doorbell', event: {
        id: 'card 1', title: 'Someone is at the door', summary: '', created_at: new Date().toISOString(), snapshot_id: 'att1', name: 'Ana' } } },
      { index: 1, ref: 'cam2', state: 'ready', command: '', data: { shape: 'doorbell', event: null } },
    ])
    renderBoard()
    const ring = await screen.findByRole('link', { name: /^Porch camera: Someone is at the door, Ana,/ })
    expect(ring).toHaveAttribute('href', '/inbox/card%201')
    await waitFor(() => expect(api.fetchAttachment).toHaveBeenCalledWith('card 1', 'att1'))
    expect(screen.getByRole('group', { name: 'Back camera: no rings yet' })).toHaveTextContent('No rings or visitors yet')
  })

  describe('package tiles', () => {
    const pkgBoard = board({ tiles: [
      { type: 'package', size: 'small', ref: 'weather.now', params: { location: 'Boston' } },
      { type: 'package', size: 'wide', ref: 'shopping.items' },
      { type: 'package', size: 'small', ref: 'laundry.dryer' },
      { type: 'package', size: 'wide', ref: 'mail.inbox' },
      { type: 'package', size: 'wide', ref: 'printer.ink' },
    ] })
    const entries = [
      { index: 0, ref: 'weather.now', state: 'ready', command: 'weather', title: 'Weather', shape: 'value', sizes: ['small', 'wide'], node_id: 'n1', as_of: '2026-12-14T14:14:00.000Z',
        data: { shape: 'value', value: '72°', label: 'Sunny', icon: 'weather-sunny', buttons: [] } },
      { index: 1, ref: 'shopping.items', state: 'ready', command: 'shopping', title: 'Shopping list', shape: 'list', node_id: 'n1',
        data: { shape: 'list', rows: [{ title: 'Milk' }, { title: 'Eggs', subtitle: '12' }], more: 3, buttons: [{ id: 'clear', label: 'Clear list', command: 'shopping', callback: 'clear', data: { list: 'g' } }] } },
      { index: 2, ref: 'laundry.dryer', state: 'offline', command: 'laundry', title: 'Dryer', node_name: 'Kitchen Pi', as_of: '2026-12-14T14:14:00.000Z',
        data: { shape: 'status', title: 'Dryer', status: 'Drying', progress: 0.4, buttons: [{ id: 'stop', label: 'Stop', command: 'laundry', callback: 'stop', data: {} }] } },
      { index: 3, ref: 'mail.inbox', state: 'not_installed', command: 'mail' },
      { index: 4, ref: 'printer.ink', state: 'error', command: 'printer', title: 'Ink', error: 'printer not found' },
    ]

    it('shows each shape and state, never as Removed', async () => {
      api.listBoards.mockResolvedValue({ boards: [fav, pkgBoard], last_board_id: 'b1' })
      api.getTileData.mockResolvedValue(entries)
      renderBoard()
      expect(await screen.findByText('72°')).toBeInTheDocument()
      expect(screen.getByText('Sunny')).toBeInTheDocument()
      expect(screen.getByText('Eggs')).toBeInTheDocument()
      expect(screen.getByText('and 3 more')).toBeInTheDocument()
      expect(screen.getByRole('progressbar', { name: 'Dryer' })).toHaveAttribute('aria-valuenow', '40')
      expect(screen.getByText(/Kitchen Pi is offline/)).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Stop' })).toBeDisabled() // offline: buttons off (P5)
      expect(screen.getByRole('group', { name: 'Mail: Not installed' })).toBeInTheDocument()
      expect(screen.getByText("This tile isn't working")).toBeInTheDocument()
      expect(screen.getByText('printer not found')).toBeInTheDocument()
      expect(screen.queryByRole('button', { name: 'Removed. Remove this tile' })).not.toBeInTheDocument()
      expect(api.getTileData).toHaveBeenCalledWith('h1', 'b1', expect.anything())
    })

    it("draws a renamed value tile's title above its value (Q22), and none when not renamed", async () => {
      api.listBoards.mockResolvedValue({ boards: [fav, board({ tiles: [
        { type: 'package', size: 'small', ref: 'weather.now', params: { location: 'Boston' }, title: "Mom's" },
        { type: 'package', size: 'small', ref: 'weather.now', params: { location: 'Here' } },
      ] })], last_board_id: 'b1' })
      api.getTileData.mockResolvedValue([
        { ...entries[0], index: 0 },
        { ...entries[0], index: 1, data: { ...entries[0].data, value: '68°' } },
      ])
      renderBoard()
      const renamed = await screen.findByRole('group', { name: "Mom's" })
      expect(within(renamed).getByText("Mom's")).toBeInTheDocument()
      expect(within(renamed).getByText('72°')).toBeInTheDocument()
      const plain = screen.getByRole('group', { name: 'Weather' })
      expect(within(plain).getByText('68°')).toBeInTheDocument()
      expect(within(plain).queryByText('Weather')).not.toBeInTheDocument()
    })

    it('draws a chart tile with its summary, and asks for an update for a shape it does not know', async () => {
      const t0 = Date.UTC(2026, 11, 15, 12)
      api.listBoards.mockResolvedValue({ boards: [fav, board({ tiles: [
        { type: 'package', size: 'wide', ref: 'weather.hourly' },
        { type: 'package', size: 'wide', ref: 'weather.radar' },
      ] })], last_board_id: 'b1' })
      api.getTileData.mockResolvedValue([
        { index: 0, ref: 'weather.hourly', state: 'ready', command: 'weather', title: 'Hourly forecast', shape: 'chart', node_id: 'n1',
          data: { shape: 'chart', kind: 'line', unit: '°F', series: [{ label: 'Temperature', points: [[t0, 40], [t0 + 3_600_000, null], [t0 + 7_200_000, 44.5]] }], buttons: [] } },
        { index: 1, ref: 'weather.radar', state: 'ready', command: 'weather', title: 'Radar', shape: 'chart', node_id: 'n1',
          data: { shape: 'chart', kind: 'heatmap', unit: '', series: [{ label: 'Rain', points: [] }], buttons: [] } },
      ])
      renderBoard()
      expect(await screen.findByRole('img', { name: 'Hourly forecast. Temperature: 40 to 44.5 °F, last 44.5 °F' })).toBeInTheDocument()
      expect(screen.getByText('Update Jarvis to see this tile.')).toBeInTheDocument()
    })

    it('draws a device chart, opens its larger view, and a range chip asks for that chart over that range', async () => {
      const now = Date.now()
      const t0 = now - 20 * 60_000
      api.listBoards.mockResolvedValue({ boards: [fav, board({ tiles: [
        { type: 'chart', size: 'wide', chart: 'line', range: '24h', series: [{ device: 'd1', field: 'state' }] },
        { type: 'chart', size: 'wide', chart: 'line', range: '6h', title: 'Garage', series: [{ device: 'd2', field: 'state' }] },
      ] })], last_board_id: 'b1' })
      const chart = (range: string, points: [number, number | null][], since?: number) => ({
        shape: 'chart', kind: 'line', unit: '°F', range, collecting_since: since, series: [{ label: 'Bedroom temperature', points }],
      })
      api.getTileData.mockImplementation(async (_hh, _b, _s, only) => only
        ? [{ index: 0, ref: '', state: 'ready', command: '', shape: 'chart', data: chart('7d', [[t0 - 86_400_000, 60], [t0, 70]]) }]
        : [
            { index: 0, ref: '', state: 'ready', command: '', shape: 'chart', data: chart('24h', [[t0, 70], [t0 + 300_000, null], [t0 + 600_000, 71.5]], t0) },
            { index: 1, ref: '', state: 'ready', command: '', shape: 'chart', data: { ...chart('6h', []), series: [{ label: 'Garage sensor', points: [] }] } },
          ])
      renderBoard()
      expect(await screen.findByRole('img', { name: 'Bedroom temperature, last 24 hours. Bedroom temperature: 70 to 71.5 °F, last 71.5 °F' })).toBeInTheDocument()
      expect(screen.getByText(/^Collecting since /)).toBeInTheDocument() // recording began inside the range
      // A chart with no reading yet says so instead of drawing an empty axis.
      expect(within(screen.getByRole('group', { name: 'Garage' })).getByText(/Collecting readings/)).toBeInTheDocument()

      fireEvent.click(screen.getByRole('button', { name: 'Open Bedroom temperature' }))
      const dialog = await screen.findByRole('dialog', { name: 'Bedroom temperature' })
      expect(within(dialog).getAllByRole('row')).toHaveLength(4) // header + 3 readings
      expect(within(dialog).getByText('No reading')).toBeInTheDocument()
      fireEvent.click(within(dialog).getByRole('radio', { name: '7 d' }))
      expect(await within(dialog).findByRole('img', { name: /last 7 days/ })).toBeInTheDocument()
      expect(api.getTileData).toHaveBeenLastCalledWith('h1', 'b1', expect.anything(), { index: 0, range: '7d' })
      expect(api.saveBoard).not.toHaveBeenCalled() // the chips never change the board
    })

    it("runs a button's callback on the tile's node, then asks for the tile again", async () => {
      api.listBoards.mockResolvedValue({ boards: [fav, pkgBoard], last_board_id: 'b1' })
      api.getTileData.mockResolvedValue(entries)
      api.sendCallback.mockResolvedValue({ id: 'job1', status: 'pending' })
      api.callbackStatus.mockResolvedValue({ id: 'job1', status: 'completed', navigation_type: 'stack', completed_at: null, error_message: null, context_data: null })
      renderBoard()
      fireEvent.click(await screen.findByRole('button', { name: 'Clear list' }))
      await waitFor(() => expect(api.sendCallback).toHaveBeenCalledWith({ command_name: 'shopping', callback_name: 'clear', data: { list: 'g' }, target_node_id: 'n1', navigation_type: 'stack' }))
      await waitFor(() => expect(api.getTileData).toHaveBeenCalledTimes(2))
    })

    it("runs a row's button and takes the row off at once (B3)", async () => {
      const bought = (item: string) => ({ id: 'bought', label: 'Bought', command: 'shopping', callback: 'check_off', data: { item } })
      const rowEntries = [{ ...entries[1], index: 0, data: { shape: 'list', more: 0, buttons: [],
        rows: [{ title: 'Milk', buttons: [bought('milk')] }, { title: 'Eggs', buttons: [bought('eggs')] }] } }]
      api.listBoards.mockResolvedValue({ boards: [fav, board({ tiles: [{ type: 'package', size: 'wide', ref: 'shopping.items' }] })], last_board_id: 'b1' })
      api.getTileData.mockResolvedValue(rowEntries)
      api.sendCallback.mockResolvedValue({ id: 'job1', status: 'pending' })
      api.callbackStatus.mockResolvedValue({ id: 'job1', status: 'completed', navigation_type: 'stack', completed_at: null, error_message: null, context_data: null })
      renderBoard()
      fireEvent.click(await screen.findByRole('button', { name: 'Bought: Milk' }))
      await waitFor(() => expect(api.sendCallback).toHaveBeenCalledWith({ command_name: 'shopping', callback_name: 'check_off', data: { item: 'milk' }, target_node_id: 'n1', navigation_type: 'stack' }))
      await waitFor(() => expect(screen.queryByText('Milk')).not.toBeInTheDocument())
      expect(screen.getByRole('button', { name: 'Bought: Eggs' })).toBeEnabled()
    })

    it("asks before a risky command's button runs, and Cancel sends nothing (P1)", async () => {
      const unlock = { id: 'unlock', label: 'Unlock', command: 'shopping', callback: 'unlock', data: {} }
      const risky = [{ ...entries[1], index: 0, risky: true, data: { shape: 'list', more: 0, buttons: [unlock],
        rows: [{ title: 'Back door', buttons: [{ ...unlock, id: 'row-unlock', data: { door: 'back' } }] }] } }]
      api.listBoards.mockResolvedValue({ boards: [fav, board({ tiles: [{ type: 'package', size: 'wide', ref: 'shopping.items' }] })], last_board_id: 'b1' })
      api.getTileData.mockResolvedValue(risky)
      api.sendCallback.mockResolvedValue({ id: 'job1', status: 'pending' })
      api.callbackStatus.mockResolvedValue({ id: 'job1', status: 'completed', navigation_type: 'stack', completed_at: null, error_message: null, context_data: null })
      renderBoard()
      fireEvent.click(await screen.findByRole('button', { name: 'Unlock: Back door' }))
      const ask = await screen.findByRole('dialog', { name: 'Unlock: Back door?' })
      expect(ask).toHaveTextContent('Shopping asks before it acts.')
      fireEvent.click(within(ask).getByRole('button', { name: 'Cancel' }))
      await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
      expect(api.sendCallback).not.toHaveBeenCalled()

      fireEvent.click(screen.getAllByRole('button', { name: 'Unlock' }).at(-1)!) // the tile's own
      fireEvent.click(within(await screen.findByRole('dialog', { name: 'Unlock?' })).getByRole('button', { name: 'Unlock' }))
      await waitFor(() => expect(api.sendCallback).toHaveBeenCalledWith({ command_name: 'shopping', callback_name: 'unlock', data: {}, target_node_id: 'n1', navigation_type: 'stack' }))
      expect(api.sendCallback).toHaveBeenCalledTimes(1)
    })

    it('resizes a package tile in Arrange through the sizes its tile-data gives', async () => {
      api.listBoards.mockResolvedValue({ boards: [fav, pkgBoard], last_board_id: 'b1' })
      api.getTileData.mockResolvedValue(entries)
      renderBoard()
      expect(await screen.findByText('72°')).toBeInTheDocument()
      fireEvent.click(screen.getByRole('button', { name: 'Edit' }))
      // Moved first: sizes and titles follow the tile, not its place.
      fireEvent.click(screen.getByRole('button', { name: 'Move Weather' }))
      fireEvent.click(screen.getByRole('button', { name: 'Move here, to Shopping list' }))
      fireEvent.click(screen.getByRole('button', { name: 'Resize Weather' }))
      // No sizes in its entry: nothing to cycle.
      expect(screen.queryByRole('button', { name: 'Resize Shopping list' })).toBeNull()
      fireEvent.click(screen.getByRole('button', { name: 'Done' }))
      await waitFor(() => expect(api.saveBoard.mock.calls[0][2].tiles.slice(0, 2)).toEqual([
        { type: 'package', size: 'wide', ref: 'shopping.items' },
        { type: 'package', size: 'wide', ref: 'weather.now', params: { location: 'Boston' } },
      ]))
    })

    it('picks the node a per-node tile reads in Arrange, with the default named', async () => {
      api.getDeviceConfig.mockResolvedValue({ primary_node_id: 'n1', use_external_devices: false, nodes: [
        { node_id: 'n1', name: 'Kitchen Pi', room: 'kitchen', online: true },
        { node_id: 'n2', name: 'Office desktop', room: 'office', online: true },
      ] })
      api.listBoards.mockResolvedValue({ boards: [fav, pkgBoard], last_board_id: 'b1' })
      api.getTileData.mockResolvedValue(entries.map((e) => (e.ref === 'shopping.items' ? { ...e, per_node: true, node: 'n1', nodes: ['n1', 'n2'] } : e)))
      renderBoard()
      expect(await screen.findByText('72°')).toBeInTheDocument()
      // Two nodes offer it: its title names the one it reads.
      expect(screen.getByText('Shopping list · Kitchen Pi')).toBeInTheDocument()
      fireEvent.click(screen.getByRole('button', { name: 'Edit' }))
      const pick = await screen.findByRole('combobox', { name: 'Shopping list: node' })
      expect(screen.getByRole('option', { name: 'Default (Kitchen Pi)' })).toBeInTheDocument()
      // Only per-node tiles have the choice.
      expect(screen.queryByRole('combobox', { name: 'Weather: node' })).toBeNull()
      fireEvent.change(pick, { target: { value: 'n2' } })
      fireEvent.click(screen.getByRole('button', { name: 'Done' }))
      await waitFor(() => expect(api.saveBoard.mock.calls[0][2].tiles[1]).toEqual({ type: 'package', size: 'wide', ref: 'shopping.items', node: 'n2' }))
    })

    it('offers no node choice when one node offers the tile', async () => {
      api.getDeviceConfig.mockResolvedValue({ primary_node_id: 'n1', use_external_devices: false, nodes: [
        { node_id: 'n1', name: 'Kitchen Pi', room: 'kitchen', online: true },
        { node_id: 'n3', name: 'Garage Pi', room: 'garage', online: true },
      ] })
      api.listBoards.mockResolvedValue({ boards: [fav, pkgBoard], last_board_id: 'b1' })
      api.getTileData.mockResolvedValue(entries.map((e) => (e.ref === 'shopping.items' ? { ...e, per_node: true, node: 'n1', nodes: ['n1'] } : e)))
      renderBoard()
      expect(await screen.findByText('72°')).toBeInTheDocument()
      fireEvent.click(screen.getByRole('button', { name: 'Edit' }))
      expect(screen.queryByRole('combobox')).toBeNull()
    })

    it('shows a loading tile until its data comes', async () => {
      api.listBoards.mockResolvedValue({ boards: [fav, pkgBoard], last_board_id: 'b1' })
      api.getTileData.mockResolvedValue([{ index: 0, ref: 'weather.now', state: 'loading', command: 'weather', title: 'Weather' }])
      renderBoard()
      expect(await screen.findByRole('status', { name: 'Weather: loading' })).toBeInTheDocument()
    })
  })

  it('removes a tile whose device is gone, for an editor', async () => {
    renderBoard()
    fireEvent.click(await screen.findByRole('button', { name: 'Removed. Remove this tile' }))
    await waitFor(() => expect(api.saveBoard).toHaveBeenCalledWith('h1', 'b1', { name: 'Evening', visibility: 'private', tiles: evening.tiles.slice(0, 3) }))
  })

  it('arranges: moves a tile by select-then-target, resizes, shares, and saves on Done', async () => {
    renderBoard()
    await screen.findByRole('button', { name: 'Lamp, Off' })
    fireEvent.click(screen.getByRole('button', { name: 'Edit' }))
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
    expect(await screen.findByRole('button', { name: 'Edit' })).toBeInTheDocument()
  })

  it('renames a tile on this board only (Q22), and clearing the name brings its own back', async () => {
    api.saveBoard.mockImplementation(async (_hh, _id, body) => ({ ...evening, ...body }))
    renderBoard()
    await screen.findByRole('button', { name: 'Lamp, Off' })
    fireEvent.click(screen.getByRole('button', { name: 'Edit' }))
    expect(screen.queryByRole('button', { name: 'Rename Downstairs' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Rename Lamp' }))
    const dialog = screen.getByRole('dialog', { name: 'Rename tile' })
    expect(within(dialog).getByText('On this board only. Leave it empty to show “Lamp”.')).toBeInTheDocument()
    fireEvent.change(within(dialog).getByLabelText('Name on this board'), { target: { value: " Kids' lamp " } })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Rename' }))
    expect(screen.getByRole('button', { name: "Move Kids' lamp" })).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Done' }))
    await waitFor(() => expect(api.saveBoard).toHaveBeenCalledWith('h1', 'b1', expect.objectContaining({
      tiles: [evening.tiles[0], { type: 'device', size: 'small', ref: 'lamp', title: "Kids' lamp" }, evening.tiles[2], evening.tiles[3]],
    })))
    expect(await screen.findByRole('button', { name: "Kids' lamp, Off" })).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Edit' }))
    fireEvent.click(screen.getByRole('button', { name: "Rename Kids' lamp" }))
    fireEvent.change(screen.getByLabelText('Name on this board'), { target: { value: '  ' } })
    fireEvent.click(within(screen.getByRole('dialog', { name: 'Rename tile' })).getByRole('button', { name: 'Rename' }))
    expect(screen.getByRole('button', { name: 'Move Lamp' })).toBeInTheDocument()
  })

  it('Cancel discards changes; on a board just made it deletes it', async () => {
    renderBoard()
    await screen.findByRole('button', { name: 'Lamp, Off' })
    fireEvent.click(screen.getByRole('button', { name: 'Edit' }))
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
    fireEvent.click(await screen.findByRole('button', { name: 'Edit' }))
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
    fireEvent.click(screen.getByRole('button', { name: 'Edit' }))
    expect(screen.queryByRole('button', { name: 'Rename' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Edit as JSON' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Resize Lamp' })).toBeNull()
    expect(screen.getByRole('button', { name: 'Remove Lamp' })).toBeInTheDocument()
  })

  it('a household board you cannot edit has no Arrange', async () => {
    api.listBoards.mockResolvedValue({ boards: [fav, board({ id: 'b2', name: 'Shared', can_edit: false, visibility: 'household', tiles: [{ type: 'device', size: 'small', ref: 'lamp' }] })], last_board_id: 'favorites' })
    renderBoard('b2')
    expect(await screen.findByRole('button', { name: 'Lamp, Off' })).toBeInTheDocument()
    expect(screen.getByText('Shared with the household.')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull()
  })

  it('says it changes by asking or Edit; the JSON waits under a closed Advanced', async () => {
    renderBoard()
    await screen.findByRole('button', { name: 'Lamp, Off' })
    expect(screen.getByText('Change it by asking: “Add the laundry status to Evening”, or press Edit to drag tiles around.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Edit' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Ask' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Edit as JSON' }).closest('details')).not.toHaveAttribute('open')
  })

  it('edits a board as JSON: the server checks it, the preview follows, and Save saves the checked board', async () => {
    const doc = { name: 'Evening', visibility: 'private', tiles: [{ device: 'Lamp' }] }
    api.boardDocument.mockResolvedValue(doc)
    const checked = { name: 'Evening', visibility: 'private', tiles: [{ type: 'device', size: 'wide', ref: 'lamp' }] }
    api.checkBoard.mockResolvedValue({ ok: true, board: checked, errors: [], resolved: [] })
    renderBoard()
    await screen.findByRole('button', { name: 'Lamp, Off' })
    fireEvent.click(screen.getByRole('button', { name: 'Edit as JSON' }))
    expect(await screen.findByText(/"device": "Lamp"/)).toBeInTheDocument()
    await waitFor(() => expect(api.checkBoard).toHaveBeenCalledWith('h1', doc), { timeout: 3000 })
    expect(await screen.findByText('No problems: 1 tiles, ready to save.')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(api.saveBoard).toHaveBeenCalledWith('h1', 'b1', checked))
    expect(await screen.findByRole('button', { name: 'Edit as JSON' })).toBeInTheDocument()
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
    fireEvent.click(screen.getByRole('button', { name: 'Edit as JSON' }))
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
    fireEvent.click(screen.getByRole('button', { name: 'Edit as JSON' }))
    expect(await screen.findByText('1 problem, underlined in the text.', undefined, { timeout: 3000 })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(await screen.findByRole('button', { name: 'Edit' })).toBeInTheDocument()
    expect(api.saveBoard).not.toHaveBeenCalled()
  })

  it('says when the board does not exist', async () => {
    renderBoard('nope')
    expect(await screen.findByText('Board not found')).toBeInTheDocument()
  })
})
