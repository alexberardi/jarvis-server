import { beforeEach, expect, it, vi } from 'vitest'
import { fireEvent, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import CameraLivePage from './CameraLivePage'

const api = vi.hoisted(() => ({ listCameras: vi.fn() }))
const live = vi.hoisted(() => ({ openLiveView: vi.fn() }))
vi.mock('@/api/cameras', () => api)
vi.mock('@/lib/liveView', () => live)
vi.mock('@/hooks/useAuth', () => ({ useAuth: () => ({ activeHouseholdId: 'h1' }) }))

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
