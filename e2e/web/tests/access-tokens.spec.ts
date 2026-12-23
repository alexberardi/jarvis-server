// The Access tokens page (docs/autonomy/SKILLS-AND-MCP-SERVER.md M3): a member makes a token,
// an MCP client lists Jarvis's tools with it through the web app's address, and revoking it
// stops it at once.
import { newUser } from '../helpers/api'
import { expect, test } from '../helpers/fixtures'

test('a member makes an access token, uses it over MCP and revokes it', async ({ asUser }) => {
  const user = await newUser('mcp-tokens')
  const page = await asUser(user)
  await page.goto('/access-tokens')
  await expect(page.getByText('No tokens yet')).toBeVisible()

  await page.getByRole('button', { name: 'New token' }).click()
  let dialog = page.getByRole('dialog')
  await dialog.getByLabel('Name').fill('e2e client')
  await dialog.getByLabel('Expires').selectOption('30')
  await dialog.getByRole('button', { name: 'Make token' }).click()
  dialog = page.getByRole('dialog', { name: 'e2e client is ready' })
  const token = (await dialog.locator('code').first().textContent()) ?? ''
  expect(token).toMatch(/^jat_/)
  await dialog.getByRole('button', { name: 'Done' }).click()

  const address = (await page.locator('code').first().textContent()) ?? ''
  const list = () =>
    page.request.post(address, {
      headers: { Authorization: `Bearer ${token}`, Accept: 'application/json, text/event-stream' },
      data: { jsonrpc: '2.0', id: 1, method: 'tools/list' },
    })
  const ok = await list()
  expect(ok.status()).toBe(200)
  expect(((await ok.json()) as { result: { tools: unknown[] } }).result.tools.length).toBeGreaterThan(0)
  await expect(page.getByRole('list', { name: 'Your tokens' }).getByText('e2e client')).toBeVisible()

  await page.getByRole('button', { name: 'Revoke e2e client' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Revoke' }).click()
  await expect(page.getByText('No tokens yet')).toBeVisible()
  expect((await list()).status()).toBe(401)
})
