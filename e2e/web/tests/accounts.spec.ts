// /accounts (docs/SIMPLE-SETUP.md N1, N11): each person's Google, Microsoft and Spotify sign-ins, shared by add-ons.
// With no OAuth relay set, Google's and Microsoft's built-in Jarvis apps (items 201, 202) say sign-in is
// coming soon, with no button for anyone and never a client ID form (item 197); Spotify gives an admin Set up (item 190) and tells a member to ask
// an admin. Settings home opens the page, and a search for an OAuth setting opens it with Advanced unfolded;
// a member gets no Advanced.
import http from 'node:http'
import type { AddressInfo } from 'node:net'
import { registerComputer, startAddonNode, type AddonNode } from '../helpers/addonnode'
import { call, householdOf, joinHousehold, must, newUser, provisionNode, setSetting, tokenOf } from '../helpers/api'
import { env, stateFile } from '../helpers/env'
import { expect, sidebar, test } from '../helpers/fixtures'

test('a member sees Google and Microsoft coming soon, asks an admin to set up Spotify, and no Advanced', async ({ asUser }) => {
  const owner = await newUser('acctsowner')
  const page = await asUser(await joinHousehold(owner, await newUser('accts')))
  await page.goto('/')
  await sidebar(page).getByRole('link', { name: 'Accounts' }).click()
  await expect(page).toHaveURL(/\/accounts$/)
  await expect(page.getByRole('heading', { name: 'Accounts', level: 1 })).toBeVisible()
  await expect(page.getByText('Services Jarvis signs in to for you. Each person connects their own.')).toBeVisible()
  const list = page.getByRole('list', { name: 'Your accounts' })
  for (const name of ['Google', 'Microsoft']) {
    const row = list.getByRole('listitem').filter({ hasText: name })
    await expect(row).toContainText(`${name} sign-in is coming soon`)
    await expect(row.getByRole('button')).toHaveCount(0)
  }
  const spotify = list.getByRole('listitem').filter({ hasText: 'Spotify' })
  await expect(spotify).toContainText('Ask an admin to set up Spotify sign-in')
  await expect(spotify.getByRole('button')).toHaveCount(0)
  await expect(page.getByTestId('advanced-accounts')).toHaveCount(0)
  await page.screenshot({ path: test.info().outputPath('accounts-member.png'), fullPage: true })
})

