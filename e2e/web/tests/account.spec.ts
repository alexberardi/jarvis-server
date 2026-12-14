// The account page (display name, chat history) and changing your own password.
import { call, login, must, newUser, provisionNode, unique, useScript } from '../helpers/api'
import { env } from '../helpers/env'
import { expect, test } from '../helpers/fixtures'
import { submitLogin } from '../helpers/login'

test('the display name is saved and shown', async ({ asUser }) => {
  const u = await newUser('dname')
  const page = await asUser(u)
  await page.goto('/account')
  await expect(page.getByRole('heading', { name: 'Account' })).toBeVisible()
  await expect(page.getByText(u.email)).toBeVisible()

  await page.getByLabel('Display name').fill('Quinn Tester')
  await page.getByRole('button', { name: 'Save' }).click()
  await expect(page.getByTestId('account-name')).toHaveText('Quinn Tester')
  const me = await must('GET', `${env('SBX_AUTH')}/auth/me`, { token: u.token })
  expect(me.display_name).toBe('Quinn Tester')

  // It survives a reload (it came from the server, not the form).
  await page.reload()
  await expect(page.getByTestId('account-name')).toHaveText('Quinn Tester')
})

test.beforeAll(() => useScript('e2e/llm/web.json'))

test('chat history: how long it is kept, and clearing it', async ({ asUser }) => {
  const u = await newUser('history')
  await provisionNode(u.token, u.householdId, { id: unique('kitchen'), name: 'Kitchen', room: 'kitchen' })
  const page = await asUser(u)
  await page.goto('/chat')
  const said = `hello there ${unique('hist')}`
  await page.getByLabel('Message').fill(said)
  await page.getByRole('button', { name: 'Send' }).click()
  await expect(page.locator('[data-role="assistant"]').last()).toHaveText('Hello from the scripted model.')

  await page.goto('/account')
  const keep = page.getByLabel('Keep for')
  await expect(keep).toHaveValue('90')
  await keep.selectOption('30')
  await expect(page.getByText('Kept for 30 days')).toBeVisible()
  await page.reload()
  await expect(page.getByLabel('Keep for')).toHaveValue('30')

  await page.getByRole('button', { name: 'Clear history' }).click()
  const dialog = page.getByRole('dialog', { name: 'Clear your chat history?' })
  await dialog.getByRole('button', { name: 'Clear history' }).click()
  await expect(dialog).toBeHidden()
  const thread = await must('GET', `${env('SBX_CC')}/api/v0/mobile/household/${u.householdId}/thread`, { token: u.token })
  expect(thread.messages).toEqual([])
  await page.goto('/chat')
  await expect(page.getByText(said)).toHaveCount(0)
})

test('changing the password: the old one stops working, the new one signs in', async ({ asUser }) => {
  const u = await newUser('chpw')
  const page = await asUser(u)
  await page.goto('/chat')
  await page.getByRole('link', { name: 'Change password' }).click()
  await expect(page).toHaveURL(/\/change-password$/)

  // The form checks before it sends.
  await page.getByLabel('Current password').fill(u.password)
  await page.getByLabel('New password', { exact: true }).fill('Another-Pass-1')
  await page.getByLabel('Confirm new password').fill('Another-Pass-2')
  await page.getByRole('button', { name: 'Change password' }).click()
  await expect(page.getByRole('alert')).toHaveText('Passwords do not match')

  const next = 'Another-Pass-1'
  await page.getByLabel('Confirm new password').fill(next)
  await page.getByRole('button', { name: 'Change password' }).click()
  await expect(page).toHaveURL(/\/chat$/)

  expect((await call('POST', `${env('SBX_AUTH')}/auth/login`, { body: { email: u.email, password: u.password } })).status).toBe(401)
  expect(await login(u.email, next)).toBeTruthy()
  await page.getByRole('button', { name: 'Log out' }).click()
  await submitLogin(page, u.email, next)
  await expect(page).toHaveURL(/\/chat$/)
})
