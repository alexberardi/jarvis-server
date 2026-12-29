// A computer with one add-on, "Email", whose node half is the agent's own code
// (e2e/web/fixtures/addon-node): the browser's sealed save is really opened, stored and checked.
import { execFileSync, spawn } from 'node:child_process'
import { once } from 'node:events'
import { mkdtempSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { call, provisionNode, tokenOf } from './api'
import { env } from './env'

const repoRoot = path.resolve(import.meta.dirname, '../../..')

export interface AddonNode {
  id: string
  stop: () => Promise<void>
}

interface Options {
  /** False: the add-on arrives with an install. */
  installed?: boolean
  /** What the add-on asks of Google once Gmail is picked. */
  gmail?: string[]
  /** A stub OAuth provider's base URL: the computer has the Music add-on too, which signs in with it. */
  oauth?: string
}

/** registerComputer adds a computer that isn't on yet; startAddonNode turns it on. */
export async function registerComputer(token: string, householdId: string, name: string): Promise<{ id: string; key: string }> {
  const id = crypto.randomUUID()
  return { id, key: await provisionNode(token, householdId, { id, name, room: 'office', kind: 'desktop' }) }
}

export async function startAddonNode(node: { id: string; key: string }, { installed = true, gmail = [], oauth = '' }: Options = {}): Promise<AddonNode> {
  const scratch = mkdtempSync(path.join(tmpdir(), 'jarvis-addon-node-'))
  const binary = path.join(scratch, 'addon-node')
  execFileSync('bash', ['-c', '. scripts/lib/go.sh; CGO_ENABLED=0 go build -o "$1" ./e2e/web/fixtures/addon-node', 'addon-fixture', binary], { cwd: repoRoot })
  const config = { URL: env('SBX_CC'), Broker: env('SBX_MQTT'), ID: node.id, Key: node.key, Dir: scratch, Installed: installed, Gmail: gmail, OAuth: oauth }
  const child = spawn(binary, [], { env: { ...process.env, ADDON_NODE_CONFIG: JSON.stringify(config) }, stdio: ['ignore', 'pipe', 'inherit'] })
  const stop = async () => {
    if (child.exitCode === null && child.signalCode === null) {
      const exited = once(child, 'exit')
      child.kill('SIGTERM')
      await exited
    }
    rmSync(scratch, { recursive: true, force: true })
    await call('DELETE', `${env('SBX_CC')}/api/v0/admin/nodes/${node.id}`, { token: tokenOf('superuser') })
  }
  try {
    await new Promise<void>((resolve, reject) => {
      const timer = setTimeout(() => reject(new Error('add-on fixture startup timed out')), 20_000)
      child.once('error', reject)
      child.once('exit', () => reject(new Error('add-on fixture exited')))
      child.stdout.once('data', () => {
        clearTimeout(timer)
        resolve()
      })
    })
  } catch (err) {
    await stop()
    throw err
  }
  return { id: node.id, stop }
}
