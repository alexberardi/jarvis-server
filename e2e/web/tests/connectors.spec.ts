// The Connectors page (docs/autonomy/ALWAYS-ON.md G7): a member adds an MCP server on this
// computer, sees its tools, switches one off and removes it, each checked on the server.
import { createServer, type Server } from 'node:http'
import type { AddressInfo } from 'node:net'
import { must, newUser } from '../helpers/api'
import { env } from '../helpers/env'
import { expect, test } from '../helpers/fixtures'

// A minimal Streamable HTTP MCP server: plain JSON answers, no session, no event stream.
function mcpServer(): Promise<Server> {
  const tools = [
    { name: 'list_notes', description: 'Lists the household notes.', inputSchema: { type: 'object' }, annotations: { readOnlyHint: true } },
    { name: 'add_note', description: 'Adds a note.', inputSchema: { type: 'object', properties: { text: { type: 'string' } } } },
  ]
  const server = createServer((req, res) => {
    if (req.method !== 'POST') {
      res.writeHead(405).end()
      return
    }
    let body = ''
    req.on('data', (c) => (body += c))
    req.on('end', () => {
      const msg = JSON.parse(body) as { id?: number; method: string; params?: { protocolVersion?: string } }
      if (msg.id === undefined) {
        res.writeHead(202).end()
        return
      }
      const result =
        msg.method === 'initialize'
          ? { protocolVersion: msg.params?.protocolVersion, capabilities: { tools: {} }, serverInfo: { name: 'notes', version: '1' } }
          : msg.method === 'tools/list'
            ? { tools }
            : {}
      res.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify({ jsonrpc: '2.0', id: msg.id, result }))
    })
  })
  return new Promise((ok) => server.listen(0, '127.0.0.1', () => ok(server)))
}

test('a member adds a connector, switches a tool off and removes it', async ({ asUser }) => {
  const server = await mcpServer()
  try {
    const url = `http://127.0.0.1:${(server.address() as AddressInfo).port}/mcp`
    const user = await newUser('connectors')
    const list = async () =>
      (
        (await must('GET', `${env('SBX_CC')}/api/v0/mobile/household/${user.householdId}/connectors`, { token: user.token })).connectors as {
          name: string
          tools: { name: string; on: boolean }[]
        }[]
      )
    const page = await asUser(user)
    await page.goto('/connectors')
    await expect(page.getByText('No connectors yet')).toBeVisible()

    await page.getByRole('button', { name: 'Add connector' }).click()
    const dialog = page.getByRole('dialog')
    await dialog.getByLabel('Name').fill('Notes')
    await dialog.getByLabel('Address').fill(url)
    await dialog.getByRole('button', { name: 'Add' }).click()
    const card = page.getByRole('article', { name: 'Notes' })
    await expect(card.getByText('2 of 2 tools on')).toBeVisible()
    await expect(card.getByText(url)).toBeVisible()

    await card.getByRole('button', { name: 'Show tools' }).click()
    await card.getByRole('switch', { name: /add_note/ }).click()
    await expect(card.getByText('1 of 2 tools on')).toBeVisible()
    await expect.poll(list).toEqual([expect.objectContaining({ name: 'Notes', tools: [{ name: 'list_notes', on: true }, { name: 'add_note', on: false }].map((t) => expect.objectContaining(t)) })])

    await card.getByRole('button', { name: 'Remove Notes' }).click()
    await page.getByRole('dialog').getByRole('button', { name: 'Remove' }).click()
    await expect.poll(list).toEqual([])
    await expect(page.getByText('No connectors yet')).toBeVisible()
  } finally {
    server.close()
  }
})
