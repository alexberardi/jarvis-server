import { useMemo, useState, type ComponentType } from 'react'
import { Link } from 'react-router-dom'
import {
  ArrowUpCircle, Bell, Box, Camera, Globe, House, KeyRound, Lock, Phone, Plug, Puzzle, Radio, Search, SearchX,
  Users, Workflow,
} from 'lucide-react'
import { useAllSettings } from '@/hooks/useSettings'
import { Button, Card, EmptyState, ErrorState, Input, List, ListItem, PageHeader, SkeletonList } from '@/components/ui'
import { errorMessage } from '@/lib/errors'
import { isLabelSetting } from '@/lib/settings'

/** The raw settings page, where search sends a setting whose screen isn't built yet (docs/SIMPLE-SETUP.md, step 7). */
const ALL = '/admin/settings/all'

/** Each settings.Screen* value in plain words (internal/platform/settings/screens.go). */
const SCREEN_LABELS: Record<string, string> = {
  brain: "Jarvis's brain",
  'brain.models': "Jarvis's brain → Models for each job",
  privacy: 'Privacy',
  phone_line: 'Phone line',
  'home.notifications': 'Your home → Notifications',
  cameras: 'Cameras',
  errands: 'Errands',
  devices: 'Devices and rooms',
  routines: 'Routines',
  'home.rules': 'Your home → House rules',
  home: 'Your home',
  accounts: 'Accounts',
  people: 'People',
  updates: 'Updates and health',
}

/** The built screens (path, then the part of the page); search opens a setting's screen with Advanced unfolded (S8). */
const SCREEN_PAGES: Record<string, [string, string?]> = {
  privacy: ['/privacy'],
  accounts: ['/accounts'],
  home: ['/household'],
  'home.rules': ['/household', 'house-rules'],
  'home.notifications': ['/household', 'notifications'],
  people: ['/people'],
  updates: ['/admin/update'],
}

/** Where a search hit opens: its screen with Advanced unfolded on it, else the raw page. */
function hitHref(key: string, screen = ''): string {
  const q = encodeURIComponent(key)
  const page = SCREEN_PAGES[screen]
  if (!page) return `${ALL}?q=${q}`
  return `${page[0]}?advanced=${encodeURIComponent(screen)}&q=${q}${page[1] ? '#' + page[1] : ''}`
}

interface Entry {
  title: string
  description: string
  icon: ComponentType<{ size?: number; 'aria-hidden'?: boolean }>
  /** Today's page; a screen not built yet opens the raw page filtered to its settings. */
  to: string
}

const GROUPS: { title: string; entries: Entry[] }[] = [
  {
    title: 'Jarvis',
    entries: [
      { title: "Jarvis's brain", description: 'The AI that answers, and what it can do', icon: Box, to: '/admin/brain' },
      { title: 'Routines', description: 'What Jarvis does when something happens', icon: Workflow, to: '/routines' },
      { title: 'Errands', description: 'Things Jarvis does on the web for you', icon: Globe, to: '/errands' },
      { title: 'Add-ons', description: 'Extra skills from the store', icon: Puzzle, to: '/addons' },
      { title: 'Use Jarvis in other apps', description: 'Let other apps talk to Jarvis', icon: Plug, to: '/connectors' },
      { title: 'Updates and health', description: 'Keep Jarvis up to date and working', icon: ArrowUpCircle, to: '/admin/update' },
    ],
  },
  {
    title: 'Your household',
    entries: [
      { title: 'Your home', description: 'Its name, where it is and the house rules', icon: House, to: '/household' },
      { title: 'People', description: "Who lives here and who's invited", icon: Users, to: '/people' },
      { title: 'Notifications', description: 'When Jarvis gets your attention', icon: Bell, to: '/household#notifications' },
      { title: 'Privacy', description: 'What Jarvis remembers and shares', icon: Lock, to: '/privacy' },
      { title: 'Accounts', description: 'The sign-ins Jarvis uses for you', icon: KeyRound, to: '/accounts' },
    ],
  },
  {
    title: 'Devices',
    entries: [
      { title: 'Devices and rooms', description: 'Speakers, lights and more, by room', icon: Radio, to: '/devices' },
      { title: 'Cameras', description: 'Doorbells and cameras Jarvis watches', icon: Camera, to: '/cameras' },
      { title: 'Phone line', description: 'Let Jarvis make and take calls', icon: Phone, to: '/admin/phone' },
    ],
  },
]

/** SettingsHomePage is the grouped settings home with search across every setting (S8). */
export default function SettingsHomePage() {
  const { data, isLoading, isError, error, refetch } = useAllSettings()
  const [search, setSearch] = useState('')
  const q = search.trim().toLowerCase()

  const hits = useMemo(() => {
    if (!data || !q) return []
    return data.services.flatMap((svc) =>
      svc.settings.filter((s) => {
        // Internal state is never shown; model-label keys are edited on the brain page only (I4).
        if (s.screen === 'none' || isLabelSetting(svc.service_name, s)) return false
        const label = SCREEN_LABELS[s.screen ?? ''] ?? ''
        return [s.key, s.description ?? '', label].some((t) => t.toLowerCase().includes(q))
      }),
    )
  }, [data, q])

  let results
  if (!q) {
    results = null
  } else if (isLoading) {
    results = <SkeletonList rows={4} label="Loading settings" />
  } else if (isError) {
    results = <ErrorState title="Couldn't load settings" message={errorMessage(error)} onRetry={() => refetch()} />
  } else if (hits.length === 0) {
    results = (
      <EmptyState
        icon={<SearchX size={20} />}
        title="No settings match"
        description="Try another word, or a setting's technical name."
        action={<Button onClick={() => setSearch('')}>Clear search</Button>}
      />
    )
  } else {
    results = (
      <List label="Matching settings">
        {hits.map((s) => (
          <ListItem
            key={s.key}
            title={s.description || s.key}
            description={SCREEN_LABELS[s.screen ?? '']}
            to={hitHref(s.key, s.screen)}
          />
        ))}
      </List>
    )
  }

  return (
    <div className="mx-auto max-w-3xl">
      <PageHeader title="Settings" description="Change how Jarvis works for your home." />

      <div className="relative mb-6">
        <Search size={16} aria-hidden className="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-text-muted" />
        <Input
          type="search"
          aria-label="Search settings"
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          placeholder="Search settings…"
          className="pl-9"
        />
      </div>

      {q ? (
        <Card flush={hits.length > 0}>{results}</Card>
      ) : (
        <div className="space-y-6">
          {GROUPS.map((g) => (
            <section key={g.title} aria-labelledby={`settings-${g.title}`}>
              <h2 id={`settings-${g.title}`} className="mb-2 text-subheading text-text-muted">
                {g.title}
              </h2>
              <Card flush>
                <List>
                  {g.entries.map((e) => (
                    <ListItem
                      key={e.title}
                      title={e.title}
                      description={e.description}
                      leading={<e.icon size={18} aria-hidden />}
                      to={e.to}
                    />
                  ))}
                </List>
              </Card>
            </section>
          ))}
          <p className="text-small text-text-muted">
            <Link to={ALL} className="text-primary underline-offset-2 hover:underline">
              Advanced: every setting
            </Link>
          </p>
        </div>
      )}
    </div>
  )
}
