import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { updateSetting } from '@/api/settings'
import HouseholdSettings from '@/components/account/HouseholdSettings'
import ScreenAdvanced from '@/components/settings/ScreenAdvanced'
import { PUSH_RELAY, SIGNIN_RELAY, relayChange } from '@/components/wizard/privacy'
import { Card, PageHeader, Switch, toast } from '@/components/ui'
import { useAuth } from '@/hooks/useAuth'
import { useAllSettings } from '@/hooks/useSettings'
import { errorMessage } from '@/lib/errors'

/**
 * PrivacyPage is the Privacy screen (docs/SIMPLE-SETUP.md): plain switches for what Jarvis
 * remembers and what it shares, then every `privacy` setting under Advanced.
 */
export default function PrivacyPage() {
  const { state } = useAuth()
  return (
    <div className="mx-auto max-w-3xl space-y-4">
      <PageHeader title="Privacy" description="What Jarvis remembers about your home, and what it sends outside it." />
      <HouseholdSettings id="privacy-remembers" title="What Jarvis remembers" keys={['memory.enabled', 'memory.extraction_enabled']} />
      <HouseholdSettings id="privacy-shares" title="What Jarvis shares" keys={['web_search.enabled', 'pantry.enabled']} />
      {state.user?.is_superuser && (
        <>
          <RelayCard
            setting={PUSH_RELAY}
            id="privacy-push"
            label="Notifications on phones"
            description="Each notification's title and text pass through a push service to Apple or Google, so phones get them. Off, notifications wait in the app's inbox."
          />
          <RelayCard
            setting={SIGNIN_RELAY}
            id="privacy-signin"
            label="Sign in with Google and Microsoft"
            description="The sign-in goes through Jarvis Automation's relay, which swaps the code for the account's tokens. The relay keeps nothing."
          />
        </>
      )}
      <ScreenAdvanced screens={['privacy']} />
    </div>
  )
}

/** A switch for a relay address (install-wide, so superusers only): on uses the project's relay (relayChange). */
function RelayCard({ setting, id, label, description }: { setting: typeof PUSH_RELAY; id: string; label: string; description: string }) {
  const qc = useQueryClient()
  const { data } = useAllSettings()
  const [saving, setSaving] = useState(false)
  const raw = data?.services.find((s) => s.service_name === setting.service)?.settings.find((s) => s.key === setting.key)?.value
  if (raw === undefined) return null
  const relay = typeof raw === 'string' ? raw : ''

  async function flip(on: boolean) {
    const c = relayChange(relay, on, setting)
    if (!c) return
    setSaving(true)
    try {
      await updateSetting(c.service, c.key, c.value)
      await qc.invalidateQueries({ queryKey: ['settings'] })
      toast.success('Saved')
    } catch (err) {
      toast.error(errorMessage(err, 'Could not save the setting'))
    } finally {
      setSaving(false)
    }
  }

  return (
    <Card>
      <Switch
        id={id}
        label={label}
        description={description}
        checked={relay !== ''}
        disabled={saving}
        onCheckedChange={(on) => void flip(on)}
      />
    </Card>
  )
}
