import { useState } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Plus } from 'lucide-react'
import { useAuth } from '@/hooks/useAuth'
import { createRoom, listDeviceRooms } from '@/api/devices'
import { updateNode } from '@/api/nodes'
import { Alert, Button, Card, EmptyState, ErrorState, Input, List, PageHeader, SkeletonList } from '@/components/ui'
import { errorMessage } from '@/lib/errors'

/** SpeakerRoomPage is "Where is it?" (docs/SIMPLE-SETUP.md, Speaker 2 of 2): the new speaker's room and name. */
export default function SpeakerRoomPage() {
  const { activeHouseholdId: household } = useAuth()
  const [params] = useSearchParams()
  const node = params.get('node')
  if (!household) return <EmptyState title="Select a household" description="Choose a household to add the speaker to." />
  if (!node) return <EmptyState title="No speaker to place" description="Set up a speaker from Add to your home first." />
  return <PickRoom key={`${household}:${node}`} household={household} node={node} />
}

function PickRoom({ household, node }: { household: string; node: string }) {
  const navigate = useNavigate()
  const qc = useQueryClient()
  const rooms = useQuery({ queryKey: ['devices', household, 'rooms'], queryFn: ({ signal }) => listDeviceRooms(household, signal) })
  const [room, setRoom] = useState('')
  const [newRoom, setNewRoom] = useState('')
  const [adding, setAdding] = useState(false)

  const add = useMutation({
    mutationFn: () => createRoom(household, { name: newRoom.trim(), parent_room_id: null }),
    onSuccess: (r) => { setRoom(r.name); setNewRoom(''); setAdding(false); void qc.invalidateQueries({ queryKey: ['devices', household, 'rooms'] }) },
  })
  const done = useMutation({
    mutationFn: () => updateNode(node, { room, name: `${room} speaker` }),
    onSuccess: () => { void qc.invalidateQueries({ queryKey: ['node-liveness'] }); navigate(`/devices/speaker/${encodeURIComponent(node)}`) },
  })
  const list = rooms.data ?? []

  return (
    <div className="mx-auto max-w-xl space-y-4">
      <PageHeader title="Where is it?" description={'Step 2 of 2. So "turn on the lights" means the lights in that room.'} />
      <Card flush>
        {rooms.isPending ? <SkeletonList rows={3} label="Loading your rooms" />
          : rooms.isError ? <ErrorState title="Couldn't load your rooms" message={errorMessage(rooms.error)} onRetry={() => void rooms.refetch()} />
          : (
            <fieldset>
              <legend className="sr-only">Room</legend>
              <List label="Rooms">{list.map((r) => (
                <li key={r.id}>
                  <label className="flex min-h-12 cursor-pointer items-center gap-3 px-4 py-3 hover:bg-surface-alt">
                    <input type="radio" name="room" className="size-5 shrink-0 accent-primary" checked={room === r.name} onChange={() => setRoom(r.name)} />
                    <span className="min-w-0 break-words text-body">{r.name}</span>
                  </label>
                </li>))}
                <li className="px-4 py-3">
                  {adding || list.length === 0 ? (
                    <form className="flex flex-wrap items-end gap-2" onSubmit={(e) => { e.preventDefault(); add.mutate() }}>
                      <Input label="New room" placeholder="Kitchen" wrapperClassName="min-w-0 flex-1" autoFocus={adding} value={newRoom}
                        error={add.isError ? errorMessage(add.error) : undefined} onChange={(e) => setNewRoom(e.target.value)} />
                      <Button type="submit" loading={add.isPending} disabled={!newRoom.trim()}>Add room</Button>
                    </form>
                  ) : <Button variant="ghost" icon={<Plus size={16} aria-hidden />} onClick={() => setAdding(true)}>New room</Button>}
                </li>
              </List>
            </fieldset>
          )}
      </Card>
      {done.isError && <Alert tone="danger">{errorMessage(done.error)}</Alert>}
      <div className="flex justify-end">
        <Button variant="primary" loading={done.isPending} disabled={!room} onClick={() => done.mutate()}>Done</Button>
      </div>
    </div>
  )
}
