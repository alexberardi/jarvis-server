// The journey lane (scripts/e2e journey, docs/dev/e2e.md): one household's first hour on a fresh
// install, in order, through the screens a household uses. First run through the wizard, a paired
// agent that is running, then Calendar and Email from the real Pantry onto it. The Google steps
// (the test account's sign-in, its events and mail, the chat) are reported as skipped until
// `loop google-consent` has written google-journey.env and those steps are built (follow-up items).
import { expect, test, type Page } from '@playwright/test'
import { existsSync } from 'node:fs'
import { call } from '../helpers/api'
import { env } from '../helpers/env'
import { startSimNode } from '../helpers/simnode'

test.describe.configure({ mode: 'serial' }) // each step needs the one before it

const AGENT = 'journey-agent'
let page: Page
let token = ''
let hh = ''

test.beforeAll(async ({ browser }) => {
  page = await (await browser.newContext()).newPage()
})

test('first run sets up the fresh install and pairs the agent', async () => {
  const admin = env('SBX_ADMIN')
  expect((await call('GET', `${admin}/api/setup/state`)).body.needs_superuser, 'the journey starts on a fresh install').toBe(true)

  await page.goto(`${admin}/setup#token=${env('SBX_SETUP_TOKEN')}`)
  const step = (name: string) => expect(page.getByRole('heading', { name }).first()).toBeVisible()
  const click = (name: string) => page.getByRole('button', { name, exact: true }).last().click()

  await step("Welcome. Let's set up Jarvis.")
  await page.getByLabel('Your name').fill('Journey')
  await page.getByLabel('Email').fill(`journey-${Date.now().toString(36)}@jarvisautomation.io`)
  await page.getByLabel('Password', { exact: true }).fill('Journey-Pass-123')
  await click('Next')
  await step('Where should Jarvis do its thinking?')
  await click('Skip for now') // the sandbox's model is already wired (--llm)
  await step('Your home')
  await page.getByLabel('Town').fill('Springfield, IL')
  await click('Next')
  await step('What Jarvis can do')
  await expect(page.getByRole('switch', { name: 'Add-on store (Pantry)' })).toBeChecked()
  await click('Next')

  await step('Get the Jarvis agent')
  const code = await startSimNode(AGENT, 'desktop', env('JARVIS_SANDBOX'))
  await page.getByLabel('Code shown on the computer').fill(code)
  await page.getByRole('button', { name: 'Approve', exact: true }).click()
  await expect(page.getByText(`${AGENT} is connected.`)).toBeVisible({ timeout: 60_000 })
  await click('Next')
  await step('Say hi to Jarvis')
  await click('Go to Jarvis')
  await expect(page).toHaveURL(/\/admin\/dashboard$/)
  await page.screenshot({ path: test.info().outputPath('dashboard-after-first-run.png'), fullPage: true })

  token = await page.evaluate(() => localStorage.getItem('jarvis-admin:access_token') ?? '')
  hh = JSON.parse(Buffer.from(token.split('.')[1], 'base64url').toString()).household_id as string
})

test('the paired agent is running', async () => {
  // Paired is not enough (#248): the node must be online, and stay online past its first check-ins.
  const admin = env('SBX_ADMIN')
  const online = async () => {
    const r = await call('GET', `${admin}/api/cc/api/v0/admin/nodes?household_id=${hh}`, { token })
    expect(r.status).toBe(200)
    return (r.body as { online: boolean }[]).filter((n) => n.online).length
  }
  await expect.poll(online, { timeout: 60_000 }).toBe(1)
  await page.waitForTimeout(30_000)
  expect(await online(), 'the agent is still online 30 s later').toBe(1)
})

for (const addon of ['Calendar', 'Email']) {
  test(`${addon} installs from the Pantry onto the agent`, async () => {
    test.setTimeout(15 * 60_000) // a real package: pip installs on the agent
    await page.goto(`${env('SBX_ADMIN')}/store`)
    await page.getByLabel('Search add-ons').fill(addon)
    await page.getByRole('button', { name: new RegExp(`^Get .*${addon}`, 'i') }).first().click()
    const dialog = page.getByRole('dialog')
    await dialog.getByRole('checkbox').first().check()
    await dialog.getByRole('button', { name: 'Install on 1 node' }).click()
    const installs = dialog.getByRole('list', { name: 'Installs' })
    // Installed or Failed, whichever comes first: a failure ends the step at once, with the dialog's reason.
    const done = installs.getByText(/^(Installed|Failed)$/)
    await expect(done).toBeVisible({ timeout: 14 * 60_000 })
    expect(await done.textContent(), `${addon}: ${await installs.textContent()}`).toBe('Installed')
    await page.screenshot({ path: test.info().outputPath(`${addon.toLowerCase()}-installed.png`), fullPage: true })
  })
}

// The real-Google steps: skipped, with the reason, until they can run.
const googleEnv = process.env.E2E_GOOGLE_ENV ?? ''
const googleSkip = !googleEnv || !existsSync(googleEnv)
  ? `no google-journey.env${googleEnv ? ` at ${googleEnv}` : ''}: run \`loop google-consent\` (#248) first`
  : 'the real-Google steps are not built yet (a follow-up item to #250)'
for (const title of [
  'Google: the test account signs in (tools/journeyseed signin)',
  "Google: today's and tomorrow's loop-journey events and today's mail exist (tools/journeyseed google)",
  "Google: chat names today's and tomorrow's events and the mail, with no repeated failing tool call",
  "Google: no token or secret in the run's files (tools/journeyseed scan)",
]) {
  test(title, () => {
    test.skip(true, googleSkip)
  })
}
