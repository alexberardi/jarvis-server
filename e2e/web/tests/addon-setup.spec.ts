// An add-on's Secrets page (docs/SETUP-PARITY.md, build item 3): Install picks the only computer
// and opens it; passwords and choices are saved sealed, a real check decides "ready"; Uninstall
// deletes them. An add-on's own OAuth signs in from the browser, sealed to the computer (item 4).
// The computer is e2e/web/fixtures/addon-node: the agent's own key, store and checks.
import { createHash } from 'node:crypto'
import http from 'node:http'
import type { AddressInfo } from 'node:net'
import type { Page, Request } from '@playwright/test'
import { householdOf, joinHousehold, must, newUser, switchHousehold, createHousehold, tokenOf, unique } from '../helpers/api'
import { registerComputer, startAddonNode, type AddonNode } from '../helpers/addonnode'
import { env, stateFile } from '../helpers/env'
import { expect, test } from '../helpers/fixtures'

/** shot keeps the page at three widths, light and dark, and checks nothing scrolls sideways. */
async function shot(page: Page, state: string) {
  await page.emulateMedia({ reducedMotion: 'reduce' })
  for (const [viewport, width, height] of [
    ['phone', 390, 844],
    ['tablet', 820, 1180],
    ['desktop', 1440, 900],
  ] as const) {
    await page.setViewportSize({ width, height })
    for (const theme of ['light', 'dark']) {
      await page.evaluate((dark) => document.documentElement.classList.toggle('dark', dark), theme === 'dark')
      await page.waitForTimeout(200) // the shared colour transition
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
      await page.screenshot({ path: test.info().outputPath(`${state}-${viewport}-${theme}.png`), fullPage: true })
    }
  }
  await page.evaluate(() => document.documentElement.classList.remove('dark'))
}

test('a member sets up an inbox: passwords sealed, choices picked, and ready only once it works', async ({ asUser, consoleErrors }) => {
  const u = await newUser('addonsetup')
  const name = unique('Study PC')
  const computer = await registerComputer(u.token, u.householdId, name)
  const page = await asUser(u)
  const sent: Request[] = []
  page.on('request', (r) => sent.push(r))
  let node: AddonNode | undefined
  try {
    // Not on yet: the page waits for it, then carries on by itself.
    await page.goto(`/addons/${computer.id}/email`)
    await expect(page.getByText(`Waiting for ${name} to come online`)).toBeVisible()
    node = await startAddonNode(computer)
    await expect(page.getByRole('heading', { name: 'Email', level: 1 })).toBeVisible({ timeout: 15_000 })
    await expect(page.getByText(`Set up Email. Jarvis keeps these on ${name} only.`)).toBeVisible()

    // Add-ons lists it, and opens the same page.
    await page.goto('/addons')
    await page.getByRole('list', { name: 'Your add-ons' }).getByRole('link', { name: /Email/ }).click()
    await expect(page).toHaveURL(new RegExp(`/addons/${computer.id}/email$`))
    await expect(page.getByRole('region', { name: 'Sign in' })).toBeVisible()
    await expect(page.getByRole('region', { name: 'Passwords and keys' })).toHaveCount(0)
    await expect(page.getByRole('button', { name: 'Uninstall' })).toHaveCount(0) // superusers only, as Install

    // The provider picks which fields there are.
    await page.getByLabel('Provider').selectOption('imap')
    const password = page.getByLabel('Mail password')
    await expect(password).toHaveAttribute('type', 'password')
    await page.getByLabel('Folder').selectOption({ label: 'Family' }) // the real folders, by name
    await page.getByLabel('Email address').fill('sam@example.com')
    await password.fill('wrong-password')
    await shot(page, 'addon-setup')
    await page.getByRole('button', { name: 'Save' }).click()
    await expect(page.getByText('Email isn’t working yet.')).toBeVisible()
    await expect(page.getByText('The mail server refused the sign-in.', { exact: false })).toBeVisible()
    await expect(page.getByText('Email is ready.')).toHaveCount(0)
    await shot(page, 'addon-setup-failed')

    // Saved, so the password is Set and never shown again; a new one replaces it.
    const set = page.getByLabel('Mail password (Set)')
    await expect(set).toHaveValue('')
    await expect(set).toHaveAttribute('placeholder', 'Type a new one to change it')
    await set.fill('right-password')
    await page.getByRole('button', { name: 'Save' }).click()
    await expect(page.getByText('Email is ready.')).toBeVisible()
    await expect(page.getByText('Try: “check my email”.')).toBeVisible()
    await shot(page, 'addon-setup-ready')

    await page.reload()
    await expect(page.getByLabel('Folder')).toHaveValue('f7')
    await expect(page.getByLabel('Email address')).toHaveValue('sam@example.com')
    await expect(page.getByLabel('Mail password (Set)')).toHaveValue('')

    // jarvisd only ever got the passwords sealed.
    const bodies = sent.map((r) => r.postData() ?? '').join('\n')
    expect(bodies).toContain('"ciphertext"')
    expect(bodies).not.toContain('wrong-password')
    expect(bodies).not.toContain('right-password')

    // The home checklist ticks the inbox, which has no sign-in of its own.
    const list = await must('GET', `${env('SBX_CC')}/api/v0/mobile/household/${u.householdId}/setup-checklist`, { token: u.token })
    expect(list.items.find((i: { id: string }) => i.id === 'inbox').state).toBe('done')
    expect(consoleErrors).toEqual([])
  } finally {
    await node?.stop()
  }
})

