import { useQueryClient } from '@tanstack/react-query'
import { Button } from '@/components/ui'
import { useAccountSignIn } from '@/hooks/useAccountSignIn'
import { useAuth } from '@/hooks/useAuth'

/**
 * ConnectGmailButton is Connect Gmail for the Email add-on (item 232): the shared Google sign-in
 * again, asking the Gmail permissions Email uses. jarvisd keeps the tokens for the member's nodes.
 */
export default function ConnectGmailButton({ size }: { size?: 'sm' }) {
  const { activeHouseholdId: hh } = useAuth()
  const qc = useQueryClient()
  const signIn = useAccountSignIn(hh, () => void qc.invalidateQueries({ queryKey: ['accounts', hh], exact: true }))
  return (
    <Button size={size} variant="primary" onClick={() => void signIn('google', 'email')}>
      Connect Gmail
    </Button>
  )
}
