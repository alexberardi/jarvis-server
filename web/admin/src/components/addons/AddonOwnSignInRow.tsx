import { Button } from '@/components/ui'
import { ownSignInRedirect, type OwnSignIn } from '@/lib/addonOAuth'

/** What an admin does in a provider's developer dashboard, for the providers whose steps are known. */
const DASHBOARD: Record<string, { url: string; where: string; steps: string }> = {
  spotify: {
    url: 'https://developer.spotify.com/dashboard',
    where: 'the Spotify developer dashboard',
    steps:
      'Create an app that uses the Web API, put its client ID in Spotify Client ID below, and add the redirect URI. Spotify takes only an https:// address or http://127.0.0.1. Until Spotify approves the app, add each person’s Spotify email under User Management, up to 25.',
  },
}

interface AddonOwnSignInRowProps {
  signIn: OwnSignIn
  nodeName: string
  superuser: boolean
  disabled: boolean
  onSignIn: () => void
}

/** AddonOwnSignInRow is the add-on's own sign-in (A15): this browser signs in, and the tokens stay on the computer. */
export default function AddonOwnSignInRow({ signIn: s, nodeName, superuser, disabled, onSignIn }: AddonOwnSignInRowProps) {
  const name = s.friendly_name || s.provider
  const dash = DASHBOARD[s.provider]
  let line: string
  if (!s.browser) line = `${name}’s sign-in only works from the Jarvis phone app. Open the app, find this add-on on ${nodeName} and sign in there.`
  else if (s.signed_in) line = `Signed in on ${nodeName}. Each computer with this add-on has its own sign-in.`
  else line = `${name} asks you to approve. Jarvis never sees your ${name} password, and only ${nodeName} keeps the sign-in.`

  return (
    <li className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 py-3 first:pt-0 last:pb-0">
      <div className="min-w-0 flex-1 basis-60">
        <p className="text-subheading text-text">{name}</p>
        <p className="text-small break-words text-text-muted">{line}</p>
        {superuser && s.browser && (
          <p className="mt-1 text-small break-words text-text-muted">
            {dash ? (
              <>
                In{' '}
                <a className="text-text underline" href={dash.url} target="_blank" rel="noreferrer">
                  {dash.where}
                </a>
                : {dash.steps}{' '}
              </>
            ) : (
              `In your ${name} app’s settings, add `
            )}
            Redirect URI: <code className="break-all text-text">{ownSignInRedirect(window.location.origin)}</code>
          </p>
        )}
      </div>
      {s.browser && (
        <Button size="sm" variant={s.signed_in ? 'secondary' : 'primary'} disabled={disabled} onClick={onSignIn}>
          {s.signed_in ? 'Sign in again' : `Connect ${name}`}
        </Button>
      )}
    </li>
  )
}
