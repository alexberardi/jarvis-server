import type { ReactNode } from 'react'
import { Button, Card } from '@/components/ui'

/**
 * revealInAdvanced opens the Advanced fold holding (or held by) the element `id` and brings it
 * into view: a screen's Change button jumps to the part of Advanced that changes it.
 */
function revealInAdvanced(id: string) {
  const el = document.getElementById(id)
  const fold = el?.closest('details') ?? el?.querySelector('details')
  if (fold) fold.open = true
  el?.scrollIntoView?.({ block: 'start' })
}

/** SummaryList is a screen's card of one-line answers ("When someone calls · …  Change"). */
export function SummaryList({ label, children }: { label: string; children: ReactNode }) {
  return (
    <Card as="section" flush aria-label={label}>
      <ul className="divide-y divide-border">{children}</ul>
    </Card>
  )
}

/** SummaryRow is one question and its answer in plain words, with the button that changes it. */
export function SummaryRow({ title, children, action }: { title: string; children: ReactNode; action?: ReactNode }) {
  return (
    <li className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 px-4 py-3">
      <div className="min-w-0 flex-1 basis-60">
        <p className="text-subheading text-text">{title}</p>
        <div className="text-small text-pretty text-text-muted">{children}</div>
      </div>
      {action && <div className="shrink-0">{action}</div>}
    </li>
  )
}

/** ChangeButton opens Advanced at `target`, the part that changes `what`. */
export function ChangeButton({ what, target, children = 'Change' }: { what: string; target: string; children?: ReactNode }) {
  return (
    <Button size="sm" aria-label={`${typeof children === 'string' ? children : 'Change'}: ${what}`} onClick={() => revealInAdvanced(target)}>
      {children}
    </Button>
  )
}
