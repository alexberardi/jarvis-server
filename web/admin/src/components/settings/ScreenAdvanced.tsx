import { useMemo, type ReactNode } from 'react'
import { ChevronRight } from 'lucide-react'
import { useSearchParams } from 'react-router-dom'
import { ErrorState, SkeletonList } from '@/components/ui'
import ServiceCard from '@/components/settings/ServiceCard'
import { useAllSettings } from '@/hooks/useSettings'
import { useAuth } from '@/hooks/useAuth'
import { errorMessage } from '@/lib/errors'
import { withoutLabelSettings } from '@/lib/settings'

/**
 * ScreenSettings lists every setting whose `screen` is one of `screens`, narrowed to the keys
 * containing `q`. The settings API answers superusers only, so it renders nothing for others.
 */
export function ScreenSettings({ screens, q = '' }: { screens: string[]; q?: string }) {
  const { state } = useAuth()
  const superuser = Boolean(state.user?.is_superuser)
  const { data, isLoading, isError, error, refetch } = useAllSettings(superuser && screens.length > 0)

  const services = useMemo(() => {
    if (!data) return []
    return withoutLabelSettings(data.services)
      .map((svc) => ({
        ...svc,
        settings: svc.settings.filter((s) => screens.includes(s.screen ?? '') && (!q || s.key.toLowerCase().includes(q))),
      }))
      .filter((svc) => svc.settings.length > 0)
  }, [data, screens, q])

  if (!superuser || screens.length === 0) return null
  if (isLoading) return <SkeletonList rows={3} label="Loading settings" />
  if (isError) return <ErrorState title="Couldn't load settings" message={errorMessage(error)} onRetry={() => refetch()} />
  if (services.length === 0) return <p className="text-small text-text-muted">No settings here.</p>
  return services.map((svc) => <ServiceCard key={svc.service_name} result={svc} defaultExpanded={Boolean(q)} />)
}

/**
 * ScreenAdvanced is a screen's folded Advanced section (docs/SIMPLE-SETUP.md S2, S8): its own
 * technical bits (`children`) and every setting whose `screen` is one of `screens`. It opens when
 * `?advanced=` names one of them; `?q=` then narrows the list to that setting. A screen whose
 * `children` already edit all its settings passes `listed={false}`: it still opens on them. The
 * settings API answers superusers only, so other callers see just `children` (and nothing when there are none).
 */
export default function ScreenAdvanced({
  screens,
  listed = true,
  children,
}: {
  screens: string[]
  listed?: boolean
  children?: ReactNode
}) {
  const { state } = useAuth()
  const [params] = useSearchParams()
  const open = screens.includes(params.get('advanced') ?? '')
  const q = open ? (params.get('q') ?? '').trim().toLowerCase() : ''

  const showSettings = listed && Boolean(state.user?.is_superuser) && screens.length > 0
  if (!children && !showSettings) return null

  return (
    <details open={open} className="group min-w-0 rounded-card border border-border bg-surface" data-testid={`advanced-${screens[0] ?? 'screen'}`}>
      <summary className="flex min-h-12 cursor-pointer list-none items-center gap-2 rounded-card px-4 text-subheading text-text hover:bg-surface-alt [&::-webkit-details-marker]:hidden">
        <ChevronRight size={18} aria-hidden className="shrink-0 text-text-muted transition-transform duration-(--duration-hover) group-open:rotate-90 motion-reduce:transition-none" />
        Advanced
      </summary>
      <div className="space-y-3 border-t border-border p-4">
        {children}
        {showSettings && <ScreenSettings screens={screens} q={q} />}
      </div>
    </details>
  )
}
