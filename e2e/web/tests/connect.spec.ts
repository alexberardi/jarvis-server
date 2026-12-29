// /connect (docs/SIMPLE-SETUP.md Connect 1–4): "Connect your inbox and calendar". Google and
// Microsoft are one sign-in (the sandbox has no client IDs, so they say they aren't set up);
// Apple and other inboxes show the steps and go on at the add-on's own page (addon-setup.spec.ts), and an
// address finds its mail servers through the gateway (N9; Yahoo is in jarvisd's own table, so no network is
// needed). This member has no add-ons yet, so each place says who can add them.
import { newUser } from '../helpers/api'
import { expect, test } from '../helpers/fixtures'

test('a member picks where their inbox is and reaches each Connect screen', async ({ asUser }) => {
  const page = await asUser(await newUser('connect'))
  await page.goto('/connect')
  await expect(page.getByRole('heading', { name: 'Connect your inbox and calendar', level: 1 })).toBeVisible()
  const list = page.getByRole('list', { name: 'Where your inbox is' })
  await expect(list.getByRole('link')).toHaveCount(4)

  await expect(list.getByRole('link', { name: /Google/ })).toContainText('Gmail and Google Calendar')
  await list.getByRole('link', { name: /Google/ }).click()
  await expect(page.getByRole('heading', { name: 'Connect Google', level: 1 })).toBeVisible()
  await expect(page.getByText('Signing in with Google isn’t set up yet')).toBeVisible()
  await expect(page.getByRole('region', { name: 'Gmail' })).toContainText('Ask whoever set up Jarvis to add the Email add-on.')
  await expect(page.getByRole('button', { name: 'Connect Gmail' })).toHaveCount(0) // it is on the add-on's page
  await page.getByRole('link', { name: 'Back' }).click()

  await list.getByRole('link', { name: /Microsoft/ }).click()
  await expect(page.getByRole('heading', { name: 'Connect Microsoft', level: 1 })).toBeVisible()
  await expect(page.getByText('Signing in with Microsoft isn’t set up yet')).toBeVisible()
  await page.getByRole('link', { name: 'Back' }).click()

  await list.getByRole('link', { name: /Apple iCloud/ }).click()
  await expect(page.getByRole('heading', { name: 'Connect iCloud', level: 1 })).toBeVisible()
  const paste = page.getByRole('region', { name: 'Where to paste it' })
  await expect(paste).toContainText('Ask whoever set up Jarvis to add the Calendar add-on.')
  await expect(paste).toContainText('Ask whoever set up Jarvis to add the Email add-on.')
  await page.getByRole('link', { name: 'Back' }).click()

  await list.getByRole('link', { name: /Something else/ }).click()
  await expect(page.getByRole('heading', { name: 'Connect your inbox', level: 1 })).toBeVisible()
  await expect(page.getByText(/only the part after the @ to Mozilla/)).toBeVisible()
  await page.getByLabel('Email').fill('sam@yahoo.com')
  await page.getByRole('button', { name: 'Find settings' }).click()
  await expect(page.getByText('Found Yahoo Mail’s settings')).toBeVisible()
  await expect(page.getByRole('link', { name: 'Show me how' })).toBeVisible()
  await expect(page.locator('input[type=password]')).toHaveCount(0)
  await expect(page.getByText('Ask whoever set up Jarvis to add the Email add-on.')).toBeVisible()
  const advanced = page.getByTestId('advanced-screen')
  await advanced.locator('summary').click()
  await expect(advanced.getByText(/imap\.mail\.yahoo\.com:993/)).toBeVisible()

  await page.getByLabel('Email').fill('sam@gmail.com')
  await page.getByRole('button', { name: 'Find settings' }).click()
  await expect(page.getByText(/then choose Connect Gmail for your mail/)).toBeVisible()
  await page.getByRole('link', { name: 'Connect Google' }).click()
  await expect(page).toHaveURL(/\/connect\/google$/)
  await expect(page.getByText(/Gmail is one more step/)).toBeVisible()
})
