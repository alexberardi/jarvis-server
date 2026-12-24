# Shared sign-in with Google and Microsoft: tokens in jarvisd, scopes reported by nodes

- **Date:** 2026-12-24 (build agent, loop item #73; the client-secret question is the user's to confirm)

Implements jarvisd's side of [SIMPLE-SETUP.md](../SIMPLE-SETUP.md) S6 and N1 (the SDK side is
jarvis-command-sdk 0.34.0: `AuthenticationConfig(provider="google", scopes=[…])` and
`get_access_token(provider)`).

- **Storage.** A member signs in once per provider **per household** (`cc_account_signins`, primary
  key household, user, provider): a node only ever gets the sign-in made in its own household. The
  row keeps the app it signed in with and its tokens, encrypted with cc's token cipher, as the MCP
  connectors' OAuth does (`connector_oauth.go`); refreshes run one at a time per sign-in.
- **Scopes.** jarvisd can't read a package's auth metadata (it is encrypted on the node), so each node
  reports what its installed packages ask of each provider (`PUT /api/v0/node/provider-scopes`, the
  whole set each time, by package, replacing the last). Scopes aren't secret. A member's sign-in asks
  for the provider's base scopes plus what the household's shared nodes (a Pi) and the member's own
  desktop agents report: another member's computer can't widen it. The accounts list says
  `needs_more` when a granted sign-in lacks one of them, so the screen can ask once more.
- **Hand-off.** The node asks `GET /api/v0/node/provider-token/{provider}?user_id=` for the person the
  command runs for, who must be a member of the node's household. It gets a fresh access token, never
  the refresh token: 404 when they haven't signed in, 409 when the provider no longer accepts the
  sign-in. A desktop agent is one member's computer: it gets only its signed-in owner's tokens, and
  none when nobody is signed in on it. **A shared node (a Pi) can get any member's**, since it runs
  commands for whoever speaks; a stolen Pi key therefore reaches every member's access tokens for the
  scopes they granted (never the refresh tokens). Accepted for now (security review, 2026-12-24).
- **Lifecycle.** A sign-in that finishes after its member left the household is revoked, not
  stored. Purges (the member leaving, the household or the account deleted) revoke the deleted
  tokens with the provider once the transaction commits, best effort. At most five sign-ins per
  member are under way at once.
- **Which app.** The household's own client ID and secret (settings `accounts.<provider>.client_id`
  and `.client_secret`, Accounts → Advanced) win; otherwise Jarvis Automation's app, built into
  jarvisd. Until those apps are registered and verified (the user's to start; it takes weeks),
  sign-in answers plainly that it isn't set up yet and points to Advanced.
- **The Jarvis-owned secret** can't be a real secret in this public repo. Proposed: register Google
  as a Desktop (installed) client with PKCE, whose secret Google treats as non-confidential so it can
  ship in the binary, and Microsoft as a public client with PKCE and no secret. The alternative is the
  cloud relay doing the code exchange and refresh. **Open for the user**, together with the redirect:
  today the sign-in returns to jarvisd's own callback (`/api/v0/accounts/oauth/callback`, what an own
  app registers); a Jarvis-owned app can't register every install's address, so it needs the relay to
  bounce to the install (the relay only bounces to the app scheme today) or to do the exchange itself.
