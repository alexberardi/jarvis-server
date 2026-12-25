// A granted scope in plain words, by a word in its name (Google's URLs, Microsoft's Mail.Read and the like).
const SCOPE_WORDS: [RegExp, string][] = [
  [/mail/i, 'email'],
  [/calendar/i, 'calendar'],
  [/contacts/i, 'contacts'],
  [/drive|files/i, 'files'],
  [/tasks/i, 'tasks'],
]
// Who signed in and a refresh token: every sign-in asks for these, so they say nothing.
const IDENTITY = new Set(['openid', 'email', 'profile', 'offline_access', 'user.read'])

/** plainScopes names what a sign-in lets add-ons use: "email, calendar", or "more" for a scope it doesn't know. */
export function plainScopes(scopes: string[]): string {
  const words = new Set<string>()
  let more = false
  for (const s of scopes) {
    if (IDENTITY.has(s.toLowerCase()) || s.includes('/userinfo.')) continue
    const w = SCOPE_WORDS.find(([re]) => re.test(s))?.[1]
    if (w) words.add(w)
    else more = true
  }
  return [...words, ...(more ? ['more'] : [])].join(', ')
}
