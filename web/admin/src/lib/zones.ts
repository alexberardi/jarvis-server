/** Time zones for the household's place (Your home, the household settings). */

/** Every IANA zone the browser knows, for the time zone picker. */
export const ZONES: string[] = (() => {
  try {
    return Intl.supportedValuesOf('timeZone')
  } catch {
    return []
  }
})()

/** zoneLabel is "America/New_York" as "America / New York". */
export const zoneLabel = (z: string) => z.replace(/_/g, ' ').replace(/\//g, ' / ')

/** browserZone is the zone this browser runs in ("" when it can't tell). */
export function browserZone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || ''
  } catch {
    return ''
  }
}

/**
 * townOf guesses a town from a zone: its city ("America/Indiana/Indianapolis" is Indianapolis).
 * shortcut: the zone's city, not where the home is; a geolocation lookup would need a service off this computer.
 */
export function townOf(zone: string): string {
  const city = zone.split('/').pop() ?? ''
  return zone.includes('/') && !/^(UTC|GMT|Etc)/.test(zone) ? city.replace(/_/g, ' ') : ''
}

/** zoneNow says a zone in words with its clock: "Eastern Standard Time (it's 10:04 AM)". */
export function zoneNow(zone: string, now = new Date()): string {
  try {
    const name =
      new Intl.DateTimeFormat('en-US', { timeZone: zone, timeZoneName: 'long' }).formatToParts(now).find((p) => p.type === 'timeZoneName')
        ?.value ?? zoneLabel(zone)
    const time = new Intl.DateTimeFormat('en-US', { timeZone: zone, hour: 'numeric', minute: '2-digit' }).format(now)
    return `${name} (it's ${time})`
  } catch {
    return zoneLabel(zone)
  }
}
