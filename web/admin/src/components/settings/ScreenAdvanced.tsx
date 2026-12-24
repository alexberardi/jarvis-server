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
 * ScreenAdvanced is a screen's folded Advanced section (docs/SIMPLE-SETUP.md S2, S8): its own
 * technical bits (`children`) and every setting whose `screen` is one of `screens`. It opens when
 * `?advanced=` names one of them; `?q=` then narrows the list to that setting. The settings API
 * answers superusers only, so other callers see just `children` (and nothing when there are none).
 */
export default function ScreenAdvanced({ screens, children }: { screens: string[]; children?: ReactNode }) {
  const { state } = useAuth()
  const superuser = Boolean(state.user?.is_superuser)
  const [params] = useSearchParams()
  const open = screens.includes(params.get('advanced') ?? '')
  const q = open ? (params.get('q') ?? '').trim().toLowerCase() : ''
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

  const showSettings = superuser && screens.length > 0
  if (!children && !showSettings) return null

  return (
    <details open={open} className="group min-w-0 rounded-card border border-border bg-surface" data-testid={`advanced-${screens[0] ?? 'screen'}`}>
      <summary className="flex min-h-12 cursor-pointer list-none items-center gap-2 rounded-card px-4 text-subheading text-text hover:bg-surface-alt [&::-webkit-details-marker]:hidden">
        <ChevronRight size={18} aria-hidden className="shrink-0 text-text-muted transition-transform duration-(--duration-hover) group-open:rotate-90 motion-reduce:transition-none" />
        Advanced
      </summary>
      <div className="space-y-3 border-t border-border p-4">
        {children}
        {showSettings &&
          (isLoading ? (
            <SkeletonList rows={3} label="Loading settings" />
          ) : isError ? (
            <ErrorState title="Couldn't load settings" message={errorMessage(error)} onRetry={() => refetch()} />
          ) : services.length === 0 ? (
            <p className="text-small text-text-muted">No settings here.</p>
          ) : (
            services.map((svc) => <ServiceCard key={svc.service_name} result={svc} defaultExpanded={Boolean(q)} />)
          ))}
      </div>
    </details>
  )
}
