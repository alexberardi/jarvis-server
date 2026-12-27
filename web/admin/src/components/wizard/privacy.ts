/**
 * The privacy choices the setup wizard asks about (AD3a, install ID8; What Jarvis can do, S4): every
 * feature that sends data off this machine or keeps personal data on it, with one plain line on
 * what it does for you and a longer one on what leaves the box.
 *
 * First run starts web search and the reader proxy off (they see what your household looks up
 * and reads) and everything else on (firstRunOn); the step shows every switch before Next writes
 * them. Values are the install-wide defaults (`PUT /api/settings/{service}/{key}`); households can
 * still change their own from Privacy or the app.
 */
import type { ServiceSettingsResult, SettingResponse } from '@/types/settings'

export interface PrivacyToggle {
  service: string
  key: string
  title: string
  /** One line for anyone: what it does for you (no hosts or jargon). */
  plain: string
  /** What leaves the box (offBox) or what is kept on it (local). */
  what: string
  offBox: boolean
  /** Where What Jarvis can do starts it when nothing is stored yet. */
  firstRunOn: boolean
}

export const PRIVACY_TOGGLES: PrivacyToggle[] = [
  {
    service: 'cc',
    key: 'web_search.enabled',
    title: 'Web search',
    plain: 'Looks things up on the internet when you ask about news, facts or places.',
    what: 'What you ask Jarvis to look up is sent to a web search engine, and the pages it reads are fetched from the internet.',
    offBox: true,
    firstRunOn: false,
  },
  {
    service: 'cc',
    key: 'web_scraping.allow_external',
    title: 'Reading help for web pages',
    plain: "Opens web pages Jarvis can't open by itself through an outside service, which sees those pages.",
    what: "When a page can't be opened directly, its address is sent to r.jina.ai, a third-party service, which then sees what pages your household reads.",
    offBox: true,
    firstRunOn: false,
  },
  {
    service: 'admin',
    key: 'updates.enabled',
    title: 'Check for updates',
    plain: 'Checks now and then for a newer Jarvis. Nothing installs by itself.',
    what: 'jarvisd asks GitHub for the list of releases, so GitHub sees your IP address. Nothing installs by itself.',
    offBox: true,
    firstRunOn: true,
  },
  {
    service: 'cc',
    key: 'pantry.enabled',
    title: 'Add-on store (Pantry)',
    plain: 'Lets you add extra skills to Jarvis, like a calendar or music, from the Pantry.',
    what: 'The app, your nodes and jarvisd contact the Pantry (pantry-api.jarvisautomation.io unless you point it elsewhere) to browse and download add-on commands, so it sees your IP address and what you install.',
    offBox: true,
    firstRunOn: true,
  },
  {
    service: 'cc',
    key: 'memory.enabled',
    title: 'Memories',
    plain: "Remembers things you ask it to, like someone's birthday.",
    what: 'Facts Jarvis is told to remember about your household, used to answer later.',
    offBox: false,
    firstRunOn: true,
  },
  {
    service: 'cc',
    key: 'memory.extraction_enabled',
    title: 'Learn from conversations',
    plain: 'Picks up useful things from what you tell it, and remembers them.',
    what: "A recognised speaker's recent voice turns are kept for a few days and turned into memories.",
    offBox: false,
    firstRunOn: true,
  },
  {
    service: 'cc',
    key: 'ambient_context.enabled',
    title: 'Knows what is going on',
    plain: "Uses the time, the weather, your calendar and who's home to give better answers.",
    what: 'The time, weather, calendar and household signals Jarvis already holds are added to each request, and recognised voices mark who is home.',
    offBox: false,
    firstRunOn: true,
  },
  {
    service: 'stt',
    key: 'voice.recognition_enabled',
    title: 'Voice recognition',
    plain: 'Knows who is talking by their voice, once each person teaches it.',
    what: 'Voiceprints of the people who enrol, used to know who is speaking.',
    offBox: false,
    firstRunOn: true,
  },
]

export type PrivacyValues = Record<string, boolean>

export function privacyId(t: Pick<PrivacyToggle, 'service' | 'key'>): string {
  return `${t.service}/${t.key}`
}

/** settingRow finds one setting in the settings list, or undefined when this jarvisd lacks it. */
export function settingRow(services: ServiceSettingsResult[] | undefined, s: { service: string; key: string }): SettingResponse | undefined {
  return services?.find((x) => x.service_name === s.service)?.settings.find((x) => x.key === s.key)
}

const isOn = (row: SettingResponse) => row.value === true || row.value === 'true'

/**
 * readPrivacy finds each toggle's current value (stored, else env fallback, else default). A key
 * this jarvisd doesn't define is left out, and the step shows it as unavailable.
 */
export function readPrivacy(services: ServiceSettingsResult[] | undefined): PrivacyValues {
  const out: PrivacyValues = {}
  for (const t of PRIVACY_TOGGLES) {
    const row = settingRow(services, t)
    if (row) out[privacyId(t)] = isOn(row)
  }
  return out
}

/**
 * firstRunPrivacy is where What Jarvis can do starts each switch: a value already stored (Back
 * from Say hi, or set before) is kept, anything else starts at firstRunOn.
 */
export function firstRunPrivacy(services: ServiceSettingsResult[] | undefined): PrivacyValues {
  const out: PrivacyValues = {}
  for (const t of PRIVACY_TOGGLES) {
    const row = settingRow(services, t)
    if (row) out[privacyId(t)] = row.from_db ? isOn(row) : t.firstRunOn
  }
  return out
}

/** privacyChanges lists the toggles whose chosen value differs from the current one. */
export function privacyChanges(current: PrivacyValues, chosen: PrivacyValues): { service: string; key: string; value: boolean }[] {
  return PRIVACY_TOGGLES.filter((t) => privacyId(t) in chosen && chosen[privacyId(t)] !== current[privacyId(t)]).map((t) => ({
    service: t.service,
    key: t.key,
    value: chosen[privacyId(t)],
  }))
}

/** The project's push relay (the legacy installer's default), offered when push is turned on. */
export const DEFAULT_RELAY_URL = 'https://relay.jarvisautomation.io'

/** The settings that hold a relay address: push (notifications) and Google/Microsoft sign-in (cc). */
export const PUSH_RELAY = { service: 'notifications', key: 'relay.url' }
export const SIGNIN_RELAY = { service: 'cc', key: 'oauth.relay_url' }

/**
 * relayChange is the relay address write for a relay switch (push by default), or null when
 * nothing changes. Turning it on keeps a relay already configured (e.g. a self-hosted one) and
 * otherwise uses the project's; turning it off clears it.
 */
export function relayChange(
  current: string,
  on: boolean,
  setting: { service: string; key: string } = PUSH_RELAY,
): { service: string; key: string; value: string } | null {
  if (on === (current !== '')) return null
  return { ...setting, value: on ? DEFAULT_RELAY_URL : '' }
}
