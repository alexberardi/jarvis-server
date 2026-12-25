// Alarms D15 on the web: a member adds an alarm under a node's Stored data with "Then the
// morning briefing" on; the node stores then_briefing and the record's subtitle says so.
import { must, newUser, useScript } from '../helpers/api'
import { env } from '../helpers/env'
import { expect, test } from '../helpers/fixtures'
import { startSimNode } from '../helpers/simnode'

test.beforeAll(() => useScript('e2e/llm/web.json'))

test('an alarm is set to be followed by the morning briefing', async ({ asUser }) => {
  const u = await newUser('alarmbrief')
  const name = `alarmbrief-${Date.now().toString(36)}`
  const code = await startSimNode(name)
  const page = await asUser(u)
  await page.goto('/nodes')
  await page.getByLabel('Code shown on the computer').fill(code)
  await page.getByRole('button', { name: 'Approve', exact: true }).click()
  const card = page.locator('[data-testid^="node-"]', { has: page.getByText(name, { exact: true }) })
  await expect(async () => {
    await page.reload()
    await expect(card.getByText('Online')).toBeVisible({ timeout: 2_000 })
  }).toPass({ timeout: 30_000 })
  const nodeId = (await card.getAttribute('data-testid'))!.replace(/^node-/, '')

  await card.getByRole('link', { name: 'Stored data' }).click()
  await page.getByLabel('Command').selectOption({ label: 'Alarm' })
  await page.getByRole('button', { name: 'Add' }).click()
  const dialog = page.getByRole('dialog', { name: /^Add to / })
  await dialog.getByLabel(/^Time \(HH:MM\)/).fill('06:50')
  const then = dialog.getByRole('switch', { name: 'Then the morning briefing' })
  await then.click()
  await expect(then).toBeChecked()
  await page.screenshot({ path: test.info().outputPath('alarm-add.png') })
  await dialog.getByRole('button', { name: 'Add' }).click()
  await expect(dialog).toHaveCount(0)
  await expect(page.getByRole('list', { name: 'Records' }).getByText(/then the briefing/)).toBeVisible()
  await page.screenshot({ path: test.info().outputPath('alarm-records.png') })

  const stored = async () =>
    (await must('GET', `${env('SBX_CC')}/api/v0/mobile/command-data/nodes/${nodeId}/commands/alarm/records`, { token: u.token })).records as {
      data: { time: string; then_briefing?: boolean }
    }[]
  await expect.poll(async () => (await stored()).map((r) => [r.data.time, r.data.then_briefing === true])).toEqual([['06:50', true]])
})
