// /admin/settings: a row opens its screen, and search finds a setting by its key and opens its screen
// with Advanced unfolded (/privacy). A household's own value of a household-scoped setting, edited on
// its screen (/admin/phone, /household's Advanced), is saved on the server and survives a reload;
// "Use default" removes it. A throwaway household, so the seeded one's settings never change.
import type { Page } from '@playwright/test'
import { householdOf, must, newUser, tokenOf } from '../../helpers/api'
import { env, stateFile } from '../../helpers/env'
import { expect, test } from '../../helpers/fixtures'

test.use({ storageState: stateFile('superuser') })

const KEY = 'household.location'
const settingURL = (hh: string) => `${env('SBX_ADMIN')}/api/settings/cc/${KEY}?household_id=${hh}`

interface Setting {
  key: string
  value: unknown
  household_values?: { household_id: string; household_name: string; value: unknown }[]
}

/** Opens Your home with Advanced unfolded on the setting, as the settings home's search does. */
async function openSetting(page: Page, key = KEY) {
  await page.goto(`/household?advanced=home&q=${key}`)
  await expect(page.getByTestId('advanced-home')).toHaveAttribute('open', '')
  const card = page.getByTestId('advanced-home').getByRole('button', { name: /Command center/ })
  await expect(card).toHaveAttribute('aria-expanded', 'true')
}

/** The Phone page's row for a setting, under Advanced (its own rows, not the generic list). */
async function phoneRow(page: Page, key: string) {
  await page.goto('/admin/phone?advanced=phone_line')
  await expect(page.getByTestId('advanced-phone_line')).toHaveAttribute('open', '')
  return page.locator('#phone-inbound-section .divide-y > div').filter({ has: page.getByText(key, { exact: true }) })
}

async function setting(key = KEY): Promise<Setting> {
  const b = await must('GET', `${env('SBX_ADMIN')}/api/settings/?service=cc`, { token: tokenOf('superuser') })
  const s = b.services.flatMap((svc: { settings: Setting[] }) => svc.settings).find((x: Setting) => x.key === key)
  if (!s) throw new Error(`no ${key} in /api/settings/`)
  return s
}

const ownValue = (s: Setting, hh: string) => s.household_values?.find((v) => v.household_id === hh)?.value

