// /devices/add, "Add to your home" (docs/SIMPLE-SETUP.md N12): the real lan-devices route answers
// a member, then, with the browse stubbed (no real LAN in screenshots), a member ticks a find and
// a camera added by hand and gets each kind's next step; a superuser's "Find its add-on" opens the
// store searched for it.
import type { Page } from '@playwright/test'
import { householdOf, must, tokenOf } from '../helpers/api'
import { env, stateFile } from '../helpers/env'
import { expect, test } from '../helpers/fixtures'

const found = {
  devices: [
    { kind: 'home_assistant', name: 'Home', address: '192.168.1.10', port: 8123, service: '_home-assistant._tcp' },
    { kind: 'hue', name: 'Philips Hue - 1A2B3C', address: '192.168.1.20', port: 443, service: '_hue._tcp' },
    { kind: 'tv', name: 'Living room TV', address: '192.168.1.30', port: 8009, service: '_googlecast._tcp' },
  ],
}

async function stubBrowse(page: Page) {
  await page.route('**/lan-devices', (r) => r.fulfill({ json: found }))
}

async function capture(page: Page, state: string) {
  await page.emulateMedia({ reducedMotion: 'reduce' })
  for (const [viewport, width, height] of [['phone', 390, 844], ['desktop', 1440, 900]] as const) {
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

test.describe('member', () => {
  test.use({ storageState: stateFile('member') })

  test('the lan-devices route answers a member of the household', async () => {
    const token = tokenOf('member')
    const hh = await householdOf(token)
    const body = await must('GET', `${env('SBX_CC')}/api/v0/households/${hh}/lan-devices`, { token })
    expect(Array.isArray(body.devices)).toBe(true)
  })

  test('ticks a find and a camera added by hand, then sees what each needs', async ({ page }) => {
    await stubBrowse(page)
    await page.goto('/devices')
    await page.getByRole('link', { name: 'Add to your home' }).click()
    await expect(page.getByRole('heading', { name: 'Add to your home' })).toBeVisible()
    await page.getByRole('checkbox', { name: 'Add Home' }).check()
    await page.getByLabel('Address').fill('192.168.1.40:554')
    await page.getByLabel('What is it').selectOption('camera')
    await page.getByRole('button', { name: 'Add to the list' }).click()
    await expect(page.getByRole('checkbox', { name: 'Add Camera you added' })).toBeChecked()
    await capture(page, 'add-to-your-home')
    await page.getByRole('button', { name: 'Continue (2)' }).click()
    await expect(page.getByRole('heading', { name: 'Get their add-ons' })).toBeVisible()
    await expect(page.getByText('Ask your household admin to install its add-on.')).toHaveCount(2)
    await capture(page, 'next-steps-member')
  })
})

test.describe('superuser', () => {
  test.use({ storageState: stateFile('superuser') })

  test('Find its add-on opens the store searched for it', async ({ page }) => {
    await stubBrowse(page)
    await page.goto('/devices/add')
    await page.getByRole('checkbox', { name: 'Add Philips Hue - 1A2B3C' }).check()
    await page.getByRole('button', { name: 'Continue (1)' }).click()
    await page.getByRole('link', { name: 'Find its add-on' }).click()
    await expect(page).toHaveURL(/\/admin\/store\?q=Hue$/)
    await expect(page.getByRole('searchbox', { name: 'Search packages' })).toHaveValue('Hue')
  })
})
