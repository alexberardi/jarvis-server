// The brain-down fallback (docs/SIMPLE-SETUP.md N7, 7c-1): the scripted model refuses every turn
// with 402, as a cloud brain out of credit does (e2e/llm/brain-down.json). The household's
// admins get one push, a speaker's first failed turn says so once, and every page shows the
// banner until the brain answers again.
import { must, newUser, unique, useScript } from '../../helpers/api'
import { env, stateFile } from '../../helpers/env'
import { expect, test } from '../../helpers/fixtures'
import { nodeOf, pushTo, registerDevice } from '../../helpers/push'

test.use({ storageState: stateFile('superuser') })

const banner = (page: import('@playwright/test').Page) => page.getByRole('alert').filter({ hasText: "Jarvis can't think right now" })

async function say(node: Record<string, string>, text: string): Promise<string> {
  const cid = unique('braindown')
  await must('POST', `${env('SBX_CC')}/api/v0/conversation/start`, {
    headers: node, body: { conversation_id: cid, node_context: {}, available_commands: [], client_tools: [] },
  })
  const r = await must('POST', `${env('SBX_CC')}/api/v0/voice/command`, { headers: node, body: { voice_command: text, conversation_id: cid } })
  return r.assistant_message ?? ''
}

// The outage must end whatever happens, or every later spec sees the banner.
test.afterAll(async () => {
  await useScript('e2e/llm/web.json')
  const u = await newUser('brainup')
  await say(await nodeOf(u), 'hello there')
})

test('a refusing brain: admins told once, the speaker says it once, a banner on every page until it answers', async ({ page }) => {
  const u = await newUser('braindown')
  const phone = await registerDevice(u)
  const node = await nodeOf(u)
  await useScript('e2e/llm/brain-down.json')

  expect(await say(node, 'what is the weather like')).toMatch(/^I can't answer questions right now; .+ has been told\.$/)
  expect(await say(node, 'what time is it')).not.toContain("I can't answer questions right now")
  const p = await pushTo(phone, "Jarvis can't think right now")
  expect(p.data).toMatchObject({ type: 'brain_problem', kind: 'credit' })

  for (const path of ['/admin/dashboard', '/chat']) {
    await page.goto(path)
    await expect(banner(page)).toContainText("Until it's fixed, Jarvis can still turn on lights, set timers and play music, but can't answer questions.")
  }
  await banner(page).getByRole('link', { name: 'Use a different brain' }).click()
  await expect(page).toHaveURL(/\/admin\/brain$/)

  // The brain answers again: the outage ends and the banner goes.
  await useScript('e2e/llm/web.json')
  await say(node, 'hello there')
  await page.reload()
  await expect(page.getByRole('heading', { name: "Jarvis's brain", exact: true })).toBeVisible()
  await expect(banner(page)).toHaveCount(0)
})
