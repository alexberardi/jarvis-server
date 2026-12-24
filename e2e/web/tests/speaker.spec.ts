// /devices/speaker/:id, a speaker's page (docs/SIMPLE-SETUP.md 5b, N5): a member finds their
// speaker in its room on Devices and rooms, opens it, sets the volume, plays the test sound
// (the real route, through the gateway: cc publishes play_test_sound) and renames it. The
// node-config calls are stubbed: no real node answers in the sandbox.
import type { Page } from '@playwright/test'
import { newUser, provisionNode, unique } from '../helpers/api'
import { expect, test } from '../helpers/fixtures'

async function capture(page: Page, state: string) {
  await page.emulateMedia({ reducedMotion: 'reduce' })
  for (const [viewport, width, height] of [['phone', 390, 844], ['tablet', 820, 1180], ['desktop', 1440, 900]] as const) {
    await page.setViewportSize({ width, height })
    for (const theme of ['light', 'dark']) {
      await page.evaluate((dark) => document.documentElement.classList.toggle('dark', dark), theme === 'dark')
      await page.waitForTimeout(200)
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
      await page.screenshot({ path: test.info().outputPath(`${state}-${viewport}-${theme}.png`), fullPage: true })
    }
  }
  await page.evaluate(() => document.documentElement.classList.remove('dark'))
}

test('a member opens their speaker, sets its volume, plays the test sound and renames it', async ({ asUser }) => {
  const u = await newUser('speaker')
  const id = unique('kitchen')
  await provisionNode(u.token, u.householdId, { id, name: 'Kitchen speaker', room: 'Kitchen' })
  const page = await asUser(u)
  const saved: unknown[] = []
  await page.route(`**/nodes/${id}/node-config`, async (r) => {
    if (r.request().method() === 'PATCH') saved.push(r.request().postDataJSON())
    await r.fulfill({ json: { fields: [], values: { volume_percent: 40 } } })
  })

  await page.goto('/devices')
  await expect(page.getByRole('heading', { name: 'Devices and rooms', exact: true })).toBeVisible()
  const kitchen = page.getByRole('region', { name: 'Kitchen' })
  await expect(kitchen.getByRole('link', { name: /Kitchen speaker/ })).toBeVisible()
  await capture(page, 'devices-and-rooms')

  await kitchen.getByRole('link', { name: /Kitchen speaker/ }).click()
  await expect(page).toHaveURL(new RegExp(`/devices/speaker/${id}$`))
  await expect(page.getByRole('heading', { name: 'Kitchen speaker' })).toBeVisible()
  await expect(page.getByText('Working', { exact: true })).toBeVisible()
  const volume = page.getByRole('slider', { name: 'Volume' })
  await expect(volume).toHaveValue('40')
  await volume.focus()
  await page.keyboard.press('ArrowRight')
  await expect.poll(() => saved).toEqual([{ settings: { volume_percent: 45 } }])
  await capture(page, 'speaker')

  const sent = page.waitForResponse((r) => r.url().endsWith(`/nodes/${id}/test-sound`))
  await page.getByRole('button', { name: 'Test sound' }).click()
  const res = await sent
  expect(res.status()).toBe(200)
  expect(await res.json()).toMatchObject({ status: 'sent' })
  await expect(page.getByText('Playing a test sound. It starts quiet.')).toBeVisible()

  await page.getByRole('button', { name: 'Change' }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByLabel('Name').fill('Kitchen radio')
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(page.getByRole('heading', { name: 'Kitchen radio' })).toBeVisible()
})
