import { useState, type FormEvent } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Button, Dialog, Input, Select } from '@/components/ui'
import { listDeviceRooms } from '@/api/devices'
import { updateNode } from '@/api/nodes'
import { errorMessage } from '@/lib/errors'

/**
 * RoomField picks one of the household's rooms. The current label stays an option when it is no
 * room (a computer joins as "desktop"); with no rooms at all it is a plain text field.
 */
export function RoomField({ householdId, value, onChange, disabled }: {
  householdId: string; value: string; onChange: (room: string) => void; disabled?: boolean
}) {
  const rooms = useQuery({
    queryKey: ['devices', householdId, 'rooms'],
    queryFn: ({ signal }) => listDeviceRooms(householdId, signal),
    enabled: !!householdId,
    retry: false,
  })
  const names = (rooms.data ?? []).map((r) => r.name)
  if (!names.length) {
    return <Input label="Room" value={value} onChange={(e) => onChange(e.target.value)} disabled={disabled}
      hint={rooms.isSuccess ? 'Add rooms on the Devices page to pick from them.' : undefined} />
  }
  const known = names.some((n) => n.toLowerCase() === value.trim().toLowerCase())
  const options = [...(known || !value.trim() ? [] : [{ value, label: `${value} (not a room)` }]), ...names.map((n) => ({ value: n, label: n }))]
  return <Select label="Room" value={known ? names.find((n) => n.toLowerCase() === value.trim().toLowerCase()) : value}
    onValueChange={onChange} options={options} disabled={disabled}
    hint="Jarvis prefers this room's devices when you talk to this node without naming a room." />
}

interface Props { nodeId: string; householdId: string; name: string; room: string }

/** NodePlacement renames a node and moves it to another room. It works while the node is offline. */
export default function NodePlacement({ label = 'Rename or move', ...props }: Props & { label?: string }) {
  const [open, setOpen] = useState(false)
  return <>
    <Button size="sm" onClick={() => setOpen(true)}>{label}</Button>
    {open && <Editor {...props} onClose={() => setOpen(false)} />}
  </>
}

function Editor({ nodeId, householdId, name, room, onClose }: Props & { onClose: () => void }) {
  const qc = useQueryClient()
  const [draftName, setDraftName] = useState(name)
  const [draftRoom, setDraftRoom] = useState(room)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const body = {
    ...(draftName.trim() && draftName.trim() !== name ? { name: draftName.trim() } : {}),
    ...(draftRoom.trim() && draftRoom.trim() !== room ? { room: draftRoom.trim() } : {}),
  }
  const dirty = Object.keys(body).length > 0
  async function save(e: FormEvent) {
    e.preventDefault()
    if (!dirty) return
    setBusy(true); setError('')
    try {
      await updateNode(nodeId, body)
      void qc.invalidateQueries()
      onClose()
    } catch (err) { setError(errorMessage(err, 'Could not save')) }
    finally { setBusy(false) }
  }
  return <Dialog open onClose={onClose} dismissible={!busy} title={`Rename or move ${name}`}
    description="The name shows in the apps. The room tells Jarvis where you are when you talk to this node.">
    <form onSubmit={save} className="space-y-4">
      {error && <p role="alert" className="text-small text-danger">{error}</p>}
      <Input label="Name" value={draftName} onChange={(e) => setDraftName(e.target.value)} maxLength={100} disabled={busy} required />
      <RoomField householdId={householdId} value={draftRoom} onChange={setDraftRoom} disabled={busy} />
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" loading={busy} disabled={!dirty}>Save</Button>
        <Button type="button" variant="ghost" disabled={busy} onClick={onClose}>Cancel</Button>
      </div>
    </form>
  </Dialog>
}
