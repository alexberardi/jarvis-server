import { useEffect, useRef } from 'react'
import { accountSignIn } from '@/api/accounts'
import { toast } from '@/components/ui'
import { errorMessage } from '@/lib/errors'

/**
 * useAccountSignIn starts a provider sign-in (N1) the way Use Jarvis in other apps does: the
 * window opens in the click (one opened after an await is blocked), goes to the provider once
 * jarvisd answers, and `onDone` runs when it closes or the start fails. The sign-in comes back to
 * Accounts in that window, where the member links it. `before` runs once the window is open.
 */
export function useAccountSignIn(hh: string, onDone: () => void) {
  const watch = useRef<number | undefined>(undefined)
  useEffect(() => () => window.clearInterval(watch.current), [])

  return async function signIn(provider: string, pkg?: 'email', before?: () => Promise<void>) {
    const win = window.open('', '_blank')
    if (!win) {
      toast.error('Your browser blocked the sign-in window. Allow pop-ups for Jarvis and try again.')
      return
    }
    win.opener = null
    try {
      if (before) {
        if (win.document?.body) win.document.body.textContent = 'Getting ready to sign in…'
        await before()
      }
      win.location.href = await accountSignIn(hh, provider, pkg)
    } catch (err) {
      win.close()
      // 409 account_provider_not_set_up: its client ID went away; the list then says so.
      toast.error(errorMessage(err, 'Could not start the sign-in'))
      onDone()
      return
    }
    window.clearInterval(watch.current)
    watch.current = window.setInterval(() => {
      if (win.closed) {
        window.clearInterval(watch.current)
        onDone()
      }
    }, 1000)
  }
}
