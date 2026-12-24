import { useState } from 'react'
import { Link, useLocation } from 'react-router-dom'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useAuth } from '@/hooks/useAuth'
import { listDeviceRooms, listDevices, updateDevice, type Device } from '@/api/devices'
import { Alert, Button, buttonStyles, Card, Dialog, EmptyState, ErrorState, PageHeader, Select, SkeletonList } from '@/components/ui'
import { errorMessage } from '@/lib/errors'

/** SmartHomeRoomsPage is simple setup 5a's "We sorted them into rooms": tap a device to move it. */
export default function SmartHomeRoomsPage() {
  const { activeHouseholdId: household } = useAuth()
  if (!household) return <EmptyState title="Select a household" description="Choose a household to see its rooms." />
  return <Rooms key={household} household={household} />
}

function Rooms({ household }: { household: string }) {
  // The devices just brought in; opened on its own, the page shows every device.
  const ids = (useLocation().state as { entityIds?: string[] } | null)?.entityIds
  const devices = useQuery({ queryKey: ['devices', household, 'registry'], queryFn: ({ signal }) => listDevices(household, signal), retry: false })
  const rooms = useQuery({ queryKey: ['devices', household, 'rooms'], queryFn: ({ signal }) => listDeviceRooms(household, signal), retry: false })
  const [moving, setMoving] = useState<Device>()

  const shown = (devices.data ?? []).filter((d) => !ids || ids.includes(d.entity_id))
  const groups = (rooms.data ?? []).map((r) => ({ room: r, devices: shown.filter((d) => d.room_id === r.id) })).filter((g) => g.devices.length)
  const loose = shown.filter((d) => !groups.some((g) => g.room.id === d.room_id))
  const chips = (list: Device[]) => <div className="mt-2 flex flex-wrap gap-2">{list.map((d) => (
    <Button key={d.id} size="sm" aria-label={`Move ${d.name}`} onClick={() => setMoving(d)}>{d.name}</Button>))}</div>

  return (
    <div className="mx-auto max-w-3xl space-y-4">
      <PageHeader title="We sorted them into rooms" description="Using the names in Home Assistant. Tap one to move it." />
      {devices.isPending || rooms.isPending ? <Card flush><SkeletonList rows={3} label="Loading your rooms" /></Card>
        : devices.isError || rooms.isError ? <Card flush><ErrorState title="Couldn't load your rooms" message={errorMessage(devices.error ?? rooms.error)} onRetry={() => { void devices.refetch(); void rooms.refetch() }} /></Card>
        : shown.length === 0 ? <EmptyState title="No devices yet" description="Add some from Add to your home, then sort them here." />
        : <div className="space-y-3">
          {groups.map(({ room, devices: list }) => <Card key={room.id} as="section" aria-label={room.name}>
            <h2 className="text-subheading">{room.name}</h2>
            {chips(list)}
          </Card>)}
          {loose.length > 0 && <Card as="section" aria-label="Without a room" className="bg-warning-soft">
            <h2 className="text-subheading text-warning">{loose.length} without a room</h2>
            <p className="text-small text-text-muted">Jarvis can still control them by name.</p>
            {chips(loose)}
          </Card>}
        </div>}

      {groups[0] && <p className="rounded-lg bg-surface-alt px-4 py-3">Try it: <b>"Turn off the {groups[0].room.name.toLowerCase()} lights"</b></p>}

      <div className="flex justify-end">
        <Link className={buttonStyles({ variant: 'primary' })} to="/devices">Looks good</Link>
      </div>

      {moving && <MoveDevice household={household} device={moving} rooms={rooms.data ?? []} onClose={() => setMoving(undefined)} />}
    </div>
  )
}

function MoveDevice({ household, device, rooms, onClose }: { household: string; device: Device; rooms: { id: string; name: string }[]; onClose: () => void }) {
  const qc = useQueryClient()
  const [room, setRoom] = useState(device.room_id ?? '')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const save = async () => {
    setBusy(true); setError('')
    try {
      await updateDevice(household, device.id, { name: device.name, room_id: room || null }, new AbortController().signal)
      await qc.invalidateQueries({ queryKey: ['devices', household, 'registry'] })
      onClose()
    } catch (err) {
      setError(errorMessage(err, "Couldn't move it. Try again."))
      setBusy(false)
    }
  }
  return <Dialog open onClose={onClose} title={`Move ${device.name}`} dismissible={!busy}
    footer={<><Button onClick={onClose} disabled={busy}>Cancel</Button><Button variant="primary" loading={busy} onClick={() => void save()}>Move</Button></>}>
    <div className="space-y-3">
      <Select label="Room" value={room} onValueChange={setRoom} options={[{ value: '', label: 'No room' }, ...rooms.map((r) => ({ value: r.id, label: r.name }))]} />
      {error && <Alert tone="danger">{error}</Alert>}
    </div>
  </Dialog>
}