// Items 190, 197: Google's row never shows an admin a client ID form. Under Advanced, Use your own Google app
// takes the home's own app (a fake client ID, never a real one); the row turns to Continue with Google, which
// opens Google's page (stubbed) with that client ID. A built-in Jarvis app gives the same row (ready).
test('an admin uses their own Google app from Advanced, and Continue with Google opens Google with it', async ({ asUser }) => {
  const clientID = 'e2e-fake-client-id.apps.googleusercontent.com'
  const page = await asUser(await newUser('acctsetup'))
  await page.context().route('https://accounts.google.com/**', (r) =>
    r.fulfill({ status: 200, contentType: 'text/html', body: '<title>Google sign-in (stub)</title>' }),
  )
  await page.goto('/accounts')
  const list = page.getByRole('list', { name: 'Your accounts' })
  const google = list.getByRole('listitem').filter({ hasText: 'Google' })
  const microsoft = list.getByRole('listitem').filter({ hasText: 'Microsoft' })
  for (const [name, row] of [['Google', google], ['Microsoft', microsoft]] as const) {
    await expect(row).toContainText(`${name} sign-in is coming soon`)
    await expect(row.getByRole('button')).toHaveCount(0)
  }
  await expect(page.getByLabel('Client ID')).toHaveCount(0)
  await expect(list.getByRole('listitem').filter({ hasText: 'Spotify' }).getByRole('button', { name: 'Set up Spotify sign-in' })).toBeVisible()
  await page.screenshot({ path: test.info().outputPath('accounts-admin-before.png'), fullPage: true })

  const advanced = page.getByTestId('advanced-accounts')
  await advanced.getByText('Advanced').click()
  await expect(advanced.getByRole('button', { name: 'Use your own Microsoft app' })).toBeVisible()
  await page.screenshot({ path: test.info().outputPath('accounts-admin-advanced.png'), fullPage: true })
  await advanced.getByRole('button', { name: 'Use your own Google app' }).click()
  const dialog = page.getByRole('dialog', { name: 'Use your own Google app' })
  await expect(dialog.getByRole('link', { name: /Google Cloud credentials/ })).toHaveAttribute('href', 'https://console.cloud.google.com/apis/credentials')
  await expect(dialog.getByTestId('setup-redirect')).toContainText(/\/accounts\/oauth\/callback$/)
  await expect(dialog.getByRole('button', { name: 'Copy the redirect URL' })).toBeVisible()
  await dialog.getByLabel('Client ID').fill(clientID)
  await dialog.getByLabel('Client secret').fill('e2e-fake-secret')
  await page.screenshot({ path: test.info().outputPath('accounts-admin-setup.png') })
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog).toHaveCount(0)

  const signIn = google.getByRole('button', { name: 'Continue with Google' })
  await expect(signIn).toBeVisible()
  await expect(google).toContainText('Not signed in')
  await expect(microsoft).toContainText('Microsoft sign-in is coming soon')
  await page.screenshot({ path: test.info().outputPath('accounts-admin-after.png'), fullPage: true })

  const popup = page.waitForEvent('popup')
  await signIn.click()
  const win = await popup
  await win.waitForURL(/^https:\/\/accounts\.google\.com\//)
  const at = new URL(win.url())
  expect(at.searchParams.get('client_id')).toBe(clientID)
  expect(at.searchParams.get('redirect_uri')).toMatch(/\/accounts\/oauth\/callback$/)
  await win.close()
})