// A package's own OAuth (A15, build item 4): this browser signs in with PKCE at the add-on's provider
// (a stub here) and seals the code and its verifier to the computer, which exchanges them; the add-on
// is ready only once its check passes. jarvisd relays the sign-in sealed, and no token reaches the browser.
test('a member signs in to an add-on’s own provider from the browser, sealed to the computer', async ({ asUser, consoleErrors }) => {
  let challenge = ''
  const tokensAsked: string[] = []
  const provider = http.createServer((req, res) => {
    const url = new URL(req.url ?? '/', 'http://x')
    if (url.pathname === '/authorize') {
      challenge = url.searchParams.get('code_challenge') ?? ''
      const back = new URL(url.searchParams.get('redirect_uri') ?? '')
      back.searchParams.set('code', 'e2e-code')
      back.searchParams.set('state', url.searchParams.get('state') ?? '')
      res.writeHead(302, { Location: back.toString() })
      res.end()
      return
    }
    let body = ''
    req.on('data', (c) => (body += c))
    req.on('end', () => {
      const form = new URLSearchParams(body)
      tokensAsked.push(body)
      const verified = createHash('sha256').update(form.get('code_verifier') ?? '').digest('base64url') === challenge
      res.writeHead(verified && form.get('code') === 'e2e-code' ? 200 : 400, { 'Content-Type': 'application/json' })
      res.end(JSON.stringify(verified ? { access_token: 'e2e-access-token', refresh_token: 'e2e-refresh-token', expires_in: 3600 } : { error: 'invalid_grant' }))
    })
  })
  await new Promise<void>((ok) => provider.listen(0, '127.0.0.1', ok))
  const owner = await newUser('ownsignin')
  const u = await joinHousehold(owner, await newUser('ownsignin-m'))
  const name = unique('Den PC')
  const computer = await registerComputer(owner.token, owner.householdId, name)
  const sent: Request[] = []
  let node: AddonNode | undefined
  try {
    node = await startAddonNode(computer, { oauth: `http://127.0.0.1:${(provider.address() as AddressInfo).port}` })
    // The household's owner (an admin, not a superuser) sets the home's client ID.
    const ownerPage = await asUser(owner)
    await ownerPage.goto(`/addons/${computer.id}/music`)
    await expect(ownerPage.getByLabel('Music Client ID')).toBeVisible({ timeout: 15_000 })
    await expect(ownerPage.getByText(/An admin sets up the rest/)).toHaveCount(0)

    const page = await asUser(u)
    page.on('request', (r) => sent.push(r))
    await page.goto(`/addons/${computer.id}/music`)
    const signIn = page.getByRole('region', { name: 'Sign in' })
    await expect(signIn.getByText(`only ${name} keeps the sign-in`, { exact: false })).toBeVisible({ timeout: 15_000 })
    // The client ID is the home's: an admin's to set, not a member's.
    await expect(page.getByLabel('Music Client ID')).toHaveCount(0)
    await expect(page.getByText('An admin sets up the rest of Music for the whole home.')).toBeVisible()
    await shot(page, 'addon-own-sign-in')

    await signIn.getByRole('button', { name: 'Connect Music' }).click()
    await expect(page.getByText('Music is ready.')).toBeVisible({ timeout: 20_000 })
    await expect(page).toHaveURL(new RegExp(`/addons/${computer.id}/music$`))
    await expect(signIn.getByText(`Signed in on ${name}`, { exact: false })).toBeVisible()
    await shot(page, 'addon-own-sign-in-ready')

    // The computer asked for the tokens once, with the browser's PKCE verifier; the browser sent the
    // code only sealed, and never asked for a token itself.
    expect(tokensAsked).toHaveLength(1)
    const bodies = sent.map((r) => r.postData() ?? '').join('\n')
    expect(bodies).toContain('"ciphertext"')
    expect(bodies).not.toContain('e2e-code')
    expect(sent.some((r) => r.url().endsWith('/token'))).toBe(false)
    expect(consoleErrors).toEqual([])
  } finally {
    await node?.stop()
    provider.close()
  }
})

