// First-run setup on the empty sandbox (scripts/sandbox --profile empty, E2E_SETUP_*): the
// wizard creates the superuser, the brain step is skipped (no download), and afterwards the
// install is set up: the new superuser signs in and the setup token is spent.
import { call } from '../helpers/api'
import { env } from '../helpers/env'
import { expect, test } from '../helpers/fixtures'
import { signInUI } from '../helpers/login'
import { startSimNode } from '../helpers/simnode'

test('the wizard sets up an empty install', async ({ freshPage }) => {
  const admin = env('E2E_SETUP_ADMIN')
  const before = await call('GET', `${admin}/api/setup/state`)
  expect(before.body.needs_superuser, 'the setup sandbox is empty').toBe(true)

  // Before setup, every page leads to the wizard.
  const visitor = await freshPage()
  await visitor.goto(`${admin}/login`)
  await expect(visitor).toHaveURL(/\/setup$/)

  // The link jarvisd prints carries the one-time token (a new page: the SPA reads it on load).
  const page = await freshPage()
  await page.goto(`${admin}/setup#token=${env('E2E_SETUP_TOKEN')}`)
  const step = (name: string) => expect(page.getByRole('heading', { name }).first()).toBeVisible()
  const click = (name: string) => page.getByRole('button', { name, exact: true }).last().click()

  // S4: You → Jarvis's brain → Your home → What Jarvis can do → Get the Jarvis agent → Say hi.
  await step("Welcome. Let's set up Jarvis.")
  // The token came with the link: the form does not ask for it.
  await expect(page.getByLabel('Setup token')).toHaveCount(0)
  const email = `owner-${Date.now().toString(36)}@jarvisautomation.io`
  const password = 'Owner-Pass-123'
  await page.getByLabel('Your name').fill('Owner')
  await page.getByLabel('Email').fill(email)
  await page.getByLabel('Password', { exact: true }).fill(password)
  await click('Next')

  // Jarvis's brain: the five cards; skipped, so nothing downloads.
  await step('Where should Jarvis do its thinking?')
  await expect(page.getByRole('group', { name: 'Where Jarvis does its thinking' }).getByRole('button')).toHaveCount(5)
  await page.getByRole('button', { name: 'How to get a key' }).click()
  const help = page.getByRole('dialog', { name: 'How to get a Claude key' })
  await expect(help.getByRole('link', { name: 'Open the Claude Console' })).toHaveAttribute('href', /^https:\/\/platform\.claude\.com\//)
  await page.keyboard.press('Escape')
  await expect(help).toHaveCount(0)
  await click('Skip for now')

  // Your home: the town and time zone are saved to the household.
  await step('Your home')
  await page.getByLabel('Town').fill('Springfield, IL')
  await click('Next')

  // What Jarvis can do (item 220): web search and the reader proxy start off, the rest on,
  // the Pantry and the Google/Microsoft sign-in relay among them.
  await step('What Jarvis can do')
  const sw = (name: string) => page.getByRole('switch', { name })
  await expect(sw('Web search')).not.toBeChecked()
  await expect(sw('Reading help for web pages')).not.toBeChecked()
  for (const name of ['Add-on store (Pantry)', 'Sign in with Google and Microsoft', 'Check for updates', 'Memories', 'Learn from conversations', 'Knows what is going on', 'Voice recognition'])
    await expect(sw(name)).toBeChecked()
  await page.screenshot({ path: test.info().outputPath('setup-what-jarvis-can-do.png'), fullPage: true })
  await click('Next')

  // Get the Jarvis agent (item 221): this computer's download, the pairing form; Later moves on.
  await step('Get the Jarvis agent')
  await expect(page.getByRole('button', { name: /^Download for / })).toBeVisible()
  await expect(page.getByLabel('Another computer?')).toBeVisible()
  await page.screenshot({ path: test.info().outputPath('setup-agent.png'), fullPage: true })
  await click('Later')
  await step('Say hi to Jarvis')
  await click('Back')
  // The agent pairs with the code it shows: the step says so, and the way on is Next.
  await step('Get the Jarvis agent')
  const code = await startSimNode('wiz-agent', 'desktop', env('E2E_SETUP_SANDBOX'))
  await page.getByLabel('Code shown on the computer').fill(code)
  await page.getByRole('button', { name: 'Approve', exact: true }).click()
  await expect(page.getByText('wiz-agent is connected.')).toBeVisible({ timeout: 60_000 })
  await page.screenshot({ path: test.info().outputPath('setup-agent-paired.png'), fullPage: true })
  await click('Next')

  // Say hi: the chat and the phone (no privacy line: the step before asked); Go to Jarvis finishes.
  await step('Say hi to Jarvis')
  await expect(page.getByText('Get Jarvis on your phone')).toBeVisible()
  await expect(page.getByText(/web search is (on|off)/)).toHaveCount(0)
  await page.screenshot({ path: test.info().outputPath('setup-say-hi.png'), fullPage: true })
  await click('Go to Jarvis')
  await expect(page).toHaveURL(/\/admin\/dashboard$/)
  await expect(page.getByRole('heading', { name: 'Dashboard', exact: true })).toBeVisible()
  // The paired computer ticks Get more out of Jarvis's computer item.
  const computer = page.getByRole('listitem').filter({ hasText: 'Let Jarvis help on this computer' })
  await expect(computer.getByText('Done', { exact: true })).toBeAttached()
  await page.screenshot({ path: test.info().outputPath('home-after-agent.png'), fullPage: true })

  // What Jarvis can do turned the sign-in relay on: Privacy's switch is on, and Accounts offers
  // the built-in Google app (jarvisd checks the relay has /oauth/token).
  await page.goto(`${admin}/privacy`)
  await expect(page.getByRole('switch', { name: 'Sign in with Google and Microsoft' })).toBeChecked()
  // The Pantry is on for the household (Privacy keeps the switch), so its browse is not refused.
  await expect(page.getByRole('switch', { name: /Pantry/ })).toBeChecked()
  const token = await page.evaluate(() => localStorage.getItem('jarvis-admin:access_token') ?? '')
  const hh = JSON.parse(Buffer.from(token.split('.')[1], 'base64url').toString()).household_id as string
  const browse = await call('GET', `${admin}/api/cc/api/v0/households/${hh}/pantry/commands?per_page=1`, { token })
  expect(browse.status, 'pantry.enabled is on after first run').not.toBe(403)
  await page.screenshot({ path: test.info().outputPath('privacy-after-setup.png'), fullPage: true })
  await page.goto(`${admin}/accounts`)
  const google = page.getByRole('list', { name: 'Your accounts' }).getByRole('listitem').filter({ hasText: 'Google' })
  await expect(google.getByRole('button', { name: 'Continue with Google' })).toBeVisible()
  await page.screenshot({ path: test.info().outputPath('accounts-after-setup.png'), fullPage: true })

  // The install is set up: no superuser needed, nothing was downloaded, the token is spent.
  const after = await call('GET', `${admin}/api/setup/state`)
  expect(after.body.needs_superuser).toBe(false)
  const installs = await call('GET', `${admin}/api/llm/v1/models/installs`, { token })
  expect(installs.status).toBe(200)
  expect(JSON.stringify(installs.body)).not.toMatch(/"state":\s*"(queued|downloading|running)"/)
  const again = await call('POST', `${admin}/api/auth/setup`, {
    headers: { 'X-Jarvis-Setup-Token': env('E2E_SETUP_TOKEN') },
    body: { email: 'second@jarvisautomation.io', username: 'second', password },
  })
  expect(again.status).toBeGreaterThanOrEqual(400)

  // And the new superuser signs in from scratch.
  await page.getByRole('button', { name: 'Log out' }).click()
  await expect(page).toHaveURL(/\/login$/)
  await signInUI(page, admin, email, password)
  await expect(page).not.toHaveURL(/\/login$/)
  await page.goto(`${admin}/admin/users`)
  await expect(page.getByText(email).first()).toBeVisible()
})
