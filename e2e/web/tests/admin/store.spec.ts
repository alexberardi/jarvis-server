// /admin/store (decision 2026-10-30-admin-store-page): the superuser browses its household's
// Pantry, keeps the default bundle and installs a package on a node it picks. The Pantry is a fake
// served by this spec, set for the household only; a disposable node (helpers/addonnode) plays the
// other side of the install (verify, then its result), so the page's progress comes from cc as it
// would from a real node. One package on one node then opens its Secrets page (addon-setup.spec.ts).
import http from 'node:http'
import type { AddressInfo } from 'node:net'
import { registerComputer, startAddonNode } from '../../helpers/addonnode'
import { call, householdOf, must, tokenOf, unique } from '../../helpers/api'
import { env, stateFile } from '../../helpers/env'
import { expect, test } from '../../helpers/fixtures'

test.use({ storageState: stateFile('superuser') })

const COMMIT = 'aab6498a5f6be699d39454d280625fa483c5ad42'
const PANTRY: Record<string, unknown> = {
  '/v1/commands': {
    commands: [{ command_name: 'e2e_hello', display_name: 'Hello', description: 'Says hello', author: 'e2e', latest_version: '1.2.0', categories: [], verified: true }],
    total: 1,
    page: 1,
    per_page: 100,
  },
  '/v1/commands/e2e_hello': { command_name: 'e2e_hello', display_name: 'Hello', description: 'Says hello', latest_version: '1.2.0', github_repo_url: 'https://github.com/e2e/hello', targets: [], apt_packages: [] },
  '/v1/commands/e2e_hello/download': { git_tag: COMMIT, git_commit_sha: COMMIT },
}

let pantry: http.Server
let hh: string
const settingsURL = () => `${env('SBX_CC')}/api/v0/mobile/household/${hh}/settings`

test.beforeAll(async () => {
  pantry = http.createServer((req, res) => {
    const body = PANTRY[new URL(req.url ?? '/', 'http://x').pathname]
    res.writeHead(body ? 200 : 404, { 'Content-Type': 'application/json' })
    res.end(JSON.stringify(body ?? { detail: 'Not found' }))
  })
  await new Promise<void>((ok) => pantry.listen(0, '127.0.0.1', ok))
  const token = tokenOf('superuser')
  hh = await householdOf(token)
  const url = `http://127.0.0.1:${(pantry.address() as AddressInfo).port}`
  const stores = [{ id: 'e2e0e2e0-0000-4000-8000-000000000001', url, name: 'E2E Pantry' }]
  await must('PUT', `${env('SBX_CC')}/settings/pantry.stores?household_id=${hh}`, { token, body: { value: stores } })
  await must('PUT', `${settingsURL()}/pantry.enabled`, { token, body: { value: true } })
})

test.afterAll(async () => {
  const token = tokenOf('superuser')
  await must('PUT', `${settingsURL()}/pantry.enabled`, { token, body: { value: false } })
  await must('PUT', `${settingsURL()}/pantry.default_bundle`, { token, body: { value: '' } })
  pantry.close()
})

test('a member is refused the Store\'s calls', async () => {
  for (const path of [`/api/cc/api/v0/households/${hh}/pantry/commands`, `/api/cc/api/v0/households/${hh}/pantry/commands/e2e_hello`]) {
    const r = await call('GET', env('SBX_ADMIN') + path, { token: tokenOf('member') })
    expect(r.status, path).toBe(403)
  }
})

test('keeps the default bundle, under Advanced on the add-on and the list', async ({ page }) => {
  await page.goto('/admin/store/e2e_hello')
  await expect(page.getByRole('heading', { level: 1, name: 'Hello' })).toBeVisible()
  await page.locator('summary', { hasText: 'Advanced' }).click()
  await page.getByRole('switch', { name: 'Hello in the default bundle' }).click()
  await expect.poll(async () => (await must('GET', settingsURL(), { token: tokenOf('superuser') })).settings['pantry.default_bundle']).toBe('e2e_hello')
  await page.goto('/admin/store')
  await expect(page.getByRole('heading', { level: 1, name: 'Get add-ons' })).toBeVisible()
  await expect(page.getByTestId('package-e2e_hello')).toContainText('Says hello')
  await page.locator('summary', { hasText: 'Advanced' }).click()
  await expect(page.getByRole('list', { name: 'In the bundle' })).toContainText('Hello')
})

