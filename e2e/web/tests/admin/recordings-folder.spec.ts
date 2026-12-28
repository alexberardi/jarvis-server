// Your home → Recordings folder (docs/cc/porch-feed.md D7, item 234): a superuser sees where camera
// clips are saved on the server and its free space, browses the server's folders (folders only) in
// the picker, and chooses one jarvisd can write in. A household admin sees no such card, and the
// server refuses them the folder browser. The seeded household's value is put back at the end.
import { call, householdOf, must, newUser, tokenOf } from '../../helpers/api'
import { env, stateFile } from '../../helpers/env'
import { expect, test } from '../../helpers/fixtures'

test.describe('as the superuser', () => {
  test.use({ storageState: stateFile('superuser') })

  test('picks a Recordings folder on the server', async ({ page }) => {
    const su = tokenOf('superuser')
    const hh = await householdOf(su)
    const settingURL = `${env('SBX_ADMIN')}/api/settings/cc/cameras.recordings_dir?household_id=${hh}`
    try {
      await page.goto('/household')
      const card = page.getByRole('region', { name: 'Recordings folder' })
      await expect(card.getByText(/recordings$/)).toBeVisible()
      await expect(card.getByText(/free\./)).toBeVisible()
      await expect(card.getByText('Moving the folder doesn’t move clips already saved; they stay where they are until they expire.')).toBeVisible()
      await card.scrollIntoViewIfNeeded()
      await page.screenshot({ path: test.info().outputPath('recordings-card.png') })

      await card.getByRole('button', { name: 'Change…' }).click()
      const picker = page.getByRole('dialog', { name: 'Choose the Recordings folder' })
      const choose = picker.getByRole('button', { name: 'Choose this folder' })
      await expect(picker.getByText(/Jarvis can save clips here/)).toBeVisible() // jarvisd's data folder
      await expect(choose).toBeEnabled()
      const start = (await picker.locator('p.font-mono').textContent()) ?? ''
      await page.screenshot({ path: test.info().outputPath('recordings-picker.png') })

      // Up to the root: folders only, and Choose is off where jarvisd can't write.
      for (let i = 0; i < 40 && (await picker.getByRole('button', { name: 'Up one folder' }).isEnabled()); i++) {
        await picker.getByRole('button', { name: 'Up one folder' }).click()
        await expect(picker.getByRole('list', { name: 'Folders' })).toBeVisible()
      }
      await expect(picker.locator('p.font-mono')).toHaveText('/')
      await expect(picker.getByRole('button', { name: 'etc', exact: true })).toBeVisible()
      await expect(picker.getByText('passwd')).toHaveCount(0)
      await page.screenshot({ path: test.info().outputPath('recordings-picker-root.png') })

      // Back down to where it started, and choose it.
      for (const part of start.split('/').filter(Boolean)) {
        await picker.getByRole('button', { name: part, exact: true }).click()
        await expect(picker.locator('p.font-mono')).toHaveText(new RegExp(`/${part}$`))
      }
      await expect(choose).toBeEnabled()
      await choose.click()
      await expect(page.getByText('Recordings folder changed')).toBeVisible()
      await expect(card.getByText(start, { exact: true })).toBeVisible()
      const saved = await must('GET', `${env('SBX_ADMIN')}/api/cc/api/v0/recordings-folder?household_id=${hh}`, { token: su })
      expect(saved.path).toBe(start)

      // The server checks the folder too.
      const bad = await call('PUT', settingURL, { token: su, body: { value: 'relative/clips' } })
      expect(bad.status).toBe(422)
    } finally {
      await must('PUT', settingURL, { token: su, body: { value: '' } })
    }
  })
})

test('a household admin gets no folder picker', async ({ asUser }) => {
  const admin = await newUser('recdir')
  const page = await asUser(admin)
  await page.goto('/household')
  await expect(page.getByRole('heading', { name: 'Your home', level: 1 })).toBeVisible()
  await expect(page.getByRole('region', { name: 'Recordings folder' })).toHaveCount(0)
  const r = await call('GET', `${env('SBX_ADMIN')}/api/cc/api/v0/server-folders?path=/`, { token: admin.token })
  expect(r.status).toBe(403)
})
