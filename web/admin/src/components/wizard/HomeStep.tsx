import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { toast } from 'sonner'
import { getHouseholdSettings, putHouseholdSetting, renameHousehold } from '@/api/household'
import { Button, Input, Select } from '@/components/ui'
import { useAuth } from '@/hooks/useAuth'
import { errorMessage } from '@/lib/errors'
import { ZONES, browserZone, townOf, zoneLabel, zoneNow } from '@/lib/zones'
import { StepActions, StepHeader, StepLoading } from './StepFrame'

const str = (v: unknown) => (typeof v === 'string' ? v : '')

/**
 * HomeStep is first run's Your home (S4): the home's name, its town and time zone, filled in from
 * what the browser knows and saved to the household's settings (the same ones Your home edits).
 */
export default function HomeStep({ onNext, onBack }: { onNext: () => void; onBack: () => void }) {
  const { activeHouseholdId: hh, households } = useAuth()
  const settings = useQuery({ queryKey: ['household-settings', hh], queryFn: () => getHouseholdSettings(hh), enabled: !!hh })
  if (!settings.data && !settings.isError) return <StepLoading>Looking up your home</StepLoading>
  return (
    <HomeForm
      hh={hh}
      savedName={households.find((h) => h.id === hh)?.name ?? ''}
      saved={settings.data ?? {}}
      onNext={onNext}
      onBack={onBack}
    />
  )
}

function HomeForm({
  hh,
  savedName,
  saved,
  onNext,
  onBack,
}: {
  hh: string
  savedName: string
  saved: Record<string, unknown>
  onNext: () => void
  onBack: () => void
}) {
  const { reloadHouseholds } = useAuth()
  const savedTown = str(saved['household.location'])
  const savedZone = str(saved['household.timezone'])
  // null until typed in: the households list may land after the form opens.
  const [typed, setName] = useState<string | null>(null)
  const name = typed ?? savedName
  const [zone, setZone] = useState(savedZone || browserZone())
  const [town, setTown] = useState(savedTown || townOf(zone))
  const [pickZone, setPickZone] = useState(false)
  const [saving, setSaving] = useState(false)
  const zones = zone && !ZONES.includes(zone) ? [zone, ...ZONES] : ZONES

  async function save() {
    setSaving(true)
    try {
      if (name.trim() && name.trim() !== savedName) {
        await renameHousehold(hh, name.trim())
        await reloadHouseholds()
      }
      if (town.trim() !== savedTown) await putHouseholdSetting(hh, 'household.location', town.trim())
      if (zone && zone !== savedZone) await putHouseholdSetting(hh, 'household.timezone', zone)
      onNext()
    } catch (err) {
      toast.error(errorMessage(err, "Couldn't save your home"))
    } finally {
      setSaving(false)
    }
  }

  return (
    <form
      className="space-y-5"
      onSubmit={(e) => {
        e.preventDefault()
        void save()
      }}
    >
      <StepHeader title="Your home">
        Jarvis uses this for the weather, reminders and the right time of day. We filled in what we could.
      </StepHeader>
      <div className="space-y-4">
        <Input label="What do you call your home?" value={name} onChange={(e) => setName(e.target.value)} placeholder="Our home" />
        <Input
          label="Town"
          hint="A town and state or a ZIP code is enough."
          autoComplete="address-level2"
          value={town}
          onChange={(e) => setTown(e.target.value)}
        />
        {pickZone || !zone ? (
          <Select
            label="Time zone"
            value={zone}
            onValueChange={setZone}
            options={zones.map((z) => ({ value: z, label: zoneLabel(z) }))}
          />
        ) : (
          <div>
            <p className="text-small font-medium text-text">Time zone</p>
            <p className="mt-1 flex flex-wrap items-baseline gap-x-3 text-body text-text">
              {zoneNow(zone)}
              <button type="button" onClick={() => setPickZone(true)} className="text-small text-primary underline underline-offset-2">
                Change
              </button>
            </p>
          </div>
        )}
      </div>
      <StepActions back={<Button onClick={onBack}>Back</Button>}>
        <Button type="submit" variant="primary" loading={saving}>
          Next
        </Button>
      </StepActions>
    </form>
  )
}
