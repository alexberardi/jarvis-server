import { beforeEach, expect, it, vi } from 'vitest'
import { fireEvent, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import CameraLivePage from './CameraLivePage'

const api = vi.hoisted(() => ({ listCameras: vi.fn() }))
const live = vi.hoisted(() => ({ openLiveView: vi.fn() }))
vi.mock('@/api/cameras', () => api)
vi.mock('@/lib/liveView', () => live)
vi.mock('@/hooks/useAuth', () => ({ useAuth: () => ({ activeHouseholdId: 'h1', households: [{ id: 'h1', role: 'member' }] }) }))
// The card has its own tests; here only who may change it.
vi.mock('@/components/faces/CameraWatchCard', () => ({ default: ({ canEdit }: { canEdit: boolean }) => <p>watch card{canEdit ? ', editable' : ''}</p> }))

const porch = { device_id: 'c1', name: 'Porch', room_name: 'Front', is_streaming: false }
beforeEach(() => { vi.clearAllMocks(); api.listCameras.mockResolvedValue([porch]) })

function view(path = '/devices/c1/live') {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={qc}><MemoryRouter initialEntries={[path]}>
    <Routes><Route path="/devices/:id/live" element={<CameraLivePage />} /></Routes>
  </MemoryRouter></QueryClientProvider>)
}

it('connects, goes live when the video plays and ends the session on leave', async () => {
  const close = vi.fn()
  live.openLiveView.mockResolvedValue({ pc: {}, close })
  const { unmount } = view()
  expect(await screen.findByRole('heading', { name: 'Porch' })).toBeVisible()
  expect(screen.getByText('watch card')).toBeVisible() // a member sees it, read-only
  expect(screen.getByRole('status')).toHaveTextContent('Connecting to the camera')
  expect(live.openLiveView).toHaveBeenCalledWith('h1', 'c1', expect.any(Function), expect.any(AbortSignal))
  fireEvent.playing(screen.getByLabelText('Porch live video'))
  expect(await screen.findByText('Live')).toBeVisible()
  expect(screen.queryByRole('status')).toBeNull()
  unmount()
  expect(close).toHaveBeenCalledTimes(1)
  expect(live.openLiveView.mock.calls[0][3].aborted).toBe(true)
})

it('shows why the view failed and tries again', async () => {
  live.openLiveView.mockRejectedValueOnce(new Error('Camera not reachable')).mockResolvedValue({ pc: {}, close: vi.fn() })
  view()
  expect(await screen.findByText('Camera not reachable')).toBeVisible()
  fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
  expect(await screen.findByText(/Connecting to the camera/)).toBeVisible()
  expect(live.openLiveView).toHaveBeenCalledTimes(2)
})

it('says so when the camera is not in the household', async () => {
  view('/devices/gone/live')
  expect(await screen.findByText('Camera not found')).toBeVisible()
  expect(live.openLiveView).not.toHaveBeenCalled()
})

async function goLive(session: object) {
  live.openLiveView.mockResolvedValue({ pc: {}, close: vi.fn(), ...session })
  view()
  const video = await screen.findByLabelText<HTMLVideoElement>('Porch live video')
  await vi.waitFor(() => expect(live.openLiveView).toHaveBeenCalled())
  await Promise.resolve()
  fireEvent.playing(video)
  await screen.findByText('Live')
  return video
}

function micAllowed() {
  const track = { stop: vi.fn() }
  const getUserMedia = vi.fn().mockResolvedValue({ getAudioTracks: () => [track] })
  vi.stubGlobal('navigator', { ...navigator, mediaDevices: { getUserMedia } })
  return { track, getUserMedia }
}
Element.prototype.setPointerCapture ??= () => {}

it('turns the camera sound on and off', async () => {
  const video = await goLive({ audio: 'listen', talk: vi.fn() })
  const sound = await screen.findByRole('button', { name: 'Sound' })
  expect(sound).toHaveAttribute('aria-pressed', 'false')
  expect(video.muted).toBe(true)
  fireEvent.click(sound)
  expect(sound).toHaveAttribute('aria-pressed', 'true')
  expect(video.muted).toBe(false)
  expect(screen.getByText(/Listen only/)).toBeVisible()
  expect(screen.queryByRole('button', { name: /talk/i })).toBeNull()
})

it('sends the microphone only while the talk button is held', async () => {
  const { track, getUserMedia } = micAllowed()
  const talk = vi.fn().mockResolvedValue(undefined)
  await goLive({ audio: 'talk', talk })
  const button = await screen.findByRole('button', { name: 'Hold to talk' })
  fireEvent.pointerDown(button, { button: 0, pointerId: 1 })
  expect(await screen.findByRole('button', { name: 'Talking' })).toHaveAttribute('aria-pressed', 'true')
  expect(talk).toHaveBeenLastCalledWith(track)
  fireEvent.pointerUp(button, { pointerId: 1 })
  expect(talk).toHaveBeenLastCalledWith(null)
  expect(screen.getByRole('button', { name: 'Hold to talk' })).toHaveAttribute('aria-pressed', 'false')

  // The keyboard holds it too, and the microphone is asked for once.
  fireEvent.keyDown(button, { key: ' ' })
  await screen.findByRole('button', { name: 'Talking' })
  fireEvent.keyUp(button, { key: ' ' })
  expect(talk).toHaveBeenLastCalledWith(null)
  expect(getUserMedia).toHaveBeenCalledTimes(1)
  vi.unstubAllGlobals()
})

it('says how to allow the microphone when the browser refuses it', async () => {
  vi.stubGlobal('navigator', { ...navigator, mediaDevices: { getUserMedia: vi.fn().mockRejectedValue(new DOMException('denied', 'NotAllowedError')) } })
  const talk = vi.fn()
  await goLive({ audio: 'talk', talk })
  fireEvent.pointerDown(await screen.findByRole('button', { name: 'Hold to talk' }), { button: 0, pointerId: 1 })
  expect(await screen.findByRole('alert')).toHaveTextContent("isn't allowed to use your microphone")
  expect(talk).not.toHaveBeenCalled()
  vi.unstubAllGlobals()
})

it('shows no sound controls for a camera without sound', async () => {
  await goLive({ audio: 'none', talk: vi.fn() })
  expect(screen.queryByRole('button', { name: 'Sound' })).toBeNull()
})

it('opens the area editor from the live view', async () => {
  live.openLiveView.mockReturnValue(new Promise(() => {}))
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(<QueryClientProvider client={qc}><MemoryRouter initialEntries={['/devices/c1/live']}>
    <Routes>
      <Route path="/devices/:id/live" element={<CameraLivePage />} />
      <Route path="/devices/:id/areas" element={<p>Area editor</p>} />
    </Routes>
  </MemoryRouter></QueryClientProvider>)
  fireEvent.click(await screen.findByRole('link', { name: 'Areas' }))
  expect(await screen.findByText('Area editor')).toBeVisible()
})