test.describe('superuser', () => {
  test.use({ storageState: stateFile('superuser') })

  test('Install picks the only computer and opens its page; Uninstall deletes what was set', async ({ asUser }) => {
    // A home of the superuser's own, with one computer in it.
    const su = tokenOf('superuser')
    const hh = await createHousehold(su, unique('addon home'))
    const token = await switchHousehold(su, hh)
    expect(await householdOf(token)).toBe(hh)
    const commit = 'aab6498a5f6be699d39454d280625fa483c5ad42'
    const store: Record<string, unknown> = {
      '/v1/commands': { commands: [{ command_name: 'email', display_name: 'Email', description: 'Reads your mail', author: 'e2e', latest_version: '1.0.0', categories: [], verified: true }], total: 1, page: 1, per_page: 100 },
      '/v1/commands/email': { command_name: 'email', display_name: 'Email', description: 'Reads your mail', latest_version: '1.0.0', github_repo_url: 'https://github.com/e2e/email', targets: [], apt_packages: [] },
      '/v1/commands/email/download': { git_tag: commit, git_commit_sha: commit },
    }
    const pantry = http.createServer((req, res) => {
      const body = store[new URL(req.url ?? '/', 'http://x').pathname]
      res.writeHead(body ? 200 : 404, { 'Content-Type': 'application/json' })
      res.end(JSON.stringify(body ?? { detail: 'Not found' }))
    })
    await new Promise<void>((ok) => pantry.listen(0, '127.0.0.1', ok))
    const setting = (key: string, value: unknown) => must('PUT', `${env('SBX_CC')}/settings/${key}?household_id=${hh}`, { token: su, body: { value } })
    await setting('pantry.stores', [{ id: 'e2e0e2e0-0000-4000-8000-000000000262', url: `http://127.0.0.1:${(pantry.address() as AddressInfo).port}`, name: 'E2E Pantry' }])
    await setting('pantry.enabled', true)
    const name = unique('Only PC')
    let node: AddonNode | undefined
    try {
      node = await startAddonNode(await registerComputer(token, hh, name), { installed: false })
      const me = await must('GET', `${env('SBX_AUTH')}/auth/me`, { token })
      // switch-household mints no refresh token; the SPA wants one stored but only refreshes every 10 minutes.
      const page = await asUser({ id: me.id, email: me.email, password: '', token, refreshToken: 'unused', householdId: hh, me })
      await page.goto('/admin/store')
      await page.getByRole('button', { name: 'Get Email' }).click()
      const install = page.getByRole('dialog')
      // The superuser is in other homes too: this one is ticked already.
      if (await install.getByRole('button', { name: 'Next' }).isVisible()) await install.getByRole('button', { name: 'Next' }).click()
      await expect(install.getByText(`It goes on ${name}.`)).toBeVisible()
      await expect(install.getByRole('checkbox')).toHaveCount(0)
      await install.getByRole('button', { name: 'Install' }).click()
      await expect(page).toHaveURL(new RegExp(`/addons/${node.id}/email$`), { timeout: 15_000 })

      await page.getByLabel('Provider').selectOption('imap')
      await page.getByLabel('Mail password').fill('right-password')
      await page.getByRole('button', { name: 'Save' }).click()
      await expect(page.getByText('Email is ready.')).toBeVisible()

      await page.getByRole('button', { name: 'Uninstall' }).click()
      const dialog = page.getByRole('dialog', { name: 'Uninstall Email?' })
      await expect(dialog).toContainText(`deletes its settings, passwords, keys and saved data on ${name}`)
      await page.waitForTimeout(400) // the dialog's fade-in, for the screenshot
      await page.screenshot({ path: test.info().outputPath('addon-uninstall.png') })
      await dialog.getByRole('button', { name: 'Uninstall' }).click()
      await expect(page).toHaveURL(/\/addons$/)
      await expect(page.getByRole('link', { name: /Email/ })).toHaveCount(0)
      const describe = await must('POST', `${env('SBX_ADMIN')}/api/cc/api/v0/nodes/${node.id}/packages/email/setup`, { token, body: {} })
      expect(describe).toMatchObject({ ok: false, code: 'not_installed' })
    } finally {
      await node?.stop()
      pantry.close()
      await must('DELETE', `${env('SBX_AUTH')}/households/${hh}`, { token: su })
    }
  })
})
