// The household's nodes for every member (mobile's Nodes tab), now Devices and rooms' Advanced
// section (/nodes lands there, unfolded): a node of the household shows up with its room and
// settings, and another household's doesn't. (Removal needs an offline node: a
// just-registered one counts as online, so the admin Nodes page's tests cover it.)
import { newUser, provisionNode, unique } from '../helpers/api'
import { expect, test } from '../helpers/fixtures'

test('the household’s nodes are listed with their settings', async ({ asUser }) => {
  const u = await newUser('nodes')
  const other = await newUser('nodes-other')
  const id = unique('porch')
  await provisionNode(u.token, u.householdId, { id, name: 'Porch node', room: 'porch' })
  await provisionNode(other.token, other.householdId, { id: unique('elsewhere'), name: 'Elsewhere', room: 'attic' })
  const page = await asUser(u)
  await page.goto('/nodes')
  await expect(page).toHaveURL(/\/devices\?advanced=devices$/)

  const card = page.getByTestId(`node-${id}`)
  await expect(card.getByRole('heading', { name: 'Porch node' })).toBeVisible()
  await expect(card.getByText('Room: porch')).toBeVisible()
  await expect(card.getByRole('button', { name: 'Settings' })).toBeVisible()
  await expect(page.getByText('Elsewhere')).toHaveCount(0)
  // A member's page has no Forge test link: that page is the admin's.
  await expect(card.getByRole('link', { name: 'Test a Forge command' })).toHaveCount(0)
})

// Help me fix it (N8): an offline node's row leads to the checks, and the report reaches the
// household's admins through the real route. A just-registered node is online, so the listing
// is answered as if it went quiet two hours ago.
test('an offline node: Help me fix it, then a report to whoever set up Jarvis', async ({ asUser }) => {
  const u = await newUser('fixit')
  const id = unique('bedroom')
  await provisionNode(u.token, u.householdId, { id, name: 'Bedroom speaker', room: 'bedroom' })
  const page = await asUser(u)
  const quiet = new Date(Date.now() - 2 * 3600_000).toISOString()
  await page.route(
    (url) => url.pathname.endsWith('/api/v0/admin/nodes'),
    async (r) => {
      const res = await r.fetch()
      const rows = (await res.json()) as { node_id: string; online: boolean; last_seen: string | null }[]
      await r.fulfill({ response: res, json: rows.map((n) => (n.node_id === id ? { ...n, online: false, last_seen: quiet } : n)) })
    },
  )
  await page.goto('/nodes')

  const card = page.getByTestId(`node-${id}`)
  await expect(card.getByText(/Bedroom speaker is offline since/)).toBeVisible()
  await card.getByRole('link', { name: 'Help me fix it' }).click()
  await expect(page).toHaveURL(new RegExp(`/nodes/${id}/fix$`))
  await expect(page.getByRole('heading', { name: 'Bedroom speaker is offline' })).toBeVisible()
  await expect(page.getByText('Your Jarvis computer is on and working.')).toBeVisible()
  await page.getByRole('button', { name: 'No, it’s dark' }).click()
  await expect(page.getByText(/Check that it’s plugged in/)).toBeVisible()
  await page.getByRole('button', { name: 'Yes' }).click()
  await expect(page.getByText(/unplug it for 10 seconds/)).toBeVisible()
  await page.getByRole('button', { name: 'Send a report to whoever set up Jarvis' }).click()
  // The new household's creator is its admin.
  await expect(page.getByText(/^Sent to .+\.$/)).toBeVisible()
})
