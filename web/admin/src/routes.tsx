import { lazy, Suspense, type ReactNode } from 'react'
import { Navigate, Route } from 'react-router-dom'

import RequireSuperuser from '@/auth/RequireSuperuser'
import AppShell from '@/components/layout/AppShell'
import ToAdmin from '@/components/layout/ToAdmin'
import AccountPage from '@/pages/AccountPage'
import AddonSetupPage from '@/pages/AddonSetupPage'
import AddonSignInPage from '@/pages/AddonSignInPage'
import AddonsPage from '@/pages/AddonsPage'
import BoardPage from '@/pages/BoardPage'
import CameraAddPage from '@/pages/CameraAddPage'
import ChangePasswordPage from '@/pages/ChangePasswordPage'
import ChatPage from '@/pages/ChatPage'
import CameraAreasPage from '@/pages/CameraAreasPage'
import AddDevicePage from '@/pages/AddDevicePage'
import SpeakerFoundPage from '@/pages/SpeakerFoundPage'
import SpeakerRoomPage from '@/pages/SpeakerRoomPage'
import CameraLivePage from '@/pages/CameraLivePage'
import CamerasPage from '@/pages/CamerasPage'
import { ConnectAccount, ConnectApple, ConnectOther, ConnectPick } from '@/pages/ConnectPage'
import DevicesPage from '@/pages/DevicesPage'
import SpeakerPage from '@/pages/SpeakerPage'
import ConnectionsPage from '@/pages/ConnectionsPage'
import ConnectorsPage from '@/pages/ConnectorsPage'
import SkillsPage from '@/pages/SkillsPage'
import SmartHomePage from '@/pages/SmartHomePage'
import SmartHomeRoomsPage from '@/pages/SmartHomeRoomsPage'
import ErrandsPage from '@/pages/ErrandsPage'
import MemoriesPage from '@/pages/MemoriesPage'
import PhonebookPage from '@/pages/PhonebookPage'
import RecentCommandsPage from '@/pages/RecentCommandsPage'
import RoutineEditPage from '@/pages/RoutineEditPage'
import RoutinesPage from '@/pages/RoutinesPage'
import DashboardPage from '@/pages/DashboardPage'
import HomeRedirect from '@/pages/HomeRedirect'
import HouseholdPage from '@/pages/HouseholdPage'
import PeoplePage from '@/pages/PeoplePage'
import CallDetailsPage from '@/pages/CallDetailsPage'
import NowPlayingPage from '@/pages/NowPlayingPage'
import StoredDataPage from '@/pages/StoredDataPage'
import InboxItemPage from '@/pages/InboxItemPage'
import InboxPage from '@/pages/InboxPage'
import LoginPage from '@/pages/LoginPage'
import LogsPage from '@/pages/LogsPage'
import BrainPage from '@/pages/BrainPage'
import NodesPage from '@/pages/NodesPage'
import NodeTuningPage from '@/pages/NodeTuningPage'
import NodeFixPage from '@/pages/NodeFixPage'
import NodeTestPage from '@/pages/NodeTestPage'
import NotFoundPage from '@/pages/NotFoundPage'
import PhonePage from '@/pages/PhonePage'
import PrivacyPage from '@/pages/PrivacyPage'
import AccountsPage from '@/pages/AccountsPage'
import RecordingsPage from '@/pages/RecordingsPage'
import AutonomyPage from '@/pages/AutonomyPage'
import TasksPage from '@/pages/TasksPage'
import LiveViewPage from '@/pages/LiveViewPage'
import SettingsHomePage from '@/pages/SettingsHomePage'
import SetupWizard from '@/pages/SetupWizard'
import SuppressedSuggestionsPage from '@/pages/SuppressedSuggestionsPage'
import StorePackagePage from '@/pages/StorePackagePage'
import StorePage from '@/pages/StorePage'
import TraceDetailPage from '@/pages/TraceDetailPage'
import TracesPage from '@/pages/TracesPage'
import UpdatePage from '@/pages/UpdatePage'
import UsersPage from '@/pages/UsersPage'
import WorkflowEditPage from '@/pages/WorkflowEditPage'
import WorkflowsPage from '@/pages/WorkflowsPage'

