// /devices/add, "Add to your home" (docs/SIMPLE-SETUP.md N12, simple setup 5a): the real lan-devices
// route answers a member and the real PUT smart-home/config refuses one; then, with the browse and the
// node's device scan stubbed (no real LAN or node in screenshots), a member ticks a find and a camera
// added by hand, gets each one's board and adds the camera; an admin brings in Home Assistant, sees
// the rooms board and moves a device. A found speaker is set up from there (Speaker 1-2): with the
// speaker's own answers stubbed (no real speaker in the sandbox), jarvisd's status route and the room are real.
import type { Page } from '@playwright/test'
import { householdOf, must, newUser, provisionNode, tokenOf, unique } from '../helpers/api'
import { env, stateFile } from '../helpers/env'
import { expect, test } from '../helpers/fixtures'

const found = {
  devices: [
    { kind: 'home_assistant', name: 'Home', address: '192.168.1.10', port: 8123, service: '_home-assistant._tcp' },
    { kind: 'hue', name: 'Philips Hue - 1A2B3C', address: '192.168.1.20', port: 443, service: '_hue._tcp' },
    { kind: 'tv', name: 'Living room TV', address: '192.168.1.30', port: 8009, service: '_googlecast._tcp' },
  ],
}

async function stubBrowse(page: Page) {
  await page.route('**/lan-devices', (r) => r.fulfill({ json: found }))
}

const scanned = [
  { entity_id: 'light.ceiling', name: 'Ceiling light', domain: 'light', protocol: null, area: 'Kitchen', already_registered: false, existing_device_id: null },
  { entity_id: 'switch.coffee', name: 'Coffee plug', domain: 'switch', protocol: null, area: 'Kitchen', already_registered: false, existing_device_id: null },
  { entity_id: 'fan.study', name: 'Desk fan', domain: 'fan', protocol: null, already_registered: false, existing_device_id: null },
  { entity_id: 'camera.front', name: 'Front door camera', domain: 'camera', protocol: null, local_ip: '192.168.1.40', already_registered: false, existing_device_id: null },
]
const device = (d: (typeof scanned)[number], i: number, room: string | null) => ({ ...d, id: `dev-${i}`, household_id: 'h', room_id: room, room_name: room && 'Kitchen', source: 'direct', is_controllable: true, supported_actions: null })

/** stubNode stands in for an online node and its device scan, and for the registry the import fills. */
async function stubNode(page: Page) {
  const rooms = [{ id: 'room-k', name: 'Kitchen' }]
  let devices: ReturnType<typeof device>[] = []
  await page.route('**/smart-home/config', (r) => r.fulfill({ json: r.request().method() === 'PUT' ? { device_manager: 'home_assistant', primary_node_id: 'n1', use_external_devices: false }
    : { device_manager: 'jarvis_direct', primary_node_id: 'n1', use_external_devices: false, nodes: [{ node_id: 'n1', name: 'Kitchen speaker', room: null, online: true }] } }))
  await page.route('**/nodes/n1/device-scan/request', (r) => r.fulfill({ json: { id: 'scan-1' } }))
  await page.route('**/nodes/n1/device-scan/scan-1', (r) => r.fulfill({ json: { status: 'completed', devices: scanned, error_message: null } }))
  await page.route(/\/households\/[^/]+\/rooms$/, (r) => r.fulfill({ json: rooms }))
  await page.route('**/devices/import', (r) => {
    const sent = (r.request().postDataJSON() as { devices: { entity_id: string; room_id: string | null }[] }).devices
    devices = [...devices, ...sent.map((s) => device(scanned.find((d) => d.entity_id === s.entity_id)!, scanned.findIndex((d) => d.entity_id === s.entity_id), s.room_id))]
    return r.fulfill({ json: { created: sent.length, updated: 0 } })
  })
  await page.route(/\/households\/[^/]+\/devices$/, (r) => r.fulfill({ json: devices }))
  await page.route(/\/households\/[^/]+\/devices\/dev-\d+$/, (r) => {
    const body = r.request().postDataJSON() as { room_id: string | null }
    devices = devices.map((d) => (r.request().url().endsWith(d.id) ? { ...d, room_id: body.room_id, room_name: body.room_id && 'Kitchen' } : d))
    return r.fulfill({ json: devices.find((d) => r.request().url().endsWith(d.id)) })
  })
}

async function capture(page: Page, state: string) {
  await page.emulateMedia({ reducedMotion: 'reduce' })
  for (const [viewport, width, height] of [['phone', 390, 844], ['desktop', 1440, 900]] as const) {
    await page.setViewportSize({ width, height })
    for (const theme of ['light', 'dark']) {
      await page.evaluate((dark) => document.documentElement.classList.toggle('dark', dark), theme === 'dark')
      await page.waitForTimeout(200)
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
      await page.screenshot({ path: test.info().outputPath(`${state}-${viewport}-${theme}.png`), fullPage: true })
    }
  }
  await page.evaluate(() => document.documentElement.classList.remove('dark'))
}

