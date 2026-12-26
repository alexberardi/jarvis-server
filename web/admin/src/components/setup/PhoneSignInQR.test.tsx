import { describe, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createSigninCode } from '@/api/auth'
import PhoneSignInQR from './PhoneSignInQR'

vi.mock('@/api/auth', async (orig) => ({
  ...(await orig<typeof import('@/api/auth')>()),
  createSigninCode: vi.fn().mockImplementation(async () => ({
    code: 'c',
    expires_at: new Date(Date.now() + 300_000).toISOString(),
    url: 'jarvis://signin?server=http://10.0.0.107:7700&code=c',
    qr_svg: '<svg xmlns="http://www.w3.org/2000/svg"></svg>',
  })),
}))

// #192: each mint replaces the caller's unused codes, so minting again while a code is on
// screen kills the one the phone scanned. One Say hi view mints once.
describe('PhoneSignInQR', () => {
  it('mints once across re-renders, remounts and a second QR', async () => {
    const qc = new QueryClient()
    const ui = (n: number) => (
      <QueryClientProvider client={qc}>
        {Array.from({ length: n }, (_, i) => (
          <PhoneSignInQR key={i} />
        ))}
      </QueryClientProvider>
    )
    const first = render(ui(1))
    await screen.findByAltText('Sign-in code for the Jarvis app')
    first.rerender(ui(1))
    first.unmount()
    render(ui(2))
    expect(await screen.findAllByAltText('Sign-in code for the Jarvis app')).toHaveLength(2)
    expect(createSigninCode).toHaveBeenCalledTimes(1)
  })
})
