/**
 * parseLANAddress takes what someone typed for "Add it by hand": a private IPv4 address or a
 * .local name, with an optional port. Anything else (a public host, a URL) is null: this page
 * only ever points at devices in the home.
 */
export function parseLANAddress(raw: string): { host: string; port?: number } | null {
  const m = raw.trim().match(/^([a-z0-9.-]+?)(?::(\d{1,5}))?$/i)
  if (!m) return null
  const [, host, p] = m
  const port = p ? Number(p) : undefined
  if (port !== undefined && (port < 1 || port > 65535)) return null
  const v4 = host.match(/^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/)
  if (v4) {
    const [a, b, c, d] = v4.slice(1).map(Number)
    if ([a, b, c, d].some((n) => n > 255)) return null
    const lan = a === 10 || (a === 172 && b >= 16 && b <= 31) || (a === 192 && b === 168) || (a === 169 && b === 254)
    return lan ? { host, port } : null
  }
  return /^[a-z0-9-]+(\.[a-z0-9-]+)*\.local$/i.test(host) ? { host: host.toLowerCase(), port } : null
}
