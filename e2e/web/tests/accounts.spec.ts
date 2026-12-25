// /accounts (docs/SIMPLE-SETUP.md N1, N11): each person's Google, Microsoft and Spotify sign-ins, shared by add-ons.
// The sandbox has no client IDs, so all three say they aren't set up: an admin gets Set up (item 190), a
// member is told to ask an admin. Settings home opens the page, and a search for an OAuth setting opens it
// with Advanced unfolded; a member gets no Advanced.
import { joinHousehold, newUser } from '../helpers/api'
import { stateFile } from '../helpers/env'
import { expect, sidebar, test } from '../helpers/fixtures'

test('a member sees their Google, Microsoft and Spotify sign-ins, asks an admin to set them up, and no Advanced', async ({ asUser }) => {
  const owner = await newUser('acctsowner')
  const page = await asUser(await joinHousehold(owner, await newUser('accts')))
  await page.goto('/')
  await sidebar(page).getByRole('link', { name: 'Accounts' }).click()
  await expect(page).toHaveURL(/\/accounts$/)
  await expect(page.getByRole('heading', { name: 'Accounts', level: 1 })).toBeVisible()
  await expect(page.getByText('Services Jarvis signs in to for you. Each person connects their own.')).toBeVisible()
  const list = page.getByRole('list', { name: 'Your accounts' })
  for (const name of ['Google', 'Microsoft', 'Spotify']) {
    const row = list.getByRole('listitem').filter({ hasText: name })
    await expect(row).toContainText(`Ask an admin to set up ${name} sign-in`)
    await expect(row.getByRole('button')).toHaveCount(0)
  }
  await expect(page.getByTestId('advanced-accounts')).toHaveCount(0)
  await page.screenshot({ path: test.info().outputPath('accounts-member.png'), fullPage: true })
})

// Item 190: an admin sets up Google with the home's own app (a fake client ID, never a real one), the row
// turns to Sign in, and signing in opens Google's page (stubbed) with that client ID.
test('an admin sets up Google sign-in, and Sign in then opens Google with the home app', async ({ asUser }) => {
  const clientID = 'e2e-fake-client-id.apps.googleusercontent.com'
  const page = await asUser(await newUser('acctsetup'))
  await page.context().route('https://accounts.google.com/**', (r) =>
    r.fulfill({ status: 200, contentType: 'text/html', body: '<title>Google sign-in (stub)</title>' }),
  )
  await page.goto('/accounts')
  const list = page.getByRole('list', { name: 'Your accounts' })
  const google = list.getByRole('listitem').filter({ hasText: 'Google' })
  await expect(google).toContainText('Not set up yet')
  for (const name of ['Microsoft', 'Spotify']) {
    await expect(list.getByRole('listitem').filter({ hasText: name }).getByRole('button', { name: `Set up ${name} sign-in` })).toBeVisible()
  }
  await page.screenshot({ path: test.info().outputPath('accounts-admin-before.png'), fullPage: true })

  await google.getByRole('button', { name: 'Set up Google sign-in' }).click()
  const dialog = page.getByRole('dialog', { name: 'Set up Google sign-in' })
  await expect(dialog.getByRole('link', { name: /Google Cloud credentials/ })).toHaveAttribute('href', 'https://console.cloud.google.com/apis/credentials')
  await expect(dialog.getByTestId('setup-redirect')).toContainText(/\/accounts\/oauth\/callback$/)
  await expect(dialog.getByRole('button', { name: 'Copy the redirect URL' })).toBeVisible()
  await dialog.getByLabel('Client ID').fill(clientID)
  await dialog.getByLabel('Client secret').fill('e2e-fake-secret')
  await page.screenshot({ path: test.info().outputPath('accounts-admin-setup.png') })
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog).toHaveCount(0)

  const signIn = google.getByRole('button', { name: 'Sign in to Google' })
  await expect(signIn).toBeVisible()
  await expect(google).toContainText('Not signed in')
  await expect(list.getByRole('listitem').filter({ hasText: 'Microsoft' })).toContainText('Not set up yet')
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
    await expect(page.getByRole('button', { name: 'Set up Google sign-in' })).toBeVisible()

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
  })
})