test.describe('member', () => {
  test.use({ storageState: stateFile('member') })

  test('the lan-devices route answers a member of the household', async () => {
    const token = tokenOf('member')
    const hh = await householdOf(token)
    const body = await must('GET', `${env('SBX_CC')}/api/v0/households/${hh}/lan-devices`, { token })
    expect(Array.isArray(body.devices)).toBe(true)
  })

  test('PUT smart-home/config refuses a member: what controls the home is an admin\'s', async () => {
    const token = tokenOf('member')
    const hh = await householdOf(token)
    const res = await fetch(`${env('SBX_CC')}/api/v0/households/${hh}/smart-home/config`, {
      method: 'PUT', headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' }, body: JSON.stringify({ device_manager: 'home_assistant' }),
    })
    expect(res.status).toBe(403)
  })

  test('ticks a find and a camera added by hand, gets their boards and adds the camera', async ({ page }) => {
    await stubBrowse(page)
    await stubNode(page)
    await page.goto('/devices')
    await page.getByRole('link', { name: 'Add to your home' }).click()
    await expect(page.getByRole('heading', { name: 'Add to your home' })).toBeVisible()
    await page.getByRole('checkbox', { name: 'Add Home' }).check()
    await page.getByLabel('Address').fill('192.168.1.40:554')
    await page.getByLabel('What is it').selectOption('camera')
    await page.getByRole('button', { name: 'Add to the list' }).click()
    await expect(page.getByRole('checkbox', { name: 'Add Camera you added' })).toBeChecked()
    await capture(page, 'add-to-your-home')
    await page.getByRole('button', { name: 'Continue (2)' }).click()
    await expect(page.getByRole('heading', { name: 'Set them up' })).toBeVisible()
    await capture(page, 'next-steps')
    await page.getByRole('link', { name: 'Set up Camera you added' }).click()
    await expect(page).toHaveURL(/\/devices\/add\/camera$/)
    await expect(page.getByRole('heading', { name: 'Found a camera' })).toBeVisible()
    await capture(page, 'camera-add')
    await page.getByRole('button', { name: 'Add camera' }).click()
    await expect(page.getByText('Front door camera is in Jarvis')).toBeVisible()
    await expect(page.getByRole('link', { name: 'Watch it live' })).toHaveAttribute('href', '/devices/dev-3/live')
    await expect(page.getByRole('link', { name: 'Tell me when…' })).toHaveAttribute('href', '/devices/dev-3/areas')
    await capture(page, 'camera-added')
  })
})

test.describe('admin', () => {
  test.use({ storageState: stateFile('admin') })

  test('brings in Home Assistant, sees the rooms and moves a device', async ({ page }) => {
    await stubBrowse(page)
    await stubNode(page)
    await page.goto('/devices/add')
    await page.getByRole('checkbox', { name: 'Add Home' }).check()
    await page.getByRole('checkbox', { name: 'Add Philips Hue - 1A2B3C' }).check()
    await page.getByRole('button', { name: 'Continue (2)' }).click()
    await page.getByRole('link', { name: 'Set up', exact: true }).click()
    await expect(page.getByRole('heading', { name: 'Found on your Wi-Fi' })).toBeVisible()
    await expect(page.getByRole('checkbox', { name: 'Control Home' })).toBeChecked()
    await capture(page, 'smart-home')
    const put = page.waitForRequest((r) => r.url().endsWith('/smart-home/config') && r.method() === 'PUT')
    await page.getByRole('button', { name: 'Continue' }).click()
    expect((await put).postDataJSON()).toEqual({ device_manager: 'home_assistant' })
    await expect(page.getByRole('heading', { name: 'We sorted them into rooms' })).toBeVisible()
    await expect(page.getByRole('region', { name: 'Kitchen' }).getByRole('button', { name: 'Move Coffee plug' })).toBeVisible()
    await expect(page.getByText('1 without a room')).toBeVisible()
    await capture(page, 'smart-home-rooms')
    await page.getByRole('button', { name: 'Move Desk fan' }).click()
    await page.getByLabel('Room', { exact: true }).selectOption('room-k')
    await page.getByRole('button', { name: 'Move', exact: true }).click()
    await expect(page.getByRole('region', { name: 'Kitchen' }).getByRole('button', { name: 'Move Desk fan' })).toBeVisible()
    await expect(page.getByText('without a room')).toHaveCount(0)
    await page.getByRole('link', { name: 'Looks good' }).click()
    await expect(page).toHaveURL(/\/devices$/)
  })
})

