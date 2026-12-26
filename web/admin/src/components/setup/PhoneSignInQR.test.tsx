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
  it('mints once across re-renders and a second QR, and again once no QR is shown', async () => {
    const qc = new QueryClient()
    const ui = (n: number) => (
      <QueryClientProvider client={qc}>
        {Array.from({ length: n }, (_, i) => (
          <PhoneSignInQR key={i} />
        ))}
      </QueryClientProvider>
    )
    const view = render(ui(1))
    await screen.findByAltText('Sign-in code for the Jarvis app')
    view.rerender(ui(1))
    view.rerender(ui(2))
    expect(await screen.findAllByAltText('Sign-in code for the Jarvis app')).toHaveLength(2)
    expect(createSigninCode).toHaveBeenCalledTimes(1)

    // A phone may have used the code; the next QR opened (dashboard, Connect) must not reuse it.
    view.unmount()
    await new Promise((r) => setTimeout(r, 10))
    render(ui(1))
    await screen.findByAltText('Sign-in code for the Jarvis app')
    expect(createSigninCode).toHaveBeenCalledTimes(2)
  })
})
