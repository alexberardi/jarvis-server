// Jobs Jarvis does on its own (the Tasks page, ALWAYS-ON.md G3): an errand scheduled in chat (scripted model,
// e2e/llm/web.json) is listed; Edit opens Chat with a message naming it, ready for the change
// (the model's side of Edit is proved by tools/pipeline/scenarios/tasks_edit.json); Stop asks
// first and cancels it on the server.
import { joinHousehold, must, newUser, provisionNode, unique, useScript } from '../helpers/api'
import { env } from '../helpers/env'
import { expect, sidebar, test } from '../helpers/fixtures'

test.beforeAll(() => useScript('e2e/llm/web.json'))

test('a scheduled errand is listed; Edit opens Chat with it; Stop cancels it', async ({ asUser }) => {
  const u = await newUser('tasks')
  await provisionNode(u.token, u.householdId, { id: unique('kitchen'), name: 'Kitchen', room: 'kitchen' })
  const page = await asUser(u)
  await page.goto('/tasks')
  await expect(page.getByText('Nothing on the go')).toBeVisible()
  await expect(page.getByRole('tab', { name: 'Household' })).toBeVisible() // the household's admin

  await sidebar(page).getByRole('link', { name: 'Chat' }).click()
  await page.getByLabel('Message').fill('every morning at 8, check the e2e weather')
  await page.getByRole('button', { name: 'Send' }).click()
  await expect(page.locator('[data-role="assistant"]').last()).toContainText("Okay — I'll do that every day, starting")

  await sidebar(page).getByRole('link', { name: 'Jobs' }).click()
  const goal = 'Check the e2e weather and say if I need an umbrella'
  const scheduled = page.getByRole('region', { name: 'Scheduled' })
  await expect(scheduled.getByText(goal)).toBeVisible()
  await expect(scheduled.getByText(/Every day/i)).toBeVisible()

  await scheduled.getByRole('button', { name: `Edit: ${goal}` }).click()
  await expect(page).toHaveURL(/\/chat$/)
  await expect(page.getByLabel('Message')).toHaveValue(new RegExp(`^Change my scheduled errand "${goal}" \\(.*id sch_[0-9a-f]+\\): $`))

  // A member sees only their own tasks, with no switch; the admin's Household view names the owner.
  const member = await joinHousehold(u, await newUser('tasks-m'))
  const mpage = await asUser(member)
  await mpage.goto('/tasks')
  await expect(mpage.getByText('Nothing on the go')).toBeVisible()
  await expect(mpage.getByRole('tab')).toHaveCount(0)

  await sidebar(page).getByRole('link', { name: 'Jobs' }).click()
  await page.getByRole('tab', { name: 'Household' }).click()
  await expect(page.getByText(/ · for /)).toBeVisible()
  await page.getByRole('button', { name: `Stop: ${goal}` }).click()
  const dialog = page.getByRole('dialog', { name: 'Cancel this scheduled errand?' })
  await dialog.getByRole('button', { name: 'Cancel it' }).click()
  await expect(page.getByText('Nothing on the go')).toBeVisible()
  const left = await must('GET', `${env('SBX_CC')}/api/v0/mobile/household/${u.householdId}/schedules`, { token: u.token })
  expect(left.schedules).toEqual([])
})

// Goals (ALWAYS-ON.md G4, decision 2026-12-14-goals): a goal set in chat is a Tasks row, and
// Stop ends it on the server.
test('a goal set in chat is listed; Stop ends it', async ({ asUser }) => {
  const u = await newUser('goals')
  await provisionNode(u.token, u.householdId, { id: unique('kitchen'), name: 'Kitchen', room: 'kitchen' })
  await must('PUT', `${env('SBX_CC')}/api/v0/mobile/household/${u.householdId}/settings/goals.enabled`, {
    token: u.token,
    body: { value: true },
  })
  const page = await asUser(u)
  await page.goto('/chat')
  await page.getByLabel('Message').fill('make it a goal to find an e2e minivan')
  await page.getByRole('button', { name: 'Send' }).click()
  await expect(page.locator('[data-role="assistant"]').last()).toContainText("Okay, it's a goal.")

  await sidebar(page).getByRole('link', { name: 'Jobs' }).click()
  const now = page.getByRole('region', { name: 'Now' })
  await expect(now.getByText('E2E minivan')).toBeVisible()
  await expect(now.getByText(/Working on it/)).toBeVisible()
  await now.getByRole('button', { name: 'Stop: E2E minivan' }).click()
  await page.getByRole('dialog', { name: 'Stop this goal?' }).getByRole('button', { name: 'Stop goal' }).click()
  await expect(page.getByRole('region', { name: 'Done this week' }).getByText('E2E minivan')).toBeVisible()
  const left = await must('GET', `${env('SBX_CC')}/api/v0/mobile/household/${u.householdId}/tasks`, { token: u.token })
  expect(left.tasks.map((t: { kind: string; status: string }) => `${t.kind}:${t.status}`)).toEqual(['goal:done'])
})
