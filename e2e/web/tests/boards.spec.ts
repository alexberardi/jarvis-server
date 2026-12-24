// Boards on the web (docs/BOARDS.md): star a routine into Favorites, make a board from the menu,
// add and arrange tiles, share it with the household, build it with Jarvis and as JSON, and delete it; each change checked on the
// server, which the phone reads too.
import { must, newUser, useScript } from '../helpers/api'
import { env } from '../helpers/env'
import { expect, sidebar, test } from '../helpers/fixtures'

test.beforeAll(() => useScript('e2e/llm/web.json'))

test('favorites and a custom board are made, arranged and deleted', async ({ asUser }) => {
  const u = await newUser('boards')
  const cc = env('SBX_CC')
  const routine = await must('POST', `${cc}/api/v0/households/${u.householdId}/routines`, { token: u.token, body: {
    name: 'E2E movie night', mode: 'advanced', trigger_phrases: ['e2e movie night'], steps: [{ command: 'get_weather', label: 'get_weather', args: [] }],
    response_instruction: '', response_length: 'short', schedule: null,
  } })
  const boards = async () => (await must('GET', `${cc}/api/v0/mobile/household/${u.householdId}/boards`, { token: u.token })).boards as any[]
  const page = await asUser(u)

  // ★ on Routines adds a tile to Favorites.
  await page.goto('/routines')
  await page.getByRole('button', { name: 'Add E2E movie night to Favorites' }).click()
  await expect(page.getByRole('button', { name: 'Remove E2E movie night from Favorites' })).toBeVisible()
  expect((await boards())[0].tiles).toEqual([{ type: 'routine', size: 'small', ref: routine.id }])
  await sidebar(page).getByRole('link', { name: 'Favorites' }).click()
  await expect(page.getByRole('button', { name: 'Run E2E movie night' })).toBeVisible()

  // + New board opens it empty, being edited.
  await sidebar(page).getByRole('button', { name: 'New board' }).click()
  await page.getByRole('dialog').getByLabel('Name').fill('E2E evening')
  await page.getByRole('dialog').getByRole('button', { name: 'Create' }).click()
  await expect(page.getByRole('heading', { name: 'E2E evening' })).toBeVisible()
  await expect(page.getByText('This board is empty')).toBeVisible()

  await page.getByRole('button', { name: 'Add tile' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Routine' }).click()
  await page.getByRole('dialog').getByRole('button', { name: /E2E movie night/ }).click()
  await page.getByRole('button', { name: 'Add tile' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Heading' }).click()
  await page.getByRole('dialog').getByLabel('Heading').fill('Living room')
  await page.getByRole('dialog').getByRole('button', { name: 'Add heading' }).click()
  // The heading goes first: select it, then the tile whose place it takes.
  await page.getByRole('button', { name: 'Move Living room', exact: true }).click()
  await page.getByRole('button', { name: 'Move here, to E2E movie night' }).click()
  await page.getByRole('button', { name: 'Resize E2E movie night', exact: true }).click()
  await page.getByRole('button', { name: 'Only me' }).click()
  await page.getByRole('button', { name: 'Done' }).click()

  await expect(page.getByRole('heading', { name: 'Living room' })).toBeVisible()
  const made = (await boards()).find((b) => b.name === 'E2E evening')
  expect(made).toMatchObject({ visibility: 'household', tiles: [
    { type: 'heading', size: 'full', text: 'Living room' },
    { type: 'routine', size: 'wide', ref: routine.id },
  ] })
  await expect(sidebar(page).getByRole('link', { name: 'E2E evening' })).toHaveAttribute('aria-current', 'page')

  // The JSON tab: the board as text with names; the server's check underlines a misspelling,
  // and Save stores the checked board.
  // Changing it by asking, or the JSON under Advanced.
  await expect(page.getByText('Change it by asking: “Add the laundry status to E2E evening”, or press Edit to drag tiles around.')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Edit as JSON' })).toBeHidden()
  await page.locator('summary', { hasText: 'Advanced' }).click()
  await page.getByRole('button', { name: 'Edit as JSON' }).click()
  await page.getByRole('tab', { name: 'JSON' }).click()
  const editor = page.getByRole('textbox', { name: 'Board JSON' })
  await expect(editor).toContainText('"routine": "E2E movie night"')
  await expect(page.getByText('No problems: 2 tiles, ready to save.')).toBeVisible()
  await editor.click()
  await page.keyboard.press('ControlOrMeta+a')
  await page.keyboard.insertText(JSON.stringify({ name: 'E2E evening', visibility: 'household', tiles: [{ routine: 'E2E movie nite' }] }))
  await expect(page.getByText('1 problem, underlined in the text.')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Save' })).toBeDisabled()
  await page.keyboard.press('ControlOrMeta+a')
  await page.keyboard.insertText(JSON.stringify({ name: 'E2E evening', visibility: 'household', tiles: [{ routine: 'E2E movie night' }, { now_playing: true }] }))
  await expect(page.getByText('No problems: 2 tiles, ready to save.')).toBeVisible()
  // Jarvis drafts the next version (the scripted model's board builder rule) into the editor.
  await page.getByLabel('Ask Jarvis').fill('E2E board builder: movie night with a heading, wide')
  await page.getByRole('button', { name: 'Send' }).click()
  await expect(page.getByText("Put movie night under a Tonight heading, with what's playing.")).toBeVisible()
  await expect(editor).toContainText('"heading": "Tonight"')
  await page.getByRole('tab', { name: 'Preview' }).click()
  await expect(page.getByRole('list', { name: 'Preview tiles' }).getByText('Tonight')).toBeVisible()
  await expect(page.getByText('No problems: 3 tiles, ready to save.')).toBeVisible()
  await page.getByRole('button', { name: 'Save' }).click()
  await expect(page.getByRole('button', { name: 'Edit', exact: true })).toBeVisible()
  expect((await boards()).find((b) => b.name === 'E2E evening').tiles).toEqual([
    { type: 'heading', size: 'full', text: 'Tonight' },
    { type: 'routine', size: 'wide', ref: routine.id },
    { type: 'now_playing', size: 'wide' },
  ])

  await page.getByRole('button', { name: 'Edit', exact: true }).click()
  await page.getByRole('button', { name: 'Delete board' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Delete board' }).click()
  await expect(page.getByRole('heading', { name: 'Favorites' })).toBeVisible()
  await expect(sidebar(page).getByRole('link', { name: 'E2E evening' })).toHaveCount(0)
  expect((await boards()).map((b) => b.name)).toEqual(['Favorites'])
})