// A provider sign-in comes back with ?confirm=<id>; one that isn't waiting (expired, or never
// this member's) is refused through the gateway, and nothing offers to link it.
test('a sign-in that is not waiting to be confirmed is refused, with no Link offered', async ({ asUser }) => {
  const page = await asUser(await newUser('acctconfirm'))
  await page.goto('/accounts?confirm=not-a-real-sign-in')
  await expect(page.getByText('That sign-in has expired. Start it again from Accounts.')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Link' })).toHaveCount(0)
  await expect(page).toHaveURL(/\/accounts$/)
})

test.describe('superuser', () => {
  test.use({ storageState: stateFile('superuser') })

  test('settings home opens Accounts, and an OAuth relay setting opens under its Advanced', async ({ page }) => {
    await page.goto('/admin/settings')
    await page.getByRole('link', { name: 'Accounts The sign-ins Jarvis uses for you' }).click()
    await expect(page).toHaveURL(/\/accounts$/)
    await expect(page.getByRole('heading', { name: 'Accounts', level: 1 })).toBeVisible()
    await expect(page.getByRole('list', { name: 'Your accounts' }).getByRole('listitem').filter({ hasText: 'Google' })).toContainText('Google sign-in is coming soon')

    await page.goBack()
    await page.getByLabel('Search settings').fill('oauth.relay_url')
    const hit = page.getByRole('list', { name: 'Matching settings' }).getByRole('link')
    await expect(hit).toHaveCount(1)
    await expect(hit).toContainText('Accounts')
    await hit.click()
    await expect(page).toHaveURL(/\/accounts\?advanced=accounts&q=oauth\.relay_url$/)
    const advanced = page.getByTestId('advanced-accounts')
    await expect(advanced).toHaveAttribute('open', '')
    await expect(advanced.getByText(/accounts\/oauth\/callback/)).toHaveCount(2) // Google or Microsoft, and Spotify (no relay set)
    await expect(advanced.getByText('oauth.relay_url', { exact: true })).toBeVisible()
    // Spotify: the home's own app, a client ID and no secret (no client_secret setting: the Go tests).
    await expect(advanced.getByText(/client ID here, no secret/)).toBeVisible()
    await expect(advanced.getByRole('button', { name: 'Use your own Google app' })).toBeVisible()
  })
})

// Items 201, 202: once the OAuth relay has /oauth/token (tools/fakerelay plays it), Google's and Microsoft's built-in
// Jarvis apps turn their rows to Continue with Google / Microsoft. The provider's page (stubbed) gets the built-in
// client ID, PKCE and the relay's bounce, and sends the browser to the relay, which brings it back to this install;
// jarvisd exchanges the code through the relay and the member links the account.
const relayed = [
  { name: 'Google', key: 'google', user: 'acctrelay', route: 'https://accounts.google.com/**', at: /^https:\/\/accounts\.google\.com\//,
    clientID: '683175564329-fk73ukp0g9jl8h7aiecgr8gjr62u2q4c.apps.googleusercontent.com', email: 'e2e-google@example.com', link: /^Link e2e-google@example\.com to / },
  { name: 'Microsoft', key: 'microsoft', user: 'acctrelayms', route: 'https://login.microsoftonline.com/**', at: /^https:\/\/login\.microsoftonline\.com\/common\//,
    clientID: 'bc90f307-cd29-45f0-b5ac-a7a3dca5c68a', email: 'e2e-microsoft@example.com', link: /^Link e2e-microsoft@example\.com to / },
] as const

// Item 212: after the Link, the page offers the add-ons that use the account, from the household's Pantry
// (this fake, which filters on ?provider= as Pantry does by the package's jarvis_package.yaml sign_ins).
const STORE = [
  { command_name: 'e2e_calendar', display_name: 'Calendar', description: 'Your calendar events', author: 'e2e', latest_version: '1.0.0', categories: [], verified: true,
    sign_ins: [{ provider: 'microsoft', setting: { key: 'CALENDAR_TYPE', value: 'microsoft' } }, { provider: 'google', setting: { key: 'CALENDAR_TYPE', value: 'google' } }] },
  { command_name: 'email', display_name: 'Email', description: 'Your inbox', author: 'e2e', latest_version: '1.0.0', categories: [], verified: true,
    sign_ins: [{ provider: 'google' }] },
  { command_name: 'e2e_news', display_name: 'News', description: 'Headlines', author: 'e2e', latest_version: '1.0.0', categories: [], verified: true },
]

// Item 232: Connect Gmail is the built-in Google sign-in again with the Gmail scopes the Email package reports (never
// another package's), asked only when the member presses it on Email's own page (item 262). reportScopes plays a node of the member's that has
// Email (asking Gmail) and another package that asks a Gmail scope too.
const GMAIL = ['https://www.googleapis.com/auth/gmail.readonly', 'https://www.googleapis.com/auth/gmail.send']
async function reportScopes(token: string, householdId: string, packages: Record<string, { google: string[] }>): Promise<Record<string, string>> {
  const id = crypto.randomUUID()
  const key = await provisionNode(token, householdId, { id, name: 'E2E kitchen', room: 'kitchen' })
  const headers = { 'X-API-Key': `${id}:${key}` }
  await must('PUT', `${env('SBX_CC')}/api/v0/node/provider-scopes`, { headers, body: { packages } })
  return headers
}
const emailScopes = { email: { google: GMAIL }, e2e_other: { google: ['https://www.googleapis.com/auth/gmail.modify'] } }
const stubGoogle = async (page: import('@playwright/test').Page, seen: (u: URL) => void) =>
  page.context().route('https://accounts.google.com/**', (r) => {
    const authorize = new URL(r.request().url())
    seen(authorize)
    const back = new URL(authorize.searchParams.get('redirect_uri')!)
    back.searchParams.set('code', 'e2e-code')
    back.searchParams.set('state', authorize.searchParams.get('state')!)
    return r.fulfill({ status: 302, headers: { location: back.toString() } })
  })
/** pressConnectGmail presses it on Email's page, and gives back the sign-in window once it is home again. */
const pressConnectGmail = async (page: import('@playwright/test').Page) => {
  await expect(page).toHaveURL(/\/addons\/[^/]+\/email$/)
  const popup = page.waitForEvent('popup')
  await page.getByRole('region', { name: 'Sign in' }).getByRole('button', { name: 'Connect Gmail' }).click()
  const win = await popup
  await win.waitForURL(/\/accounts\?confirm=/, { timeout: 30_000 }) // the computer takes the setting first
  return win
}
const expectGmailAsked = (authorize: URL | undefined) => {
  const scope = authorize?.searchParams.get('scope')?.split(' ') ?? []
  expect(scope).toEqual(expect.arrayContaining(GMAIL))
  expect(scope).not.toContain('https://www.googleapis.com/auth/gmail.modify')
  expect(authorize?.searchParams.get('include_granted_scopes')).toBe('true')
  expect(authorize?.searchParams.get('client_id')).toBe(relayed[0].clientID)
  expect(authorize?.searchParams.get('redirect_uri')).toBe(`${env('SBX_FAKERELAY')}/oauth/bounce`)
  expect(authorize?.searchParams.get('code_challenge_method')).toBe('S256')
}

test.describe('the OAuth relay is live', () => {
  let pantry: http.Server
  const asked: string[] = []
  test.beforeAll(async () => {
    await setSetting(env('SBX_CC'), 'oauth.relay_url', env('SBX_FAKERELAY'))
    pantry = http.createServer((req, res) => {
      const u = new URL(req.url ?? '/', 'http://x')
      const provider = u.searchParams.get('provider')
      if (provider) asked.push(provider)
      const commands = STORE.filter((c) => !provider || c.sign_ins?.some((s) => s.provider === provider))
      res.writeHead(u.pathname === '/v1/commands' ? 200 : 404, { 'Content-Type': 'application/json' })
      res.end(JSON.stringify(u.pathname === '/v1/commands' ? { commands, total: commands.length, page: 1, per_page: 100 } : { detail: 'Not found' }))
    })
    await new Promise<void>((ok) => pantry.listen(0, '127.0.0.1', ok))
  })
  test.afterAll(async () => {
    await setSetting(env('SBX_CC'), 'oauth.relay_url', '')
    pantry.close()
  })
  const usePantry = async (hh: string, on = true) => {
    const stores = [{ id: 'e2e0e2e0-0000-4000-8000-000000000212', url: `http://127.0.0.1:${(pantry.address() as AddressInfo).port}`, name: 'E2E Pantry' }]
    await must('PUT', `${env('SBX_CC')}/settings/pantry.stores?household_id=${hh}`, { token: tokenOf('superuser'), body: { value: stores } })
    await must('PUT', `${env('SBX_CC')}/settings/pantry.enabled?household_id=${hh}`, { token: tokenOf('superuser'), body: { value: on } })
  }

  // Item 212: a sign-in alone does nothing, so once a superuser links Microsoft the page offers the household's Pantry
  // add-ons that declare it (sign_ins), each with Install. Members get this offer in the app instead.
  test.describe('superuser', () => {
    test.use({ storageState: stateFile('superuser') })
    let hh = ''
    let node: Record<string, string> | undefined
    let computer: AddonNode | undefined
    test.afterAll(async () => {
      await computer?.stop()
      if (node) await call('PUT', `${env('SBX_CC')}/api/v0/node/provider-scopes`, { headers: node, body: { packages: {} } })
      if (!hh) return
      await call('DELETE', `${env('SBX_ADMIN')}/api/cc/api/v0/mobile/household/${hh}/accounts/microsoft`, { token: tokenOf('superuser') })
      await call('DELETE', `${env('SBX_ADMIN')}/api/cc/api/v0/mobile/household/${hh}/accounts/google`, { token: tokenOf('superuser') })
      await must('PUT', `${env('SBX_CC')}/settings/pantry.enabled?household_id=${hh}`, { token: tokenOf('superuser'), body: { value: false } })
    })

    // Item 220: with the household's Pantry off the offer says so, and Turn on Pantry brings it.
    test('after linking Microsoft, the page offers Calendar to install', async ({ page }) => {
      hh = await householdOf(tokenOf('superuser'))
      await usePantry(hh, false)
      await page.context().route('https://login.microsoftonline.com/**', (r) => {
        const authorize = new URL(r.request().url())
        const back = new URL(authorize.searchParams.get('redirect_uri')!)
        back.searchParams.set('code', 'e2e-code')
        back.searchParams.set('state', authorize.searchParams.get('state')!)
        return r.fulfill({ status: 302, headers: { location: back.toString() } })
      })
      await page.goto('/accounts')
      const popup = page.waitForEvent('popup')
      await page.getByRole('button', { name: 'Continue with Microsoft' }).click()
      const win = await popup
      await win.waitForURL(/\/accounts\?confirm=/)
      const link = win.getByRole('dialog', { name: /^Link e2e-microsoft@example\.com to / })
      await link.getByRole('button', { name: 'Link' }).click()
      await expect(link).toHaveCount(0)
      await expect(win.getByText(/The Pantry add-on store is off/)).toBeVisible()
      await win.waitForTimeout(400) // the Link dialog's fade-out, for the screenshot
      await win.screenshot({ path: test.info().outputPath('accounts-microsoft-pantry-off.png'), fullPage: true })
      await win.getByRole('button', { name: 'Turn on Pantry' }).click()
      await expect(win.getByText('Use your Microsoft account with:')).toBeVisible()
      const offer = win.getByRole('list', { name: 'Use your Microsoft account with' })
      await expect(offer.getByRole('listitem')).toHaveCount(1)
      await expect(offer.getByRole('button', { name: 'Install Calendar' })).toBeVisible()
      expect(asked).toContain('microsoft')
      await expect(win.getByText('That sign-in has expired', { exact: false })).toHaveCount(0)
      await win.screenshot({ path: test.info().outputPath('accounts-microsoft-use-with.png'), fullPage: true })
      await offer.getByRole('button', { name: 'Install Calendar' }).click()
      await expect(win.getByRole('dialog', { name: 'Install Calendar' })).toBeVisible()
      await win.waitForTimeout(400) // the dialog's fade-in, for the screenshot
      await win.screenshot({ path: test.info().outputPath('accounts-microsoft-use-with-install.png'), fullPage: true })
      await win.close()
    })

    test('after linking Google, the offer opens Email\'s page, which has Connect Gmail', async ({ page }) => {
      hh = await householdOf(tokenOf('superuser'))
      await usePantry(hh)
      node = await reportScopes(tokenOf('superuser'), hh, emailScopes)
      computer = await startAddonNode(await registerComputer(tokenOf('superuser'), hh, 'E2E study'), { gmail: GMAIL })
      let authorize: URL | undefined
      await stubGoogle(page, (u) => (authorize = u))
      await page.goto('/accounts')
      const popup = page.waitForEvent('popup')
      await page.getByRole('list', { name: 'Your accounts' }).getByRole('listitem').filter({ hasText: 'Google' })
        .getByRole('button', { name: /Continue with Google|Sign in again/ }).click()
      const win = await popup
      await win.waitForURL(/\/accounts\?confirm=/)
      expect(authorize?.searchParams.get('scope')).not.toMatch(/gmail\./) // a plain Google sign-in asks no Gmail
      const link = win.getByRole('dialog', { name: relayed[0].link })
      await link.getByRole('button', { name: 'Link' }).click()
      await expect(link).toHaveCount(0)
      const offer = win.getByRole('list', { name: 'Use your Google account with' })
      const email = offer.getByRole('listitem').filter({ hasText: 'Email' })
      await expect(email.getByRole('link', { name: 'Set up Email' })).toBeVisible()
      await expect(win.getByRole('button', { name: 'Connect Gmail' })).toHaveCount(0)
      await win.waitForTimeout(400) // the Link dialog's fade-out, for the screenshot
      await win.screenshot({ path: test.info().outputPath('accounts-google-offer-email.png'), fullPage: true })
      await email.getByRole('link', { name: 'Set up Email' }).click()
      const gmail = await pressConnectGmail(win)
      expectGmailAsked(authorize)
      await gmail.close()
      await win.close()
    })
  })

  test('Connect Gmail on Email\'s page asks Email\'s Gmail scopes through the relay and comes back to Accounts', async ({ asUser }) => {
    const user = await newUser('acctgmail')
    // Another package asks a Gmail scope too; Email asks its own once Gmail is picked.
    await reportScopes(user.token, user.householdId, { e2e_other: emailScopes.e2e_other })
    const computer = await startAddonNode(await registerComputer(user.token, user.householdId, 'Study PC'), { gmail: GMAIL })
    try {
      const page = await asUser(user)
      let authorize: URL | undefined
      await stubGoogle(page, (u) => (authorize = u))

      await page.goto('/connect/google')
      const gmail = page.getByRole('region', { name: 'Gmail' })
      await expect(gmail.getByRole('link', { name: 'Set up Email' })).toBeVisible()
      await expect(page.getByRole('button', { name: 'Connect Gmail' })).toHaveCount(0)
      await page.screenshot({ path: test.info().outputPath('connect-google-set-up-email.png'), fullPage: true })
      await gmail.getByRole('link', { name: 'Set up Email' }).click()
      const win = await pressConnectGmail(page)
      expectGmailAsked(authorize)
      const dialog = win.getByRole('dialog', { name: relayed[0].link })
      await dialog.getByRole('button', { name: 'Link' }).click()
      await expect(dialog).toHaveCount(0)
      await win.close()
      // The fake relay grants no Gmail, so it isn't connected and the button stays.
      await expect(page.getByRole('region', { name: 'Sign in' }).getByRole('button', { name: 'Connect Gmail' })).toBeVisible()
      await page.screenshot({ path: test.info().outputPath('addon-email-connect-gmail.png'), fullPage: true })

      // Add-ons lists Email and opens its page; the button is nowhere else.
      await page.goto('/addons')
      await expect(page.getByRole('list', { name: 'Your add-ons' }).getByRole('link', { name: /Email/ })).toBeVisible()
      await expect(page.getByRole('button', { name: 'Connect Gmail' })).toHaveCount(0)
    } finally {
      await computer.stop()
    }
  })

  // Item 254: before a sign-in, Accounts and Connect say what the member's add-ons would use it for. The built-in
  // Google sign-in asks no Gmail (Connect Gmail does), so Email and the other Gmail package are left out.
  test('Accounts and Connect say what a Google sign-in would be used for', async ({ asUser }) => {
    const user = await newUser('acctusedfor')
    await reportScopes(user.token, user.householdId, { ...emailScopes, calendar: { google: ['https://www.googleapis.com/auth/calendar.readonly'] } })
    const page = await asUser(user)
    await page.goto('/accounts')
    const row = page.getByRole('list', { name: 'Your accounts' }).getByRole('listitem').filter({ hasText: 'Google' })
    await expect(row.getByText('Not signed in · Used for: Calendar', { exact: true })).toBeVisible()
    await page.screenshot({ path: test.info().outputPath('accounts-google-used-for.png'), fullPage: true })
    await page.goto('/connect/google')
    await expect(page.getByRole('button', { name: 'Continue with Google' })).toBeVisible()
    await expect(page.getByText('Used for: Calendar', { exact: true })).toBeVisible()
    await page.screenshot({ path: test.info().outputPath('connect-google-used-for.png'), fullPage: true })
  })

  for (const p of relayed) {
    test(`Continue with ${p.name} signs in with the built-in app through the relay`, async ({ asUser }) => {
      const user = await newUser(p.user)
      await usePantry(user.householdId)
      const page = await asUser(user)
      let authorize: URL | undefined
      await page.context().route(p.route, (r) => {
        authorize = new URL(r.request().url())
        const back = new URL(authorize.searchParams.get('redirect_uri')!)
        back.searchParams.set('code', 'e2e-code')
        back.searchParams.set('state', authorize.searchParams.get('state')!)
        return r.fulfill({ status: 302, headers: { location: back.toString() } })
      })
      await page.goto('/accounts')
      const row = page.getByRole('list', { name: 'Your accounts' }).getByRole('listitem').filter({ hasText: p.name })
      const signIn = row.getByRole('button', { name: `Continue with ${p.name}` })
      await expect(signIn).toBeVisible()
      await expect(row).toContainText('Not signed in')
      await page.screenshot({ path: test.info().outputPath(`accounts-${p.key}-relay-before.png`), fullPage: true })

      const popup = page.waitForEvent('popup')
      await signIn.click()
      const win = await popup
      await win.waitForURL(/\/accounts\?confirm=/)
      expect(authorize?.href).toMatch(p.at)
      expect(authorize?.searchParams.get('client_id')).toBe(p.clientID)
      expect(authorize?.searchParams.get('redirect_uri')).toBe(`${env('SBX_FAKERELAY')}/oauth/bounce`)
      expect(authorize?.searchParams.get('code_challenge_method')).toBe('S256')
      const dialog = win.getByRole('dialog', { name: p.link })
      await expect(dialog).toBeVisible()
      await win.screenshot({ path: test.info().outputPath(`accounts-${p.key}-relay-link.png`) })
      await dialog.getByRole('button', { name: 'Link' }).click()
      await expect(dialog).toHaveCount(0)
      // Item 212: the web Store is the superuser's, so a member is offered no add-ons here (the app offers them).
      await expect(win.getByText(`Use your ${p.name} account with:`)).toHaveCount(0)
      await win.close()

      await page.reload()
      await expect(row).toContainText(p.email)
      await page.screenshot({ path: test.info().outputPath(`accounts-${p.key}-relay-after.png`), fullPage: true })
    })
  }

  // Item 205: a work tenant that blocks unverified apps refuses consent; Microsoft sends an error and no code, and the
  // relay passes Microsoft's words back to this install instead of failing.
  test('a Microsoft refusal through the relay shows Microsoft\'s words and leaves the account not signed in', async ({ asUser }) => {
    const page = await asUser(await newUser('acctrelaymsno'))
    await page.context().route('https://login.microsoftonline.com/**', (r) => {
      const authorize = new URL(r.request().url())
      const back = new URL(authorize.searchParams.get('redirect_uri')!)
      back.searchParams.set('error', 'access_denied')
      back.searchParams.set('error_description', 'AADSTS65001: The user or administrator has not consented to use the application.')
      back.searchParams.set('state', authorize.searchParams.get('state')!)
      return r.fulfill({ status: 302, headers: { location: back.toString() } })
    })
    await page.goto('/accounts')
    const row = page.getByRole('list', { name: 'Your accounts' }).getByRole('listitem').filter({ hasText: 'Microsoft' })
    const popup = page.waitForEvent('popup')
    await row.getByRole('button', { name: 'Continue with Microsoft' }).click()
    const win = await popup
    await expect(win.getByText('Microsoft said: AADSTS65001: The user or administrator has not consented')).toBeVisible()
    await expect(win.getByText('Some work or school accounts need their IT admin to approve Jarvis Automation first.')).toBeVisible()
    await win.screenshot({ path: test.info().outputPath('accounts-microsoft-relay-refused.png') })
    await win.close()

    await page.reload()
    await expect(row).toContainText('Not signed in')
  })
})

