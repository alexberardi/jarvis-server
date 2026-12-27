/** The setup wizard's steps and where it resumes (pure, so the page file only exports a component). */

/** S4 (docs/SIMPLE-SETUP.md): You → Jarvis's brain → Your home → What Jarvis can do → Get the Jarvis agent → Say hi. */
export const STEPS = ['you', 'brain', 'home', 'can', 'agent', 'hi'] as const
export type Step = (typeof STEPS)[number]

export const TITLES: Record<Step, string> = {
  you: 'You',
  brain: "Jarvis's brain",
  home: 'Your home',
  can: 'What Jarvis can do',
  agent: 'Get the Jarvis agent',
  hi: 'Say hi',
}

/** Where a reload resumes (this tab only): the steps after Account need the session it made. */
export const STEP_STORAGE_KEY = 'jarvis-admin:setup-step'

function savedStep(): Step | null {
  try {
    const s = sessionStorage.getItem(STEP_STORAGE_KEY)
    return STEPS.includes(s as Step) ? (s as Step) : null
  } catch {
    return null
  }
}

export function saveStep(s: Step | null): void {
  try {
    if (s) sessionStorage.setItem(STEP_STORAGE_KEY, s)
    else sessionStorage.removeItem(STEP_STORAGE_KEY)
  } catch {
    // Storage blocked: a reload starts over, which is safe.
  }
}

export const idx = (s: Step) => STEPS.indexOf(s)

/** isResumable: a step the server may record and resume at (Jarvis's brain on). */
export function isResumable(s: Step | null): s is Step {
  return s !== null && idx(s) >= idx('brain')
}

/** 'server': signed in with nothing saved in this tab, so the install decides (A10 F9). */
export type Initial = Step | 'server' | null

/**
 * initialStep picks where the wizard opens. Before the first superuser exists it is You. Once
 * signed in, a reload resumes where this tab was, never before Jarvis's brain; a new tab or browser asks the server ('server'), which knows whether
 * the wizard was finished and how far the install got.
 */
export function initialStep(needsSuperuser: boolean, signedIn: boolean): Initial {
  const saved = savedStep()
  if (!signedIn) {
    if (!needsSuperuser) return null
    return 'you'
  }
  if (saved && idx(saved) >= idx('brain')) return saved
  if (saved || needsSuperuser) return 'brain'
  return 'server'
}

/** serverStep turns /api/setup/state's setup_step into a step; null when setup is finished. */
export function serverStep(step: string | undefined): Step | null {
  return step && STEPS.includes(step as Step) && idx(step as Step) >= idx('brain') ? (step as Step) : null
}
