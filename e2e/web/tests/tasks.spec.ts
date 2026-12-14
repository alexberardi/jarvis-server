// The Tasks page (ALWAYS-ON.md G3): an errand scheduled in chat (scripted model,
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

  await sidebar(page).getByRole('link', { name: 'Tasks' }).click()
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

  await sidebar(page).getByRole('link', { name: 'Tasks' }).click()
  await page.getByRole('tab', { name: 'Household' }).click()
  await expect(page.getByText(/ · for /)).toBeVisible()
  await page.getByRole('button', { name: `Stop: ${goal}` }).click()
  const dialog = page.getByRole('dialog', { name: 'Cancel this scheduled errand?' })
  await dialog.getByRole('button', { name: 'Cancel it' }).click()
  await expect(page.getByText('Nothing on the go')).toBeVisible()
  const left = await must('GET', `${env('SBX_CC')}/api/v0/mobile/household/${u.householdId}/schedules`, { token: u.token })
  expect(left.schedules).toEqual([])
})
