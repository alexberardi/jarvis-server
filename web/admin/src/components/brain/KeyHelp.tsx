import { ClipboardPaste, CreditCard, KeyRound, LogIn, type LucideIcon } from 'lucide-react'
import { Dialog, buttonStyles } from '@/components/ui'
import type { CardId } from './brain'

type CloudId = Extract<CardId, 'claude' | 'chatgpt' | 'gemini'>

interface Help {
  /** What the person signs in to, in the button's words. */
  site: string
  note: string
  steps: [LucideIcon, string][]
}

/**
 * HELP is each cloud card's How to get a key (docs/SIMPLE-SETUP.md N6, Step2-KeyHelp): four plain
 * steps and the note on paying. The key page's address comes from the server (key_url).
 */
const HELP: Record<CloudId, Help> = {
  claude: {
    site: 'Open the Claude Console',
    note: 'Paying for a key is separate from a Claude.ai subscription: you buy a little credit up front, and Jarvis uses it as you go.',
    steps: [
      [LogIn, 'Open the Claude Console and sign in, or make an account. It is separate from the Claude app.'],
      [CreditCard, 'Go to Billing and add credit. $5 lasts most homes a month or more.'],
      [KeyRound, 'Go to API keys and choose Create key. Call it "Jarvis".'],
      [ClipboardPaste, 'Copy the key (it starts with sk-ant-) and paste it here. It is shown only once.'],
    ],
  },
  chatgpt: {
    site: 'Open the OpenAI platform',
    note: 'Paying for a key is separate from a ChatGPT Plus subscription: you buy a little credit up front, and Jarvis uses it as you go.',
    steps: [
      [LogIn, 'Open the OpenAI platform and sign in with your ChatGPT account, or make one.'],
      [CreditCard, 'Go to Billing and add credit. $5 lasts most homes a month or more.'],
      [KeyRound, 'Go to API keys and choose Create new secret key. Call it "Jarvis".'],
      [ClipboardPaste, 'Copy the key (it starts with sk-) and paste it here. It is shown only once.'],
    ],
  },
  gemini: {
    site: 'Open Google AI Studio',
    note: 'Gemini has a free tier with daily limits. On the free tier Google may use what you send to improve its products; turning on billing stops that.',
    steps: [
      [LogIn, 'Open Google AI Studio and sign in with your Google account.'],
      [KeyRound, 'Choose Create API key. If it asks for a project, let it make one.'],
      [CreditCard, 'Optional: turn on billing for higher limits and more privacy.'],
      [ClipboardPaste, 'Copy the key and paste it here.'],
    ],
  },
}

/** KeyHelp is the How to get a key popup for one cloud card. */
export default function KeyHelp({
  open,
  onClose,
  card,
  name,
  keyUrl,
}: {
  open: boolean
  onClose: () => void
  card: CardId
  name: string
  keyUrl?: string
}) {
  const help = HELP[card as CloudId]
  if (!help) return null
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={`How to get a ${name} key`}
      description={`About 3 minutes. A key is like a password that lets Jarvis use your ${name} account.`}
      footer={
        keyUrl && (
          // A new tab, so this page and the key typed so far stay put.
          <a href={keyUrl} target="_blank" rel="noopener noreferrer" className={buttonStyles({ variant: 'primary' })}>
            {help.site}
          </a>
        )
      }
    >
      <ol className="space-y-3">
        {help.steps.map(([Icon, text], i) => (
          <li key={i} className="flex items-start gap-3">
            {/* shortcut: an icon stands in for a picture of the provider's page; swap in screenshots when we have them. */}
            <span aria-hidden className="flex size-14 shrink-0 flex-col items-center justify-center gap-0.5 rounded-card bg-primary-soft text-primary">
              <Icon size={20} />
              <span className="text-small font-semibold">{i + 1}</span>
            </span>
            <span className="pt-1 text-body text-text">{text}</span>
          </li>
        ))}
      </ol>
      <p className="mt-4 rounded-card bg-surface-alt p-3 text-small text-text-muted">{help.note}</p>
      <p className="mt-2 text-small text-text-muted">Jarvis keeps the key on this computer and never shows it again.</p>
    </Dialog>
  )
}
