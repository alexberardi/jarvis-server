import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { updateSetting } from '@/api/settings'
import HouseholdSettings from '@/components/account/HouseholdSettings'
import ScreenAdvanced from '@/components/settings/ScreenAdvanced'
import { relayChange } from '@/components/wizard/privacy'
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
      {state.user?.is_superuser && <PushCard />}
      <ScreenAdvanced screens={['privacy']} />
    </div>
  )
}

/** Push through the relay (install-wide, so superusers only): the wizard's switch (relayChange). */
function PushCard() {
  const qc = useQueryClient()
  const { data } = useAllSettings()
  const [saving, setSaving] = useState(false)
  const raw = data?.services.find((s) => s.service_name === 'notifications')?.settings.find((s) => s.key === 'relay.url')?.value
  if (raw === undefined) return null
  const relay = typeof raw === 'string' ? raw : ''

  async function flip(on: boolean) {
    const c = relayChange(relay, on)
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
        id="privacy-push"
        label="Notifications on phones"
        description="Each notification's title and text pass through a push service to Apple or Google, so phones get them. Off, notifications wait in the app's inbox."
        checked={relay !== ''}
        disabled={saving}
        onCheckedChange={(on) => void flip(on)}
      />
    </Card>
  )
}
