import type { Account } from '@/api/accounts'
import type { AddonSetupOk, SealedValues, SetupField } from '@/api/addonSetup'

/** The add-ons an inbox and a calendar need, by package name. */
export const EMAIL = { pkg: 'email', name: 'Email' }
export const CALENDAR = { pkg: 'get_calendar_events', name: 'Calendar' }

/** Edits are the page's unsaved values; null clears a saved one. */
export type Edits = SealedValues

/** valueOf is what a field holds on the page: the edit, else what is saved ("" for a secret). */
export function valueOf(f: SetupField, edits: Edits): string {
  return f.key in edits ? (edits[f.key] ?? '') : (f.value ?? '')
}

/** visibleFields leaves out the ones whose show_when doesn't hold with the values on the page. */
export function visibleFields(fields: SetupField[], edits: Edits): SetupField[] {
  const byKey = new Map(fields.map((f) => [f.key, f]))
  return fields.filter((f) =>
    Object.entries(f.show_when ?? {}).every(([key, values]) => {
      const on = byKey.get(key)
      return !on || values.includes(valueOf(on, edits))
    }),
  )
}

/** toSave is what Save writes: every edit that changes something, but never a password for a field no longer shown. */
export function toSave(fields: SetupField[], edits: Edits): SealedValues {
  const shown = new Set(visibleFields(fields, edits).map((f) => f.key))
  const out: SealedValues = {}
  for (const f of fields) {
    if (!(f.key in edits) || (f.is_sensitive && !shown.has(f.key))) continue
    const v = edits[f.key]?.trim() ? edits[f.key] : null
    if (f.is_sensitive ? v !== null || f.is_set : (v ?? '') !== (f.value ?? '')) out[f.key] = v
  }
  return out
}

/** missing is the shown fields that need a value and have none. */
export function missing(fields: SetupField[], edits: Edits): string[] {
  return visibleFields(fields, edits)
    .filter((f) => f.required && (f.key in edits ? !edits[f.key]?.trim() : !f.is_set && !f.value))
    .map((f) => f.key)
}

/** pick is the edits after choosing `value` in a picker: the field, and what its preset fills in. */
export function pick(f: SetupField, value: string): Record<string, string> {
  return { [f.key]: value, ...f.presets?.[value] }
}

/** fieldLabel is the field's name in words. */
export const fieldLabel = (f: SetupField) => f.friendly_name || words(f.key)

const SPELLING: Record<string, string> = { icloud: 'iCloud', caldav: 'CalDAV', imap: 'Another provider (IMAP)', gmail: 'Gmail' }

/** words turns a declared name (IMAP_HOST, celsius) into something readable. */
export function words(s: string): string {
  if (SPELLING[s.toLowerCase()]) return SPELLING[s.toLowerCase()]
  const t = s.replace(/[_-]+/g, ' ').trim()
  const lower = t === t.toUpperCase() ? t.toLowerCase() : t
  return lower.charAt(0).toUpperCase() + lower.slice(1)
}

/** optionsOf is a picker's choices, the real ones first; null when the field is free text. A saved value that isn't listed stays. */
export function optionsOf(f: SetupField): { value: string; label: string }[] | null {
  const list = f.options?.length ? f.options : f.enum_values?.map((v) => ({ value: v, label: words(v) }))
  if (!list?.length) return null
  return f.value && !list.some((o) => o.value === f.value) ? [...list, { value: f.value, label: f.value }] : list
}

/** Gmail is its own consent on the shared Google sign-in, for the Email add-on only (item 232). */
export const isGmail = (pkg: string, provider: string) => pkg === EMAIL.pkg && provider === 'google'

/**
 * signInState is where one shared sign-in stands for this add-on: not set up on the server, signed
 * out, signed in with less than the add-on needs, or connected.
 */
export function signInState(pkg: string, a: Account): 'not-ready' | 'signed-out' | 'needs-more' | 'connected' {
  if (!a.signed_in) return a.ready ? 'signed-out' : 'not-ready'
  if (isGmail(pkg, a.provider)) return a.gmail_connected ? 'connected' : 'needs-more'
  const granted = new Set(a.scopes)
  return a.package_scopes.some((s) => s.package === pkg && !granted.has(s.scope)) ? 'needs-more' : 'connected'
}

/** usesSignIn: the add-on's settings pick this sign-in (or it has no such setting). */
export function usesSignIn(setup: AddonSetupOk, provider: string, edits: Edits, signedIn: string[] = []): boolean {
  const setting = setup.sign_ins.find((s) => s.provider === provider)?.setting
  const f = setting && setup.fields.find((x) => x.key === setting.key)
  if (!f) return true
  const v = valueOf(f, edits)
  if (v) return v === setting.value
  // Unset: the add-on uses the person's only sign-in among the ones it offers (as the packages do).
  const mine = setup.sign_ins.filter((s) => signedIn.includes(s.provider))
  return mine.length === 1 && mine[0].provider === provider
}
