// Errands on the web (docs/SIMPLE-SETUP.md, the Errands board): what Jarvis does in its own
// browser. The box drafts the errand in chat; scheduled errands repeat, so they are Jobs now and
// the old address opens Jobs. A running errand needs a real Chromium the web lane doesn't install
// (see /tasks/errand/:id/live in e2e/coverage.json); the page's rows are covered by ErrandsPage.test.tsx.
import { newUser, provisionNode, unique } from '../helpers/api'
import { expect, sidebar, test } from '../helpers/fixtures'

test('Errands drafts an errand in chat, and scheduled errands open Jobs', async ({ asUser }) => {
  const u = await newUser('errands')
  await provisionNode(u.token, u.householdId, { id: unique('kitchen'), name: 'Kitchen', room: 'kitchen' }) // chat asks for a node
  const page = await asUser(u)
  await page.goto('/errands')
  await expect(page.getByRole('heading', { level: 1, name: 'Errands' })).toBeVisible()
  await expect(page.getByText('No errands right now')).toBeVisible()
  await expect(sidebar(page).getByRole('link', { name: 'Errands' })).toHaveAttribute('href', '/errands')

  await page.getByLabel('Send Jarvis on an errand').fill('find rain boots in size 11')
  await page.getByRole('button', { name: 'Go' }).click()
  await expect(page).toHaveURL(/\/chat$/)
  await expect(page.getByLabel('Message')).toHaveValue('Errand: find rain boots in size 11')

  await page.goto('/routines/errands')
  await expect(page).toHaveURL(/\/tasks$/)
  await expect(page.getByRole('heading', { level: 1, name: 'Jobs Jarvis does on its own' })).toBeVisible()
})
