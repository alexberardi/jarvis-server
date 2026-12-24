// The household switches: watches, goals and errand autonomy (House rules on Your home) and web search
// (What Jarvis shares on Privacy), off by default, flipped by a household admin and only shown to a member.
import { call, joinHousehold, must, newUser, useScript } from '../helpers/api'
import { env } from '../helpers/env'
import { expect, test } from '../helpers/fixtures'

const RULES = { path: '/household', region: 'House rules' }
const SWITCHES = [
  { key: 'watches.enabled', label: 'Watches', ...RULES },
  { key: 'goals.enabled', label: 'Goals', ...RULES },
  { key: 'errands.autonomous_enabled', label: 'Errand autonomy', ...RULES },
  { key: 'web_search.enabled', label: 'Web search', path: '/privacy', region: 'What Jarvis shares' },
]

const settingsURL = (hh: string) => `${env('SBX_CC')}/api/v0/mobile/household/${hh}/settings`

for (const s of SWITCHES) {
  test(`a household admin turns ${s.label} on and it stays on`, async ({ asUser }) => {
    const admin = await newUser('hhset')
    const page = await asUser(admin)
    await page.goto(s.path)
    const section = page.getByRole('region', { name: s.region })
    const sw = section.getByRole('switch', { name: s.label })
    await expect(sw).toBeEnabled()
    await expect(sw).not.toBeChecked()
    await expect(sw).toHaveAccessibleDescription(/Off by default\./)

    await sw.click()
    await expect(page.getByText('Saved')).toBeVisible()
    await expect(sw).toBeChecked()
    const after = await must('GET', settingsURL(admin.householdId), { token: admin.token })
    expect(after.settings[s.key]).toBe(true)

    // It came from the server, not the form.
    await page.reload()
    await expect(page.getByRole('switch', { name: s.label })).toBeChecked()

    await page.getByRole('switch', { name: s.label }).click()
    await expect(page.getByRole('switch', { name: s.label })).not.toBeChecked()
    await expect
      .poll(async () => (await must('GET', settingsURL(admin.householdId), { token: admin.token })).settings[s.key])
      .toBe(false)
  })
}

test('a member sees both switches but cannot change them', async ({ asUser }) => {
  const admin = await newUser('hhadm')
  await must('PUT', `${settingsURL(admin.householdId)}/watches.enabled`, { token: admin.token, body: { value: true } })
  const member = await joinHousehold(admin, await newUser('hhmem'))

  const page = await asUser(member)
  await page.goto('/household')
  const section = page.getByRole('region', { name: 'House rules' })
  await expect(section.getByText('Only a household admin can change these.')).toBeVisible()
  await expect(section.getByRole('switch', { name: 'Watches' })).toBeChecked()
  await expect(section.getByRole('switch', { name: 'Errand autonomy' })).not.toBeChecked()
  for (const s of SWITCHES.filter((x) => x.path === '/household')) await expect(section.getByRole('switch', { name: s.label })).toBeDisabled()

  // The server refuses a member's write too.
  for (const s of SWITCHES) {
    const r = await call('PUT', `${settingsURL(admin.householdId)}/${s.key}`, { token: member.token, body: { value: false } })
    expect(r.status, s.key).toBe(403)
  }
  const after = await must('GET', settingsURL(admin.householdId), { token: member.token })
  expect(after.settings['watches.enabled']).toBe(true)
})

// N15: an admin adds a house rule, Jarvis reads it (the scripted model, e2e/llm/web.json) and the
// list shows how; a member sees it but can't add or remove; the admin removes it.
test('a household admin adds a house rule and sees how Jarvis read it', async ({ asUser }) => {
  await useScript('e2e/llm/web.json')
  const admin = await newUser('hhrule')
  const member = await joinHousehold(admin, await newUser('hhrulem'))
  const page = await asUser(admin)
  await page.goto('/household')
  const section = page.getByRole('region', { name: 'House rules' })
  await section.getByRole('button', { name: 'Add a rule' }).click()
  await section.getByLabel('Rule').fill('Nobody changes the e2e thermostat.')
  await section.getByRole('button', { name: 'Save rule' }).click()
  const rules = section.getByRole('list', { name: 'Rules' })
  await expect(rules.getByText('Nobody changes the e2e thermostat.')).toBeVisible()
  await expect(rules.getByText("Everyone: can't change the thermostat's temperature or mode.")).toBeVisible()
  const url = `${env('SBX_CC')}/api/v0/mobile/household/${admin.householdId}/house-rules`
  const stored = await must('GET', url, { token: admin.token })
  expect(stored.rules[0].limit).toEqual({ tools: ['control_device'], actions: ['set_temperature', 'set_mode'] })

  const mpage = await asUser(member)
  await mpage.goto('/household')
  const msection = mpage.getByRole('region', { name: 'House rules' })
  await expect(msection.getByText('Nobody changes the e2e thermostat.')).toBeVisible()
  await expect(msection.getByRole('button', { name: 'Add a rule' })).toHaveCount(0)
  const r = await call('POST', url, { token: member.token, body: { text: 'Anything.' } })
  expect(r.status).toBe(403)

  await rules.getByRole('button', { name: 'Remove “Nobody changes the e2e thermostat.”' }).click()
  await expect(section.getByText('No rules yet.')).toBeVisible()
})
