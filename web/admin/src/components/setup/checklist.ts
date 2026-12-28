/**
 * Get more out of Jarvis (S4): what left the first run, as the home page's checklist. jarvisd
 * keeps each step's state (GET …/setup-checklist, docs/SETUP-PARITY.md build item 5) so the web
 * and the phone agree; this file only words it. Pure, so the card and its tests share it.
 */

export type ChecklistId = 'phone' | 'family' | 'inbox' | 'speaker' | 'computer' | 'voice'

/** One step as jarvisd sends it. family carries the member count; a waiting computer its name. */
export interface ChecklistStep {
  id: ChecklistId
  state: 'done' | 'todo' | 'locked' | 'waiting'
  count?: number
  name?: string
}

export interface ChecklistState {
  items: ChecklistStep[]
  done: number
  total: number
}

export interface ChecklistItem {
  id: ChecklistId
  name: string
  line2: string
  done: boolean
  locked: boolean
  waiting: boolean
  /** The button; none when the item is done, locked or waiting. */
  cta?: string
  /** Where the button goes; the phone's button opens the sign-in code instead. */
  to?: string
}

interface Words {
  name: string
  line2: string
  cta?: string
  to?: string
  doneLine: (s: ChecklistStep) => string
  lockedLine?: string
}

const WORDS: Record<ChecklistId, Words> = {
  phone: {
    name: 'Get Jarvis on your phone',
    line2: 'Scan a code with your phone’s camera and the app opens signed in.',
    cta: 'Show code',
    doneLine: () => 'Jarvis is on your phone',
  },
  family: {
    name: 'Invite your family',
    line2: 'Each person gets their own reminders, calendar and voice. 1 minute.',
    cta: 'Invite',
    to: '/household',
    doneLine: (s) => `${s.count} people in your home`,
  },
  inbox: {
    name: 'Connect your inbox and calendar',
    line2: 'Sign in with Google, Apple or Microsoft. 2 minutes.',
    cta: 'Connect',
    to: '/connect',
    doneLine: () => 'Your inbox and calendar are connected',
  },
  speaker: {
    name: 'Talk to Jarvis from any room',
    line2: 'Set up a Jarvis speaker, or use an old phone or tablet. 5 minutes.',
    cta: 'Set up',
    to: '/devices/add',
    doneLine: () => 'A speaker is set up',
  },
  computer: {
    name: 'Let Jarvis help on this computer',
    line2: 'Open apps, fill in forms and browse for you. 3 minutes.',
    cta: 'Install',
    to: '/nodes',
    doneLine: () => 'Jarvis is on a computer in your home',
  },
  voice: {
    name: 'Teach Jarvis everyone’s voice',
    line2: 'Each person says a few sentences on a speaker or computer, so Jarvis knows who’s asking.',
    cta: 'Open',
    to: '/nodes',
    doneLine: () => 'Jarvis knows everyone’s voice',
    lockedLine: 'Opens once a speaker or this computer can hear the room, so Jarvis knows who’s asking.',
  },
}

export function checklist(s: ChecklistState): { items: ChecklistItem[]; done: number; total: number } {
  const items = s.items
    .filter((st) => st.id in WORDS) // a step this build has no words for yet
    .map((st): ChecklistItem => {
      const w = WORDS[st.id]
      const base = { id: st.id, name: w.name, done: false, locked: false, waiting: false }
      switch (st.state) {
        case 'done':
          return { ...base, line2: w.doneLine(st), done: true }
        case 'locked':
          return { ...base, line2: w.lockedLine ?? w.line2, locked: true }
        case 'waiting':
          return { ...base, line2: `Waiting for ${st.name} to come online`, waiting: true }
        default:
          return { ...base, line2: w.line2, cta: w.cta, to: w.to }
      }
    })
  return { items, done: s.done, total: s.total }
}
