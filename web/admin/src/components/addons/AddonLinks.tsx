import { Link } from 'react-router-dom'
import { addonPath } from '@/api/addonSetup'
import { buttonStyles, Skeleton } from '@/components/ui'
import { useAuth } from '@/hooks/useAuth'
import { useInstalledAddons } from '@/hooks/useInstalledAddons'

interface AddonLinksProps {
  addon: { pkg: string; name: string }
  /** Values its page starts with. Never a password. */
  prefill?: Record<string, string>
  /** The button's words, "Set up Email" unless given. */
  label?: string
  primary?: boolean
}

/**
 * AddonLinks opens an add-on's Secrets page, wherever else its setup comes up: one button per
 * device that has it, or how to get it.
 */
export default function AddonLinks({ addon, prefill, label = `Set up ${addon.name}`, primary }: AddonLinksProps) {
  const { state } = useAuth()
  const { addons, offline, isLoading } = useInstalledAddons()
  const on = addons.filter((a) => a.name === addon.pkg)
  if (isLoading) return <Skeleton className="h-9 w-32" />
  if (on.length > 0) {
    return (
      <div className="flex flex-wrap gap-2">
        {on.map((a) => (
          <Link
            key={a.node.node_id}
            className={buttonStyles({ size: 'sm', variant: primary ? 'primary' : undefined })}
            to={addonPath(a.node.node_id, a.name)}
            state={prefill ? { prefill } : undefined}
          >
            {on.length > 1 ? `${label} on ${a.nodeName}` : label}
          </Link>
        ))}
      </div>
    )
  }
  return (
    <p className="text-small text-text-muted">
      {offline.length > 0 ? `The ${addon.name} add-on isn’t on any device that is online now. ` : ''}
      {state.user?.is_superuser ? (
        <Link className="text-text underline" to={`/admin/store/${addon.pkg}`}>
          Get the {addon.name} add-on
        </Link>
      ) : (
        `Ask whoever set up Jarvis to add the ${addon.name} add-on.`
      )}
    </p>
  )
}
