// Skills (docs/autonomy/SKILLS-AND-MCP-SERVER.md S5): a member asks Jarvis in chat to make a
// skill (scripted model, e2e/llm/web.json), saves it from the preview card, uses it in a later
// ask, and finds it on the Skills page, where sharing it is checked on the server.
import { inbox, must, newUser, provisionNode, unique, useScript } from '../helpers/api'
import { env } from '../helpers/env'
import { expect, sidebar, test } from '../helpers/fixtures'

test.beforeAll(() => useScript('e2e/llm/web.json'))

test('a skill made in chat is saved from its card, used, and shared from the Skills page', async ({ asUser }) => {
  const u = await newUser('skills')
  await provisionNode(u.token, u.householdId, { id: unique('kitchen'), name: 'Kitchen', room: 'kitchen' })
  const skills = async () =>
    (await must('GET', `${env('SBX_CC')}/api/v0/mobile/household/${u.householdId}/skills`, { token: u.token })) as {
      skills: { name: string; visibility: string }[]
      drafts: { name: string }[]
    }
  const page = await asUser(u)
  await page.goto('/skills')
  await expect(page.getByText('No skills yet')).toBeVisible()

  await sidebar(page).getByRole('link', { name: 'Chat' }).click()
  await page.getByLabel('Message').fill('make a skill for my e2e notes')
  await page.getByRole('button', { name: 'Send' }).click()
  await expect(page.locator('[data-role="assistant"]').last()).toContainText('I drafted the skill E2E notes')
  expect((await skills()).drafts.map((d) => d.name)).toEqual(['E2E notes'])

  // The preview card is in the inbox (the chat page shows only the conversation, item 227).
  await page.getByRole('button', { name: 'New conversation' }).click()
  const draft = (await inbox(u.token)).find((i) => i.body.includes('note that the e2e gate code is 4512'))
  expect(draft).toBeTruthy()
  await page.goto(`/inbox/${draft!.id}`)
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  await expect.poll(async () => (await skills()).skills.map((s) => s.name)).toEqual(['E2E notes'])

  await sidebar(page).getByRole('link', { name: 'Chat' }).click()
  await page.getByLabel('Message').fill('e2e note: the gate code is 4512')
  await page.getByRole('button', { name: 'Send' }).click()
  await expect(page.locator('[data-role="assistant"]').last()).toContainText('On it, with your skill E2E notes.')

  await sidebar(page).getByRole('link', { name: 'Skills' }).click()
  const card = page.getByRole('article', { name: 'E2E notes' })
  await expect(card.getByText('Yours', { exact: true })).toBeVisible()
  await card.getByText('Instructions text, trigger phrases, sharing, what it may send').click() // the skill's Advanced fold
  await card.getByRole('switch', { name: /Share with the family/ }).click()
  await expect(card.getByText('Yours · shared with the family')).toBeVisible()
  expect((await skills()).skills[0].visibility).toBe('household')
})
