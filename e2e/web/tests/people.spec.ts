// The People screen (docs/SIMPLE-SETUP.md, N10): the seeded household's child (Kai) and guest
// (Pat, lights and music, ending 14 days after seeding) each in a line; an admin makes someone a
// child, then a guest with an end date and scopes, each checked on the server; a child and a guest
// see the people but no controls.
import { must, newUser } from '../helpers/api'
import { env, stateFile } from '../helpers/env'
import { expect, test } from '../helpers/fixtures'

const row = (page: import('@playwright/test').Page, name: string) => page.getByRole('list', { name: 'Members' }).getByRole('listitem').filter({ hasText: name })

test.describe('the seeded household, as its admin', () => {
  test.use({ storageState: stateFile('admin') })

  test('Settings opens People; the child and the guest each read in a line', async ({ page }) => {
    await page.goto('/settings')
    await page.getByRole('link', { name: /People/ }).click()
    await expect(page).toHaveURL(/\/people$/)
    await expect(page.getByRole('heading', { name: 'People', exact: true })).toBeVisible()
    await expect(row(page, 'Kai')).toContainText("Child · can't buy things or change settings")
    await expect(row(page, 'Pat')).toContainText(/Guest until .+ · can use lights and music/)
    await row(page, 'Pat').getByRole('button', { name: 'Edit Pat' }).click()
    const dialog = page.getByRole('dialog')
    await expect(dialog.getByLabel('Access ends')).not.toHaveValue('')
    await expect(dialog.getByLabel('Lights')).toBeChecked()
    await dialog.getByRole('button', { name: 'Cancel' }).click()
    // Advanced: each role's permissions and the access tokens.
    await page.getByText('Advanced', { exact: true }).click()
    await expect(page.getByRole('heading', { name: 'What each role can do' })).toBeVisible()
    await expect(page.getByText('Assistants that use Jarvis')).toBeVisible()
  })
})

for (const role of ['child', 'guest'] as const) {
  test.describe(role, () => {
    test.use({ storageState: stateFile(role) })

    test('sees the people but no controls or invites', async ({ page }) => {
      await page.goto('/people')
      await expect(row(page, 'Kai')).toBeVisible()
      await expect(page.getByRole('list', { name: 'Members' }).getByRole('button')).toHaveCount(0)
      await expect(page.getByRole('region', { name: 'Invite someone' })).toHaveCount(0)
    })
  })
}

test('an admin makes someone a child, then a guest with an end date and scopes', async ({ asUser }) => {
  const owner = await newUser('ppl-owner', 'People home')
  const kid = await newUser('ppl-kid', 'Kid home')
  const auth = env('SBX_AUTH')
  const inv = await must('POST', `${auth}/households/${owner.householdId}/invites`, { token: owner.token, body: { default_role: 'member', max_uses: 1 } })
  await must('POST', `${auth}/households/join`, { token: kid.token, body: { invite_code: inv.code } })
  const member = async () => ((await must('GET', `${auth}/households/${owner.householdId}/members`, { token: owner.token })) as any[]).find((m) => m.user_id === kid.id)
  const name = kid.email.split('@')[0].replace(/[^a-z0-9]/g, '')

  const page = await asUser(owner)
  await page.goto('/people')
  const dialog = page.getByRole('dialog')

  await row(page, name).getByRole('button', { name: `Edit ${name}` }).click()
  await dialog.getByLabel('Role').selectOption('child')
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect.poll(async () => (await member())?.role).toBe('child')
  await expect(row(page, name)).toContainText("Child · can't buy things or change settings")

  await row(page, name).getByRole('button', { name: `Edit ${name}` }).click()
  await dialog.getByLabel('Role').selectOption('guest')
  await expect(dialog.getByRole('button', { name: 'Save' })).toBeDisabled() // a guest needs an end date
  const end = new Date(Date.now() + 10 * 86_400_000)
  const ymd = `${end.getFullYear()}-${String(end.getMonth() + 1).padStart(2, '0')}-${String(end.getDate()).padStart(2, '0')}`
  await dialog.getByLabel('Access ends').fill(ymd)
  await dialog.getByLabel('Music').check()
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect.poll(async () => (await member())?.role).toBe('guest')
  const m = await member()
  expect(m.scopes).toEqual(['music'])
  expect(new Date(m.expires_at).getTime()).toBeGreaterThan(Date.now() + 9 * 86_400_000)
  await expect(row(page, name)).toContainText(/Guest until .+ · can use music/)
})
