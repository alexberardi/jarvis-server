import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { apiClient } from './client'
import { controlDevice, importDevices, requestDeviceJob, updateDeviceConfig, waitForSpeaker } from './devices'

vi.mock('./client', () => ({ apiClient: { get: vi.fn(), post: vi.fn(), put: vi.fn(), patch: vi.fn(), delete: vi.fn() } }))
beforeEach(() => { vi.clearAllMocks(); vi.useFakeTimers() })
afterEach(() => vi.useRealTimers())

it('polls only its node/request and returns completed results', async () => {
  vi.mocked(apiClient.post).mockResolvedValue({ data: { id: 'request/1' } })
  vi.mocked(apiClient.get).mockResolvedValueOnce({ data: { status: 'pending' } })
    .mockResolvedValueOnce({ data: { status: 'completed', devices: [{ name: 'Desk' }] } })
  const job = requestDeviceJob('node/1', 'device-scan', new AbortController().signal)
  await vi.advanceTimersByTimeAsync(2000)
  expect((await job).devices).toEqual([{ name: 'Desk' }])
  expect(apiClient.get).toHaveBeenLastCalledWith('/api/cc/api/v0/nodes/node%2F1/device-scan/request%2F1', expect.objectContaining({ signal: expect.any(AbortSignal) }))
})

it.each([401, 403, 404, 410])('stops polling on HTTP %s', async (status) => {
  vi.mocked(apiClient.post).mockResolvedValue({ data: { id: 'r' } })
  vi.mocked(apiClient.get).mockRejectedValue({ response: { status } })
  const job = requestDeviceJob('n', 'device-scan', new AbortController().signal)
  await expect(job).rejects.toBeDefined()
  await vi.advanceTimersByTimeAsync(5000)
  expect(apiClient.get).toHaveBeenCalledTimes(1)
})

it('cancels pending polling when the view closes', async () => {
  vi.mocked(apiClient.post).mockResolvedValue({ data: { id: 'r' } })
  vi.mocked(apiClient.get).mockResolvedValue({ data: { status: 'pending' } })
  const controller = new AbortController()
  const job = requestDeviceJob('n', 'device-scan', controller.signal)
  const rejected = expect(job).rejects.toBeDefined()
  await vi.advanceTimersByTimeAsync(0)
  controller.abort()
  await rejected
  await vi.advanceTimersByTimeAsync(5000)
  expect(apiClient.get).toHaveBeenCalledTimes(1)
})

it('bounds pending jobs to two minutes', async () => {
  vi.mocked(apiClient.post).mockResolvedValue({ data: { id: 'r' } })
  vi.mocked(apiClient.get).mockResolvedValue({ data: { status: 'pending' } })
  const failed = expect(requestDeviceJob('n', 'device-list', new AbortController().signal)).rejects.toThrow(/expired/i)
  await vi.advanceTimersByTimeAsync(120000)
  await failed
})

it('imports with the selected node and allows the server pairing wait', async () => {
  vi.mocked(apiClient.post).mockResolvedValue({ data: { success: true } })
  const signal = new AbortController().signal
  await importDevices('h', 'n', [], signal)
  expect(apiClient.post).toHaveBeenLastCalledWith('/api/cc/api/v0/households/h/devices/import', { node_id: 'n', devices: [] }, expect.objectContaining({ signal }))
  await controlDevice('h', 'd', 'pair_finish', { session_id: 's', pin: '0123' }, signal)
  expect(apiClient.post).toHaveBeenLastCalledWith('/api/cc/api/v0/households/h/devices/d/control', { action: 'pair_finish', data: { session_id: 's', pin: '0123' } }, expect.objectContaining({ timeout: 30000, signal }))
})

it('waits through a speaker that drops off while it changes networks, until it joined', async () => {
  vi.mocked(apiClient.get).mockRejectedValueOnce({ response: { status: 502 } })
    .mockResolvedValueOnce({ data: { state: 'CONNECTING' } })
    .mockResolvedValueOnce({ data: { state: 'PROVISIONED' } })
  const wait = waitForSpeaker('h1', { address: '192.168.1.50', port: 8080 }, 'n1', 'MapleHome', new AbortController().signal)
  await vi.advanceTimersByTimeAsync(6000)
  await expect(wait).resolves.toBe('n1')
  expect(apiClient.get).toHaveBeenLastCalledWith('/api/cc/api/v0/households/h1/lan-devices/speaker/status',
    expect.objectContaining({ params: { address: '192.168.1.50', port: 8080, node_id: 'n1' } }))
})

it('says in words why a speaker could not join, and gives up when it stays quiet', async () => {
  vi.mocked(apiClient.get).mockResolvedValueOnce({ data: { state: 'ERROR', error_code: 'wifi_connect_failed' } })
  const at = { address: 'a', port: 1 }
  const failed = waitForSpeaker('h1', at, 'n1', 'MapleHome', new AbortController().signal)
  const failedSeen = expect(failed).rejects.toThrow("The speaker couldn't join MapleHome. Check the password, then try again.")
  await vi.advanceTimersByTimeAsync(2000)
  await failedSeen

  vi.mocked(apiClient.get).mockRejectedValue(new Error('unreachable'))
  const quiet = waitForSpeaker('h1', at, 'n1', 'MapleHome', new AbortController().signal)
  const quietSeen = expect(quiet).rejects.toThrow('The speaker went quiet')
  await vi.advanceTimersByTimeAsync(3 * 60 * 1000 + 2000)
  await quietSeen
})

it('switches the household to Home Assistant through PUT smart-home/config', async () => {
  vi.mocked(apiClient.put).mockResolvedValue({ data: { device_manager: 'home_assistant' } })
  expect(await updateDeviceConfig('h 1', { device_manager: 'home_assistant' })).toEqual({ device_manager: 'home_assistant' })
  expect(apiClient.put).toHaveBeenCalledWith('/api/cc/api/v0/households/h%201/smart-home/config', { device_manager: 'home_assistant' }, expect.anything())
})
