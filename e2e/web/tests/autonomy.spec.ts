// The Autonomy page (docs/autonomy/PLAN.md P3): a household admin adds a rule for a tool and
// removes it, each checked on the server; a member of the household sees the rules read-only.
import { joinHousehold, must, newUser } from '../helpers/api'
import { env } from '../helpers/env'
import { expect, test } from '../helpers/fixtures'

test('an admin adds and removes a rule; a member only reads them', async ({ asUser }) => {
  const admin = await newUser('autonomy')
  const rules = async () =>
    (
      (await must('GET', `${env('SBX_CC')}/api/v0/mobile/household/${admin.householdId}/autonomy`, { token: admin.token })).rules as {
        tool: string
        effect: string
        note: string
      }[]
    )
  const page = await asUser(admin)
  await page.goto('/autonomy')
  const card = page.getByRole('region', { name: 'Rules' })
  await expect(card.getByText('No rules yet')).toBeVisible()

  const tool = card.getByLabel('Tool')
  await tool.selectOption({ index: 1 })
  const name = await tool.inputValue()
  await card.getByLabel('Without asking').selectOption('allow')
  await card.getByLabel('Note (optional)').fill('Harmless lookup')
  await card.getByRole('button', { name: 'Save rule' }).click()
  await expect.poll(rules).toEqual([expect.objectContaining({ tool: name, effect: 'allow', note: 'Harmless lookup' })])
  await expect(card.getByRole('list', { name: 'Rules' }).getByText('Runs on its own')).toBeVisible()

  const member = await joinHousehold(admin, await newUser('autonomy-m'))
  const mpage = await asUser(member)
  await mpage.goto('/autonomy')
  const mcard = mpage.getByRole('region', { name: 'Rules' })
  await expect(mcard.getByText(name, { exact: true })).toBeVisible()
  await expect(mcard.getByText(/Only a household admin can change these/)).toBeVisible()
  await expect(mcard.getByRole('button', { name: 'Save rule' })).toHaveCount(0)
  await expect(mcard.getByRole('button', { name: `Remove the rule for ${name}` })).toHaveCount(0)

  await card.getByRole('button', { name: `Remove the rule for ${name}` }).click()
  await expect.poll(rules).toEqual([])
})
