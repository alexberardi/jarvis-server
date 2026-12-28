import { useId, useState } from 'react'
import { Link } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { Check, Clock, Lock } from 'lucide-react'
import { getSetupChecklist } from '@/api/household'
import PhoneSignInQR from '@/components/setup/PhoneSignInQR'
import { checklist } from '@/components/setup/checklist'
import { Button, Card, CardHeader, Dialog, buttonStyles } from '@/components/ui'
import { useAuth } from '@/hooks/useAuth'
import { USER_LOCAL_PREFIX } from '@/lib/session'
import { cn } from '@/lib/utils'

const hiddenKey = (user: number) => `${USER_LOCAL_PREFIX}checklist-hidden:${user}`

function readHidden(key: string): boolean {
  try {
    return localStorage.getItem(key) === '1'
  } catch {
    return false
  }
}

/**
 * ChecklistCard is Get more out of Jarvis (S4), the home page's top card: what left the first
 * run, each with its way in, until the user hides it. jarvisd keeps the steps' states (the phone
 * shows the same); hiding is kept in this browser.
 */
export default function ChecklistCard() {
  const id = useId()
  const { state, activeHouseholdId: hh } = useAuth()
  const key = hiddenKey(state.user?.id ?? 0)
  const [hidden, setHidden] = useState(() => readHidden(key))
  const [showCode, setShowCode] = useState(false)
  const steps = useQuery({
    queryKey: ['household', hh, 'setup-checklist'],
    queryFn: () => getSetupChecklist(hh!),
    enabled: !!hh && !hidden,
    retry: false,
  })

  if (hidden || !steps.data) return null
  const list = checklist(steps.data)
  if (list.done === list.total) return null

  function hide() {
    try {
      localStorage.setItem(key, '1')
    } catch {
      // Storage blocked: hidden until the page reloads.
    }
    setHidden(true)
  }

  return (
    <Card as="section" aria-labelledby={id} flush className="overflow-hidden">
      <CardHeader
        id={id}
        title="Get more out of Jarvis"
        description={`${list.done} of ${list.total} done`}
        className="mb-1 px-4 pt-4 md:px-5 md:pt-5"
      />
      <ul className="divide-y divide-border">
        {list.items.map((it) => (
          <li key={it.id} className="flex items-center gap-3 px-4 py-3 md:px-5">
            <span
              className={cn(
                'flex size-6 shrink-0 items-center justify-center rounded-full border-2',
                it.done ? 'border-success bg-success text-surface' : 'border-text-muted text-text-muted',
              )}
            >
              {it.done && <Check size={14} strokeWidth={3} aria-hidden />}
              {it.locked && <Lock size={12} aria-hidden />}
              {it.waiting && <Clock size={12} aria-hidden />}
              <span className="sr-only">{it.done ? 'Done' : it.locked ? 'Not yet available' : it.waiting ? 'Waiting' : 'Not done'}</span>
            </span>
            <div className="min-w-0 flex-1">
              <p className={cn('text-body font-medium', it.done || it.locked || it.waiting ? 'text-text-muted' : 'text-text')}>{it.name}</p>
              <p className="text-small text-text-muted">{it.line2}</p>
            </div>
            {it.cta &&
              (it.to ? (
                <Link to={it.to} className={buttonStyles({ size: 'sm', className: 'shrink-0' })}>
                  {it.cta}
                </Link>
              ) : (
                <Button size="sm" className="shrink-0" onClick={() => setShowCode(true)}>
                  {it.cta}
                </Button>
              ))}
          </li>
        ))}
      </ul>
      <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border px-4 py-3 md:px-5">
        <p className="text-small text-text-muted">Each one is also under Settings, so nothing is lost if you hide this.</p>
        <Button size="sm" variant="ghost" className="-mx-3" onClick={hide}>
          Hide for now
        </Button>
      </div>
      <Dialog
        open={showCode}
        onClose={() => setShowCode(false)}
        title="Get Jarvis on your phone"
        description="Scan this with your phone's camera. It opens the Jarvis app already signed in."
      >
        <div className="flex justify-center">{showCode && <PhoneSignInQR />}</div>
      </Dialog>
    </Card>
  )
}