test.describe('admin settings', () => {
  test('the settings home finds a setting by its key, names its screen and opens it', async ({ page }) => {
    await page.goto('/admin/settings')
    await page.getByRole('link', { name: 'Privacy What Jarvis remembers and shares' }).click()
    await expect(page).toHaveURL(/\/privacy$/)
    await expect(page.getByRole('heading', { name: 'Privacy', level: 1 })).toBeVisible()
    await page.goBack()
    await page.getByLabel('Search settings').fill('web_search.enabled')
    const hit = page.getByRole('list', { name: 'Matching settings' }).getByRole('link')
    await expect(hit).toHaveCount(1)
    await expect(hit).toContainText('Privacy')
    await hit.click()
    await expect(page).toHaveURL(/\/privacy\?advanced=privacy&q=web_search\.enabled$/)
    const advanced = page.getByTestId('advanced-privacy')
    await expect(advanced).toHaveAttribute('open', '')
    await expect(advanced.getByText('web_search.enabled', { exact: true })).toBeVisible()
  })

  test('inbound household setup: create the first override, reload, disable and use default', async ({ page }) => {
    const key = 'phone.inbound.enabled'
    const name = `Phone home ${Date.now().toString(36)}`
    const u = await newUser('inbound-settings', name)
    const before = await setting(key)
    expect(ownValue(before, u.householdId)).toBeUndefined()

    let phone = await phoneRow(page, key)
    await phone.getByRole('button', { name: 'Set for a household', exact: true }).click()
    await phone.getByRole('combobox', { name: 'Household', exact: true }).selectOption(u.householdId)
    const editor = phone.getByRole('group', { name: `Set ${key} for a household` })
    await editor.getByRole('switch', { name: key, exact: true }).check()
    await editor.getByRole('button', { name: 'Save', exact: true }).click()
    await expect(page.getByText(`Updated for ${name}`)).toBeVisible()
    expect(ownValue(await setting(key), u.householdId)).toBe(true)

    await page.reload()
    phone = await phoneRow(page, key)
    const row = phone.getByTestId(`household-value-${u.householdId}`)
    await expect(row).toContainText(name)
    await expect(row).toContainText('true')
    await row.getByRole('button', { name: `Edit ${name}`, exact: true }).click()
    await row.getByRole('switch', { name: key, exact: true }).uncheck()
    await row.getByRole('button', { name: 'Save', exact: true }).click()
    await expect(page.getByText(`Updated for ${name}`)).toBeVisible()
    expect(ownValue(await setting(key), u.householdId)).toBe(false)

    await row.getByRole('button', { name: 'Use default', exact: true }).click()
    await expect(page.getByText(`${name} now uses the default`)).toBeVisible()
    await expect(row).toHaveCount(0)
    const after = await setting(key)
    expect(after.value).toEqual(before.value)
    expect(after.household_values).toEqual(before.household_values)
  })

  test("a household's own value: edited, kept across a reload, then back to the default", async ({ page }) => {
    const u = await newUser('settings', `Settings home ${Date.now().toString(36)}`)
    const name = (await must('GET', `${env('SBX_AUTH')}/households/${u.householdId}`, { token: u.token })).name
    const defaultBefore = (await setting()).value
    // The household sets its own value (as the mobile app would); the admin then edits it.
    await must('PUT', settingURL(u.householdId), { token: tokenOf('superuser'), body: { value: 'Springfield' } })

    await openSetting(page)
    const row = page.getByTestId(`household-value-${u.householdId}`)
    await expect(row).toContainText(name)
    await expect(row).toContainText('Springfield')

    await row.getByRole('button', { name: `Edit ${name}` }).click()
    await row.getByRole('textbox').fill('Shelbyville')
    await row.getByRole('button', { name: 'Save' }).click()
    await expect(page.getByText(`Updated for ${name}`)).toBeVisible()
    expect(ownValue(await setting(), u.householdId)).toBe('Shelbyville')

    await page.reload()
    await openSetting(page)
    await expect(page.getByTestId(`household-value-${u.householdId}`)).toContainText('Shelbyville')

    await page.getByTestId(`household-value-${u.householdId}`).getByRole('button', { name: 'Use default' }).click()
    await expect(page.getByText(`${name} now uses the default`)).toBeVisible()
    await expect(page.getByTestId(`household-value-${u.householdId}`)).toHaveCount(0)
    const after = await setting()
    expect(ownValue(after, u.householdId)).toBeUndefined()
    // The default itself never changed.
    expect(after.value).toEqual(defaultBefore)
  })

  test("Your home's Notifications switch saves the household's own value and survives a reload", async ({ page }) => {
    const key = 'attention.enabled'
    const hh = await householdOf(tokenOf('superuser'))
    const before = ownValue(await setting(key), hh)
    const url = `${env('SBX_ADMIN')}/api/settings/cc/${key}?household_id=${hh}`
    try {
      await page.goto('/household')
      const sw = page.getByRole('switch', { name: 'Hold back less urgent alerts' })
      const was = (await sw.getAttribute('aria-checked')) === 'true'
      await sw.click()
      await expect(page.getByText('Saved', { exact: true })).toBeVisible()
      await page.reload()
      await expect(sw).toHaveAttribute('aria-checked', String(!was))
      expect(ownValue(await setting(key), hh)).toBe(!was)
    } finally {
      if (before === undefined) await must('DELETE', url, { token: tokenOf('superuser') })
      else await must('PUT', url, { token: tokenOf('superuser'), body: { value: before } })
    }
    expect(ownValue(await setting(key), hh)).toEqual(before)
  })
})
