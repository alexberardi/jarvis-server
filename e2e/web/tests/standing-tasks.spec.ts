// Standing tasks (ALWAYS-ON.md G9, decision 2026-12-22-standing-tasks): a repeating errand asked
// for in chat (scripted model, e2e/llm/web.json, which also plans it) gets a setup card at once;
// one tap approves it, and Tasks says it runs on its own. A run firing on its own is proved by
// internal/modules/cc/errands/standing_test.go (the schedule's clock isn't the test's).
import { inbox, must, newUser, provisionNode, unique, useScript } from '../helpers/api'
import { env } from '../helpers/env'
import { expect, sidebar, test } from '../helpers/fixtures'

test.beforeAll(() => useScript('e2e/llm/web.json'))

test('a repeating errand is approved once from its setup card and runs on its own', async ({ asUser }) => {
  const u = await newUser('standing')
  await provisionNode(u.token, u.householdId, { id: unique('kitchen'), name: 'Kitchen', room: 'kitchen' })
  // quick_search, the scripted plan's step, is offered only with web search on.
  await must('PUT', `${env('SBX_CC')}/api/v0/mobile/household/${u.householdId}/settings/web_search.enabled`, {
    token: u.token,
    body: { value: true },
  })
  const page = await asUser(u)
  await page.goto('/chat')
  await page.getByLabel('Message').fill('every morning at 8, check the e2e weather')
  await page.getByRole('button', { name: 'Send' }).click()
  await expect(page.locator('[data-role="assistant"]').last()).toContainText('approve it once and it runs on its own')

  let card: { id: string } | undefined
  await expect
    .poll(async () => {
      card = (await inbox(u.token)).find((i) => i.title.startsWith('🔁 Standing task:'))
      return card?.id ?? ''
    })
    .not.toBe('')
  await page.goto(`/inbox/${card!.id}`)
  await expect(page.getByText("Here's what each run will do")).toBeVisible()
  await expect(page.getByText("Look up today's weather")).toBeVisible()
  await expect(page.getByRole('button', { name: 'Not now' })).toBeVisible()
  await page.getByRole('button', { name: 'Run this every day' }).click()
  await expect(page.getByText('It runs on its own now')).toBeVisible({ timeout: 30_000 }) // the tap's result comes back through the job queue

  await sidebar(page).getByRole('link', { name: 'Tasks' }).click()
  const scheduled = page.getByRole('region', { name: 'Scheduled' })
  await expect(scheduled.getByText(/Every day .* · Runs on its own/)).toBeVisible()
})
