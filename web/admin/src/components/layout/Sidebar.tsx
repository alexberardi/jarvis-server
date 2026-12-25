import { NavLink } from 'react-router-dom'
import {
  Cctv,
  Workflow,
  History,
  ShieldCheck,
  Brain,
  BrainCircuit,
  BookUser,
  House,
  LayoutDashboard,
  Settings,
  Link2,
  Cpu,
  Activity,
  ScrollText,
  Users,
  ArrowUpCircle,
  X,
  MessageSquare,
  Lock,
  KeyRound,
  Plug,
  Puzzle,
  Inbox,
  Globe,
  ListChecks,
  Phone,
  Store,
  Radio,
  Music,
  Star,
  LayoutGrid,
  Plus,
  Sparkles,
} from 'lucide-react'
import { useState } from 'react'
import { FAVORITES_ID } from '@/api/boards'
import { useBoards } from '@/hooks/useBoards'
import NewBoardDialog from '@/components/boards/NewBoardDialog'
import { useAuth } from '@/hooks/useAuth'
import { useInboxAlerts } from '@/hooks/useInbox'
import { cn } from '@/lib/utils'
import SystemInfoBar from './SystemInfoBar'
import HouseholdSwitcher from './HouseholdSwitcher'
import type { LucideIcon } from 'lucide-react'

interface NavItem {
  label: string
  icon: LucideIcon
  path: string
  /** A count shown after the label (the inbox's unread items). */
  badge?: number
}

/** Every user's pages (webapp 01 §4.1). */
const memberNav: NavItem[] = [
  { label: 'Chat', icon: MessageSquare, path: '/chat' },
  { label: 'Devices', icon: Radio, path: '/devices' },
  { label: 'Cameras', icon: Cctv, path: '/cameras' },
  { label: 'Now playing', icon: Music, path: '/now-playing' },
  { label: 'Add-ons', icon: Puzzle, path: '/addons' },
  { label: 'Other apps', icon: Plug, path: '/connectors' },
  { label: 'Skills', icon: Sparkles, path: '/skills' },
  { label: 'Inbox', icon: Inbox, path: '/inbox' },
  { label: 'Jobs', icon: ListChecks, path: '/tasks' },
  { label: 'Errands', icon: Globe, path: '/errands' },
  { label: 'Recent commands', icon: History, path: '/recent' },
  { label: 'Routines', icon: Workflow, path: '/routines' },
  { label: 'Memories', icon: Brain, path: '/memories' },
  { label: 'Phonebook', icon: BookUser, path: '/phonebook' },
  { label: 'Your home', icon: House, path: '/household' },
  { label: 'People', icon: Users, path: '/people' },
  { label: 'Privacy', icon: Lock, path: '/privacy' },
  { label: 'Accounts', icon: KeyRound, path: '/accounts' },
  { label: 'Autonomy', icon: ShieldCheck, path: '/autonomy' },
  // Workflows and Recordings are shelved (docs/decisions/2026-11-15-taught-workflows-shelved.md):
  // their pages and routes stay, with no link to them.
]

/** The Admin group: superusers only, and the server refuses these routes to anyone else (G1). */
const adminNav: NavItem[] = [
  { label: 'Dashboard', icon: LayoutDashboard, path: '/admin/dashboard' },
  { label: 'Store', icon: Store, path: '/admin/store' },
  { label: "Jarvis's brain", icon: BrainCircuit, path: '/admin/brain' },
  { label: 'Settings', icon: Settings, path: '/admin/settings' },
  { label: 'Connections', icon: Link2, path: '/admin/connections' },
  { label: 'Logs', icon: ScrollText, path: '/admin/logs' },
  { label: 'Traces', icon: Activity, path: '/admin/traces' },
  // The household's are on Devices and rooms; this is every household's.
  { label: 'All nodes', icon: Cpu, path: '/admin/nodes' },
  { label: 'Users', icon: Users, path: '/admin/users' },
  { label: 'Phone', icon: Phone, path: '/admin/phone' },
  // /update used to be reachable ONLY via the dashboard's UpdateBanner, which
  // renders only when an update is available. With update checks off, the server
  // never contacts GitHub and always reports updateAvailable:false — so the
  // banner never appeared, so the page was unreachable, so its "Check for
  // updates" toggle was unreachable. To turn updates ON you had to reach a page
  // that only existed once updates were already on. It needs a permanent home.
  { label: 'Updates', icon: ArrowUpCircle, path: '/admin/update' },
]

