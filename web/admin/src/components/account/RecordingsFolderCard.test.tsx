import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import RecordingsFolderCard from './RecordingsFolderCard'
import { childPath } from '@/lib/serverPath'

const cams = vi.hoisted(() => ({ getRecordingsFolder: vi.fn(), browseServerFolders: vi.fn() }))
const settings = vi.hoisted(() => ({ updateSetting: vi.fn() }))
vi.mock('@/api/cameras', async (orig) => ({ ...(await orig<typeof import('@/api/cameras')>()), ...cams }))
vi.mock('@/api/settings', async (orig) => ({ ...(await orig<typeof import('@/api/settings')>()), ...settings }))

const GB = 1024 ** 3
const tree: Record<string, { parent: string; dirs: string[]; writable: boolean }> = {
  '/var/lib/jarvisd': { parent: '/var/lib', dirs: [], writable: true },
  '/var/lib': { parent: '/var', dirs: ['jarvisd'], writable: false },
  '/var': { parent: '/', dirs: ['lib'], writable: false },
  '/': { parent: '', dirs: ['mnt', 'var'], writable: false },
  '/mnt': { parent: '/', dirs: ['nas'], writable: false },
  '/mnt/nas': { parent: '/mnt', dirs: [], writable: true },
}

function renderCard() {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <RecordingsFolderCard hh="h1" />
    </QueryClientProvider>,
  )
}

describe('recordings folder card', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    cams.getRecordingsFolder.mockResolvedValue({ path: '/var/lib/jarvisd/recordings', default: '/var/lib/jarvisd/recordings', free_bytes: 50 * GB })
    cams.browseServerFolders.mockImplementation(async (_hh: string, p?: string) => {
      const path = p ?? '/var/lib/jarvisd'
      return { path, free_bytes: 20 * GB, ...tree[path] }
    })
    settings.updateSetting.mockResolvedValue({ success: true })
  })

  it('shows the folder, its free space, and that moving it moves no clips', async () => {
    renderCard()
    expect(await screen.findByText('/var/lib/jarvisd/recordings')).toBeInTheDocument()
    expect(screen.getByText(/50(\.0)? GB free/)).toBeInTheDocument()
    expect(screen.getByText(/doesn’t move clips already saved/)).toBeInTheDocument()
    expect(screen.getByText(/saves clips only/)).toBeInTheDocument()
  })

  it('browses folders and chooses only one jarvisd can write in', async () => {
    renderCard()
    await screen.findByText('/var/lib/jarvisd/recordings')
    fireEvent.click(screen.getByRole('button', { name: 'Change…' }))
    const choose = await screen.findByRole('button', { name: 'Choose this folder' })
    await waitFor(() => expect(choose).toBeEnabled()) // starts at the current folder's nearest one

    fireEvent.click(screen.getByRole('button', { name: 'Up one folder' }))
    expect(await screen.findByText(/can’t save files in this folder/)).toBeInTheDocument()
    expect(choose).toBeDisabled()

    fireEvent.click(screen.getByRole('button', { name: 'Up one folder' }))
    await screen.findByRole('button', { name: /lib/ })
    fireEvent.click(screen.getByRole('button', { name: 'Up one folder' }))
    fireEvent.click(await screen.findByRole('button', { name: /mnt/ }))
    fireEvent.click(await screen.findByRole('button', { name: /nas/ }))
    expect(await screen.findByText('/mnt/nas')).toBeInTheDocument()
    await waitFor(() => expect(choose).toBeEnabled())
    fireEvent.click(choose)
    await waitFor(() => expect(settings.updateSetting).toHaveBeenCalledWith('cc', 'cameras.recordings_dir', '/mnt/nas', 'h1'))
  })

  it('shows why the server refused a folder', async () => {
    settings.updateSetting.mockRejectedValue({ isAxiosError: true, response: { status: 422, data: { detail: 'Invalid value for cameras.recordings_dir: jarvisd can’t write in that folder' } } })
    renderCard()
    await screen.findByText('/var/lib/jarvisd/recordings')
    fireEvent.click(screen.getByRole('button', { name: 'Change…' }))
    const choose = await screen.findByRole('button', { name: 'Choose this folder' })
    await waitFor(() => expect(choose).toBeEnabled())
    fireEvent.click(choose)
    expect(await screen.findByRole('alert')).toBeInTheDocument()
  })

  it('joins server paths', () => {
    expect(childPath('/', 'mnt')).toBe('/mnt')
    expect(childPath('/mnt', 'nas')).toBe('/mnt/nas')
    expect(childPath('C:\\', 'clips')).toBe('C:\\clips')
    expect(childPath('C:\\data', 'clips')).toBe('C:\\data\\clips')
  })
})