test.describe('superuser', () => {
  test.use({ storageState: stateFile('superuser') })

  test('when the scan finds nothing, Find its add-on opens the store searched for it', async ({ page }) => {
    await stubBrowse(page)
    await page.goto('/devices/add')
    await page.getByRole('checkbox', { name: 'Add Philips Hue - 1A2B3C' }).check()
    await page.getByRole('button', { name: 'Continue (1)' }).click()
    await page.route('**/smart-home/config', (r) => r.fulfill({ json: { device_manager: 'jarvis_direct', primary_node_id: 'n1', use_external_devices: false, nodes: [{ node_id: 'n1', name: 'Kitchen speaker', room: null, online: true }] } }))
    await page.route('**/nodes/n1/device-scan/request', (r) => r.fulfill({ json: { id: 'scan-1' } }))
    await page.route('**/nodes/n1/device-scan/scan-1', (r) => r.fulfill({ json: { status: 'completed', devices: [], error_message: null } }))
    await page.getByRole('link', { name: 'Set up' }).click()
    await page.getByRole('button', { name: 'Continue' }).click()
    // The household's Pantry is off unless store.spec.ts ran first; the store's own calls are its spec's.
    await page.route('**/pantry/commands?*', (r) => r.fulfill({ json: { commands: [] } }))
    await page.getByRole('link', { name: 'Find its add-on' }).click()
    await expect(page).toHaveURL(/\/admin\/store\?q=Hue$/)
    await expect(page.getByRole('searchbox', { name: 'Search add-ons' })).toHaveValue('Hue')
  })
})

test('a found speaker gets its Wi-Fi, then its room', async ({ asUser }) => {
  const u = await newUser('speaker')
  const id = unique('speaker')
  const page = await asUser(u)
  const speaker = { kind: 'speaker', name: 'Jarvis setup', address: '192.168.1.50', port: 8080, service: '_jarvis-setup._tcp' }
  await page.route('**/lan-devices', (r) => r.fulfill({ json: { devices: [speaker] } }))
  await page.route((url) => url.pathname.endsWith('/lan-devices/speaker'), (r) => r.fulfill({ json: {
    info: { node_id: 'pi-e2e', firmware_version: '1.0.0', setup_mode: 'lan' },
    networks: [{ ssid: 'MapleHome', signal_strength: -40, security: 'WPA2' }, { ssid: 'MapleHome-5G', signal_strength: -60, security: 'WPA2' }],
  } }))
  // The speaker would redeem the token jarvisd hands it; the test registers the node the same way.
  let sent: Record<string, unknown> = {}
  await page.route('**/lan-devices/speaker/provision', async (r) => {
    sent = r.request().postDataJSON()
    await provisionNode(u.token, u.householdId, { id, name: id, room: 'default' })
    await r.fulfill({ json: { node_id: id } })
  })

  await page.goto('/devices/add')
  await page.getByRole('checkbox', { name: 'Add Jarvis setup' }).check()
  await page.getByRole('button', { name: 'Continue (1)' }).click()
  await page.getByRole('link', { name: 'Set it up' }).click()
  await expect(page.getByRole('heading', { name: 'Found a Jarvis speaker' })).toBeVisible()
  await expect(page.getByLabel('Wi-Fi', { exact: true })).toHaveValue('MapleHome')
  await expect(page.getByText('192.168.1.50:8080')).toBeHidden()
  await capture(page, 'speaker-found')
  await page.getByLabel('Wi-Fi password').fill('hunter22')
  await page.getByRole('button', { name: 'Connect speaker' }).click()

  await expect(page.getByRole('heading', { name: 'Where is it?' })).toBeVisible({ timeout: 15000 })
  expect(sent).toMatchObject({ address: '192.168.1.50', port: 8080, wifi_ssid: 'MapleHome', wifi_password: 'hunter22' })
  // A new household has no rooms yet, so the new-room field is already open.
  await page.getByLabel('New room').fill('Kitchen')
  await page.getByRole('button', { name: 'Add room' }).click()
  await expect(page.getByRole('radio', { name: 'Kitchen' })).toBeChecked()
  await capture(page, 'speaker-room')
  await page.getByRole('button', { name: 'Done' }).click()

  // Done opens the new speaker's own page, where its test sound is (N5).
  await expect(page).toHaveURL(new RegExp(`/devices/speaker/${id}$`))
  await expect(page.getByRole('heading', { name: 'Kitchen speaker' })).toBeVisible()
  await expect(page.getByText('Kitchen', { exact: true })).toBeVisible()
})