/**
 * The design-system gallery (pages/dev/UiGalleryPage) is dev-only: there under `vite dev` and in
 * a build made with VITE_UI_GALLERY=1 (scripts/sandbox up --ui, for its screenshots). A release
 * build leaves the route and the page's chunk out.
 */
const UiGalleryPage =
  import.meta.env.DEV || import.meta.env.VITE_UI_GALLERY === '1' ? lazy(() => import('@/pages/dev/UiGalleryPage')) : null

/**
 * The Admin pages (webapp 01 §4.2), under /admin/. Their old top-level paths redirect, so
 * bookmarks and links in docs keep working.
 */
const adminPages: { path: string; element: ReactNode }[] = [
  { path: 'dashboard', element: <DashboardPage /> },
  { path: 'store', element: <StorePage /> },
  { path: 'store/:name', element: <StorePackagePage /> },
  { path: 'brain', element: <BrainPage /> },
  // The Models page became Jarvis's brain (simple setup S5); ?tab= and ?job= still land.
  { path: 'models', element: <ToAdmin to="/admin/brain" /> },
  { path: 'settings', element: <SettingsHomePage /> },
  { path: 'connections', element: <ConnectionsPage /> },
  { path: 'logs', element: <LogsPage /> },
  { path: 'traces', element: <TracesPage /> },
  { path: 'traces/:id', element: <TraceDetailPage /> },
  { path: 'nodes', element: <NodesPage /> },
  { path: 'nodes/:id/test', element: <NodeTestPage /> },
  { path: 'users', element: <UsersPage /> },
  { path: 'phone', element: <PhonePage /> },
  { path: 'update', element: <UpdatePage /> },
]

/**
 * appRoutes is the whole route tree: the pages outside the app shell, then the shell's.
 * e2e/coverage.json maps each of its paths to the E2E tests covering it (coverage.test.tsx).
 */
export function appRoutes(needsSuperuser = false) {
  return (
    <>
      <Route path="/setup" element={<SetupWizard needsSuperuser={needsSuperuser} />} />
      <Route path="/change-password" element={<ChangePasswordPage />} />
      <Route path="/login" element={<LoginPage />} />
      <Route element={<AppShell />}>{shellRoutes()}</Route>
    </>
  )
}

