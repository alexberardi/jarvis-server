import { execFileSync, spawn } from 'node:child_process'
import { mkdtempSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { once } from 'node:events'
import { householdOf, must, repoRoot, tokenOf, unique } from '../helpers/api'
import { env, stateFile } from '../helpers/env'
import { expect, test } from '../helpers/fixtures'

// Chromium's fake microphone (a beep) stands in for the member's voice; no permission prompt.
test.use({
  storageState: stateFile('member'),
  permissions: ['microphone'],
  launchOptions: { args: ['--use-fake-device-for-media-stream', '--use-fake-ui-for-media-stream'] },
})

// The browser player (docs/cc/camera-webrtc.md W3, W6, W7): a member opens a camera from Devices,
// real WebRTC video and sound from an RTSP camera (e2e/web/fixtures/camera) play in Chromium,
// holding the talk button reaches the camera's speaker, and leaving ends it.
test('member watches, hears and talks through a camera over WebRTC', async ({ page, consoleErrors }) => {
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
    const heard = new Promise<void>((resolve) => camera!.stdout!.on('data', (b: Buffer) => { if (b.toString().includes('heard')) resolve() }))
    // Registered the way an operator does today (cmd/jarvisd/camera.go), in the sandbox's home.
    const jarvisd = path.join(repoRoot, '.sandbox', env('JARVIS_SANDBOX'), 'jarvisd')
    const out = execFileSync(jarvisd, ['--home', env('JARVIS_HOME'), 'camera', 'add', '--household', hh, '--name', name, url]).toString()
    device = /\(device ([^)]+)\)/.exec(out)?.[1]
    expect(device, out).toBeTruthy()

    // Every peer the page opens, for its receive stats.
    await page.addInitScript(() => {
      const Native = window.RTCPeerConnection
      const peers: RTCPeerConnection[] = ((window as unknown as { peers: RTCPeerConnection[] }).peers = [])
      window.RTCPeerConnection = class extends Native { constructor(c?: RTCConfiguration) { super(c); peers.push(this) } }
    })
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

    // The camera's sound arrives (W7) and the member turns it on.
    await expect.poll(() => page.evaluate(async () => {
      const pc = (window as unknown as { peers: RTCPeerConnection[] }).peers.at(-1)!
      let packets = 0
      ;(await pc.getStats()).forEach((r) => { if (r.type === 'inbound-rtp' && r.kind === 'audio') packets = r.packetsReceived })
      return packets
    }), { timeout: 15_000 }).toBeGreaterThan(10)
    const sound = page.getByRole('button', { name: 'Sound' })
    await sound.click()
    await expect(sound).toHaveAttribute('aria-pressed', 'true')
    expect(await video.evaluate((v: HTMLVideoElement) => v.muted)).toBe(false)

    // Holding the talk button sends the microphone to the camera's speaker (W6); releasing stops.
    const talk = page.getByRole('button', { name: 'Hold to talk' })
    await talk.hover()
    await page.mouse.down()
    await expect(page.getByRole('button', { name: 'Talking' })).toHaveAttribute('aria-pressed', 'true')
    await Promise.race([heard, new Promise((_, reject) => setTimeout(() => reject(new Error('the camera heard nothing')), 15_000))])
    await page.mouse.up()
    await expect(talk).toHaveAttribute('aria-pressed', 'false')

    // Leaving the page ends the WHEP session on the server.
    const ended = page.waitForResponse((r) => r.request().method() === 'DELETE' && r.url().includes('/api/cc/api/v0/cameras/webrtc/'))
    await page.getByRole('main').getByRole('link', { name: 'Cameras', exact: true }).click()
    expect((await ended).status()).toBe(200)
    // The Cameras screen lists it, with the zones and settings folded under Advanced.
    await expect(page.getByRole('heading', { level: 1, name: 'Cameras' })).toBeVisible()
    await expect(page.getByRole('list', { name: 'Your cameras' }).getByRole('link', { name: new RegExp(name) })).toHaveAttribute('href', `/devices/${device}/live`)
    await expect(page.getByRole('region', { name: 'What Jarvis does with your cameras' })).toContainText('Recognise family and friends')
    expect(consoleErrors).toEqual([])
  } finally {
    if (camera && camera.exitCode === null && camera.signalCode === null) { const exited = once(camera, 'exit'); camera.kill('SIGTERM'); await exited }
    rmSync(scratch, { recursive: true, force: true })
    if (device) await must('DELETE', `${devicesURL}/${device}`, { token })
  }
})
