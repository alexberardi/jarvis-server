import { Star } from 'lucide-react'
import type { StarType } from '@/api/boards'
import { useStar } from '@/hooks/useBoards'
import { cn } from '@/lib/utils'

/** StarButton adds a device, routine or scene to the user's Favorites board, or takes it off. */
export default function StarButton({ hh, type, id, name }: { hh: string; type: StarType; id: string; name: string }) {
  const star = useStar(hh, type, id)
  return (
    <button
      type="button"
      aria-pressed={star.starred}
      aria-label={star.starred ? `Remove ${name} from Favorites` : `Add ${name} to Favorites`}
      disabled={!star.ready || star.busy}
      onClick={star.toggle}
      className="press inline-flex size-10 shrink-0 items-center justify-center rounded-control text-text-muted hover:bg-surface-alt hover:text-text disabled:opacity-50"
    >
      <Star size={18} aria-hidden className={cn(star.starred && 'fill-current text-primary')} />
    </button>
  )
}
