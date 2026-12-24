import { useEffect, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import { Download, Package, PackageOpen, Search } from 'lucide-react'
import { Link, useSearchParams } from 'react-router-dom'
import { browseStore } from '@/api/store'
import type { StorePackage } from '@/api/store'
import InstallDialog from '@/components/store/InstallDialog'
import StorePicker from '@/components/store/StorePicker'
import { Badge, Banner, Button, Card, CardHeader, EmptyState, ErrorState, Input, List, PageHeader, SkeletonList } from '@/components/ui'
import ScreenAdvanced from '@/components/settings/ScreenAdvanced'
import { useAuth } from '@/hooks/useAuth'
import { useBundle } from '@/hooks/useBundle'
import { usePantryStore } from '@/hooks/usePantryStore'
import { errorMessage } from '@/lib/errors'

/** pantryOff: cc's 403 for a household with the Pantry switched off. */
function pantryOff(err: unknown): boolean {
  return isAxiosError(err) && (err.response?.data as { code?: string } | undefined)?.code === 'pantry_disabled'
}

/**
 * StorePage is the Pantry for the active household (decision 2026-10-30-admin-store-page): browse,
 * install a package on the nodes the admin picks, and keep a default bundle that installs together.
 * Nothing installs on its own; a new node gets its packages from here.
 */
export default function StorePage() {
  const { households, activeHouseholdId: hh } = useAuth()
  // ?q= opens the store searched, e.g. from "Add to your home" for a kind's add-on.
  const [params] = useSearchParams()
  const [q, setQ] = useState(params.get('q') ?? '')
  const [term, setTerm] = useState(q.trim())
  // Ask Pantry once typing pauses, not on every key.
  useEffect(() => {
    const t = setTimeout(() => setTerm(q.trim()), 300)
    return () => clearTimeout(t)
  }, [q])
  const [installing, setInstalling] = useState<{ names: string[]; label: string } | null>(null)
  const household = households.find((h) => h.id === hh)

  const pantry = usePantryStore()
  const list = useQuery({
    queryKey: ['store', hh, pantry.storeId, term],
    queryFn: () => browseStore(hh, term, pantry.storeId),
    enabled: !!hh && pantry.ready,
  })
  const { bundle, canEdit } = useBundle()
  const items = list.data ?? []
  const nameOf = (n: string) => items.find((p) => p.command_name === n)?.display_name || n
  const [category, setCategory] = useState('')
  const categories = [...new Set(items.flatMap((p) => p.categories ?? []))].sort()
  // A category the search left no add-on in shows them all again.
  const active = categories.includes(category) ? category : ''
  const shown = active ? items.filter((p) => p.categories?.includes(active)) : items

  if (!hh) {
    return (
      <div className="mx-auto max-w-3xl">
        <PageHeader title="Get add-ons" />
        <EmptyState icon={<Package size={20} />} title="You aren't in a household" description="Add-ons work on a household's speakers." />
      </div>
    )
  }

  return (
    <div className="mx-auto max-w-3xl space-y-4">
      <PageHeader
        title="Get add-ons"
        description={`Extra things Jarvis can do for ${household?.name ?? 'your home'}. Each one works only on the speakers you choose.`}
      />

      {pantryOff(list.error) ? (
        <Banner
          tone="warning"
          title="The Pantry is turned off for this household"
          actions={
            <Link to="/account" className="text-small font-medium text-primary underline underline-offset-2">
              Turn it on in Account
            </Link>
          }
        />
      ) : (
        <>
          <Input
            type="search"
            aria-label="Search add-ons"
            placeholder="Search add-ons"
            value={q}
            onChange={(e) => setQ(e.target.value)}
          />
          {categories.length > 1 && (
            <div role="group" aria-label="Categories" className="flex flex-wrap gap-2">
              {['', ...categories].map((c) => (
                <Button key={c || 'all'} size="sm" className="rounded-pill" variant={active === c ? 'primary' : 'secondary'} aria-pressed={active === c} onClick={() => setCategory(c)}>
                  {c ? c.charAt(0).toUpperCase() + c.slice(1) : 'All'}
                </Button>
              ))}
            </div>
          )}

          <Card flush className="overflow-hidden">
            {list.isError ? (
              <ErrorState
                title="Couldn't load the add-ons"
                message={errorMessage(list.error, 'Check your connection and try again.')}
                onRetry={() => list.refetch()}
              />
            ) : list.isPending ? (
              <SkeletonList rows={4} label="Loading add-ons" />
            ) : shown.length === 0 ? (
              <EmptyState
                icon={<Search size={20} />}
                title={term ? 'No add-ons match' : `${pantry.storeId ? pantry.store?.name : 'The store'} has no add-ons`}
              />
            ) : (
              <List label="Add-ons">
                {shown.map((p) => (
                  <PackageRow
                    key={p.command_name}
                    pkg={p}
                    onInstall={() => setInstalling({ names: [p.command_name], label: p.display_name || p.command_name })}
                  />
                ))}
              </List>
            )}
          </Card>

          <ScreenAdvanced screens={[]}>
            <p className="text-small text-text-muted">Which store to get add-ons from, and the bundle every new speaker gets.</p>
            <StorePicker {...pantry} />
            <Card as="section" aria-labelledby="store-bundle">
              <CardHeader
                id="store-bundle"
                title="Default bundle"
                icon={<PackageOpen size={18} />}
                description="The add-ons a new speaker usually needs, got together."
                actions={
                  <Button
                    variant="primary"
                    icon={<Download size={16} aria-hidden />}
                    disabled={bundle.length === 0}
                    onClick={() => setInstalling({ names: bundle, label: 'the default bundle' })}
                  >
                    Get the bundle
                  </Button>
                }
                className="mb-3"
              />
              {bundle.length ? (
                <ul className="flex flex-wrap gap-2" aria-label="In the bundle">
                  {bundle.map((n) => (
                    <li key={n}>
                      <Badge tone="primary">{nameOf(n)}</Badge>
                    </li>
                  ))}
                </ul>
              ) : (
                <p className="text-small text-text-muted">
                  {canEdit ? 'Empty. Turn on “In the bundle” under Advanced on an add-on’s page.' : 'Empty. A household admin chooses what goes in it.'}
                </p>
              )}
            </Card>

          </ScreenAdvanced>
        </>
      )}

      {installing && (
        <InstallDialog
          names={installing.names}
          label={installing.label}
          householdId={hh}
          store={pantry.storeId ? pantry.store : undefined}
          onClose={() => setInstalling(null)}
        />
      )}
    </div>
  )
}

interface PackageRowProps {
  pkg: StorePackage
  onInstall: () => void
}

function PackageRow({ pkg, onInstall }: PackageRowProps) {
  const name = pkg.display_name || pkg.command_name
  return (
    <li className="flex flex-col gap-3 px-4 py-3 sm:flex-row sm:items-center" data-testid={`package-${pkg.command_name}`}>
      <Link
        to={`/admin/store/${encodeURIComponent(pkg.command_name)}`}
        className="group block min-w-0 flex-1 rounded-control"
      >
        <p className="text-subheading text-text group-hover:underline group-hover:underline-offset-2">{name}</p>
        <p className="mt-0.5 line-clamp-2 text-small text-text-muted">{pkg.description}</p>
      </Link>
      <Button size="sm" className="shrink-0 self-start sm:self-center" icon={<Download size={16} aria-hidden />} onClick={onInstall} aria-label={`Get ${name}`}>
        Get
      </Button>
    </li>
  )
}
