/**
 * Get more out of Jarvis (S4): what left the first run, as the home page's checklist. Pure, so
 * the card and its tests share it. The phone and the inbox have no signal on the web yet, so
 * they never tick here; the voice item stays locked, and last, until a node or agent exists.
 */

export type ChecklistId = 'phone' | 'family' | 'inbox' | 'speaker' | 'computer' | 'voice'

export interface ChecklistItem {
  id: ChecklistId
  name: string
  line2: string
  done: boolean
  locked: boolean
  /** The button; none when the item is done or locked. */
  cta?: string
  /** Where the button goes; the phone's button opens the sign-in code instead. */
  to?: string
}

export interface ChecklistFacts {
  /** node_kind of every node in the household: "desktop" for the agent, null for a speaker. */
  nodeKinds: (string | null | undefined)[]
  /** How many people are in the household. */
  members: number
}

type Def = Omit<ChecklistItem, 'done' | 'locked'> & { done?: boolean; locked?: boolean; doneLine?: string }

export function checklist({ nodeKinds, members }: ChecklistFacts): { items: ChecklistItem[]; done: number; total: number } {
  const speaker = nodeKinds.some((k) => k !== 'desktop')
  const computer = nodeKinds.includes('desktop')
  const hears = nodeKinds.length > 0
  const defs: Def[] = [
    {
      id: 'phone',
      name: 'Get Jarvis on your phone',
      line2: 'Scan a code with your phone’s camera and the app opens signed in.',
      cta: 'Show code',
    },
    {
      id: 'family',
      name: 'Invite your family',
      line2: 'Each person gets their own reminders, calendar and voice. 1 minute.',
      cta: 'Invite',
      to: '/household',
      done: members > 1,
      doneLine: `${members} people in your home`,
    },
    {
      id: 'inbox',
      name: 'Connect your inbox and calendar',
      line2: 'Sign in with Google, Apple or Microsoft. 2 minutes.',
      cta: 'Connect',
      to: '/connectors',
    },
    {
      id: 'speaker',
      name: 'Talk to Jarvis from any room',
      line2: 'Set up a Jarvis speaker, or use an old phone or tablet. 5 minutes.',
      cta: 'Set up',
      to: '/devices/add',
      done: speaker,
      doneLine: 'A speaker is set up',
    },
    {
      id: 'computer',
      name: 'Let Jarvis help on this computer',
      line2: 'Open apps, fill in forms and browse for you. 3 minutes.',
      cta: 'Install',
      to: '/nodes',
      done: computer,
      doneLine: 'Jarvis is on a computer in your home',
    },
    hears
      ? {
          id: 'voice',
          name: 'Teach Jarvis everyone’s voice',
          line2: 'Each person says a few sentences on a speaker or computer, so Jarvis knows who’s asking.',
          cta: 'Open',
          to: '/nodes',
        }
      : {
          id: 'voice',
          name: 'Teach Jarvis everyone’s voice',
          line2: 'Opens once a speaker or this computer can hear the room, so Jarvis knows who’s asking.',
          locked: true,
        },
  ]
  const items = defs.map(({ doneLine, done = false, locked = false, ...d }): ChecklistItem => {
    if (done) return { id: d.id, name: d.name, line2: doneLine ?? d.line2, done, locked }
    if (locked) return { id: d.id, name: d.name, line2: d.line2, done, locked }
    return { ...d, done, locked }
  })
  return { items, done: items.filter((i) => i.done).length, total: items.length }
}
