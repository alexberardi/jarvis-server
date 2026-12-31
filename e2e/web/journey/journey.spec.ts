// The journey lane (scripts/e2e journey, docs/dev/e2e.md): one household's first hour on a fresh
// install, in order, through the screens a household uses. First run through the wizard, a paired
// agent that is running, then Calendar and Email from the real Pantry onto it. On the add-on pages:
// Email set to Gmail, cleared and set again; Calendar given a choice, a setting and a password,
// uninstalled, reinstalled with nothing set, and set to Google (the shared sign-in). The Google steps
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
  await expect(page.getByText(`${AGENT} is online.`)).toBeVisible({ timeout: 60_000 })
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

/**
 * install gets the add-on from the Pantry through the Store page onto the agent. With the one
 * computer, the dialog picks it and opens the add-on's page once it is installed (#1044).
 */
async function install(addon: string, shot: string) {
  await page.goto(`${env('SBX_ADMIN')}/store`)
  await page.getByLabel('Search add-ons').fill(addon)
  await page.getByRole('button', { name: new RegExp(`^Get .*${addon}`, 'i') }).first().click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByText(`It goes on ${AGENT}.`)).toBeVisible({ timeout: 30_000 })
  await dialog.getByRole('button', { name: 'Install', exact: true }).click()
  const installs = dialog.getByRole('list', { name: 'Installs' })
  // Its page or Failed, whichever comes first: a failure ends the step at once, with the dialog's reason.
  const failed = installs.getByText('Failed', { exact: true }).first()
  await expect(failed.or(page.getByRole('button', { name: 'Uninstall' }))).toBeVisible({ timeout: 14 * 60_000 })
  expect(await failed.isVisible() ? await installs.textContent() : '', `${addon} failed to install`).toBe('')
  await expect(page).toHaveURL(/\/addons\/[^/]+\/[^/]+$/)
  await page.screenshot({ path: test.info().outputPath(shot), fullPage: true })
}

for (const addon of ['Calendar', 'Email']) {
  test(`${addon} installs from the Pantry onto the agent`, async () => {
    test.setTimeout(15 * 60_000) // a real package: pip installs on the agent
    await install(addon, `${addon.toLowerCase()}-installed.png`)
  })
}

// Part B: the add-on's own page (docs/SETUP-PARITY.md item 3). A value is saved there and cleared
// again, and Uninstall must take every value and password with it (#1031): a reinstall starts empty.
let agentId = ''

/** open goes to the add-on's page from Add-ons, as a household does, and waits for its fields. */
async function open(addon: string) {
  await page.goto(`${env('SBX_ADMIN')}/addons`)
  await page.getByRole('list', { name: 'Your add-ons' }).getByRole('link', { name: new RegExp(addon) }).click()
  await expect(page.getByRole('button', { name: 'Save' })).toBeEnabled({ timeout: 60_000 })
  agentId = new URL(page.url()).pathname.split('/').at(-2) ?? ''
}

/** save presses Save and waits for what the real check found: anything but a refusal means it is saved. */
async function save() {
  await page.getByRole('button', { name: 'Save' }).click()
  const outcome = page.getByText(/( is ready\.| isn’t working yet\.|^Saved$|^Nothing was saved$|^That didn’t work$| hasn’t taken the change yet$|^Fill in what’s missing first\.$)/)
  await expect(outcome.first()).toBeVisible({ timeout: 60_000 })
  expect(await outcome.first().textContent(), 'the values are saved on the agent').toMatch(/ is ready\.| isn’t working yet\.|^Saved$/)
}

/** status is what the agent last told jarvisd (#1043) about the package with this key (it reports display names): key -> set, or undefined while it lists none. */
async function status(key: string): Promise<Record<string, boolean> | undefined> {
  const r = await call('GET', `${env('SBX_CC')}/api/v0/nodes/${agentId}/secrets/status`, { token })
  expect(r.status, `secrets status of ${agentId}: ${JSON.stringify(r.body)}`).toBe(200)
  const p = (r.body.packages as { name: string; secrets: { key: string; is_set: boolean }[] }[]).find((x) => x.secrets.some((s) => s.key === key))
  return p && Object.fromEntries(p.secrets.map((s) => [s.key, s.is_set]))
}

