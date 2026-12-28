import { useState } from 'react'
import { LogOut } from 'lucide-react'
import { useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import { isAxiosError } from 'axios'
import { joinHousehold, leaveHousehold, renameHousehold, ROLE_LABEL } from '@/api/household'
import HouseholdSettings, { AutonomyInstructions } from '@/components/account/HouseholdSettings'
import { HouseRulesAdvanced } from '@/components/account/HouseRules'
import ScreenAdvanced from '@/components/settings/ScreenAdvanced'
import { updateSetting } from '@/api/settings'
import SignalAutomations from '@/components/account/SignalAutomations'
import CheckinCard from '@/components/account/CheckinCard'
import CameraTurnCard from '@/components/account/CameraTurnCard'
import RecordingsFolderCard from '@/components/account/RecordingsFolderCard'
import FacialRecognitionCard from '@/components/faces/FacialRecognitionCard'
import { PlaceCard, VoiceCard } from '@/components/account/HouseholdVoiceAndPlace'
import { Button, Card, CardHeader, Dialog, Input, PageHeader, Switch } from '@/components/ui'
import { useAllSettings } from '@/hooks/useSettings'
import { useScrollToHash } from '@/hooks/useScrollToHash'
import { useAuth } from '@/hooks/useAuth'
import { errorMessage } from '@/lib/errors'

/** The household switches on house rules; memory, web search and the Pantry are on Privacy. */
const HOUSE_RULES = ['goals.enabled', 'proposals.enabled', 'errands.autonomous_enabled', 'errands.standing_tasks', 'watches.enabled', 'browser.enabled']

/** The detail auth sends with a refusal ("You are the last admin"), else the fallback. */
const refusal = (err: unknown, fallback: string) => {
  const d = isAxiosError(err) ? (err.response?.data as { detail?: unknown } | undefined)?.detail : undefined
  return typeof d === 'string' && d.trim() ? d : errorMessage(err, fallback)
}

/**
 * HouseholdPage is the Your home screen (docs/SIMPLE-SETUP.md) and mobile's Household settings:
 * its name (its people and invites are on People), how Jarvis talks, where the household is,
 * the house rules, the household's notification limits, joining another household and leaving
 * this one, each technical part under its own Advanced. Location and presence
 * detection stay on the phone (they come from its GPS). Auth and cc enforce who may do what;
 * the page only hides controls the caller's role can't use.
 */
export default function HouseholdPage() {
  const { activeHouseholdId: hh, households, state } = useAuth()
  const me = households.find((h) => h.id === hh)
  const role = me?.role ?? 'member'
  const isAdmin = role === 'admin' || role === 'owner'
  const superuser = Boolean(state.user?.is_superuser)
  useScrollToHash() // the Notifications row and settings search link a part (#notifications)

  return (
    <div className="mx-auto max-w-3xl space-y-4">
      <PageHeader
        title="Your home"
        description={`Its name, where it is, how Jarvis talks here and the rules it follows.${me ? ` You’re ${ROLE_LABEL[role]?.toLowerCase() ?? role} of ${me.name}.` : ''}`}
      />
      {isAdmin && me && <NameCard id={hh} name={me.name} />}
      <VoiceCard hh={hh} canEdit={isAdmin} />
      <PlaceCard hh={hh} canEdit={isAdmin} />
      <div id="house-rules" className="scroll-mt-4 space-y-4">
        <HouseholdSettings id="household-rules" title="House rules" description="Plain sentences Jarvis always follows, and what it may do here on its own." keys={HOUSE_RULES} rules />
        <ScreenAdvanced screens={['home.rules']}>
          <HouseRulesAdvanced hh={hh} />
          <AutonomyInstructions hh={hh} canEdit={isAdmin} />
        </ScreenAdvanced>
      </div>
      <div id="notifications" className="scroll-mt-4 space-y-4">
        <NotificationsCard hh={hh} superuser={superuser} />
        <ScreenAdvanced screens={['home.notifications']} />
      </div>
      <SignalAutomations hh={hh} />
      <CheckinCard hh={hh} />
      {isAdmin && <CameraTurnCard hh={hh} />}
      {superuser && <RecordingsFolderCard hh={hh} />}
      <FacialRecognitionCard hh={hh} isAdmin={isAdmin} />
      <ScreenAdvanced screens={['home']} />
      <JoinCard />
      {households.length > 1 && me && <LeaveCard id={hh} name={me.name} />}
    </div>
  )
}

/**
 * The household's notification limits (attention, docs/SIMPLE-SETUP.md). The switch is a
 * household value in the server settings, which only a superuser can write.
 */
function NotificationsCard({ hh, superuser }: { hh: string; superuser: boolean }) {
  const { data } = useAllSettings(superuser)
  const qc = useQueryClient()
  const [saving, setSaving] = useState(false)
  const row = data?.services.find((s) => s.service_name === 'cc')?.settings.find((s) => s.key === 'attention.enabled')
  const own = row?.household_values?.find((v) => v.household_id === hh)
  const on = (own ? own.value : row?.value) === true

  async function flip(value: boolean) {
    setSaving(true)
    try {
      await updateSetting('cc', 'attention.enabled', value, hh)
      await qc.invalidateQueries({ queryKey: ['settings'] })
      toast.success('Saved')
    } catch (err) {
      toast.error(errorMessage(err, 'Could not save the setting'))
    } finally {
      setSaving(false)
    }
  }

  return (
    <Card as="section" aria-labelledby="household-notifications">
      <CardHeader
        id="household-notifications"
        title="Notifications"
        description="How often Jarvis may get the household's attention. Each person picks their own alerts in the phone app."
      />
      {superuser ? (
        row && (
          <Switch
            id="hh-attention"
            label="Hold back less urgent alerts"
            description="Jarvis keeps to a daily limit, waits out the night and sums up what it held back each evening. Reminders, medication and safety alerts always come through."
            checked={on}
            disabled={saving}
            onCheckedChange={(v) => void flip(v)}
          />
        )
      ) : (
        <p className="text-small text-text-muted">Only the person who set up Jarvis can change these.</p>
      )}
    </Card>
  )
}

function NameCard({ id, name }: { id: string; name: string }) {
  const { reloadHouseholds } = useAuth()
  const [value, setValue] = useState(name)
  const [saving, setSaving] = useState(false)
  async function save() {
    setSaving(true)
    try {
      await renameHousehold(id, value.trim())
      await reloadHouseholds()
      toast.success('Renamed')
    } catch (err) {
      toast.error(refusal(err, 'Could not rename it'))
    } finally {
      setSaving(false)
    }
  }
  return (
    <Card as="section" aria-labelledby="household-name">
      <CardHeader id="household-name" title="Name" />
      <form
        className="flex items-end gap-2"
        onSubmit={(e) => {
          e.preventDefault()
          void save()
        }}
      >
        <Input label="Household name" value={value} onChange={(e) => setValue(e.target.value)} wrapperClassName="flex-1" />
        <Button type="submit" loading={saving} disabled={!value.trim() || value.trim() === name}>
          Save
        </Button>
      </form>
    </Card>
  )
}

function JoinCard() {
  const { reloadHouseholds, switchHousehold } = useAuth()
  const [code, setCode] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [joining, setJoining] = useState(false)
  async function join() {
    setJoining(true)
    setError(null)
    try {
      const joined = await joinHousehold(code.trim())
      await reloadHouseholds()
      await switchHousehold(joined.household_id)
      toast.success(`You joined ${joined.household_name}`)
      setCode('')
    } catch (err) {
      setError(refusal(err, 'That code didn’t work'))
    } finally {
      setJoining(false)
    }
  }
  return (
    <Card as="section" aria-labelledby="household-join">
      <CardHeader
        id="household-join"
        title="Join a household"
        description="Got an invite code from someone else’s household? Enter it to join; you keep this one too."
      />
      <form
        className="flex items-start gap-2"
        onSubmit={(e) => {
          e.preventDefault()
          if (code.trim()) void join()
        }}
      >
        <Input
          label="Invite code"
          value={code}
          autoComplete="off"
          spellCheck={false}
          onChange={(e) => setCode(e.target.value)}
          error={error ?? undefined}
          wrapperClassName="flex-1"
        />
        <Button type="submit" className="mt-6" loading={joining} disabled={!code.trim()}>
          Join
        </Button>
      </form>
    </Card>
  )
}

function LeaveCard({ id, name }: { id: string; name: string }) {
  const { households, reloadHouseholds, switchHousehold } = useAuth()
  const [open, setOpen] = useState(false)
  const [busy, setBusy] = useState(false)
  async function leave() {
    setBusy(true)
    try {
      await leaveHousehold(id)
      const next = households.find((h) => h.id !== id)
      if (next) await switchHousehold(next.id)
      await reloadHouseholds()
      toast(`You left ${name}`)
      setOpen(false)
    } catch (err) {
      toast.error(refusal(err, 'Could not leave'))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Card as="section" aria-labelledby="household-leave">
      <CardHeader
        id="household-leave"
        title="Leave this household"
        description="You lose access to its nodes, devices and settings. Your other households stay."
      />
      <Button variant="danger" icon={<LogOut size={16} aria-hidden />} onClick={() => setOpen(true)}>
        Leave {name}
      </Button>
      <Dialog
        open={open}
        onClose={() => !busy && setOpen(false)}
        dismissible={!busy}
        title={`Leave ${name}?`}
        description="To come back you’ll need a new invite code."
        footer={
          <>
            <Button disabled={busy} onClick={() => setOpen(false)}>
              Stay
            </Button>
            <Button variant="danger" loading={busy} onClick={() => void leave()}>
              Leave
            </Button>
          </>
        }
      />
    </Card>
  )
}
