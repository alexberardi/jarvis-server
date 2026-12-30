import { Button } from '@/components/ui'
import { DASHBOARD, ownSignInRedirect, type OwnSignIn } from '@/lib/addonOAuth'

/** ClientIdSteps are the dashboard steps for a client ID setting (an admin's), or nothing for another setting. */
/** redirect: the relay's bounce when the install has one, else this page's own sign-in address. */
export function ClientIdSteps({ fieldKey, redirect }: { fieldKey: string; redirect?: string }) {
  const dash = DASHBOARD[fieldKey]
  if (!dash) return null
  return (
    <p className="text-small break-words text-text-muted">
      In{' '}
      <a className="text-text underline" href={dash.url} target="_blank" rel="noreferrer">
        {dash.where}
      </a>
      : {dash.steps} Redirect URI: <code className="break-all text-text">{redirect || ownSignInRedirect(window.location.origin)}</code>
    </p>
  )
}

interface AddonOwnSignInRowProps {
  signIn: OwnSignIn
  nodeName: string
  /** A household admin or owner, or a superuser: they register the app with the provider. */
  admin: boolean
  disabled: boolean
  /** The relay's bounce the sign-in returns through, when the install has one. */
  redirect?: string
  onSignIn: () => void
}

/** AddonOwnSignInRow is the add-on's own sign-in (A15): this browser signs in, and the tokens stay on the computer. */
export default function AddonOwnSignInRow({ signIn: s, nodeName, admin, disabled, redirect, onSignIn }: AddonOwnSignInRowProps) {
  const name = s.friendly_name || s.provider
  const known = Object.values(DASHBOARD).some((d) => d.provider === s.provider) // its steps are beside its client ID
  let line: string
  if (!s.browser) line = `${name}’s sign-in only works from the Jarvis phone app. Open the app, find this add-on on ${nodeName} and sign in there.`
  else if (s.signed_in) line = `Signed in on ${nodeName}. Each computer with this add-on has its own sign-in.`
  else line = `${name} asks you to approve. Jarvis never sees your ${name} password, and only ${nodeName} keeps the sign-in.`

  return (
    <li className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 py-3 first:pt-0 last:pb-0">
      <div className="min-w-0 flex-1 basis-60">
        <p className="text-subheading text-text">{name}</p>
        <p className="text-small break-words text-text-muted">{line}</p>
        {admin && s.browser && !known && (
          <p className="mt-1 text-small break-words text-text-muted">
            In your {name} app’s settings, add Redirect URI: <code className="break-all text-text">{redirect || ownSignInRedirect(window.location.origin)}</code>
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
