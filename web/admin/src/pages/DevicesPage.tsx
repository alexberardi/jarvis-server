import { useState, type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ChevronRight, DoorOpen, Laptop, Plus, Radio, RefreshCw, Speaker, Wifi } from 'lucide-react'
import { useAuth } from '@/hooks/useAuth'
import { listChatNodes } from '@/api/chat'
import type { NodeLiveness } from '@/api/nodes'
import { defaultDeviceNode, deviceNodeName, getDeviceConfig, listDeviceRooms, listDevices, requestDeviceJob, type Device, type DiscoveredDevice } from '@/api/devices'
import { Alert, Button, buttonStyles, Card, EmptyState, ErrorState, List, PageHeader, SkeletonList } from '@/components/ui'
import DeviceDiscovery from '@/components/devices/DeviceDiscovery'
import DeviceDetails from '@/components/devices/DeviceDetails'
import RoomsDialog from '@/components/devices/RoomsDialog'
import StarButton from '@/components/boards/StarButton'
import { HouseholdNodes } from '@/components/nodes/HouseholdNodes'
import ScreenAdvanced from '@/components/settings/ScreenAdvanced'
import { errorMessage } from '@/lib/errors'
import { groupByRoom, NO_ROOM, nodeStatus, nodeTitle } from '@/lib/devices'

export default function DevicesPage() {
  const { activeHouseholdId: household, state } = useAuth()
  if (!household) return <EmptyState title="Select a household" description="Choose a household to see its devices." />
  // A new household/user gets a new component lifetime: requests, dialogs and PINs cannot leak.
  return <HouseholdDevices key={`${state.user?.id}:${household}`} household={household} superuser={!!state.user?.is_superuser} />
}

function HouseholdDevices({ household, superuser }: { household: string; superuser: boolean }) {
  const qc = useQueryClient()
  const [discover, setDiscover] = useState(false)
  const [selected, setSelected] = useState<string | null>(null)
  const [roomsOpen, setRoomsOpen] = useState(false)
  const nodes = useQuery({ queryKey: ['node-liveness', 'household', household], queryFn: () => listChatNodes(household), refetchInterval: 30_000, retry: false })
  const config = useQuery({ queryKey: ['devices', household, 'config'], queryFn: ({ signal }) => getDeviceConfig(household, signal), retry: false })
  const external = !!config.data?.use_external_devices
  const devices = useQuery({ queryKey: ['devices', household, 'registry'], queryFn: ({ signal }) => listDevices(household, signal), enabled: !!config.data && !external, retry: false })
  const rooms = useQuery({ queryKey: ['devices', household, 'rooms'], queryFn: ({ signal }) => listDeviceRooms(household, signal), enabled: !!config.data && !external, retry: false })
  const node = config.data && defaultDeviceNode(config.data)
  const manager = useQuery({ queryKey: ['devices', household, 'manager', node?.node_id], queryFn: ({ signal }) => requestDeviceJob(node!.node_id, 'device-list', signal), enabled: external && !!node, retry: false, refetchOnWindowFocus: false, staleTime: Infinity })
  const list = external ? manager : devices
  const items = external ? manager.data?.devices ?? [] : devices.data ?? []
  const device = devices.data?.find((d) => d.id === selected)
  const changed = () => { void qc.invalidateQueries({ queryKey: ['devices', household, 'registry'] }) }
  const loading = nodes.isPending || config.isPending || (external ? !!node && manager.isPending : devices.isPending)
  const error = nodes.error || config.error || list.error
  const groups = groupByRoom(nodes.data ?? [], items, rooms.data ?? [])
  const offline = (nodes.data ?? []).filter((n) => !n.online)

  return (
    <div className="mx-auto max-w-3xl space-y-4">
      <PageHeader title="Devices and rooms" description="Everything in your home that Jarvis listens through or controls, room by room."
        actions={<>
          {external
            ? <Button icon={<RefreshCw size={16} aria-hidden />} disabled={!node} loading={manager.isFetching} onClick={() => void manager.refetch()}>Refresh devices</Button>
            : <Button icon={<DoorOpen size={16} aria-hidden />} disabled={!rooms.data} onClick={() => setRoomsOpen(true)}>Rooms</Button>}
          <Link className={buttonStyles({ variant: 'primary' })} to="/devices/add"><Wifi size={16} aria-hidden />Add to your home</Link>
        </>} />
      {external && <Alert title="Managed by your integrations">{node ? `Listed using ${deviceNodeName(node)}. ` : 'No household speaker or computer is online. '}Manage these devices in their integration or the mobile app.</Alert>}
      {offline.length > 0 && (
        <Alert tone="warning" title={offline.length === 1 ? 'A device needs a look' : `${offline.length} devices need a look`}>
          <ul className="space-y-1">{offline.map((n) => <li key={n.node_id}>{nodeTitle(n)} is {nodeStatus(n).toLowerCase()}.{' '}
            <Link to={`/nodes/${encodeURIComponent(n.node_id)}/fix`} className="font-medium whitespace-nowrap text-primary underline-offset-2 hover:underline">Help me fix it</Link></li>)}</ul>
        </Alert>
      )}
      {error ? <Card><ErrorState title="Couldn't load your devices" message={errorMessage(error)} onRetry={() => { void nodes.refetch(); void (config.error ? config.refetch() : list.refetch()) }} /></Card>
        : loading ? <Card flush><SkeletonList rows={4} label="Loading devices" /></Card>
        : groups.length === 0 ? <Card><EmptyState icon={<Radio size={20} />} title="Nothing here yet" description="Add a speaker, a light or anything else on your Wi-Fi with Add to your home." /></Card>
        : groups.map((g) => (
          <Card key={g.room} as="section" flush aria-label={g.room}>
            <div className="px-4 pt-4">
              <h2 className="text-subheading text-text">{g.room}</h2>
              {g.room === NO_ROOM && <p className="text-small text-text-muted">{g.things.length === 1 ? '1 device' : `${g.things.length} devices`}: give them a room so “turn off the lights” knows which.</p>}
            </div>
            <List label={`${g.room} devices`}>{g.things.map((t) => t.kind === 'node'
              ? <NodeRow key={t.node.node_id} node={t.node} />
              : <DeviceRow key={'id' in t.device ? t.device.id : t.device.entity_id} device={t.device} household={household} onOpen={setSelected} />)}
            </List>
          </Card>
        ))}
      <ScreenAdvanced screens={['devices']}>
        {!external && <div className="space-y-2">
          <Button icon={<Plus size={16} aria-hidden />} disabled={!config.data} onClick={() => setDiscover(true)}>Add devices</Button>
          <p className="text-small text-text-muted">Discovery uses the integrations installed on your node. {superuser
            ? <Link className="text-primary underline underline-offset-4" to="/admin/store">Browse the Store</Link>
            : 'Use the mobile app or ask your household administrator to set up an integration.'}</p>
        </div>}
        <HouseholdNodes />
      </ScreenAdvanced>
      {discover && config.data && <DeviceDiscovery household={household} config={config.data} rooms={rooms.data ?? []} roomsError={rooms.isError} onClose={() => setDiscover(false)} onChanged={changed} onExisting={(id) => { changed(); setDiscover(false); setSelected(id) }} />}
      {roomsOpen && rooms.data && <RoomsDialog household={household} rooms={rooms.data} onClose={() => setRoomsOpen(false)} />}
      {device && <DeviceDetails key={device.id} device={device} rooms={rooms.data ?? []} roomsError={rooms.isError} onClose={() => setSelected(null)} onChanged={changed} />}
    </div>
  )
}

