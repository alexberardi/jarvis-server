// Setup's last step, Say hi (S4), on the seeded sandbox: the household has a device, so the
// step is a live chat, and a question gets the scripted model's answer (e2e/llm/web.json).
// The empty sandbox in setup-wizard.spec.ts has no device and shows the "add one" message.
import { useScript } from '../helpers/api'
import { stateFile } from '../helpers/env'
import { expect, test } from '../helpers/fixtures'

test.use({ storageState: stateFile('superuser') })
test.beforeAll(() => useScript('e2e/llm/web.json'))

for (const [viewport, size] of [
  ['desktop', { width: 1280, height: 900 }],
  ['phone', { width: 390, height: 844 }],
] as const) {
  test(`Say hi asks Jarvis and shows the answer (${viewport})`, async ({ page }) => {
    await page.setViewportSize(size)
    // This tab was on Say hi: the wizard resumes there (steps.ts initialStep).
    await page.addInitScript(() => sessionStorage.setItem('jarvis-admin:setup-step', 'hi'))
    await page.goto('/setup')
    await expect(page.getByRole('heading', { name: 'Say hi to Jarvis' })).toBeVisible()

    const box = page.getByLabel('Say something to Jarvis')
    const send = page.getByRole('button', { name: 'Send' })
    await expect(send).toBeDisabled()
    await box.fill('hello Jarvis')
    const req = page.waitForRequest((r) => r.url().endsWith('/mobile/chat') && r.method() === 'POST')
    await send.click()
    expect((await req).postDataJSON()).toMatchObject({ message: 'hello Jarvis' })
    await expect(page.locator('[data-role="user"]').last()).toContainText('hello Jarvis')
    await expect(page.locator('[data-role="assistant"]').last()).toHaveText('Hello from the scripted model.')
    await expect(box).toHaveValue('')

    // The phone's sign-in QR (N2) from POST /api/auth/signin-codes, in place of the old placeholder.
    await expect(page.getByRole('img', { name: 'Sign-in code for the Jarvis app' })).toBeVisible()

    const shot = test.info().outputPath(`say-hi-${viewport}.png`)
    await page.screenshot({ path: shot, fullPage: true, animations: 'disabled' })
    await test.info().attach('screenshot', { path: shot, contentType: 'image/png' })
  })
}
