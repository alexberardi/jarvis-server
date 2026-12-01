import { execFileSync, spawn } from 'node:child_process'
import { mkdtempSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { once } from 'node:events'
import { householdOf, must, repoRoot, tokenOf, unique } from '../helpers/api'
import { env, stateFile } from '../helpers/env'
import { expect, test } from '../helpers/fixtures'

test.use({ storageState: stateFile('member') })

// The browser player (docs/cc/camera-webrtc.md W3): a member opens a camera from Devices and real
// WebRTC video from an RTSP camera (e2e/web/fixtures/camera) plays in Chromium; leaving ends it.
test('member watches a camera live over WebRTC', async ({ page, consoleErrors }) => {
  const token = tokenOf('member')
  const hh = await householdOf(token)
  const name = unique('Porch camera')
  const devicesURL = `${env('SBX_CC')}/api/v0/households/${hh}/devices`
  const scratch = mkdtempSync(path.join(tmpdir(), 'jarvis-camera-'))
  const binary = path.join(scratch, 'camera')
  let camera: ReturnType<typeof spawn> | undefined
  let device: string | undefined
  try {
    execFileSync('bash', ['-c', '. scripts/lib/go.sh; CGO_ENABLED=0 go build -o "$1" ./e2e/web/fixtures/camera', 'camera-fixture', binary], { cwd: repoRoot })
    camera = spawn(binary, [])
    const url = await new Promise<string>((resolve, reject) => {
      const timer = setTimeout(() => reject(new Error('camera fixture startup timed out')), 20_000)
      camera!.once('error', (e) => { clearTimeout(timer); reject(e) })
      camera!.once('exit', () => { clearTimeout(timer); reject(new Error('camera fixture exited')) })
      camera!.stdout!.once('data', (b: Buffer) => { clearTimeout(timer); resolve(b.toString().trim()) })
    })
    // Registered the way an operator does today (cmd/jarvisd/camera.go), in the sandbox's home.
    const jarvisd = path.join(repoRoot, '.sandbox', env('JARVIS_SANDBOX'), 'jarvisd')
    const out = execFileSync(jarvisd, ['--home', env('JARVIS_HOME'), 'camera', 'add', '--household', hh, '--name', name, url]).toString()
    device = /\(device ([^)]+)\)/.exec(out)?.[1]
    expect(device, out).toBeTruthy()

    await page.goto('/devices')
    await page.getByRole('button', { name: `Manage ${name}` }).click()
    await page.getByRole('link', { name: 'View live' }).click()
    await expect(page).toHaveURL(`/devices/${device}/live`)
    await expect(page.getByRole('heading', { name, exact: true })).toBeVisible()

    // Real frames decoded: the video has a size and its clock moves.
    const video = page.getByLabel(`${name} live video`)
    await expect(page.getByText('Live', { exact: true })).toBeVisible({ timeout: 30_000 })
    await video.evaluate((v: HTMLVideoElement) => new Promise<void>((resolve) => {
      if (v.videoWidth > 0) resolve(); else v.addEventListener('resize', () => resolve(), { once: true })
    }))
    const start = await video.evaluate((v: HTMLVideoElement) => v.currentTime)
    await page.waitForFunction(([label, t]) => {
      const v = document.querySelector<HTMLVideoElement>(`video[aria-label="${label}"]`)
      return !!v && v.videoWidth > 0 && v.currentTime > t + 0.5
    }, [`${name} live video`, start] as const, { timeout: 15_000 })
    expect(await video.evaluate((v: HTMLVideoElement) => [v.videoWidth, v.videoHeight])).toEqual([64, 64])

    // Leaving the page ends the WHEP session on the server.
    const ended = page.waitForResponse((r) => r.request().method() === 'DELETE' && r.url().includes('/api/cc/api/v0/cameras/webrtc/'))
    await page.getByRole('main').getByRole('link', { name: 'Devices', exact: true }).click()
    expect((await ended).status()).toBe(200)
    expect(consoleErrors).toEqual([])
  } finally {
    if (camera && camera.exitCode === null && camera.signalCode === null) { const exited = once(camera, 'exit'); camera.kill('SIGTERM'); await exited }
    rmSync(scratch, { recursive: true, force: true })
    if (device) await must('DELETE', `${devicesURL}/${device}`, { token })
  }
})
