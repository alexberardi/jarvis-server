// A household's people on the web (mobile's Household settings): an admin renames the household
// on Your home and makes an invite code on People; someone else joins with it from their own Your
// home; the admin makes them a power user and removes them on People. Each change checked on the server.
import { must, newUser } from '../helpers/api'
import { env } from '../helpers/env'
import { expect, sidebar, test } from '../helpers/fixtures'

test('rename, invite, join, change a role and remove', async ({ asUser }) => {
  const owner = await newUser('hh-owner', 'E2E home')
  const guest = await newUser('hh-guest', 'Guest home')
  const auth = env('SBX_AUTH')
  const members = async () => (await must('GET', `${auth}/households/${owner.householdId}/members`, { token: owner.token })) as any[]

  const page = await asUser(owner)
  await page.goto('/chat')
  await sidebar(page).getByRole('link', { name: 'Your home' }).click()
  await page.getByLabel('Household name').fill('The E2E House')
  await page.getByRole('region', { name: 'Name' }).getByRole('button', { name: 'Save' }).click()
  await expect.poll(async () => (await must('GET', `${auth}/households/${owner.householdId}`, { token: owner.token })).name).toBe('The E2E House')

  await sidebar(page).getByRole('link', { name: 'People' }).click()
  const invites = page.getByRole('region', { name: 'Invite someone' })
  await invites.getByRole('button', { name: 'New invite code' }).click()
  const code = (await invites.getByRole('status').locator('code').textContent())?.trim() ?? ''
  expect(code).not.toBe('')
  // Setup parity 6: the new code also shows as a QR the Jarvis app scans to join.
  await expect(invites.getByRole('img', { name: `Invite code ${code} for the Jarvis app` })).toBeVisible()

  const guestPage = await asUser(guest)
  await guestPage.goto('/household')
  const join = guestPage.getByRole('region', { name: 'Join a household' })
  await join.getByLabel('Invite code').fill(code)
  await join.getByRole('button', { name: 'Join' }).click()
  await expect(guestPage.getByRole('heading', { name: 'Your home', exact: true })).toBeVisible()
  await expect(guestPage.getByText(/of The E2E House\.$/)).toBeVisible()

  await page.reload()
  const list = page.getByRole('list', { name: 'Members' })
  const guestName = guest.email.split('@')[0].replace(/[^a-z0-9]/g, '')
  await list.getByRole('button', { name: `Edit ${guestName}` }).click()
  await page.getByRole('dialog').getByLabel('Role').selectOption('power_user')
  await page.getByRole('dialog').getByRole('button', { name: 'Save' }).click()
  await expect.poll(async () => (await members()).find((m) => m.user_id === guest.id)?.role).toBe('power_user')

  await list.getByRole('button', { name: `Edit ${guestName}` }).click()
  await page.getByRole('dialog').getByRole('button', { name: `Remove ${guestName}` }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Remove', exact: true }).click()
  await expect(list.getByText(guestName)).toHaveCount(0)
  expect((await members()).some((m) => m.user_id === guest.id)).toBe(false)
})
