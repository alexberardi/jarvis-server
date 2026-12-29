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
  for the provider's base scopes plus what the household's shared nodes and the member's own nodes
  report: another member's node can't widen it. The accounts list says `needs_more` when a granted
  sign-in lacks one of them, so the screen can ask once more, and `package_scopes`
  (`[{scope, package}]`) says which add-on wants which permission.
- **Shared nodes (loop item #125).** A node is shared only when an admin (or the admin key) set it
  up: `POST /provisioning/token` or the speaker add by a household admin or the admin key, or
  `POST /admin/nodes`. The token records it (`cc_provisioning_tokens.shared`) and register copies it
  to `cc_nodes.shared`; nothing else writes it, so a heartbeat or `/nodes/register` reporting
  `node_kind` or `install_mode` can't change it. A computer paired through the pairing flow is never
  shared, even when an admin approves it. Any other node (a Pi or speaker a plain member set up, or
  a computer that reports itself as a Pi) uses only its owner's sign-in and widens only its owner's
  scopes, until an admin sets it up again. A shared node that reports itself as a computer is held
  to its owner too (what a node reports can only narrow). Nodes registered before this: computers
  not shared, nodes the admin key made shared, the rest shared when their owner is a household
  admin (decided at start from auth, owner-only until then).
- **Hand-off.** The node asks `GET /api/v0/node/provider-token/{provider}?user_id=` for the person the
  command runs for, who must be a member of the node's household. It gets a fresh access token, never
  the refresh token: 404 when they haven't signed in, 409 when the provider no longer accepts the
  sign-in. A node that isn't shared (above), such as a desktop agent, gets only its owner's tokens,
  and none when it has no owner. **A shared node (a Pi an admin set up) can get any member's**, since it runs
  commands for whoever speaks; a stolen Pi key therefore reaches every member's access tokens for the
  scopes they granted (never the refresh tokens). Accepted for now (security review, 2026-12-24).
- **Lifecycle.** A sign-in that finishes after its member left the household is revoked, not
  stored. Purges (the member leaving, the household or the account deleted) revoke the deleted
  tokens with the provider once the transaction commits, best effort. At most five sign-ins per
  member are under way at once.
- **Confirming the link (login CSRF, loop item #114).** The callback is open (its state is the
  capability), so a member could send their sign-in link to someone else, whose Google or Microsoft
  tokens would land under the sender. The callback therefore stores nothing: it exchanges the code,
  keeps the tokens in memory under a fresh confirm id for five minutes, and sends only that browser on
  (the web app's `/accounts?confirm=<id>`, host-relative; the app's `jarvis://auth-complete?provider=&confirm=`).
  The member links it from their own Jarvis session: `GET …/accounts/pending/{confirm}` shows "Link
  <email> to <user> in <household>?", `POST …/pending/{confirm}/confirm` stores it after checking the
  caller is the member who started it and still a member of that household, `DELETE` cancels it.
  Another user presenting the id, an expired one and a cancelled one are dropped and revoked. An
  expired one nobody presents is revoked when its member next starts a sign-in (in memory only: a
  restart forgets it unrevoked).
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
- **Google through the relay (user decision 12-27, loop item #201).** Jarvis Automation's Google web
  client (`683175564329-fk73…apps.googleusercontent.com`, in the source: a client ID is public) is
  built in, with `Relay: true`. jarvis-relay holds its secret (Fly secrets `GOOGLE_CLIENT_ID` /
  `GOOGLE_CLIENT_SECRET`); no home ever does. With the built-in client the sign-in redirects to
  `<oauth.relay_url>/oauth/bounce` with the relay state (`{"t", "r"}`, `r` the install's callback on
  the address the member came from), PKCE S256 (the verifier stays in jarvisd), and no Gmail scopes
  (Google verifies them only after a paid CASA assessment; email keeps IMAP or an own app, and
  `needs_more` doesn't ask for them). A home's own Google app (Advanced) wins and goes straight to
  Google on jarvisd's own callback, as before. **The relay's exchange** (what jarvis-relay must serve):
  `POST <relay>/oauth/token?provider=google`, a form exactly as Google's token endpoint takes it but
  without `client_secret` (`client_id`, `grant_type=authorization_code` with `code`, `code_verifier`,
  `redirect_uri`; or `grant_type=refresh_token` with `refresh_token`). The relay adds the secret, posts
  it to Google and answers with Google's response as is (status and JSON). `provider` is in the query
  because a refresh (golang.org/x/oauth2's TokenSource) can't add body fields. **Coming soon until
  then:** Google is ready only when `oauth.relay_url` is set and a `GET <relay>/oauth/token?provider=google` answers
  anything but a 404 or a 5xx (a POST-only route's 405 counts), looked at once per 5 minutes; the
  relay doesn't serve it yet, so Google stays coming soon. tools/fakerelay plays this relay in the
  e2e suite.
- **Microsoft through the relay (user decision 12-27, loop item #202).** The same path as Google, so
  Microsoft is a confidential client, not the public one proposed above. Jarvis Automation's Entra app
  (`bc90f307-cd29-45f0-b5ac-a7a3dca5c68a`, multi-tenant and personal accounts, authority `common`,
  Web redirect `https://jarvis-relay.fly.dev/oauth/bounce`) is built in with `Relay: true`; the relay
  holds its secret (Fly secrets `MICROSOFT_CLIENT_ID` / `MICROSOFT_CLIENT_SECRET`) and serves
  `POST <relay>/oauth/token?provider=microsoft` against `login.microsoftonline.com/common`. Sign-in
  asks `openid profile email offline_access User.Read`; Calendars.ReadWrite, Mail.ReadWrite and
  Mail.Send come from what the add-ons report, as Google's scopes do. The readiness probe names the
  provider (`GET <relay>/oauth/token?provider=<p>`, one per provider), so a relay that answers 404 for a
  provider it can't exchange keeps that one coming soon. The publisher is unverified for now: some
  work tenants block such apps, so a refused consent shows the provider's `error_description` (on the
  page, and as `error` on the app's `jarvis://auth-complete`) with a line that a work or school
  account may need its IT admin's approval.

## Spotify (loop item #87, SIMPLE-SETUP N11)

**Superseded (2026-12-28, item #263, docs/SETUP-PARITY.md Spotify option 2):** Spotify is no longer a
shared sign-in. It signs in with the Spotify add-on's own OAuth on its page, sealed to each computer; the
household client ID, the home account and the tokens jarvisd held are gone. What follows is the history. See [the approval](2026-12-28-setup-parity-approved.md).

- **No Jarvis-owned app.** Spotify's developer policy has each home register its own app, so
  `spotify` has no built-in client: sign-in answers that it isn't set up until an admin enters the
  home's client ID under Accounts → Advanced. It is a public client (PKCE, no secret; there is no
  `accounts.spotify.client_secret` setting). Spotify has no revoke endpoint and no id token: the row's
  label is `/v1/me`'s email, else its display name. An unapproved Spotify app (development mode)
  lets in only the people the home adds in its Spotify dashboard, at most 25; the screen says so.
- **Redirect through the relay.** Spotify takes only HTTPS or loopback redirect URIs, which most
  installs' own callback isn't. With `oauth.relay_url` set, a Spotify sign-in redirects to
  `<relay>/oauth/bounce` with the smart-home relay state (`{"t": csrf, "r": <install>/api/v0/accounts/oauth/callback}`),
  and the code exchange sends that same redirect URI. The callback takes the state back either as
  sent or as the bare csrf key. **jarvis-relay must forward to an install's http(s) callback** (it
  bounces only to the app scheme today, and that needs an allow-list or signed target, not an open
  redirect): pending, not in this repo. Until it ships, an install with an HTTPS or loopback
  address uses its own callback (relay unset).
- **The home's account.** An admin marks their own Spotify sign-in as the home's
  (`PUT …/accounts/spotify/home`; `DELETE` clears it; `cc_account_signins.home`, at most one per
  household and provider). The mark lives on the row, so signing out, leaving the household or a
  purge clears it with no extra step. An admin later made a plain member keeps the mark and can't
  clear it themselves; another admin can, or they sign out. When a member hasn't signed in, `provider-token` on a
  **shared** node (not a computer) hands out the home's token, marked `"account": "home"` (`"own"`
  otherwise), so the package knows it is playing as the home. A personal node or a computer never
  falls back: that would widen what it gets. A child or guest falls back too; filtering what they
  hear is the package's job (#124).
- **The Go agent (loop item #179).** Its package sidecar registers the SDK's `OAuthBackend`
  (SDK 0.36.0): `get_access_token(_info)` asks the agent (`oauth.token`), which asks jarvisd for the
  call's user, and none without a user. `account` is `"home"` or the person, named by their user id
  as a string (`"7"`). The agent reports the packages' scopes (commands, device families and
  managers naming google, microsoft or spotify) on every connect and every package install or
  removal, but not while installed packages aren't loaded (an empty set would erase what they
  asked for). It drops scopes jarvisd would refuse, naming the package in the log, so one bad
  package doesn't cost the others theirs. It logs the provider, status and account, never the token.
- **Playback** (switching go-librespot to the account that asked) is jarvis-cmd-spotify's (loop
  item #137), and the phone's Spotify row is jarvis-node-mobile's (#138).