function RowText({ title, detail }: { title: string; detail: ReactNode }) {
  return <span className="flex min-w-0 flex-1 flex-col gap-0.5 text-left">
    <span className="break-words text-subheading text-text">{title}</span>
    <span className="break-words text-small text-text-muted">{detail}</span>
  </span>
}

function NodeRow({ node }: { node: NodeLiveness }) {
  const desktop = node.node_kind === 'desktop'
  const Icon = desktop ? Laptop : Speaker
  return <li>
    <Link to={`/devices/speaker/${encodeURIComponent(node.node_id)}`} className="flex items-center gap-3 px-4 py-4 hover:bg-surface-alt">
      <Icon size={18} className="shrink-0 text-text-muted" aria-hidden />
      <RowText title={nodeTitle(node)} detail={[desktop ? 'Computer' : 'Speaker', node.online ? null : nodeStatus(node)].filter(Boolean).join(' · ')} />
      <ChevronRight size={18} className="shrink-0 text-text-muted" aria-hidden />
    </Link>
  </li>
}

function DeviceRow({ device: d, household, onOpen }: { device: Device | DiscoveredDevice; household: string; onOpen: (id: string) => void }) {
  const saved = 'id' in d ? d : undefined
  const content = <RowText title={d.name} detail={d.domain.replaceAll('_', ' ')} />
  return <li>{saved
    ? <div className="flex items-center hover:bg-surface-alt">
        <button type="button" aria-label={`Manage ${d.name}`} className="flex min-w-0 flex-1 items-center gap-3 py-4 pl-4" onClick={() => onOpen(saved.id)}>
          {content}<ChevronRight size={18} className="shrink-0 text-text-muted" aria-hidden />
        </button>
        <span className="px-2"><StarButton hh={household} type={saved.domain === 'scene' ? 'scene' : 'device'} id={saved.id} name={saved.name} /></span>
      </div>
    : <div className="flex items-center gap-3 px-4 py-4">{content}</div>}</li>
}
