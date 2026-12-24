import { useState, type ReactNode } from 'react'
import { useNavigate } from 'react-router-dom'
import { ChevronDown } from 'lucide-react'
import { cn } from '@/lib/utils'
import Button from './Button'
import Card from './Card'
import Input from './Input'

interface SayItBoxProps {
  /** The field's label, the board's words ("Describe a routine"). */
  label: string
  /** The button ("Make it"). */
  action: string
  /** What the chat message starts with, so Jarvis knows what to make ("Make a routine: "). */
  lead: string
  /** The line under the field: what happens next. */
  hint: string
  /** An example ask for "Or just say it". */
  example: string
}

/**
 * SayItBox is a screen's "describe it" box (docs/SIMPLE-SETUP.md writing rules): chat makes
 * routines, jobs, skills and errands, so the box opens Chat with the message drafted, to send.
 */
export function SayItBox({ label, action, lead, hint, example }: SayItBoxProps) {
  const navigate = useNavigate()
  const [text, setText] = useState('')
  return (
    <Card className="mb-6">
      <form
        className="flex flex-wrap items-end gap-2"
        onSubmit={(e) => {
          e.preventDefault()
          if (text.trim()) void navigate('/chat', { state: { draft: lead + text.trim() } })
        }}
      >
        <Input wrapperClassName="min-w-0 flex-1 basis-60" label={label} value={text} onChange={(e) => setText(e.target.value)} />
        <Button type="submit" variant="primary" disabled={!text.trim()}>
          {action}
        </Button>
      </form>
      <p className="mt-2 text-small text-text-muted">{hint}</p>
      <p className="mt-1 text-small text-text-muted">Or just say it: “{example}”</p>
    </Card>
  )
}

interface AdvancedProps {
  /** What is inside, in a few words ("Step editor, conditions, raw steps"). */
  summary: string
  children: ReactNode
  className?: string
  /** Open from the start (the step editor of a routine built with it). */
  open?: boolean
}

/** Advanced is a screen's fold for everything technical, closed until opened. */
export function Advanced({ summary, children, className, open }: AdvancedProps) {
  return (
    <details className={cn('group', className)} open={open}>
      <summary className="flex min-h-10 cursor-pointer list-none items-center gap-2 rounded-control text-small text-text-muted hover:text-text [&::-webkit-details-marker]:hidden">
        <ChevronDown size={14} aria-hidden className="transition-transform duration-(--duration-hover) group-open:rotate-180 motion-reduce:transition-none" />
        <span>
          <span className="font-medium text-text">Advanced</span> · {summary}
        </span>
      </summary>
      <div className="mt-2 space-y-3">{children}</div>
    </details>
  )
}
