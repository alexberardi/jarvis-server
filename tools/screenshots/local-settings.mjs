// Called by TestLocalSettingsBrowser with its disposable server URL on stdin.
import { chromium, expect } from '../../e2e/web/node_modules/@playwright/test/index.mjs'
import { readFile, mkdir } from 'node:fs/promises'
let input = ''
for await (const chunk of process.stdin) input += chunk
const { url, settings, secrets, output } = JSON.parse(input)
const browser = await chromium.launch({ headless: true })
try {
 const page = await browser.newPage()
 const errors = []
 page.on('pageerror', e => errors.push(e.message))
 await page.goto(url)
 const form = page.locator('#settings-form')
 await expect(form.getByLabel('Follow-up duration')).toHaveValue('3')
 await form.getByLabel('Follow-up duration').fill('1.5')
 await form.getByLabel('Wake acknowledgment audio').uncheck()
 await form.getByLabel('On-screen indicator').uncheck()
 await form.getByRole('button', { name: 'Save changes' }).click()
 await expect(page.locator('#settings-result')).toContainText('Saved.')
 const saved = JSON.parse(await readFile(settings, 'utf8'))
 expect(saved.follow_up).toBe(1.5)
 expect(saved.chimes).toBe(false)
 expect(saved.island).toBe(false)
 await page.reload()
 await expect(form.getByLabel('Follow-up duration')).toHaveValue('1.5')
 await expect(form.getByLabel('Wake acknowledgment audio')).not.toBeChecked()
 await expect(form.getByLabel('On-screen indicator')).not.toBeChecked()
 await form.getByLabel('Speaker device').fill('wav:/tmp/private')
 await form.getByRole('button', { name: 'Save changes' }).click()
 await expect(page.locator('#settings-error')).toContainText('invalid audio device')
 await expect(form.getByLabel('Speaker device')).toHaveValue('wav:/tmp/private')
 await form.getByRole('button', { name: 'Discard changes and reload' }).click()
 await expect(form.getByLabel('Speaker device')).toHaveValue('default')
 // Secrets: a provider's preset fills the server; a sensitive value is stored, never shown again.
 const sec = page.locator('#secrets-form')
 await expect(sec.getByRole('group', { name: 'Email' })).toBeVisible()
 await expect(page.locator('#secrets-step')).toContainText('1 personal setting is set by each person in the Jarvis app.')
 await sec.getByLabel('Provider (required)').selectOption('icloud')
 await expect(sec.getByLabel('Mail server')).toHaveValue('imap.mail.me.com')
 await sec.getByLabel('App password (required)').fill('app-pw-123')
 await sec.getByLabel('Days ahead').fill('7')
 await sec.getByRole('button', { name: 'Save changes' }).click()
 await expect(page.locator('#secrets-result')).toContainText('Saved on this computer.')
 const stored = JSON.parse(await readFile(secrets, 'utf8')).secrets
 const value = k => stored.find(s => s.key === k)?.value
 expect([value('EMAIL_PROVIDER'), value('EMAIL_IMAP_HOST'), value('EMAIL_PASSWORD'), value('CALENDAR_DAYS_AHEAD')]).toEqual(['icloud', 'imap.mail.me.com', 'app-pw-123', '7'])
 await page.reload()
 await expect(sec.getByLabel('App password (required)')).toHaveValue('')
 expect(await page.content()).not.toContain('app-pw-123')
 await sec.getByRole('button', { name: 'Clear Days ahead' }).click()
 await sec.getByRole('button', { name: 'Save changes' }).click()
 await expect(page.locator('#secrets-result')).toContainText('Saved')
 expect(JSON.parse(await readFile(secrets, 'utf8')).secrets.find(s => s.key === 'CALENDAR_DAYS_AHEAD')).toBeUndefined()
 for (const colorScheme of ['light', 'dark']) {
  for (const width of [390, 820, 1440]) {
   await page.emulateMedia({ colorScheme })
   await page.setViewportSize({ width, height: 900 })
   await page.locator('#settings-step').scrollIntoViewIfNeeded()
   expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
   if (output) {
    await mkdir(output, { recursive: true })
    await page.locator('#settings-step').screenshot({ path: `${output}/desktop-settings-${width}-${colorScheme}.png` })
    await page.locator('#secrets-step').screenshot({ path: `${output}/desktop-secrets-${width}-${colorScheme}.png` })
   }
  }
 }
 expect(errors).toEqual([])
} finally { await browser.close() }