/** shellRoutes are the pages inside the app shell: member pages at the root, admin under /admin. */
export function shellRoutes() {
  return (
    <>
      <Route path="/" element={<HomeRedirect />} />
      <Route path="/chat" element={<ChatPage />} />
      <Route path="/boards/:id" element={<BoardPage />} />
      <Route path="/devices" element={<DevicesPage />} />
      <Route path="/cameras" element={<CamerasPage />} />
      <Route path="/devices/add" element={<AddDevicePage />} />
      <Route path="/devices/speaker/:id" element={<SpeakerPage />} />
      <Route path="/devices/add/speaker" element={<SpeakerFoundPage />} />
      <Route path="/devices/add/speaker/room" element={<SpeakerRoomPage />} />
      <Route path="/devices/add/smart-home" element={<SmartHomePage />} />
      <Route path="/devices/add/smart-home/rooms" element={<SmartHomeRoomsPage />} />
      <Route path="/devices/add/camera" element={<CameraAddPage />} />
      <Route path="/devices/:id/live" element={<CameraLivePage />} />
      <Route path="/devices/:id/areas" element={<CameraAreasPage />} />
      <Route path="/addons" element={<AddonsPage />} />
      <Route path="/addons/:node/:package" element={<AddonSetupPage />} />
      <Route path="/addon-sign-in" element={<AddonSignInPage />} />
      <Route path="/inbox" element={<InboxPage />} />
      <Route path="/routines" element={<RoutinesPage />} />
      <Route path="/memories" element={<MemoriesPage />} />
      <Route path="/connectors" element={<ConnectorsPage />} />
      {/* Access tokens are part of Use Jarvis in other apps (SIMPLE-SETUP). */}
      <Route path="/access-tokens" element={<Navigate to="/connectors#access-tokens" replace />} />
      <Route path="/privacy" element={<PrivacyPage />} />
      <Route path="/accounts" element={<AccountsPage />} />
      <Route path="/connect" element={<ConnectPick />} />
      <Route path="/connect/google" element={<ConnectAccount key="google" provider="google" />} />
      <Route path="/connect/microsoft" element={<ConnectAccount key="microsoft" provider="microsoft" />} />
      <Route path="/connect/apple" element={<ConnectApple />} />
      <Route path="/connect/other" element={<ConnectOther />} />
      <Route path="/skills" element={<SkillsPage />} />
      <Route path="/phonebook" element={<PhonebookPage />} />
      <Route path="/recent" element={<RecentCommandsPage />} />
      <Route path="/routines/new" element={<RoutineEditPage />} />
      {/* Scheduled errands repeat, so they are Jobs now (docs/SIMPLE-SETUP.md). */}
      <Route path="/routines/errands" element={<Navigate to="/tasks" replace />} />
      <Route path="/routines/:id" element={<RoutineEditPage />} />
      <Route path="/errands" element={<ErrandsPage />} />
      <Route path="/inbox/suppressed" element={<SuppressedSuggestionsPage />} />
      <Route path="/inbox/:id" element={<InboxItemPage />} />
      <Route path="/workflows" element={<WorkflowsPage />} />
      <Route path="/workflows/:id" element={<WorkflowEditPage />} />
      <Route path="/recordings" element={<RecordingsPage />} />
      <Route path="/account" element={<AccountPage />} />
      <Route path="/household" element={<HouseholdPage />} />
      <Route path="/people" element={<PeoplePage />} />
      <Route path="/tasks" element={<TasksPage />} />
      <Route path="/tasks/errand/:id/live" element={<LiveViewPage />} />
      <Route path="/autonomy" element={<AutonomyPage />} />
      <Route path="/call-details" element={<CallDetailsPage />} />
      {/* The household's nodes are Devices and rooms' Advanced section now (SIMPLE-SETUP 5b). */}
      <Route path="/nodes" element={<Navigate to="/devices?advanced=devices" replace />} />
      <Route path="/now-playing" element={<NowPlayingPage />} />
      <Route path="/nodes/:id/data" element={<StoredDataPage />} />
      <Route path="/nodes/:id/tuning" element={<NodeTuningPage />} />
      <Route path="/nodes/:id/fix" element={<NodeFixPage />} />
      {UiGalleryPage && (
        <Route
          path="/dev/ui"
          element={
            <Suspense fallback={null}>
              <UiGalleryPage />
            </Suspense>
          }
        />
      )}
      <Route path="/admin" element={<RequireSuperuser />}>
        <Route index element={<Navigate to="/admin/dashboard" replace />} />
        {adminPages.map((p) => (
          <Route key={p.path} path={p.path} element={p.element} />
        ))}
        <Route path="services" element={<Navigate to="/admin/connections" replace />} />
        <Route path="*" element={<NotFoundPage />} />
      </Route>
      {/* /nodes is the household's (it lands on Devices and rooms' Advanced), not the old admin path. */}
      {adminPages
        .filter((p) => p.path !== 'nodes')
        .map((p) => (
          <Route key={p.path} path={'/' + p.path} element={<ToAdmin />} />
        ))}
      <Route path="/services" element={<ToAdmin to="/admin/connections" />} />
      <Route path="*" element={<NotFoundPage />} />
    </>
  )
}

