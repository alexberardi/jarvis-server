/**
 * The brain cards (docs/SIMPLE-SETUP.md S3): which card a label runs on, and the labels write a
 * picked card makes. Pure, so the brain page, the first run (#66) and tests share it.
 */
import type { BrainCheck } from '@/api/brain'
import type { Label, LabelConfig, LabelUpdate } from '@/api/llm'

export type CardId = 'claude' | 'chatgpt' | 'gemini' | 'local' | 'other'

export interface BrainCard {
  id: CardId
  name: string
  line: string
  /** The card takes an API key (the three cloud cards). */
  cloud: boolean
}

/** CARDS in display order; the cloud ids match the server's presets (brainpresets.Cloud). */
export const CARDS: BrainCard[] = [
  { id: 'claude', name: 'Claude', line: 'By Anthropic. Paste a key and go.', cloud: true },
  { id: 'chatgpt', name: 'ChatGPT', line: 'By OpenAI. Paste a key and go.', cloud: true },
  { id: 'gemini', name: 'Gemini', line: 'By Google. Paste a key and go.', cloud: true },
  { id: 'local', name: 'On this computer', line: 'Free and private. Nothing leaves your home.', cloud: false },
  { id: 'other', name: 'Another computer', line: 'Already run Ollama or a similar server? Point Jarvis at it.', cloud: false },
]

export function cardOf(id: CardId): BrainCard {
  return CARDS.find((c) => c.id === id)!
}

const CLOUD_HOSTS: [string, CardId][] = [
  ['api.anthropic.com', 'claude'],
  ['api.openai.com', 'chatgpt'],
  ['generativelanguage.googleapis.com', 'gemini'],
]

/** brainOf reads which card a label's config runs on; null when it runs nothing. */
export function brainOf(c: LabelConfig | undefined): BrainCard | null {
  if (!c) return null
  if (c.engine === 'local') return c.model ? cardOf('local') : null
  if (c.engine !== 'remote' || !c.remote_url) return null
  let host = ''
  try {
    host = new URL(c.remote_url).hostname
  } catch {
    // A URL the server took but the browser can't parse is still another computer.
  }
  return cardOf(CLOUD_HOSTS.find(([h]) => host === h)?.[1] ?? 'other')
}

function contextOf(check: BrainCheck, model: string, fallback: number): number {
  return check.models?.find((m) => m.id === model)?.context || fallback
}

/**
 * cloudLabels is a cloud card's write: live runs the picked model, background (working on its
 * own) the provider's cheaper one, both with the key. remote_app_id is cleared: it belongs to a
 * remote that is another jarvisd.
 */
export function cloudLabels(check: BrainCheck, model: string, key: string, presetContext: number): Partial<Record<Label, LabelUpdate>> {
  const background = check.background_model || model
  // The three cloud providers' current models all read pictures (S3: the card fills in the rest).
  const common = { engine: 'remote', remote_url: check.url ?? '', remote_api: check.api ?? 'auto', remote_api_key: key, remote_app_id: '', remote_vision: true }
  return {
    live: { ...common, remote_model: model, context: contextOf(check, model, presetContext) },
    background: { ...common, remote_model: background, context: contextOf(check, background, presetContext) },
  }
}

/**
 * otherLabels is "Another computer": live runs the picked model there and background shares it.
 * The key is cleared, so a cloud key never goes to a computer on the network.
 */
export function otherLabels(check: BrainCheck, model: string): Partial<Record<Label, LabelUpdate>> {
  return {
    live: {
      engine: 'remote',
      remote_url: check.url ?? '',
      remote_api: check.api ?? 'auto',
      remote_model: model,
      remote_api_key: '',
      remote_app_id: '',
      // Unknown model there: pictures stay off until the user turns them on.
      remote_vision: false,
      context: contextOf(check, model, 0),
    },
    background: { engine: 'shared' },
  }
}

/** money reads a monthly estimate in dollars ("under $1" below a dollar). */
export function money(usd: number): string {
  if (usd < 1) return 'under $1'
  return new Intl.NumberFormat('en-US', { style: 'currency', currency: 'USD', maximumFractionDigits: 0 }).format(usd)
}
