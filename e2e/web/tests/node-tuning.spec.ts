// A node's tuned model (docs/llm/SPEC-tuned-models.md §5 B): a household admin approves a
// computer's code, opens its Tuned model page from the node card and learns why the household
// model can't be trained (the e2e sandbox's model is the scripted one, not a local model on the
// tested list); a member of the same household gets no link. A real training job needs RunPod
// and is checked by hand (PR #745's run); the page's other states are in NodeTuningPage.test.tsx.
import { joinHousehold, newUser } from '../helpers/api'
import type { Page } from '@playwright/test'
import { expect, test } from '../helpers/fixtures'
import { startSimNode } from '../helpers/simnode'

// shot keeps the page at a phone and a desktop, light and dark, for the PR's audit, and checks
// nothing scrolls sideways.
async function shot(page: Page, state: string) {
  await page.emulateMedia({ reducedMotion: 'reduce' })
  for (const [viewport, width, height] of [
    ['phone', 390, 844],
    ['desktop', 1440, 900],
  ] as const) {
    await page.setViewportSize({ width, height })
    for (const theme of ['light', 'dark']) {
      await page.evaluate((dark) => document.documentElement.classList.toggle('dark', dark), theme === 'dark')
      // Theme colors use the shared 120ms transition; capture the settled palette.
      await page.waitForTimeout(200)
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
      await page.screenshot({ path: test.info().outputPath(`${state}-${viewport}-${theme}.png`) })
    }
  }
  await page.evaluate(() => document.documentElement.classList.remove('dark'))
}

test('an admin opens a node’s tuned model; a member has no link', async ({ asUser }) => {
  const owner = await newUser('tuning')
  const name = `tuning-${Date.now().toString(36)}`
  const code = await startSimNode(name)
  const page = await asUser(owner)
  await page.goto('/nodes')
  await page.getByLabel('Code shown on the computer').fill(code)
  await page.getByRole('button', { name: 'Approve', exact: true }).click()
  const card = page.locator('[data-testid^="node-"]', { has: page.getByText(name, { exact: true }) })
  await expect(async () => {
    await page.reload()
    await expect(card.getByText('Online')).toBeVisible({ timeout: 2_000 })
  }).toPass({ timeout: 30_000 })

  await card.getByRole('link', { name: 'Tuned model' }).click()
  await expect(page.getByRole('heading', { name: 'Tuned model' })).toBeVisible()
  await expect(page.getByText(`Jarvis trained on ${name}’s own commands.`)).toBeVisible()
  await expect(page.getByText('The household model can’t be trained yet')).toBeVisible()
  await expect(page.getByText(/Tested models: Qwen3 4B/)).toBeVisible()
  await expect(page.getByRole('button', { name: 'Estimate the cost' })).toHaveCount(0)
  await shot(page, 'not-trainable')

  const member = await joinHousehold(owner, await newUser('tuning-member'))
  const mpage = await asUser(member)
  await mpage.goto('/nodes')
  const mcard = mpage.locator('[data-testid^="node-"]', { has: mpage.getByText(name, { exact: true }) })
  await expect(mcard.getByRole('link', { name: 'Stored data' })).toBeVisible()
  await expect(mcard.getByRole('link', { name: 'Tuned model' })).toHaveCount(0)
})
