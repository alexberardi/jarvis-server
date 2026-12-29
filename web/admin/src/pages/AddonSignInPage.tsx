import { useEffect, useRef, useState } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router-dom'
import { addonPath, saveAddonValues } from '@/api/addonSetup'
import { getNodeLiveness } from '@/api/nodes'
import { Card, ErrorState, PageHeader, Spinner } from '@/components/ui'
import { useAuth } from '@/hooks/useAuth'
import { finishOwnSignIn, peekOwnSignIn } from '@/lib/addonOAuth'
import { errorMessage } from '@/lib/errors'

/** What the add-on's page gets after a sign-in: the sealed write to check. */
export interface AddonSignedIn {
  signedIn: { requestId: string; name: string }
}

/**
 * AddonSignInPage is where an add-on's own provider sends the browser back (A15): it seals the code
 * and its PKCE verifier to the add-on's computer, which exchanges them, and returns to the page, which
 * checks that the add-on works.
 */
export default function AddonSignInPage() {
  const [params] = useSearchParams()
  const navigate = useNavigate()
  const { state } = useAuth()
  const user = state.user
  const [error, setError] = useState('')
  const started = useRef(false)
  const [from] = useState(() => peekOwnSignIn(params.get('state') ?? ''))

  useEffect(() => {
    if (!user || started.current) return
    started.current = true // the code works once
    void (async () => {
      try {
        const done = finishOwnSignIn(params)
        const node = (await getNodeLiveness()).find((n) => n.node_id === done.nodeId)
        if (!node?.public_key) throw new Error('That computer can’t take a sign-in from here yet. Update Jarvis on it, then try again.')
        const requestId = await saveAddonValues({ nodeId: node.node_id, publicKey: node.public_key }, done.pkg, user.id, done.values, Date.now(), done.provider)
        navigate(addonPath(done.nodeId, done.pkg), { replace: true, state: { signedIn: { requestId, name: from?.friendly ?? done.provider } } satisfies AddonSignedIn })
      } catch (err) {
        setError(errorMessage(err, 'The sign-in didn’t finish. Try again.'))
      }
    })()
  }, [user, params, navigate, from])

  const back = from ? addonPath(from.nodeId, from.pkg) : '/addons'
  return (
    <div className="mx-auto max-w-3xl space-y-4">
      <PageHeader title={from ? `Sign in to ${from.friendly}` : 'Sign in'} />
      {error ? (
        <>
          <ErrorState title="That didn’t work" message={error} />
          <Link className="text-body text-text underline" to={back}>
            Back to the add-on
          </Link>
        </>
      ) : (
        <Card>
          <p role="status" className="flex items-center gap-3 text-body text-text">
            <Spinner />
            Finishing your sign-in and saving it on the computer
          </p>
        </Card>
      )}
    </div>
  )
}
