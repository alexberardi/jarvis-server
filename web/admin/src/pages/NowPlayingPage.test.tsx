import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import NowPlayingPage from './NowPlayingPage'

const api = vi.hoisted(() => ({ getPlayback: vi.fn(), controlPlayback: vi.fn(), fetchCover: vi.fn() }))
vi.mock('@/api/playback', () => api)
vi.mock('@/hooks/useAuth', () => ({ useAuth: () => ({ activeHouseholdId: 'h1' }) }))

const playing = {
  node_id: 'n1',
  node_name: 'Office',
  source: 'spotify',
  name: 'Spotify',
  updated_at: new Date().toISOString(),
  state: {
    state: 'playing',
    media_title: 'Holocene',
    media_artist: 'Bon Iver',
    media_album: 'Bon Iver',
    context: 'Focus mix',
    actions: ['pause', 'play', 'next', 'previous', 'shuffle', 'like'],
    shuffle: true,
    liked: false,
  },
}

function renderPage() {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <NowPlayingPage />
    </QueryClientProvider>,
  )
}

describe('now playing', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    api.getPlayback.mockResolvedValue([playing])
  })

  it('shows the track with its source’s controls, and a control’s read-back replaces the card', async () => {
    api.controlPlayback.mockResolvedValue({ ...playing, state: { ...playing.state, state: 'paused' } })
    renderPage()
    const card = await screen.findByRole('region', { name: 'Office: Holocene' })
    expect(within(card).getByText('Office · Focus mix')).toBeInTheDocument()
    expect(within(card).getByRole('button', { name: 'Shuffle' })).toHaveAttribute('aria-pressed', 'true')
    expect(within(card).queryByRole('button', { name: /Repeat/ })).toBeNull()
    // No cover, no request for one.
    expect(api.fetchCover).not.toHaveBeenCalled()
    fireEvent.click(within(card).getByRole('button', { name: 'Pause' }))
    await vi.waitFor(() => expect(api.controlPlayback).toHaveBeenCalledWith({ node_id: 'n1', action: 'pause' }))
    expect(await within(card).findByRole('button', { name: 'Play' })).toBeInTheDocument()
    expect(within(card).getByText('Paused')).toBeInTheDocument()
  })

  it('a stopped node’s card goes away', async () => {
    api.controlPlayback.mockResolvedValue(null)
    renderPage()
    const card = await screen.findByRole('region', { name: 'Office: Holocene' })
    fireEvent.click(within(card).getByRole('button', { name: 'Next track' }))
    expect(await screen.findByText('Nothing is playing')).toBeInTheDocument()
  })

  it('says so when a control fails', async () => {
    api.controlPlayback.mockRejectedValue(Object.assign(new Error('Node is offline'), {}))
    renderPage()
    const card = await screen.findByRole('region', { name: 'Office: Holocene' })
    fireEvent.click(within(card).getByRole('button', { name: 'Like this track' }))
    expect(await screen.findByText('That didn’t work')).toBeInTheDocument()
  })

  it('a ringing alarm offers Snooze and Stop, and Stop ends it (ALARMS.md D14)', async () => {
    const alarm = {
      ...playing,
      node_name: 'Kitchen',
      source: 'alarm',
      name: 'Alarm',
      state: { state: 'playing', media_title: 'School run', media_artist: '6:50 AM', media_album: '', context: '', actions: ['stop', 'snooze'] },
    }
    api.getPlayback.mockResolvedValue([alarm])
    api.controlPlayback.mockResolvedValue(null)
    renderPage()
    const card = await screen.findByRole('region', { name: 'Kitchen: School run' })
    expect(within(card).getByText('Kitchen · Alarm')).toBeInTheDocument()
    expect(within(card).getByText('6:50 AM')).toBeInTheDocument()
    expect(within(card).getByRole('button', { name: 'Snooze' })).toBeInTheDocument()
    expect(within(card).queryByRole('button', { name: /Pause|Play/ })).toBeNull()
    fireEvent.click(within(card).getByRole('button', { name: 'Stop' }))
    await vi.waitFor(() => expect(api.controlPlayback).toHaveBeenCalledWith({ node_id: 'n1', action: 'stop' }))
    expect(await screen.findByText('Nothing is playing')).toBeInTheDocument()
  })
})
