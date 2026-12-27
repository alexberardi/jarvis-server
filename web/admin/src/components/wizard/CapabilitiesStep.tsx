import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import { updateSetting } from '@/api/settings'
import { Button, Switch } from '@/components/ui'
import { useAllSettings } from '@/hooks/useSettings'
import { errorMessage } from '@/lib/errors'
import type { ServiceSettingsResult } from '@/types/settings'
import { PRIVACY_TOGGLES, SIGNIN_RELAY, firstRunPrivacy, privacyChanges, privacyId, readPrivacy, relayChange, settingRow, type PrivacyValues } from './privacy'
import { StepActions, StepHeader, StepLoading } from './StepFrame'

const RELAY_ID = 'signin-relay'

/**
 * CapabilitiesStep is first run's What Jarvis can do (S4): each privacy toggle and the Google and
 * Microsoft sign-in relay as a plain switch, started at firstRunPrivacy (a stored value is kept).
 * Next writes only what differs from the install's current values; Privacy keeps the switches.
 */
export default function CapabilitiesStep({ onNext, onBack }: { onNext: () => void; onBack: () => void }) {
  const settings = useAllSettings()
  if (!settings.data && !settings.isError) return <StepLoading>Looking up what Jarvis can do</StepLoading>
  return <Capabilities services={settings.data?.services} onNext={onNext} onBack={onBack} />
}

function Capabilities({ services, onNext, onBack }: { services: ServiceSettingsResult[] | undefined; onNext: () => void; onBack: () => void }) {
  const qc = useQueryClient()
  const relayRow = settingRow(services, SIGNIN_RELAY)
  const relayNow = typeof relayRow?.value === 'string' ? relayRow.value : ''
  const [chosen, setChosen] = useState<PrivacyValues>(() => firstRunPrivacy(services))
  // Sign-in through the relay starts on unless one was stored (on, or turned off).
  const [relayOn, setRelayOn] = useState(relayRow?.from_db ? relayNow !== '' : true)
  const [saving, setSaving] = useState(false)

  async function save() {
    setSaving(true)
    try {
      for (const c of privacyChanges(readPrivacy(services), chosen)) await updateSetting(c.service, c.key, c.value)
      const r = relayRow ? relayChange(relayNow, relayOn, SIGNIN_RELAY) : null
      if (r) await updateSetting(r.service, r.key, r.value)
      await qc.invalidateQueries({ queryKey: ['settings'] })
      onNext()
    } catch (err) {
      toast.error(errorMessage(err, "Couldn't save your choices"))
    } finally {
      setSaving(false)
    }
  }

  const row = (t: (typeof PRIVACY_TOGGLES)[number]) =>
    privacyId(t) in chosen && (
      <Switch
        key={privacyId(t)}
        id={privacyId(t)}
        label={t.title}
        description={t.plain}
        checked={chosen[privacyId(t)]}
        disabled={saving}
        onCheckedChange={(on) => setChosen((c) => ({ ...c, [privacyId(t)]: on }))}
      />
    )

  return (
    <form
      className="space-y-5"
      onSubmit={(e) => {
        e.preventDefault()
        void save()
      }}
    >
      <StepHeader title="What Jarvis can do">
        Pick what you'd like Jarvis to do. You can change any of these later on the Privacy page.
      </StepHeader>
      <section aria-labelledby="can-online" className="space-y-3">
        <h3 id="can-online" className="text-body font-semibold text-text">
          Uses the internet
        </h3>
        {PRIVACY_TOGGLES.filter((t) => t.offBox).map(row)}
        {relayRow && (
          <Switch
            id={RELAY_ID}
            label="Sign in with Google and Microsoft"
            description="Lets you connect a Google or Microsoft account, for your calendar or email, through Jarvis's sign-in helper."
            checked={relayOn}
            disabled={saving}
            onCheckedChange={setRelayOn}
          />
        )}
      </section>
      <section aria-labelledby="can-local" className="space-y-3">
        <h3 id="can-local" className="text-body font-semibold text-text">
          Stays on this computer
        </h3>
        {PRIVACY_TOGGLES.filter((t) => !t.offBox).map(row)}
      </section>
      <StepActions back={<Button onClick={onBack}>Back</Button>}>
        <Button type="submit" variant="primary" loading={saving}>
          Next
        </Button>
      </StepActions>
    </form>
  )
}
