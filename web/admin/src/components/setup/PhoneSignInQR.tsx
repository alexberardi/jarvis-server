import { useQuery } from '@tanstack/react-query'
import { createSigninCode, type SigninCode } from '@/api/auth'
import { Button, Skeleton } from '@/components/ui'

// A new code a little before the old one runs out, so the one on screen always works.
const EARLY_MS = 15_000
// The server's code life (signInCodeTTL).
const CODE_LIFE_MS = 5 * 60_000

/** nextRefresh is how long to keep a code on screen: until shortly before it expires, at least 5 s. */
function nextRefresh(code: SigninCode | undefined, now = Date.now()): number {
  if (!code) return 5_000
  return Math.max(5_000, Date.parse(code.expires_at) - now - EARLY_MS)
}

/**
 * PhoneSignInQR shows the QR that opens the Jarvis app on a phone, pointed at this server and
 * signed in as the caller (N2). The code is one use and short lived, so it is renewed on its own.
 */
export default function PhoneSignInQR() {
  const q = useQuery({
    queryKey: ['signin-code'],
    queryFn: createSigninCode,
    // One code per view (#192): every mint deletes the caller's unused codes, so a remount, a
    // second QR or a reconnect that minted again would kill the code a phone just scanned. The
    // code stays fresh until its renewal is due, and cached for its life across remounts.
    staleTime: (query) => nextRefresh(query.state.data as SigninCode | undefined),
    gcTime: CODE_LIFE_MS,
    retry: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    refetchInterval: (query) => nextRefresh(query.state.data),
  })

  if (q.isError) {
    return (
      <div className="flex size-40 shrink-0 flex-col items-center justify-center gap-2 rounded-control bg-surface-alt p-3 text-center">
        <p className="text-small text-text-muted">The code didn't load.</p>
        <Button size="sm" onClick={() => void q.refetch()}>
          Try again
        </Button>
      </div>
    )
  }
  if (!q.data) return <Skeleton className="size-40 shrink-0 rounded-control" />
  return (
    // White behind the code in both themes: phone cameras read dark on light.
    <img
      src={`data:image/svg+xml;utf8,${encodeURIComponent(q.data.qr_svg)}`}
      alt="Sign-in code for the Jarvis app"
      className="size-40 shrink-0 rounded-control bg-white p-2"
    />
  )
}
