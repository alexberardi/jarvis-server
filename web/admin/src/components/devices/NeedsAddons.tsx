import { Link } from 'react-router-dom'
import type { LANKind } from '@/api/devices'
import { buttonStyles, List } from '@/components/ui'
import { addonSearch, kindNames } from '@/lib/deviceSetup'

/** NeedsAddons: a scan found nothing to bring in, so each kind needs the add-on that controls it (N12). */
export default function NeedsAddons({ kinds, superuser }: { kinds: Exclude<LANKind, 'speaker'>[]; superuser: boolean }) {
  return <List label="Add-ons to get">{kinds.map((k) => (
    <li key={k} className="flex flex-wrap items-center gap-3 px-4 py-4">
      <span className="min-w-0 flex-1">
        <span className="block text-subheading">{kindNames[k]}</span>
        <span className="block text-small text-text-muted">{superuser ? 'Install its add-on, then come back and try again.' : 'Ask your household admin to install its add-on.'}</span>
      </span>
      {superuser && <Link className={buttonStyles({ variant: 'primary', size: 'sm' })} to={`/admin/store?q=${encodeURIComponent(addonSearch[k])}`}>Find its add-on</Link>}
    </li>))}</List>
}