/** provider picks Email's provider on its page, saves, and checks it reads back after a reload. */
async function provider(value: string) {
  await page.getByLabel('Email Provider').selectOption(value)
  await save()
  await page.reload()
  await expect(page.getByLabel('Email Provider')).toHaveValue(value)
  await expect.poll(async () => (await status('EMAIL_PROVIDER'))?.EMAIL_PROVIDER, { timeout: 30_000 }).toBe(value !== '')
}

test('Email is set to Gmail on its page, cleared, and set again', async () => {
  // Gmail: the shared Google sign-in serves Email and Calendar (#224, #1020); the Google steps need it.
  await open('Email')
  await provider('gmail')
  await page.screenshot({ path: test.info().outputPath('email-set-gmail.png'), fullPage: true })
  await provider('') // Not set: the saved value is cleared on the agent
  await page.screenshot({ path: test.info().outputPath('email-cleared.png'), fullPage: true })
  await provider('gmail')
})

test('Calendar is set on its page: a choice, a setting and a password', async () => {
  // iCloud, for a password to uninstall; Google comes after the reinstall.
  await open('Calendar')
  await page.getByLabel('Calendar Type').selectOption('icloud')
  await page.getByLabel('Apple ID').fill('journey@icloud.example')
  await page.getByLabel('Password', { exact: true }).fill('journey-app-pass')
  await page.getByLabel('Calendar for new events').fill('Family')
  await save()
  await page.reload()
  await expect(page.getByLabel('Calendar Type')).toHaveValue('icloud')
  await expect(page.getByLabel('Calendar for new events')).toHaveValue('Family')
  await expect(page.getByLabel('Password (Set)')).toHaveValue('') // saved, never shown back
  await expect.poll(async () => (await status('CALENDAR_TYPE'))?.CALENDAR_PASSWORD, { timeout: 30_000 }).toBe(true)
  await page.screenshot({ path: test.info().outputPath('calendar-set.png'), fullPage: true })
})

test('Calendar uninstalls from its page', async () => {
  await open('Calendar')
  await page.getByRole('button', { name: 'Uninstall' }).click()
  const dialog = page.getByRole('dialog', { name: /^Uninstall .*\?$/ })
  await expect(dialog).toContainText(`deletes its settings, passwords, keys and saved data on ${AGENT}`)
  await page.waitForTimeout(400) // the dialog's fade-in, for the screenshot
  await page.screenshot({ path: test.info().outputPath('calendar-uninstall.png') })
  await dialog.getByRole('button', { name: 'Uninstall' }).click()
  await expect(page).toHaveURL(/\/addons$/, { timeout: 120_000 })
  await expect(page.getByRole('list', { name: 'Your add-ons' }).getByRole('link', { name: /Calendar/ })).toHaveCount(0)
  await page.screenshot({ path: test.info().outputPath('calendar-uninstalled.png'), fullPage: true })
})

test('Calendar reinstalled from the Pantry starts with nothing set', async () => {
  test.setTimeout(15 * 60_000) // a real package again
  await install('Calendar', 'calendar-reinstalled.png')
  await open('Calendar')
  await expect(page.getByLabel('Calendar Type')).toHaveValue('')
  await expect(page.getByLabel('Calendar for new events')).toHaveValue('')
  await expect(page.getByLabel(/\(Set\)$/)).toHaveCount(0)
  // The agent's own report agrees once it has Calendar again: none of its values or passwords came back.
  const setKeys = async () => {
    const s = await status('CALENDAR_TYPE')
    return s ? Object.keys(s).filter((k) => s[k]) : 'not reported yet'
  }
  await expect.poll(setKeys, { timeout: 60_000 }).toEqual([])
  await page.screenshot({ path: test.info().outputPath('calendar-reinstalled-empty.png'), fullPage: true })

  // Back on Google for the Google steps that follow.
  await page.getByLabel('Calendar Type').selectOption('google')
  // The package declares it required (the SDK's default), though its help says to leave it empty;
  // an unknown name reads the main calendar, and "primary" is that calendar's id on Google.
  await page.getByLabel('Calendar for new events').fill('primary')
  await save()
  await page.reload()
  await expect(page.getByLabel('Calendar Type')).toHaveValue('google')
  await page.screenshot({ path: test.info().outputPath('calendar-set-google.png'), fullPage: true })
})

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
