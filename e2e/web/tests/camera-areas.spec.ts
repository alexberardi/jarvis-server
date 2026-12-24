import { execFileSync } from 'node:child_process'
import path from 'node:path'
import { householdOf, must, repoRoot, tokenOf, unique } from '../helpers/api'
import { env, stateFile } from '../helpers/env'
import { expect, test } from '../helpers/fixtures'

test.use({ storageState: stateFile('admin') })

// The area editor (docs/cc/porch-feed.md assumption 3): a household admin draws an area on the
// camera's picture (the blank one: this camera has no stream) and saves it; a member sees it
// read-only. The camera's stream URL is never opened here.
test('household admin draws a camera area; a member sees it read-only', async ({ page, browser, consoleErrors }) => {
  const token = tokenOf('admin')
  const hh = await householdOf(token)
  const name = unique('Doorbell')
  const jarvisd = path.join(repoRoot, '.sandbox', env('JARVIS_SANDBOX'), 'jarvisd')
  const out = execFileSync(jarvisd, ['--home', env('JARVIS_HOME'), 'camera', 'add', '--household', hh, '--name', name, 'rtsp://127.0.0.1:9/none']).toString()
  const device = /\(device ([^)]+)\)/.exec(out)?.[1]
  expect(device, out).toBeTruthy()
  const porchURL = `${env('SBX_CC')}/api/v0/households/${hh}/cameras/${device}/porch`
  try {
    await page.goto(`/devices/${device}/areas`)
    await expect(page.getByRole('heading', { name: 'Detection zones', exact: true })).toBeVisible()
    await expect(page.getByText(/No picture from the camera/)).toBeVisible()

    await page.getByLabel('New area').selectOption('path')
    await page.getByRole('button', { name: 'Add area' }).click()
    const picture = page.getByRole('application')
    const box = (await picture.boundingBox())!
    for (const [x, y] of [[0.2, 0.5], [0.6, 0.5], [0.6, 0.9], [0.2, 0.9]]) await picture.click({ position: { x: x * box.width, y: y * box.height } })
    await page.getByRole('button', { name: 'Finish area' }).click()
    await page.getByRole('button', { name: 'Save areas' }).click()
    await expect(page.getByText('Areas saved')).toBeVisible()

    const saved = await must('GET', porchURL, { token })
    expect(saved.areas).toHaveLength(1)
    expect(saved.areas[0]).toMatchObject({ id: 'path', kind: 'path' })
    expect(saved.areas[0].points).toHaveLength(4)
    expect(saved.areas[0].points[0][0]).toBeCloseTo(0.2, 1)
    expect(saved.areas[0].points[2][1]).toBeCloseTo(0.9, 1)

    const member = await browser.newContext({ baseURL: env('SBX_ADMIN'), storageState: stateFile('member') })
    try {
      const mp = await member.newPage()
      await mp.goto(`/devices/${device}/areas`)
      await expect(mp.getByRole('region', { name: "This camera's areas" }).getByText('Path', { exact: true })).toBeVisible()
      await expect(mp.getByRole('button', { name: 'Add area' })).toHaveCount(0)
      await expect(mp.getByRole('button', { name: 'Save areas' })).toHaveCount(0)
    } finally {
      await member.close()
    }
    expect(consoleErrors).toEqual([])
  } finally {
    await must('DELETE', `${env('SBX_CC')}/api/v0/households/${hh}/devices/${device}`, { token })
  }
})
