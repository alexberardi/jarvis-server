# Setup parity: one setup, on the web or the phone

Status: spec, **open question P1 for the user** (below). Loop item #241, from the user on 2026-12-28:

> it's completely arbitrary switching from phone to web back and forth. it needs to live in both places and it
> needs to be more seamless... an unsavvy user would have no clue how to get this working.

This builds on [SIMPLE-SETUP.md](SIMPLE-SETUP.md) (S1–S8, its screen names and writing rules) and changes one
boundary: the 2026-12-09 rule that anything needing K2 stays on the phone ([STATUS.md](STATUS.md), "Not ported,
on purpose"), together with [2026-10-14](decisions/2026-10-14-desktop-agent-node-settings-k2.md),
[2026-11-01](decisions/2026-11-01-node-settings-without-k2.md) and the "nothing goes to the web admin" line of
[2026-12-22](decisions/2026-12-22-desktop-agent-local-secrets-and-k2-keychain.md). Nothing here is built until P1
is answered; the build items are at the end.

## Every setup action, and where it lives today

Checked on main at 22eae661 (web, agent page) and on a 2026-12-21 copy of jarvis-node-mobile (`ca6243c`, the
phone column; Connect and shared sign-in landed after it, so the phone's state for those rows is marked
*not checked*). "Web" is `web/admin/src/`, "Phone" is `jarvis-node-mobile/src/`, "Agent page" is the desktop
agent's loopback page `internal/agent/firstrun/assets/` (`jarvis-agent setup`).

| # | Setup action | Web | Phone | Agent page | Where it breaks parity |
| --- | --- | --- | --- | --- | --- |
| A1 | Create the household and its first admin | First run, You (`pages/SetupWizard.tsx`, `components/wizard/AccountStep.tsx`) | No: the phone only signs in or registers on a server that already has an admin (`screens/Auth/*`) | No | Web only. The setup token gates it ([AD2](admin/QUESTIONS.md)). |
| A2 | Jarvis's brain, home, what Jarvis can do | First run steps 2–4 (`BrainStep`, `HomeStep`, `CapabilitiesStep`); later Brain, Your home, Privacy pages | Household settings in part (`Settings/HouseholdEditScreen.tsx`); no brain | No | Brain is web only. |
| A3 | Sign the phone in | Say hi QR and `components/setup/PhoneSignInQR` (N2, #1008) | Opens `jarvis://signin` | No | Fine: one surface hands to the other on purpose. |
| A4 | Settings / encryption key (K2): create | Never | Made by the phone when it sets up a node or first opens its settings, sent over the AP or the K2 relay (`POST /nodes/{id}/k2`, [cc/05](cc/05-nodes.md) §3.3) | The agent keeps its own K2 in the keychain; the page says "The Jarvis app shows these once it has set up encryption" | **Phone only.** Until a phone has done it, no add-on secret can be set anywhere, even on the agent page (`secrets-no-k2`). |
| A5 | K2: back up (QR), import, sync to other phones | No | `components/K2QRCode` on a node, `ImportKey/ImportKeyScreen.tsx`, "Sync to other nodes" | No | Phone only. |
| A6 | K2: reset | `components/nodes/ResetKey.tsx` on a node's card ([2026-12-06](decisions/2026-12-06-k2-reset.md)) | Deletes its local key after a reset | No | Web only, then the phone must set a new key. |
| A7 | Add a computer (desktop agent) | First run, Get the Jarvis agent (`AgentStep.tsx`), Add-ons page pairing form, Nodes "Pending pairings" | `Nodes/AddComputerScreen.tsx` | "Find your Jarvis" (`pair-view`), Just me / The whole family | All three, with different words. |
| A8 | Add a speaker / Pi | `AddDevicePage`, `SpeakerFoundPage`, `SpeakerRoomPage` (a speaker jarvisd heard) | `Provisioning/*` (hotspot, Wi-Fi, about six screens) | No | Both, different flows; a by-hand device says "Finish setting it up in the Jarvis phone app". |
| A9 | Install add-ons | Store (`StorePage`, `StorePackagePage`, `components/store/InstallDialog.tsx`), superusers only | `Store/*` | No | Both, but the web's install dialog ends with "A package that needs accounts or keys is set up in the mobile app" (`SetupNote`). |
| A10 | Add-on settings (not secret: calendar type, IMAP host) | Only voice and Pi hardware scalars ([2026-11-01](decisions/2026-11-01-node-settings-without-k2.md)); Add-ons says "Package secrets stay in the mobile app" (`SETTINGS_NOTE`) | `Nodes/NodeSettingsScreen.tsx` (K2 snapshot) | Secrets section shows them for its own packages | **Phone** (or the agent page for that one computer). |
| A11 | Add-on secrets, household (`scope` node) | No | `Nodes/NodeSettingsScreen.tsx`, `Household/CredentialsScreen.tsx` | Secrets section, this computer's packages only, once K2 exists | **Phone**; the agent page for itself. The [QR pairing design](decisions/2026-12-22-pair-phone-with-desktop-agent-by-qr.md) would add other nodes from the agent page (not built). |
| A12 | Add-on secrets, per person (`scope: user`) | No | Same screens (the phone knows who is asking) | No: the page counts them and says they stay with the phone | **Phone only.** |
| A13 | Sign in to Google / Microsoft (shared sign-in, N1) | Accounts (`AccountsPage.tsx`), Connect (`ConnectPage.tsx`), tokens in jarvisd ([2026-12-24](decisions/2026-12-24-shared-sign-in.md)) | Not checked (after the 12-21 copy; Connect 1–4 is SIMPLE-SETUP build step 3) | No | Web; phone unknown. |
| A14 | Package sign-ins: Connect Gmail (#1026) | `components/accounts/ConnectGmailButton` (the shared Google sign-in with Gmail scopes) | Not checked | No | Web. |
| A15 | Package sign-ins, other OAuth (Spotify, a package's own provider) | Spotify app client ID on Accounts (N11) | `Settings/IntegrationAuthScreen.tsx`, tokens sealed with K2 to the node | No | **Phone** for the sign-in itself. |
| A16 | App passwords (iCloud, other inboxes), Home Assistant token | Connect's Apple / other end in "Finish on your phone" (`ConnectPage` `FinishOnPhone`); Smart home ticks Home Assistant (`SmartHomePage`) | `CredentialDetailScreen.tsx`, `SmartHome/HAAuthScreen.tsx` | Secrets section for its own packages | **Phone.** The web walks you there with a QR. |
| A17 | Voice: hearing, speaking voice, wake word, models | Brain page (S5), model downloads | No | No | Web only (fine: it is the server's). |
| A18 | Teach Jarvis your voice | No (STATUS: "the phone records it well") | `Settings/VoiceProfileScreen.tsx`; recording on a node via N4 (loop #111) | Family computers record their own samples (N3) | Phone. The recording happens on a node anyway (S7), so the web can start it too. |
| A19 | Invite members | People (`PeoplePage.tsx`): code, role | `Settings/HouseholdEditScreen.tsx` members part | No | Both; the invite QR (N2) is not built on either. |

**The pattern.** Everything that touches an add-on's secrets or a package's own sign-in (A4, A10–A12, A15, A16)
is phone only, because those values are sealed with K2 and only phones hold K2. Everything about the server
(A1, A2, A17) is web only. The rest exists on both with different words. The user's complaint is the first
group: an unsavvy person who started on the web is sent to the phone at add-on setup, and one who started on
the phone is sent to the web for the brain.

## One guided path, the same on both

Two lists, each shown the same way on the web and in the phone app, from one list of steps and states kept by
jarvisd (so finishing a step on one surface ticks it on the other at once).

**First run** (S4's six steps; who installs Jarvis). It starts where the person is:

| Step | Copy (top sentence, both surfaces) |
| --- | --- |
| You | "Make your account. You'll be the one who looks after Jarvis." |
| Jarvis's brain | "Choose what does Jarvis's thinking." (the five cards) |
| Your home | "Name your home. We found your town and time zone." |
| What Jarvis can do | "Everything is on. Turn off what you don't want." |
| Add your computers | "Jarvis on your computer can listen, talk and do things there." (download + pairing code; **Later**) |
| Say hi | "Say hello to Jarvis." (chat box; on the web also the phone QR, on the phone a "Use Jarvis on a computer" link) |

On the phone, first run starts when the app finds a jarvisd that has no admin yet. The setup token (AD2) reaches
it as a QR next to the printed setup link (`jarvis://setup?server=…&token=…`), so the phone never asks for a
token or an address.

**Get more out of Jarvis** (the home page card on the web, the member home checklist on the phone; same items,
same order, same words, each with a plain status line):

1. **Add a speaker** ("Put Jarvis in a room."): A8. Phone: the hotspot flow; web: "Add to your home" lists the
   speakers jarvisd heard, and the by-hand case shows a QR that continues on the phone (the one step where the
   device decides: only a phone can join a speaker's hotspot).
2. **Add-ons** ("Teach Jarvis new things."): A9, and right after Install, **that add-on's setup screen** (A10–A12):
   its choices, then its passwords and keys, then its sign-in if it has one. No "set up in the mobile app".
3. **Connect your inbox and calendar**: A13, A14, A16 (Google, Apple, Microsoft, something else). The app
   password is typed wherever the person is.
4. **Your accounts** ("Sign in once, for every add-on."): A13, A15 (Spotify and package sign-ins).
5. **Invite your family** ("Give each person their own Jarvis."): A19, with a code and a QR.
6. **Teach Jarvis your voice** (shown once a listener exists, S7): A18. Either surface picks the speaker and
   starts the recording on it; the sentence to read shows on the screen that started it.

The settings key (K2, A4–A6) is not a step in either list: it is made for each node without asking (as today)
and its backup, import and reset sit in that device's Advanced. With P1 answered (a) or (b), the web never needs
it.

**The agent page** keeps what only that computer can do (sign in to Jarvis, Just me / The whole family, its own
preferences while jarvisd is offline) and its Secrets section as a **loopback fallback** for when jarvisd is
unreachable. It uses the same add-on setup screen and wording.

## Open questions

### P1. May the web set add-on secrets by sealing them in the browser to the node's own key?

**Context.** Secrets need K2 today so that jarvisd never sees them. The proposal: every node (the Go agent on
desktops and Pis) gets an X25519 key pair whose private half stays on the node (keychain, else a 0600 file, as
K2 and the QR pairing design's key). The browser (and the phone, through the same path) seals each secret with
HPKE (RFC 9180 base mode, as the [QR pairing design](decisions/2026-12-22-pair-phone-with-desktop-agent-by-qr.md))
to that public key; jarvisd relays the ciphertext (nudge + authenticated pull, as `settings:secrets` pushes),
and the node opens it and stores it as if a phone had pushed it. The plaintext and AAD bind node id, package,
key, scope, the user it is for, a request id and a time, so a blob cannot be moved to another node, key or
person, or replayed. The web never reads a secret back: the node publishes only which secrets are set (metadata,
not values), and the screen shows "Set" with an empty field, as the agent page does now. K2 is not moved into
the web admin (the line the user drew on 2026-11-01); it simply stops being needed for this.

`scope: user` works on the web too: the web session knows who is asking as surely as the phone does. jarvisd
attaches the signed-in user to the relay, and the node stores the value under that user only when it matches
the user inside the sealed plaintext.

**Today no node has such a key.** There is no X25519/HPKE code in the Go tree; the QR pairing design's agent key
is not built (only its screenshot name exists). So this needs a node key on the agent, Pi and desktop alike;
one key pair can serve both this and the QR pairing design. A node that cannot make one (an old Python node, if
any are still in use) keeps the phone path.

**The honest caveat.** In the QR design the agent's public key reaches the phone **by camera**, a channel
jarvisd is not on, which is why that design holds even against a malicious jarvisd. In a browser, both the page's
JavaScript and the node's public key come **from jarvisd**. A compromised jarvisd could serve a key of its own
or JavaScript that sends the typed password elsewhere. HPKE base mode also says nothing about who sealed, so a
compromised jarvisd could *write* (not read) a secret of its choosing. So "jarvisd cannot read them" holds
against a passive or honest-but-curious server (database dumps and backups, logs, a body-logging bug, whoever
looks at the disk), not against an actively malicious one.

For scale, what a compromised jarvisd already reaches today: it serves the web login and holds every member's
Google and Microsoft refresh tokens ([shared sign-in](decisions/2026-12-24-shared-sign-in.md)); a Pi key already
reaches every member's access tokens (accepted 2026-12-24); and the K2 relay for headless nodes holds K2 itself
in jarvisd's memory and a `/tmp` file for one call ([cc/05](cc/05-nodes.md) §3.3).

**Options.**

- **(a) Seal in the browser, trust jarvisd for the key.** Simplest. Protects at rest and against a curious
  server, not a malicious one.
- **(b) (a), with the node key pinned on first sight and a fingerprint.** jarvisd records the node's public key
  when the node first registers it and refuses a different one for that node id unless the node is enrolled
  again (sign-out, factory reset). Phones keep their own copy and refuse a change; the node's page (speaker page,
  agent page) and the add-on setup screen show the same short fingerprint ("4 words") for anyone who wants to
  compare. Still the browser's JavaScript comes from jarvisd, so a malicious jarvisd can still capture what is
  typed into its own page; pinning stops a *later* silent key swap and makes one visible.
- **(c) The web seals only to keys delivered out of band.** A phone scans the node's key (camera) and vouches for
  it to the browser. Keeps the QR design's strength, but every node needs a phone first, which is the
  dependency this item removes.
- **(d) Keep the phone (today).** The web shows a QR hand-off for each secret (as Connect's "Finish on your
  phone"). Parity in reach, not in place.

**Recommendation: (b).** It removes the phone dependency the user asked to remove, keeps every secret out of
jarvisd's storage, logs and backups, and the extra cost over (a) is small (one stored key per node, one check, a
fingerprint string). Against a malicious jarvisd no option but (c)/(d) holds, and that jarvisd already reaches
the shared sign-in tokens, so (b) does not open a door that is shut today. The phone keeps the stronger
guarantee for those who want it (its code is not served by jarvisd, and it pins the key). This supersedes the
2026-12-09 "K2 stays on the phone" boundary for **secrets entered on the web**; K2 itself still never goes to the
web admin.

### P2. May non-secret add-on settings be readable by jarvisd? (follows P1)

A10's values (calendar type, IMAP host and port, a city) are not secret but live in the K2 snapshot today, so the
web cannot show them. **Recommendation: yes**, the node publishes a package's non-sensitive settings in clear,
the way [2026-11-01](decisions/2026-11-01-node-settings-without-k2.md) does for voice and hardware scalars, and
the web and phone write them through the same route; only fields a package marks sensitive take P1's sealed path.

## Build items (filed after P1 and P2)

Web and phone screens of a step land together; the phone changes are batched into one mobile item. Sizes are
rough. Items marked *held* add an `/api` route or touch auth, so they wait for the user's review (AGENTS.md
merge holds).

1. **jarvis-server, agent and jarvisd: the node key** (M, *held*). X25519 key pair on the Go agent (keychain,
   else 0600 file; wiped with K2 on sign-out, re-enrolment, factory reset, `uninstall --purge`), registered with
   jarvisd and pinned per node id (P1 b), fingerprint on the agent page and in the node list. Shares its key
   with the QR pairing design if that is built.
2. **jarvis-server: sealed secret writes and the settings status** (M–L, *held*). The relay route for web and
   phone (JWT; jarvisd checks household membership and attaches the user), nudge + single-use pull, the agent
   opening, checking AAD and storing under the right scope, then running what a `settings:secrets` push runs.
   The node publishes "which secrets are set" and (P2) its non-sensitive package settings. A golden HPKE vector
   in `testdata/` that the web and the phone both test against.
3. **jarvis-server, web: one add-on setup screen** (M). After Install and from Add-ons: choices, passwords and
   keys sealed in the browser (P1), the fingerprint (P1 b). Drops `SetupNote`, `SETTINGS_NOTE` and Connect's
   "Finish on your phone" for app passwords; Home Assistant's token goes in here too. The agent page's Secrets
   section takes the same wording.
4. **jarvis-server, web: package sign-ins on the web** (S–M). A15: the browser does the PKCE code exchange and
   seals the tokens to the node, as the phone does; a provider whose token endpoint refuses browser calls stays
   on the phone until it moves to shared sign-in (N1).
5. **jarvis-server: one setup checklist** (S–M). jarvisd keeps the Get more out of Jarvis steps and their states
   (one route both surfaces read); the web home card renders it with the copy above. Web "Teach Jarvis your
   voice" starts the recording on a node through N4's server side.
6. **jarvis-server and jarvis-installer: first run from the phone** (S). The setup QR (`jarvis://setup?…`) next
   to the printed setup link and on the first page.
7. **jarvis-server, web and phone: invite QR** (S). N2's invite part, on People and the phone's members screen.
8. **jarvis-node-mobile, batched** (L; may split into two PRs, both filed before the first lands): first run when
   the server has no admin (step 6), the checklist (step 5), the add-on setup screen on the sealed path with the
   web's wording (steps 2–3), package sign-ins (step 4), the invite QR (step 7), pinning the node key. Shown
   working on Android and iOS.
9. **Docs** (S): fold the answers into this file, STATUS.md's "Not ported, on purpose" and the decisions above.
