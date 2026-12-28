// Chat through a node with the scripted model (e2e/llm/web.json): the reply shown, a tool
// call's effect on the server, a photo reaching the model, and the device picker.
import { asSuperuser, memories, modelCalls, newUser, provisionNode, setSetting, unique, useScript } from '../helpers/api'
import { env, stateFile } from '../helpers/env'
import { expect, test } from '../helpers/fixtures'

// An 8x8 red PNG.
const PNG = Buffer.from(
  'iVBORw0KGgoAAAANSUhEUgAAAAgAAAAIAQMAAAD+wSzIAAAABlBMVEX/AAD///9BHTQRAAAAEUlEQVQI12P4z8DAwMDAAAMAD+IB/y/7oK0AAAAASUVORK5CYII=',
  'base64',
)

test.use({ storageState: stateFile('superuser') })
test.beforeAll(() => useScript('e2e/llm/web.json'))

const assistant = (page: import('@playwright/test').Page) => page.locator('[data-role="assistant"]')

async function send(page: import('@playwright/test').Page, text: string) {
  const req = page.waitForRequest((r) => r.url().endsWith('/mobile/chat') && r.method() === 'POST')
  await page.getByLabel('Message').fill(text)
  await page.getByRole('button', { name: 'Send' }).click()
  return (await req).postDataJSON()
}

test('a message gets the scripted reply; New conversation clears it, History opens and continues it', async ({ page }) => {
  await page.goto('/chat')
  const said = `hello there ${unique('e2e')}`
  await send(page, said)
  await expect(page.locator('[data-role="user"]').last()).toContainText(said)
  await expect(assistant(page).last()).toHaveText('Hello from the scripted model.')
  // The tab keeps its conversation over a reload.
  await page.reload()
  await expect(page.locator('[data-role="user"]').last()).toContainText(said)

  // A new conversation is an empty screen; the last one is in History (the side panel at 1440 px).
  await page.getByRole('button', { name: 'New conversation' }).click()
  await expect(page.getByRole('button', { name: 'New conversation' })).toBeDisabled()
  await expect(page.locator('[data-role="user"]')).toHaveCount(0)
  const listed = page.waitForResponse((r) => /\/mobile\/household\/[^/]+\/conversations(\?|$)/.test(r.url()))
  await page.getByRole('button', { name: 'History' }).click()
  const rows = (await (await listed).json()) as { conversations: { id: string; first_user_text: string; open: boolean }[] }
  const row = rows.conversations.find((c) => c.first_user_text === said)
  expect(row?.open).toBe(true) // still warm on the server
  await page.getByRole('complementary', { name: 'History' }).getByRole('button', { name: new RegExp(said) }).click()
  await expect(assistant(page).last()).toHaveText('Hello from the scripted model.')
  await expect(page.getByLabel('Message')).toHaveCount(0) // read-only

  await page.getByRole('button', { name: 'Continue' }).click()
  const again = await send(page, 'and again')
  expect(again.conversation_id).toBe(row?.id)
  await expect(page.locator('[data-role="user"]')).toHaveCount(2)
})

test('a tool call does what it says: remember saves a memory', async ({ page }) => {
  const token = await asSuperuser()
  const before = new Set((await memories(token)).map((m) => m.id))
  await page.goto('/chat')
  await send(page, 'remember that my e2e code word is marmalade')
  await expect(assistant(page).last()).toContainText('Saved to your memories.')
  const added = (await memories(token)).filter((m) => !before.has(m.id))
  expect(added.map((m) => m.content)).toEqual(['The e2e code word is marmalade'])
})

test('picking a device sends the turn through it, and the choice is remembered', async ({ asUser }) => {
  // A private household keeps the exact two-option assertion independent of Forge,
  // Store and device-discovery tests that provision nodes in the seeded household.
  const u = await newUser('chat-picker')
  const KITCHEN = unique('kitchen'), LIVING = unique('living')
  await provisionNode(u.token, u.householdId, { id: KITCHEN, name: 'Kitchen', room: 'kitchen' })
  await provisionNode(u.token, u.householdId, { id: LIVING, name: 'Living Room', room: 'living room' })
  const page = await asUser(u)
  await page.goto('/chat')
  const picker = page.getByLabel('Device')
  await expect(picker.locator('option')).toHaveCount(2)
  await picker.selectOption(LIVING)
  let body = await send(page, 'hello from the living room')
  expect(body.node_id).toBe(LIVING)
  await expect(assistant(page).last()).toHaveText('Hello from the scripted model.')

  await page.reload()
  await expect(page.getByLabel('Device')).toHaveValue(LIVING)
  await page.getByLabel('Device').selectOption(KITCHEN)
  body = await send(page, 'hello from the kitchen')
  expect(body.node_id).toBe(KITCHEN)
  await expect(assistant(page).last()).toHaveText('Hello from the scripted model.')
})

test.describe('with a vision model', () => {
  test.beforeAll(() => setSetting(env('SBX_LLM'), 'llm.live.remote_vision', true))
  test.afterAll(() => setSetting(env('SBX_LLM'), 'llm.live.remote_vision', false))

  test('an attached photo is shown and reaches the model', async ({ page }) => {
    const callsBefore = modelCalls().length
    await page.goto('/chat')
    await page.getByTestId('chat-file').setInputFiles({ name: 'red.png', mimeType: 'image/png', buffer: PNG })
    await expect(page.getByRole('list', { name: 'Photos to send' }).locator('img')).toHaveCount(1)
    const body = await send(page, 'what is in this photo?')
    expect(body.images).toHaveLength(1)
    await expect(assistant(page).last()).toHaveText('Scripted model: I got your photo.')
    await expect(page.locator('[data-role="user"]').last()).toContainText('1 photo')
    // The model got the picture itself, not only the words.
    const turn = modelCalls()
      .slice(callsBefore)
      .map((c) => JSON.stringify(c))
      .find((c) => c.includes('what is in this photo'))
    expect(turn, 'a model call with the message').toBeTruthy()
    expect(turn).toContain('image_url')
  })

  test('without vision there is no photo button', async ({ page }) => {
    await setSetting(env('SBX_LLM'), 'llm.live.remote_vision', false)
    await page.goto('/chat')
    await expect(page.getByLabel('Message')).toBeEnabled()
    await expect(page.getByRole('button', { name: 'Add a photo' })).toHaveCount(0)
  })
})