test("opens a package's page from the list", async ({ page }) => {
  await page.goto('/admin/store')
  await page.getByTestId('package-e2e_hello').getByRole('link').click()
  await expect(page).toHaveURL(/\/admin\/store\/e2e_hello$/)
  await expect(page.getByRole('heading', { level: 1, name: 'Hello' })).toBeVisible()
  await expect(page.getByRole('region', { name: 'About this add-on' })).toContainText('Works on')
  await page.locator('summary', { hasText: 'Advanced' }).click()
  await expect(page.getByRole('region', { name: 'About this package' })).toContainText('github.com/e2e/hello')
  await page.getByRole('button', { name: 'Back to add-ons' }).click()
  await expect(page).toHaveURL(/\/admin\/store$/)
})

test('installs a package on a chosen node, then opens its page', async ({ page }) => {
  const name = unique('store pc')
  // Not on yet: it is listed, and can't be picked until it is.
  const computer = await registerComputer(tokenOf('superuser'), hh, name)
  await page.goto('/admin/store')
  await page.getByRole('button', { name: 'Get Hello' }).click()
  const dialog = page.getByRole('dialog')
  // The superuser may be in more than one household: keep its own, then pick the node.
  if (await dialog.getByRole('button', { name: 'Next' }).isVisible()) await dialog.getByRole('button', { name: 'Next' }).click()
  const pick = dialog.getByRole('checkbox', { name: new RegExp(name) })
  await expect(pick).toBeDisabled()
  const node = await startAddonNode(computer, { installed: false })
  try {
    await expect(pick).toBeEnabled({ timeout: 15_000 })
    await pick.check()
    const [created] = await Promise.all([
      page.waitForResponse((r) => r.url().endsWith(`/nodes/${node.id}/package-install`) && r.request().method() === 'POST'),
      dialog.getByRole('button', { name: 'Install on 1 node' }).click(),
    ])
    expect(created.status()).toBe(201)
    expect(created.request().postDataJSON()).toEqual({ command_name: 'e2e_hello', github_repo_url: 'https://github.com/e2e/hello', git_tag: COMMIT })
    await expect(page).toHaveURL(new RegExp(`/addons/${node.id}/e2e_hello$`), { timeout: 15_000 })
  } finally {
    await node.stop()
  }
})

// Several pantries (decision 2026-11-11-several-pantries): with two stores the page offers a picker,
// and what it lists and installs comes from the store picked, which this browser remembers.
test('browses the store picked from several', async ({ page }) => {
  const workshop = http.createServer((req, res) => {
    const path = new URL(req.url ?? '/', 'http://x').pathname
    const body =
      path === '/v1/commands'
        ? { commands: [{ command_name: 'e2e_garage', display_name: 'Garage', description: 'Opens the garage', author: 'e2e', latest_version: '0.3.0', categories: [], verified: true }], total: 1, page: 1, per_page: 100 }
        : null
    res.writeHead(body ? 200 : 404, { 'Content-Type': 'application/json' })
    res.end(JSON.stringify(body ?? { detail: 'Not found' }))
  })
  await new Promise<void>((ok) => workshop.listen(0, '127.0.0.1', ok))
  const token = tokenOf('superuser')
  const put = (stores: unknown[]) => must('PUT', `${env('SBX_CC')}/settings/pantry.stores?household_id=${hh}`, { token, body: { value: stores } })
  const one = (await must('GET', settingsURL(), { token })).settings['pantry.stores']
  try {
    // The new store is sent without an id: cc makes it.
    await put([...one, { url: `http://127.0.0.1:${(workshop.address() as AddressInfo).port}`, name: 'Workshop' }])
    await page.goto('/admin/store')
    // Which store is under Advanced.
    await page.locator('summary', { hasText: 'Advanced' }).click()
    const picker = page.getByRole('combobox', { name: 'Pantry store' })
    await expect(picker).toHaveValue(one[0].id)
    await expect(page.getByTestId('package-e2e_hello')).toBeVisible()
    await picker.selectOption({ label: 'Workshop' })
    await expect(page.getByTestId('package-e2e_garage')).toBeVisible()
    await expect(page.getByTestId('package-e2e_hello')).toHaveCount(0)
    await page.reload()
    await expect(page.getByTestId('package-e2e_garage')).toBeVisible()
  } finally {
    await put(one)
    workshop.close()
  }
})
