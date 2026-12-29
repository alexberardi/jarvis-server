# Setup in one place: one add-on page, the same on the web and the phone

Status: **approved by the user on 2026-12-28**, Spotify included: (b) approved, then tightened to option 2 by
#263 ([decision](decisions/2026-12-28-setup-parity-approved.md)). **Q1 decided (b)** and **Q2 decided yes** (Q2 in
item #253); **Q3 decided** (item #256): Accounts stays an active page; shared sign-ins rule decided (#255);
Spotify decided option 2 ([Spotify](#spotify)). Loop item #247, which replaces #241 (PR #1027); goal, path and
build list corrected by #252 (the user's 12-28 clarification: first run stays on the web). The build items at the
end are filed; each says its item and state.

## The complaint and the goal

From the user, 2026-12-28:

> everything seems to be disjointed... i shouldn't have to flip back and forth between things to set up... the
> goal here was to make things much easier to set up and i think we've done the opposite.

And, clarifying the goal the same day:

> you can spin up the server, install the agent, install the packages, hook up accounts, set the secrets on the
> package and then immediately chat with jarvis in the browser or microphone and it works. you don't need to swap
> devices. likewise, in future sessions you can still use the phone to edit those secrets... the point is that you
> can administer your jarvis after initial setup from either device seamlessly.

**Goal.** First setup happens **on the web** (the server's first run stays web only). From install to a working
add-on a non-technical person never switches devices: spin up the server, install the agent, install the add-ons,
sign in to accounts, set the add-on's secrets, then chat with Jarvis in the browser or by microphone, and it
works. **After** setup, administering Jarvis (editing those secrets, sign-ins and choices) works the same from
the web or the phone. Nobody has to know which part of Jarvis keeps what.

**Decided by the user (2026-12-28), not reopened here:**

- An add-on's sign-ins (Connect Google, Connect Microsoft, Connect Gmail) live on **that add-on's Secrets
  page**, next to its other secrets ("i think it should just live in the secrets page. that makes the most
  sense to me").
- That page is **one page per add-on, identical on the web and the phone**: its secrets, its settings and its
  sign-in buttons, in the same order with the same words.
- **Setup lands on the add-on's page, and Accounts is an equal place to sign in** (Q3, #256). The add-on's
  Connect button and Accounts' Sign in run the same shared sign-in; whichever a person uses first, the other
  shows them signed in.

This builds on [SIMPLE-SETUP.md](SIMPLE-SETUP.md) (S1–S8, its screen names and writing rules). It changes one
boundary: the 2026-12-09 rule that anything needing K2 stays on the phone ([STATUS.md](STATUS.md), "Not ported,
on purpose"), together with [2026-10-14](decisions/2026-10-14-desktop-agent-node-settings-k2.md),
[2026-11-01](decisions/2026-11-01-node-settings-without-k2.md) and the "nothing goes to the web admin" line of
[2026-12-22](decisions/2026-12-22-desktop-agent-local-secrets-and-k2-keychain.md). K2 itself still never goes to
the web; Q1 (decided (b)) makes it unnecessary for secrets typed on the web.

## The add-on's Secrets page

One page per installed add-on, reached from **Install** (it opens right after) and from the add-on's row
wherever add-ons are listed. Title: the add-on's name. Top sentence: "Set up {name}. Jarvis keeps these on
{node name} only." Three parts, top to bottom, each shown only when the add-on has one:

1. **Sign in** — one button per provider the add-on declares: "Connect Google", "Connect Microsoft",
   "Connect Gmail" (the shared Google sign-in with Gmail's scopes, #1026). The button runs the shared sign-in
   ([2026-12-24](decisions/2026-12-24-shared-sign-in.md)) for the person on the page. Once done it reads
   "Connected as {email}" with **Sign out**; when the add-on now needs more than was granted (#224) it reads
   "Sign in again: {name} needs more access". A package with its own OAuth (Spotify, a package's own provider,
   A15) gets its button here too.
2. **Passwords and keys** — each secret field the add-on declares (app passwords, API keys, Home Assistant's
   token), with its own help line. A set secret shows "Set" and an empty field ("Type a new one to change it");
   a secret is never shown back. Per-person secrets (`scope: user`) say "Only for you".
3. **Choices** — the add-on's non-secret settings (calendar type, IMAP host and port, a city), shown with their
   current values (Q2). A choice with a right answer (which calendar, which inbox folder) is a **picker of the
   real options** wherever the add-on can list them; free text only where it cannot.

One **Save** at the bottom. After Save the page runs a **real check** (for a calendar add-on, read one event;
for email, read one email) and says the add-on is ready only when it passes. When the check fails the page
says "{name} isn't working yet." with the add-on's own sentence about what is wrong, and what was saved stays
to be corrected. An add-on that can't be checked says "Saved. Jarvis can't check {name} by itself. Ask
it for something to see that it works.", never "ready". The phone renders the same parts from the same package manifest, so the two cannot
drift. The page has no "set this up on your phone" anywhere.

## The path, on the web

First setup, all in the browser. Each step names where it is today (inventory rows below).

1. **Install Jarvis** (the installer; prints a setup link).
2. **First run** (S4's six steps: You, Jarvis's brain, Your home, What Jarvis can do, Add your computers, Say hi):
   A1, A2, A7. Web only.
3. **Install the agent** on the computer (Add your computers, A7), if it was not done in first run. The step
   waits until the computer is online ("Waiting for {name} to come online") before setup continues.
4. **Add-ons → Install** (A9): pick the add-on, **Install**. With one computer or speaker it is chosen
   automatically; the picker shows only with two or more.
5. **The add-on's Secrets page opens** (above): sign in to its accounts, type its passwords, pick its choices,
   **Save**. (A10–A16.)
6. **Done**: once the real check passes (one event, one email), the page says "{name} is ready. Try: '{example}'." and the home checklist ticks it.
7. **Chat**: in the browser or by microphone, and it works. No step asks for the phone.

**Afterwards, from either device.** The add-on's Secrets page is the same on the phone, so later edits (a new
password, a sign-in again, a changed choice) work from the web or the phone, whichever is at hand.

What still needs a particular device, on purpose: joining a speaker's own hotspot (A8 by hand) needs a phone,
because only a phone can join that Wi-Fi; a speaker jarvisd already heard is added from either. That is about
the speaker, not the add-on, and the web says so in one line with a QR.

## Every setup action today, and where it moves

Checked on main at 22eae661 (web, agent page) and on a 2026-12-21 copy of jarvis-node-mobile (`ca6243c`, the
phone column; Connect and shared sign-in landed after it, so the phone's state for those rows is marked *not
checked*). "Web" is `web/admin/src/`, "Phone" is `jarvis-node-mobile/src/`, "Agent page" is the desktop agent's
loopback page `internal/agent/firstrun/assets/` (`jarvis-agent setup`). The inventory is PR #1027's; the last
column is new.

| # | Setup action | Web | Phone | Agent page | Moves to |
| --- | --- | --- | --- | --- | --- |
| A1 | Create the household and its first admin | First run, You (`pages/SetupWizard.tsx`, `components/wizard/AccountStep.tsx`) | No: signs in or registers only on a server that already has an admin (`screens/Auth/*`) | No | **Web only (first run)**, unchanged. |
| A2 | Brain, home, what Jarvis can do | First run steps 2–4; later Brain, Your home, Privacy | Household settings in part (`Settings/HouseholdEditScreen.tsx`); no brain | No | **Web only (first run)**, unchanged. Later edits stay where they are (Brain a server page; household settings in part on the phone). |
| A3 | Sign the phone in | Say hi QR, `components/setup/PhoneSignInQR` (N2, #1008) | Opens `jarvis://signin` | No | Unchanged: optional, not on the path. |
| A4 | Settings key (K2): create | Never | Made by the phone when it sets up a node or opens its settings | Keeps its own K2 in the keychain once a phone sent it | **Off the path** (Q1): secrets typed on the web are sealed to the node's key, not K2. The phone keeps making K2 as today for its own read-back. |
| A5 | K2: back up, import, sync to other phones | No | `components/K2QRCode`, `ImportKey/ImportKeyScreen.tsx` | No | Unchanged, phone's Advanced; off the path. |
| A6 | K2: reset | `components/nodes/ResetKey.tsx` | Deletes its local key after a reset | No | Unchanged, node's Advanced; off the path. |
| A7 | Add a computer (desktop agent) | First run Get the Jarvis agent (`AgentStep.tsx`), Add-ons pairing form, Nodes "Pending pairings" | `Nodes/AddComputerScreen.tsx` | "Find your Jarvis" (`pair-view`) | **Both**, one wording (S4's "Add your computers"); waits for the computer, "Waiting for {name} to come online", before setup continues. |
| A8 | Add a speaker / Pi | `AddDevicePage`, `SpeakerFoundPage`, `SpeakerRoomPage` (one jarvisd heard) | `Provisioning/*` (hotspot) | No | **Both** for a speaker jarvisd heard; by hand stays on the phone (it joins the speaker's hotspot). |
| A9 | Install add-ons | Store (`StorePage`, `StorePackagePage`, `components/store/InstallDialog.tsx`), superusers | `Store/*` | No | **Both**; Install picks the computer automatically when there is only one (picker with two or more) and opens the add-on's Secrets page. `SetupNote` ("set up in the mobile app") is deleted. |
| A10 | Add-on settings (not secret) | Only voice and Pi hardware scalars; Add-ons shows `SETTINGS_NOTE` ("Package secrets stay in the mobile app") | `Nodes/NodeSettingsScreen.tsx` (K2 snapshot) | Secrets section, own packages | **The add-on's Secrets page, Choices**, both (Q2, decided yes): readable by jarvisd, pickers of the real options where the add-on can list them. `SETTINGS_NOTE` is deleted. |
| A11 | Add-on secrets, household (`scope: node`) | No | `Nodes/NodeSettingsScreen.tsx`, `Household/CredentialsScreen.tsx` | Secrets section, own packages, once K2 exists | **The add-on's Secrets page, Passwords and keys**, both (Q1). The agent page keeps its section as the offline fallback, same words. |
| A12 | Add-on secrets, per person (`scope: user`) | No | Same screens | No (counts them only) | **The add-on's Secrets page**, "Only for you", both (Q1). |
| A13 | Sign in to Google / Microsoft (shared sign-in, N1) | Accounts (`AccountsPage.tsx`), Connect (`ConnectPage.tsx`); tokens in jarvisd | Not checked | No | **The add-on's Secrets page, Sign in**, both. Connect's pages become a shortcut to the same buttons; **Accounts and the add-on's page, same sign-in** (Q3, #256). Credentials once: [shared sign-ins rule](#shared-sign-ins-credentials-once) (#255). |
| A14 | Connect Gmail (#1026) | `components/accounts/ConnectGmailButton` on Accounts, Add-ons and Connect | Not checked | No | **The Email add-on's Secrets page, Sign in**. Removed from Accounts and Add-ons (`pages/AddonsPage.tsx:231`, `pages/AccountsPage.tsx:326`). A consent for more access on the shared sign-in, not a second sign-in (#255). |
| A15 | Package's own OAuth (Spotify, other providers) | Spotify's app client ID on Accounts (N11) | `Settings/IntegrationAuthScreen.tsx`, tokens sealed with K2 to the node | No | **The add-on's Secrets page, Sign in**, both (build item 4). Spotify's one-time app client ID moves to the Spotify add-on's page too (admin only); whether Spotify also keeps its Accounts entry is the user's call ([Spotify](#spotify)). |
| A16 | App passwords (iCloud, other inboxes), Home Assistant token | Connect's Apple / other end in "Finish on your phone" (`ConnectPage` `FinishOnPhone`); Smart home ticks HA | `CredentialDetailScreen.tsx`, `SmartHome/HAAuthScreen.tsx` | Secrets section, own packages | **The add-on's Secrets page, Passwords and keys**, both (Q1). `FinishOnPhone` is deleted. |
| A17 | Voice: hearing, speaking voice, wake word, models | Brain page, model downloads | No | No | Unchanged: a server page, not on the add-on path. |
| A18 | Teach Jarvis your voice | No | `Settings/VoiceProfileScreen.tsx`; recording on a node (N4) | Family computers record their own (N3) | **Both**: either starts the recording on a node (item 5). Not on the add-on path. |
| A19 | Invite members | People (`PeoplePage.tsx`) | `Settings/HouseholdEditScreen.tsx` | No | **Both**, with an invite QR (item 6; the QR carries `jarvis://join?server=…&code=…`, on the create answer only). Not on the add-on path. |

**The pattern.** Every row on the add-on path (A9–A16) lands on one page. The rows that were phone only (A4,
A10–A12, A15, A16) were phone only because their values are sealed with K2 and only phones hold K2; Q1 removes
that reason. First setup is all web; after it, the add-on rows are one page that works the same from the web or
the phone.

## How the web sets secrets without jarvisd reading them

**Proposal (Q1).** Every node (the Go agent on desktops and Pis) gets an X25519 key pair whose private half
stays on the node (keychain, else a 0600 file, as K2 and the [QR pairing design](decisions/2026-12-22-pair-phone-with-desktop-agent-by-qr.md)'s
agent key). The browser seals each secret with HPKE (RFC 9180 base mode, the same construction #949's design uses
to carry K2) to that public key. jarvisd relays the ciphertext the way it relays `settings:secrets` config pushes
today (nudge, then the node's authenticated pull, single use), and the node opens it and stores it exactly as if
a phone had pushed it (`internal/agent/nodesettings`). The phone uses the same sealed path, so there is one way
in.

The sealed plaintext and its AAD bind the node id, package, key, scope, the user it is for, a request id and a
time, so a blob cannot be moved to another node, key or person, or replayed. For `scope: user`, jarvisd attaches
the signed-in user to the relay and the node stores the value only if that matches the user inside the
plaintext.

**What jarvisd still sees:** which node, package and key names were written, by whom and when, the ciphertext
size, and (from the node) which secrets are *set*, never their values. **What it never sees:** a value typed on
the Secrets page.

**Sign-ins are different, and stay as they are.** The shared Google / Microsoft sign-in (A13, A14) already ends
on jarvisd: its callback (`/api/v0/accounts/oauth/callback`, `internal/modules/cc/account_signins.go`) exchanges
the code (through jarvis-relay for the built-in apps), and the refresh token is stored in jarvisd encrypted with
cc's token cipher; packages get a short-lived access token from jarvisd through their node when they run. That
was decided on 2026-12-24 and moving the button to the Secrets page does not change it. Only a package's own
OAuth (A15, Spotify) ends on the node: the browser runs PKCE and seals the code to the node, as the phone does
with K2 today. **As built (item #263):** the browser keeps the verifier, the provider sends it back to
`/addon-sign-in`, and the page seals the code, its verifier and the redirect URI (a sealed write with
`provider`); the node's sidecar (`sign_in`) exchanges them at the token URL from the package's own code and
hands the tokens to `store_auth_values` as the person. The browser can't do the exchange itself: jarvisd's
CSP is `connect-src 'self'`, and loosening it would weaken the page's guard against injected scripts. So the
tokens never reach the page, and a provider's CORS doesn't matter. A provider that needs a client secret or a
local discovery (Home Assistant) stays phone-only: the page says "…'s sign-in only works from the Jarvis phone
app", with no button.

**Today no node has such a key.** There is no X25519/HPKE code in the Go tree or the web; #949's design is not
built (only `nodesettings/crypto.go`, K2's AES-GCM, exists). So this needs a node key on the agent, Pi and
desktop alike; one key pair serves both this and the QR pairing design.

**The honest caveat.** In #949's design the agent's public key reaches the phone **by camera**, a channel jarvisd
is not on. In a browser, both the page's JavaScript and the node's public key come **from jarvisd**, so a
compromised jarvisd could serve its own key or JavaScript that sends the typed value elsewhere. "jarvisd cannot
read them" holds against a passive or curious server (database dumps, backups, logs, a body-logging bug), not an
actively malicious one. For scale: that same jarvisd already serves the web login and holds every member's
Google and Microsoft refresh tokens.

## Shared sign-ins: credentials once

**Decided** by the user on 2026-12-28 (item #255). The shared Google sign-in **stays shared now**, with Google's
unverified-app warning on the Gmail consent until CASA passes; CASA only removes the warning. The shared
Microsoft sign-in stays shared too. In the user's words: *"I just don't want people to have to enter their
credentials twice. And if they do need to enter credentials twice (accounts, email) then we should have a
description on the account one explaining it's calendar only."*

**The rule.**

- One person signs in **once per account**. Connect Gmail (#1026) on the shared Google sign-in asks that person to
  allow more access; it is a consent, not a second sign-in. The same holds for "Sign in again: {name} needs more
  access" (#224).
- Where an add-on still needs **its own separate sign-in or password for the same account**, the shared
  sign-in's item says plainly what it covers, e.g. **"Calendar only: Email signs in separately"**. It reuses
  #254's "Used for" line, worked out from the scopes and the add-ons using the sign-in, not a fixed label.
- The same words wherever the sign-in shows: Accounts, the add-on's Secrets page (Sign in), and the phone.

**Double sign-ins today** (checked 2026-12-28 against jarvis-cmd-email 1.9.0 and jarvis-cmd-calendar 0.9.2 on
their main; jarvis-server's own web, Connect and Accounts, use the one shared sign-in plus `ConnectGmailButton`,
so they add none; the phone's own sign-in screens are **not checked**, as in A13/A14):

| Case | Where | Typed twice | Fix / label |
| --- | --- | --- | --- |
| Gmail on legacy tokens | Email reads the shared Google token, else the old `GMAIL_ACCESS_TOKEN` / `GMAIL_REFRESH_TOKEN` from its native `google_gmail` client (`email_shared/email_service_factory.py`) | A member with Calendar on the shared Google sign-in and Email on legacy tokens consented to Google twice | Label "Calendar only: Email signs in separately" until that member connects Gmail on the shared sign-in. New members: none, Email declares `sign_ins: google → EMAIL_PROVIDER=gmail` (#236). |
| Outlook over IMAP next to Microsoft Calendar | Email `EMAIL_PROVIDER=outlook` takes an IMAP app password; Calendar uses the shared Microsoft sign-in | The Microsoft account, once as a sign-in and once as an app password | Email's `microsoft` provider on the shared sign-in (#222); IMAP stays a fallback. Until a member switches: "Calendar only: Email signs in separately". |
| iCloud | Calendar's default `icloud` takes `CALENDAR_PASSWORD`; Email's Apple inbox takes `IMAP_PASSWORD` | The same Apple ID's app password, in two add-ons | **Open.** There is no shared Apple sign-in and none is proposed here. Whether an app password typed in two add-ons counts under the rule (and what the label would sit on) is the user's call. |
| Spotify | Accounts → Advanced client ID today (one app per home, #87); the package's own OAuth (A15) | — | A shared Jarvis-wide sign-in is not feasible; the user picks (a) or (b) in [Spotify](#spotify). |

The Accounts page's final shape is decided (Q3, #256): an active page with the same shared sign-ins.

### Spotify

The user (2026-12-28, item #256): a shared Spotify sign-in *"if we can make a user friendly flow would be nice
to have"*; otherwise Spotify uses the package's own sign-in on its add-on page and has **no Accounts entry**.

**Today** ([2026-12-24 §Spotify](decisions/2026-12-24-shared-sign-in.md), `internal/modules/cc/account_signins.go`):
Spotify is already an Accounts entry with no Jarvis-owned app. An admin registers a Spotify app in Spotify's
developer dashboard, enters its client ID under Accounts → Advanced (PKCE, no secret), and adds every member who
will sign in to that app's user list. #87 (home account), #137 (playback) and #138 (the phone's row) built it;
all in qa.

**Finding: a Jarvis-wide shared client (one app for every home, as Google and Microsoft) is not feasible.**
Per Spotify's developer policy as of 2025–26 (**to be confirmed** against
developer.spotify.com's "Quota modes" page and Spotify's developer blog; the build sandbox could not reach
them):

- An app in **development mode** lets in only users its owner adds by hand in the dashboard: at most 25, and a
  2026 change was reported to lower it (around 5 for new apps) and to require the owner to have Premium. One
  shared app would cap all of Jarvis at that number.
- **Extended quota mode** (any Spotify user can sign in) has, since Spotify's 2025 policy change, been granted
  only to registered businesses with a large active user base (reported as around 250k monthly users). Jarvis
  does not qualify.

So "shared" can only mean **one app per home**, which is today's design, and it cannot be made user friendly:
the developer-dashboard step and adding each member's Spotify email by hand stay, wherever the button sits.
The Spotify Connect receiver (go-librespot, [2026-11-07](decisions/2026-11-07-provider-agnostic-playback.md))
needs no developer app and is unaffected either way.

**Decided (user, 2026-12-28, item #263): option (2), stronger than (b).** Spotify's tokens live on each
computer, sealed to it like any A15 provider: each person signs in on every computer that has the Spotify
add-on. Spotify is no longer a shared sign-in (out of cc's providers and the sidecar's `SIGN_IN_PROVIDERS`;
the household client ID setting, the home account and its routes are gone, and a migration drops the tokens
jarvisd held). Its client ID is the add-on's own `SPOTIFY_CLIENT_ID` setting, shown on its page to a
household admin or owner (or a superuser) with the developer-dashboard steps and the redirect URI
(`<origin>/addon-sign-in`) beside it, also before it is set (the package declares its sign-in only once it is);
a member sees that an admin sets Spotify up first. There is no Accounts entry. Only an admin's write of a
household-wide key is stored: jarvisd marks the sealed write's envelope `admin`, and the node refuses a
household key without it (an older jarvisd's envelope has none, so it fails closed). A sealed sign-in's
one-time code is exchanged at most once, whatever comes of it.
**Left to #269 (jarvis-cmd-spotify):** cmd-spotify still keeps one household token (scope integration), so it
becomes per person; #137's playback path reads the node's tokens instead of jarvisd's `oauth.token`; and the
package's setup guide drops the relay's redirect URI and its "Authenticate" steps for this page's.

The options as they were put to the user:

- **(a) Keep the per-home app on Accounts**, with a guided setup (dashboard steps, redirect URI to copy, the
  member list), and the same Connect on the Spotify add-on's page. Keeps what #87/#138 built.
- **(b) The user's fallback: Spotify signs in on its add-on's page only, no Accounts entry.** The client ID
  (admin only) and the dashboard steps move to that page (A15, build item 4).

*History:* the recommendation put to the user, approved as (b) and then tightened to option 2 above (#263).

**Recommendation: (b).** Spotify cannot meet the bar for a shared sign-in, and only one add-on uses it, so an
Accounts entry adds a second place without saving anyone a sign-in. Cost: it undoes built work (Spotify in
`signInOrder` and the Advanced client ID, #87's home account, #138's phone row) and needs follow-up code items,
not filed here (build item 7). **Approved (b), then option 2 (#263).**

## In-flight items this must fit

- **#244 (uninstall deletes secrets).** Uninstalling an add-on deletes what its Secrets page set (its secrets
  and choices on the node), but **not** a shared sign-in: Connect Google belongs to the person and other add-ons
  may use it. The uninstall dialog says so: "Your Google sign-in stays; other add-ons use it."
- **#224 (per-user provider scopes).** The Sign in part shows "Sign in again: {name} needs more access" when the
  add-on's scopes are not all granted for this person, and the button asks only for what is missing plus what is
  held.
- **#254 ("Used for" line), #236 (Email on the shared Google sign-in), #222 (Email's `microsoft` provider).** The
  pieces that end today's double sign-ins and carry the "Calendar only: Email signs in separately" label
  ([Shared sign-ins: credentials once](#shared-sign-ins-credentials-once)).

## Open questions, one at a time

Asked in order; each waits for the one before.

### Q1. May the web set add-on secrets by sealing them in the browser to the node's own key?

**Decided: (b)**, by the user on 2026-12-28: "a shared key or separate keys for mobile/computer that both work.
i'm indifferent". Both the web and the phone seal to the node's (pinned) key: one sealed path. The options are
kept as the record.

Options:

- **(a) Seal in the browser, trust jarvisd for the node's key.** Simplest; protects at rest and against a curious
  server.
- **(b) (a), plus the node's key pinned on first sight with a short fingerprint.** jarvisd records each node's
  public key when the node first registers it and refuses a different one for that node id until the node is
  enrolled again (sign-out, factory reset). The node's own page and the add-on's Secrets page show the same
  fingerprint (four words). A later silent key swap is stopped and a deliberate one is visible.
- **(c) Seal only to keys a phone scanned.** Keeps #949's camera guarantee, but every node needs a phone first:
  the device switching this item removes.
- **(d) Keep secrets on the phone (today).** The web shows a QR hand-off per secret. Fails the goal.

**Recommendation: (b).** It removes the phone dependency, keeps every secret out of jarvisd's storage, logs and
backups, and costs little over (a): one stored key per node, one check, a fingerprint string. No option short of
(c)/(d) holds against a malicious jarvisd, and that jarvisd already holds the shared sign-in tokens, so (b) opens
no door that is shut today.

### Q2. May an add-on's non-secret choices be readable by jarvisd?

**Decided: yes**, by the user on 2026-12-28 (item #253), with these parts of the same decision:

- Choices with a right answer (e.g. which calendar) become a **picker of the real options** wherever the add-on
  can list them.
- The add-on's Secrets page runs a **real check** (read one event, one email) before it says Ready.
- **Add your computer waits** until the computer is online ("Waiting for {name} to come online") before setup
  continues.
- **Install picks the computer automatically** when there is only one; the picker shows only with two or more.

The question as asked, kept as the record: the Choices part (calendar type, IMAP host, a city) lives in the K2
snapshot today, so the web cannot show their current values. **Recommendation: yes.** The node publishes a package's non-sensitive settings in clear, as
[2026-11-01](decisions/2026-11-01-node-settings-without-k2.md) does for voice and hardware scalars, and both
surfaces write them through one route; only fields the package marks sensitive take Q1's sealed path.

### Q3. What happens to the Accounts page?

**Decided** by the user on 2026-12-28 (item #256): *"I like the flow of accounts being able to auth easily on web
for multiple packages."* Accounts stays an **active** page, not read-only:

- Signing in there serves **every add-on that uses that provider**.
- Each add-on's Secrets page has the **same** Connect button for the **same** shared sign-in, never a second
  sign-in.
- Accounts keeps **Sign in**, **Sign in again (more access)**, **Sign out** and #254's **"Used for"** line, the
  same on web and phone.
- Spotify: see [Spotify](#spotify).

The question as asked, kept as the record (superseded by the decision above): **Still open.** Decided since
(item #255): the shared Google and Microsoft sign-ins **stay shared now**; Google
shows its unverified-app warning until it passes CASA (Google's security assessment for restricted scopes such
as Gmail's), which only removes the warning ([Shared sign-ins](#shared-sign-ins-credentials-once)). The rest of
the user's leaning (2026-12-28, item #253), **not a decision**: drop Spotify; later, curate which sign-ins are
offered.

**Recommendation: keep it as a read-only "who is signed in to what" list**, off the setup path: each sign-in, the
add-ons using it, and **Sign out**. No Connect buttons on it (they are on each add-on's Secrets page), nothing in
setup links to it, and it moves under the person's own settings (You). The admin-only "use your own Google /
Microsoft / Spotify app" moves to Advanced. The alternative, deleting it, leaves no place to sign out of a
sign-in that several add-ons share.

## Build items (approved 2026-12-28; each with its item and state)

Web and phone screens of a step land together. Items marked *held* add an `/api` route or touch auth, so they
wait for the user's review.

1. **Node key** (M, *held*). X25519 key pair on the Go agent and Pi (keychain, else 0600 file; wiped on sign-out,
   re-enrolment, factory reset, `uninstall --purge`), registered with jarvisd and pinned per node (Q1 b),
   fingerprint on the node's page. Shared with #949's design. *Built (item #260, PR #1042)*: see
   [agent DESIGN, "The node key"](agent/DESIGN.md).
2. **Sealed secret writes and settings status** (M–L, *held*). The relay route for web and phone, the node opening
   and storing under the right scope, "which secrets are set", and (Q2, decided yes) non-sensitive choices in clear. A golden
   HPKE vector in `testdata/` the web and phone both test against. *Built (item #261, PR #1043)*: `POST
   /api/v0/nodes/{id}/secrets/sealed` (a member's sealed write, relayed as a `settings:sealed` config push, deleted
   on ack, dropped after 24 h), `PUT`/`GET …/secrets/status` (the node's report: which secrets are set, per person
   only for the caller, and the non-sensitive values). Suite DHKEM(X25519, HKDF-SHA256) / HKDF-SHA256 /
   AES-128-GCM, info `jarvis sealed secrets v1`, AAD the node id; plaintext `{node_id, package, user_id,
   request_id, sealed_at, values}` (null clears). The node stores each key under the scope its package declares and
   refuses another node, package, key set, person or request id than the relay's, a replay, or a write older than
   24 h. Choices go through the same sealed route (one route for both). Code and vector:
   `internal/agent/nodesettings/sealed.go`, `testdata/hpke_golden.json`; `internal/modules/cc/sealedsecrets.go`.
3. **Web: the add-on's Secrets page** (M). Sign in, Passwords and keys, Choices (pickers of the real options
   where the add-on can list them), the real check before "ready", opened after Install (computer picked
   automatically when there is one); Add your computers waits for the computer to come online. Deletes
   `SetupNote`, `SETTINGS_NOTE`, `FinishOnPhone`; moves `ConnectGmailButton` off Accounts and Add-ons. The agent
   page's Secrets section takes the same words. *Built (item #262, PR #1044)*: `/addons/{node}/{package}` on the web, opened
   from Install, Add-ons ("Your add-ons"), Connect and Accounts. The add-on is named by its **package name**
   (`email`), the same name the sealed write carries.
   - *What it shows* comes live from the device: `POST /api/v0/nodes/{id}/packages/{package}/setup` asks it for the
     fields, choices and sign-ins as the person on the page (`draft` carries unsaved choices, never a secret, so the
     fields that follow a choice show at once). Sensitive values are never answered.
   - *Save* seals every value in the browser (`web/admin/src/lib/hpke.ts`, tested against the vector of item 2; pure
     JavaScript, because browsers have no WebCrypto on a plain-http home address), then
     `POST …/packages/{package}/check` with that write's `request_id`: the device applies it, then tries the add-on
     as that person. Ready, failed (with the add-on's words), unchecked, refused, or waiting.
   - *The check* is the add-on's own `setup_check()` when it has one. Otherwise the device reads what the add-on
     already reads for a briefing or a board (one person's events, their unread mail), whose notice says what is
     missing. *Pickers* come from the add-on's `setup_options(key)`; without it a choice is its declared values, or
     text. Both hooks are optional and new: no released package has them yet, so today Calendar's "which calendar"
     and Email's folder stay text until those packages add `setup_options`.
   - *Online* means connected: `GET /admin/nodes` gains `connected`, because `online` ("heard from within 15
     minutes") is true from the moment a computer registers, before it can take an install.
   - *Uninstall* is there for superusers, as Install is, and deletes the add-on's settings, secrets and saved data.
   - The home checklist's inbox item is also done once Email or Calendar passed its check for that person, for
     the inboxes that have no shared sign-in (iCloud, Yahoo).
   - *Left for other repos*: `setup_options` / `setup_check` in the Calendar and Email packages, and their setup
     guides, which still send people to Accounts.
4. **Package's own OAuth on the web** (S–M). A15 through the browser, sealed to the node. *Built (item #263, PR
   #1046)*, with Spotify option 2 ([Spotify](#spotify)). The cmd-spotify side is follow-up item #269.
5. **One setup checklist** (S–M). jarvisd keeps the steps and their states; both surfaces render it. *Built on the web
   (PR #1041)*; the phone's is in item 8.
6. **Invite QR** (S). People and the phone's members screen. *Built on the web (PR #1040)*; the phone's is in
   item 8.
7. **Accounts parity** (S). Q3 decided: Accounts has the same actions (Sign in, Sign in again, Sign out) and
   "Used for" line on web and phone; checks what #91/#93/#138 (in qa) already cover. With Spotify option 2, removes
   the Spotify entry from Accounts on both. *Partly done:* the "Used for" line is on the web (#254, PR #1036) and
   Spotify left the web's Accounts with #263 (PR #1046). The phone's Spotify row (jarvis-node-mobile, not
   checked here) and the parity check itself are not built and have no item yet.
8. **jarvis-node-mobile, batched** (L): the same Secrets page on the sealed path (for edits after setup), the
   checklist, the invite QR, pinning the node key. No first run on the phone. Shown on Android and iOS. *Item #267 (in qa).*
9. **Docs** (S): fold the answers into this file, STATUS.md's "Not ported, on purpose" and the decisions above.
   *Done (item #268)*: [decision](decisions/2026-12-28-setup-parity-approved.md).
