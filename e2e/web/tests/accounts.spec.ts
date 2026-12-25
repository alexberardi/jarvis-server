// /accounts (docs/SIMPLE-SETUP.md N1, N11): each person's Google, Microsoft and Spotify sign-ins, shared by add-ons.
// The sandbox has no client IDs, so all three say they aren't set up. Settings home opens the page, and a
// search for an OAuth setting opens it with Advanced unfolded; a member gets no Advanced.
import { newUser } from '../helpers/api'
import { stateFile } from '../helpers/env'
import { expect, sidebar, test } from '../helpers/fixtures'

test('a member sees their Google, Microsoft and Spotify sign-ins, not set up, and no Advanced', async ({ asUser }) => {
  const page = await asUser(await newUser('accts'))
  await page.goto('/')
  await sidebar(page).getByRole('link', { name: 'Accounts' }).click()
  await expect(page).toHaveURL(/\/accounts$/)
  await expect(page.getByRole('heading', { name: 'Accounts', level: 1 })).toBeVisible()
  await expect(page.getByText('Services Jarvis signs in to for you. Each person connects their own.')).toBeVisible()
  const list = page.getByRole('list', { name: 'Your accounts' })
  for (const name of ['Google', 'Microsoft', 'Spotify']) {
    const row = list.getByRole('listitem').filter({ hasText: name })
    await expect(row).toContainText('Not set up yet')
    await expect(row.getByRole('button')).toHaveCount(0)
  }
  await expect(page.getByText(/needs an admin/)).toBeVisible()
  await expect(page.getByTestId('advanced-accounts')).toHaveCount(0)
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
    await expect(page.getByText(/client ID and secret, under Advanced/)).toBeVisible()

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