function NavItems({ items, onPick }: { items: NavItem[]; onPick: () => void }) {
  return items.map((item) => (
    <NavLink
      key={item.path}
      to={item.path}
      onClick={onPick}
      className={({ isActive }) =>
        cn(
          'flex min-h-9 items-center gap-3 rounded-control px-3 py-2 text-small font-medium max-md:min-h-11',
          'transition-colors duration-(--duration-hover)',
          isActive ? 'bg-primary-soft text-primary' : 'text-text-muted hover:bg-surface-alt hover:text-text',
        )
      }
    >
      <item.icon size={18} aria-hidden />
      {item.label}
      {!!item.badge && (
        <span
          aria-label={`${item.badge} unread`}
          className="ml-auto inline-flex h-5 min-w-5 items-center justify-center rounded-pill bg-primary px-1.5 text-caption text-on-primary"
        >
          {item.badge > 99 ? '99+' : item.badge}
        </span>
      )}
    </NavLink>
  ))
}

/** Boards (docs/BOARDS.md Q11): Favorites and each board the user can see is its own entry. */
function BoardsNav({ onPick }: { onPick: () => void }) {
  const { activeHouseholdId: hh } = useAuth()
  const boards = useBoards(hh)
  const [creating, setCreating] = useState(false)
  const items: NavItem[] = (boards.data?.boards ?? [{ id: FAVORITES_ID, name: 'Favorites' }]).map((b) => ({
    label: b.name,
    icon: b.id === FAVORITES_ID ? Star : LayoutGrid,
    path: `/boards/${encodeURIComponent(b.id)}`,
  }))
  if (!hh) return null
  return (
    <>
      <p className="px-3 pt-5 pb-1 text-caption tracking-wide text-text-muted uppercase">Boards</p>
      <NavItems items={items} onPick={onPick} />
      <button
        type="button"
        onClick={() => setCreating(true)}
        className="flex min-h-9 w-full items-center gap-3 rounded-control px-3 py-2 text-small font-medium text-text-muted transition-colors duration-(--duration-hover) hover:bg-surface-alt hover:text-text max-md:min-h-11"
      >
        <Plus size={18} aria-hidden />
        New board
      </button>
      {creating && <NewBoardDialog hh={hh} onClose={() => setCreating(false)} onCreated={onPick} />}
    </>
  )
}

interface SidebarProps {
  /** Below the md breakpoint the sidebar is an off-canvas drawer; this opens it. */
  open?: boolean
  onClose?: () => void
}

export const SIDEBAR_ID = 'admin-sidebar'

/**
 * Sidebar is a static column from md up. Below md it is a drawer the header's menu button opens;
 * picking a destination, the backdrop or Escape closes it.
 */
export default function Sidebar({ open = false, onClose }: SidebarProps) {
  const close = () => onClose?.()
  const { state } = useAuth()
  const superuser = Boolean(state.user?.is_superuser)
  // The unread badge polls (and toasts new items) only for a usable session, not while the
  // password must change.
  const unread = useInboxAlerts(state.isAuthenticated && !state.user?.must_change_password)
  const member = memberNav.map((i) => (i.path === '/inbox' ? { ...i, badge: unread.data ?? 0 } : i))
  return (
    <>
      {open && (
        <div
          className="fixed inset-0 z-40 animate-fade-in bg-black/50 md:hidden"
          aria-hidden="true"
          data-testid="sidebar-backdrop"
          onClick={close}
        />
      )}
      <aside
        id={SIDEBAR_ID}
        aria-label="Main navigation"
        data-open={open ? 'true' : 'false'}
        className={cn(
          'flex w-64 shrink-0 flex-col border-r border-border bg-surface md:w-56',
          // Drawer below md: fixed, off-canvas unless open. Static column from md. It slides in
          // 220ms on the drawer curve; visibility flips after the slide, so closing is seen too.
          'fixed inset-y-0 left-0 z-50 max-w-[85vw] md:static md:z-auto md:max-w-none md:translate-x-0',
          'transition-[translate,visibility] duration-(--duration-drawer) ease-drawer motion-reduce:transition-none',
          open ? 'translate-x-0 shadow-overlay md:shadow-none' : '-translate-x-full max-md:invisible',
        )}
      >
        <div className="flex h-14 shrink-0 items-center justify-between border-b border-border px-4">
          <span className="text-heading text-primary">Jarvis Automation</span>
          <button
            type="button"
            onClick={close}
            aria-label="Close navigation"
            className="press -mr-2 inline-flex size-10 items-center justify-center rounded-control text-text-muted hover:bg-surface-alt hover:text-text md:hidden"
          >
            <X size={20} aria-hidden />
          </button>
        </div>

        <nav className="flex-1 space-y-0.5 overflow-y-auto p-2">
          <HouseholdSwitcher className="mb-2 w-full sm:hidden" />
          <NavItems items={member} onPick={close} />
          {state.isAuthenticated && <BoardsNav onPick={close} />}
          {superuser && (
            <>
              <p className="px-3 pt-5 pb-1 text-caption tracking-wide text-text-muted uppercase">
                Admin
              </p>
              <NavItems items={adminNav} onPick={close} />
            </>
          )}
        </nav>

        {superuser && <SystemInfoBar />}
      </aside>
    </>
  )
}
