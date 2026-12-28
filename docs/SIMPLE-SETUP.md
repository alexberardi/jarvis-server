# Jarvis made simple

Status: spec, decided 2026-12-24 (S1–S8). The screens are mocked up and a non-technical tester signed off on
them (Q1), and a second tester's first notes are in; later tweaks go in as edits. The build is in the loop
(feature `simple-setup`). Items marked **(proposal)** are not decided yet. The new features were answered on
2026-12-24 (Q2): N1–N13 and N15 are in, N14 is not now. Q3–Q5 were answered the same day
([decision](decisions/2026-12-24-simple-setup-q3-q5.md)).
Setup in one place (one add-on Secrets page on the web and the phone, #247): [SETUP-PARITY.md](SETUP-PARITY.md), spec; Q1 decided (b), Q2 decided yes, Q3 open; first run stays on the web (#252).

Mockups: <https://claude.ai/artifact/TAaacPXn2Jxf79dWfAkz3S>, with a copy of every board in
[simple-setup/mockups/](simple-setup/mockups/). Each board's title is used below as the screen's
name. These are the target for the build; when this doc and a mockup disagree, this doc wins.

## Goal

A non-technical person (the user's examples: family members and a friend) installs Jarvis, invites the family and uses it
without ever being intimidated. Power users keep every option they have today. This applies to everything: the
installer, first run, the web app, the phone app and the desktop agent.

What "intimidating" meant in the 2026-12-24 survey of today's screens:

1. Remote models have no provider choice: the person types a base URL, picks an API dialect, types a model name
   and a context size in tokens (`web/admin/src/components/models/LabelsEditor.tsx`). The wizard has no remote
   option at all.
2. The wizard's first model step asks for "Prompt provider", "Tool calling" and "Thinking switch" and shows a red
   "voice turns will fail" banner (`PromptProviderCard.tsx`).
3. The setup token fallback ("copy it from the setup-token file in jarvisd's home directory", `sudo jarvisd
   setup-link`).
4. The labels idea: `live`, `background`, `cloud`, `embeddings`, "Share live's engine", "ctx × parallel".
5. The hardware step: "Which llama.cpp build", CUDA/ROCm/Vulkan/Metal, GPU per label.
6. The phone's "Config Service URL" dialog when discovery fails (`jarvis-node-mobile/src/screens/Auth/LandingScreen.tsx`).
7. Package secrets as raw fields: IMAP/SMTP host and port, "app-specific password", "Calendar Type" typed as
   text, "Access Token" and "Refresh Token" shown as fields.
8. Home Assistant: an IP address, then "Paste your HA long-lived access token".
9. Hugging Face: "owner/name", GGUF, mmproj, an `hf_` token.
10. The settings page lists raw keys (`web_search.enabled`, `relay.url`).
11. MCP connectors: "Create an app (an OAuth client)", "Client ID", "Callback address".
12. Pi provisioning: a hotspot, a manual IP and port, about six screens.
13. The first wizard screen can show port and firewall failures with shell commands.
14. Remote speech: "Base URL", "Timeout (ms)", even though presets exist.
15. Twelve wizard steps, five of them multi-GB model downloads, before anything works.

## Decisions

- **S1 (both audiences, installer first).** Design for the person who installs Jarvis and for invited members.
  Start with the installer's path: if a non-technical person can install it, members' screens follow.
- **S2 (Advanced per screen).** Each screen has a simple default and a folded **Advanced** section underneath
  with that screen's technical settings. **(proposal)** It opens by default when something in it differs from
  the default. There is no per-user "advanced mode" (it would unlock everything when only one feature needs it) and never a
  separate power-user app.
- **S3 (the brain is five cards).** Claude, ChatGPT (OpenAI), Gemini, **On this computer** and **Another
  computer**. The three cloud cards take only an API key and fill in everything else (models for chat and for
  working on its own, which can be changed (Q5), address, dialect, context size). "On this computer" is marked
  Recommended only when the hardware runs it well, and Jarvis picks the model. "Another computer" takes an
  address, detects Ollama or any OpenAI-compatible server, lists its models and reads the context size where
  the server reports it. **(proposal)** Speech stays on this computer by default with no question asked. Reuse
  the speech preset pattern (`SpeechPresetPicker.tsx`, `internal/voice/speechpresets/presets.go`).
- **S4 (first run is six steps).** You (name, email, password) → Jarvis's brain → Your home (name; town and
  time zone detected) → What Jarvis can do → Get the Jarvis agent (the download for this computer's OS, the
  others in a picker, one line on what it adds, the pairing code form, and a line once the new computer has
  joined; **Later** moves on) → Say hi (a live chat box and a QR code for the phone). **What Jarvis can do**
  (user 12-27) lists each capability as a plain switch with one easy line: under "Uses the internet", web
  search, reading help for web pages (the reader proxy), check for updates, the add-on store (Pantry) and sign
  in with Google and Microsoft (the relay); under "Stays on this computer", memories, learn from conversations,
  knows what is going on (ambient context) and voice recognition. Every switch starts on (item 223,
  user 12-27: most people wouldn't know what to turn off), web search and the reader proxy too; turn off what
  you don't want, here with one tap or later on Privacy. A value already stored is kept. The switches are `components/wizard/privacy.ts`, and the Privacy
  page keeps them afterwards. The checks and hardware detection run silently and appear only when something is
  wrong, in plain words with a fix. Voice and memory models download in the background. Voice recognition and
  cameras move to a **Get more out of Jarvis** checklist on the home page, and the desktop agent stays there too
  for whoever chose Later. Condition (user): everything that leaves the wizard must stay easy to find and turn
  on afterwards. (User 12-27: the agent step went back into the wizard, after What Jarvis can do.)
- **S5 (Models becomes Jarvis's brain).** One page in three parts: the brain card with Change (the same five
  cards); **What Jarvis can do** (talking, working on its own, hearing you, speaking voice, knowing who is
  talking, remembering and searching, seeing pictures, watching cameras), each with a status line and a switch
  or a button; and a folded Advanced with every current control regrouped (models per job, model library,
  downloaded models, hardware, engine settings, prompts). The simple view has no labels: one brain by default,
  and a different model for working on its own is an Advanced choice.
- **S6 (sign-in with Google and Microsoft).** Jarvis Automation owns one verified sign-in app per provider, so
  "Continue with Google" works on every install. Bringing your own app (client ID and secret) is the Advanced
  option, built at the same time if it is cheap, otherwise later. The SDK grows shared sign-in providers (see
  N1).
- **S7 (voice recognition needs a listener).** "Teach Jarvis your voice" appears only once the home has a
  shared listener, a desktop agent or a voice node; a phone is already one person. Samples are recorded on the
  agent or node, never on the phone. The phone only starts a recording on a node. The desktop agent gets voice
  recognition built in (today it signs in and runs as one user).
- **S8 (no all-settings page).** Every technical setting lives in the Advanced section of exactly one screen.
  The raw settings list goes away as a page; settings search, also by key, opens the owning screen with Advanced
  unfolded.

## Writing rules for every screen

- One sentence at the top says what the screen is for, in the household's words ("Jobs Jarvis does on its own",
  not "Standing tasks").
- Nothing technical outside Advanced: no keys, ports, URLs, model file names, units like tokens or ms.
- Defaults are detected or chosen for the person; a value they must type is a last resort.
- A problem is a sentence and a button that fixes it ("Bedroom speaker is offline since 9:12 am · Help me fix
  it"), never a code or a log line.
- Where saying it is easier than the form, the screen says so ("Or just say it: 'Wake me up at 6:30'").
- Every screen exists on the web and on the phone at the same time (2026-12-23 rule), except where the device
  decides (recording a voice happens on the node or agent).

## Screen map

What each mockup replaces. "Web" is `web/admin/src/`, "Phone" is `jarvis-node-mobile/src/`, "Agent" is
`internal/agent/firstrun/assets/`.

| Mockup | Replaces today |
| --- | --- |
| Download page (home server and Jarvis for your computer, colour-coded) | `jarvis-installer/site/index.template.html` |
| First run 1–4 | Web `pages/SetupWizard.tsx`, `components/wizard/*` (12 steps) |
| Jarvis's brain | Web `pages/ModelsPage.tsx` (Jobs, Catalog, Installed, Prompts, Hardware tabs) |
| Web home: Get more out of Jarvis | New; the home page's top card |
| Phone 1–4 (open, join, voice, home) | Phone `screens/Auth/LandingScreen.tsx`, `RegisterScreen.tsx`, `Settings/VoiceProfileScreen.tsx`, `Household/HouseholdHomeScreen.tsx` |
| Connect 1–4 (pick, Google, Apple, other), titled "Connect your inbox and calendar" | Phone `Household/CredentialsScreen.tsx`, `CredentialDetailScreen.tsx` for email and calendar; web: new `pages/ConnectPage.tsx` (`/connect`, the checklist's Connect). On the web, Apple and other inboxes show the steps and finish on the phone: an app password is only typed there (decision 2026-10-14). N9's lookup is `GET …/mobile/household/{id}/mail-settings?address=` |
| Desktop agent 1–2, its settings | Agent `index.html`, `settings.js` |
| Add 1, Speaker 1–2 | Phone `screens/Provisioning/*`, `Nodes/AddComputerScreen.tsx`; web `pages/AddDevicePage.tsx`, `SpeakerFoundPage.tsx`, `SpeakerRoomPage.tsx` (jarvisd talks to a speaker it heard, `cc/landevices_speaker.go`) |
| Smart home 1–2 | Phone `SmartHome/HADiscoveryScreen.tsx`, `HAAuthScreen.tsx`, `HADeviceImportScreen.tsx`, `DeviceRoomAssignmentScreen.tsx` |
| Camera: found a doorbell; Cameras | Phone `Devices/*` cameras; web `CameraAreasPage.tsx`, `CameraLivePage.tsx` |
| Settings home | Web `pages/SettingsHomePage.tsx` (the raw keys page `SettingsPage.tsx` is gone: every key is under its screen's Advanced) |
| People and invites | Web `UsersPage.tsx`, `HouseholdPage.tsx`; phone `Settings/HouseholdEditScreen.tsx` members part |
| Privacy | Wizard `PrivacyStep.tsx`; scattered toggles |
| Add-ons, Add-on setup | Web `StorePage.tsx`, `StorePackagePage.tsx`, `AddonsPage.tsx`; phone `Store/*` |
| Use Jarvis in other apps | Web `ConnectorsPage.tsx`, `AccessTokensPage.tsx`; phone `Household/ConnectorsScreen.tsx`, `Household/AccessTokensScreen.tsx` |
| Updates and health | Web `UpdatePage.tsx`, `LogsPage.tsx` and `TracesPage.tsx` (both move into its Advanced), `CheckStep.tsx` |
| Devices and rooms (web, phone), a speaker's page | Web `NodesPage.tsx`, `HouseholdNodesPage.tsx`, `DevicesPage.tsx`; phone `Nodes/*`, `Devices/*` |
| Phone: settings | Phone `Settings/SettingsScreen.tsx` |
| Routines, Jobs, Skills, Errands | Web `RoutinesPage.tsx`, `TasksPage.tsx`, `SkillsPage.tsx`, errands; phone equivalents |
| Home screen (boards) | Web `BoardPage.tsx`; phone `Home/BoardsScreen.tsx` |
| Phone line | Web `PhonePage.tsx` and the SIP settings keys |
| Recognise faces | Phone `Household/FacialRecognitionScreen.tsx` |
| Alarms, check-in, inbox, recipes, phonebook, chat | Their current screens, restyled to the writing rules |
| Accounts | New: one list of sign-ins per person, shared across add-ons (N1) |
| Your home + house rules | Web `components/account/HouseholdSettings.tsx`, `HouseholdVoiceAndPlace.tsx` |
| When the brain stops working; Help me fix it | New |

Pages that stay as they are and are reached from an Advanced section: logs, traces, workflows, the Forge
package workshop, autonomy internals.

## Where each setting lives (S8)

Settings are the `settings.Definition` values, including the model-choice ones made by `llm.SlotSetting`
(a few hundred on 2026-12-24, counting the per-label engine fields). Their `Category` and the screen they move to are below. The build adds a `Screen`
field to `settings.Definition` and a test that fails when a definition has none, so the redesign orphans
nothing. Where a category splits across screens, the field is set per key.

| Category | Screen (Advanced unless noted) |
| --- | --- |
| `llm`, `llm.live`, `llm.background`, `model`, `engine.downloads`, `engine.<label>` | Jarvis's brain (engine settings, model library) |
| Every `llm.SlotSetting` (the model for one job: `conversation`, `memory`, `signals`, `watches`, `research`, `checkin`, `goals`, `review`, `boards`, `skills`, `workflows`, `computer`, `errands`, `phone_calls`, `recipes`, `ocr.processing`) | Jarvis's brain → Models for each job |
| `tts`, `whisper`, `voice` | Jarvis's brain (speaking voice, hearing you, wake word); per-node values on a speaker's page |
| `image`, `ocr.providers`, `ocr.processing` | Jarvis's brain (seeing pictures) |
| `memory` | Privacy (what Jarvis remembers) |
| `web_search`, `relay`, `pantry` | Privacy (simple switches); the store's other options on Add-ons |
| `phone_calls` | Phone line |
| `attention`, `inbox` | Your home → Notifications for the household's limits (web and phone); each person's own choices in their notification settings |
| `cameras` | Cameras |
| `computer`, `browser`, `errands` | Errands; per-computer values on the agent's own settings |
| `smart_home` | Devices and rooms |
| `watches`, `signals` | Routines |
| `goals`, `proposals`, `autonomy` | Your home → house rules |
| `household`, `persona`, `conversation`, `chat` | Your home |
| `oauth` | Accounts |
| `auth`, `auth.token` | People |
| `updates`, `health_check`, `logs`, `queue`, `server`, `parse_job`, `scraper` | Updates and health |
| `setup` | None: internal state, never shown |

Per-node settings (the node settings schema) live on that device's page; package settings live on that add-on's
setup page.

## New features the mockups need

Decided (build them):

- **N1, shared sign-in providers in the SDK.** Today `AuthenticationConfig` (`jarvis_command_sdk/authentication.py`)
  already groups commands that name the same `provider` so they share sign-in state, but each package brings its own
  client ID, sign-in URLs and token fields. The new part: Google and Microsoft become built-in providers with a
  Jarvis-owned client, and a package declares only `provider="google"` and its scopes; it no longer carries a client
  ID, URLs or token fields. Jarvis signs each person in once per provider, merges the scopes every installed package
  asks for (asking once more when a new package needs more), stores and refreshes the tokens, and hands a fresh
  token to the command when it runs. The Jarvis-owned app is the default; your own client ID and secret go in
  Advanced. Packages using today's form keep working (Spotify, Home Assistant and the rest). Registering and
  verifying the Google and Microsoft apps is a process for the user to start early; it takes weeks.
- **N2, QR sign-in on the phone.** The Say hi step, the web app and invites show a QR code. Scanning it with the
  phone's camera opens the Jarvis app already pointed at this server and signed in (or, for an invite, joined).
  One use, a few minutes' life. This also removes the "Config Service URL" dialog. Today the app's only QR scan
  imports node keys (`services/qrImportService.ts`).
  **Server side (built, #67):** `POST /auth/signin-codes` (any signed-in user; also `/api/auth/…` on the web
  port) answers `{code, expires_at, url, qr_svg}`. The QR carries
  `jarvis://signin?server=<config URL>&code=<code>`: `server` is the config port on the host the web app was
  opened at (left out behind a tunnel or proxy whose Host names no port), and the code lives 5 minutes; a new
  code replaces the user's unused one. The phone opens the link, points itself at `server` (as the Config
  Service URL dialog does today), finds `jarvis-auth` in `<server>/services` and calls
  `POST <auth>/auth/signin-codes/redeem {code}` (on the single port: `<server>/auth/auth/signin-codes/redeem`),
  which answers what `POST /auth/login` does, once (401 `Invalid or expired sign-in code` otherwise; the
  per-IP flood guard applies). The invite QR is not built yet.
- **N3, voice recognition on the desktop agent (S7).** "Just me" or "The whole family" at pairing; with the
  family, the agent records each person's samples on its own screen and answers as whoever spoke. The agent's
  voice client already reads `speaker.user_id` from the transcript (`internal/agent/voice/client.go`).
  Built (loop #83): the agent sends `who_uses` in its heartbeat's capabilities; on "family" jarvisd runs the
  speaker pass and answers as whoever spoke (`voiceOwner`, decision
  `2026-10-14-desktop-voice-speaks-as-its-owner.md`). Provider tokens stay the signed-in member's.
- **N4, start a voice recording on a node from the phone.** The phone picks the speaker, shows the sentence,
  and the node records. Built server side (loop #83): `POST /v0/mobile/voice-profile/start-node-enrollment`
  (and `-verification`) records on a Pi or on a family computer's agent; a "just me" computer answers 409.
  The phone's screen is loop #111.
- **N5, test sound on a speaker's page.** Plays a short sound on that node. It starts at a low volume.
- **N6, provider cards and key check.** The five brain cards with a live "Key works" check and per-provider
  defaults. The provider addresses and dialects are known (`internal/modules/llm/engine/config.go`; the
  test-only `livetest` table has them too, with cheap models picked for CI). Each card shows a model
  list with the provider's mid-tier model chosen; any listed model can be picked (Q5). Under it, an
  estimate of the monthly bill for a stated day ("10 questions, 1 errand, 3 skills or routines a day",
  editable). **(proposal)** It is computed from a price list shipped and updated with each release and
  from measured tokens per kind of action, and once Jarvis has history the screen shows what was actually
  spent instead. The
  estimate assumes prompt caching, which jarvisd uses for Claude and the providers apply on their own.
  A first measurement (2026-12-24, 36 node tools) put a question at about 1.8 model calls of 5,800 input
  and 45 output tokens; an errand is not measured yet and probably dominates the bill.
  Server side built (2026-12-24): `internal/modules/llm/brainpresets` (presets, the dated price list
  `PricesAsOf`, tokens per action, the check) behind `GET /api/brain/providers`, `POST /api/brain/check`
  and `GET /api/brain/estimate`, all superuser. The errand and skill token figures there are placeholders
  until usage history measures them. `TestQuestionCachePrefixIsStable` (cc) keeps the cached prefix free of
  the clock and the speaker. Each cloud card has **How to get a
  key**, a popup with four plain steps (a picture each) and a button to the provider's key page:
  platform.claude.com/settings/keys, platform.openai.com/api-keys and aistudio.google.com/apikey (check each
  address when building). It says that paying for a key is separate from a Claude.ai or ChatGPT Plus
  subscription, and that Gemini's free tier lets Google use what is sent to improve its products until billing
  is on.

Decided on 2026-12-24 (Q2, user):

- **N7, the brain-down fallback.** When the cloud key fails (no credit, revoked), the web shows the problem at the
  top of every page, the person who set Jarvis up is told, and speakers say it once. Device control, timers and
  music keep working. Offer "Use a different brain" and "Switch to this computer for now".
- **N8, Help me fix it.** A step-by-step check for an offline device, ending in "Send a report to whoever set up
  Jarvis".
- **N9, email settings by address.** Typing an address fills the IMAP and SMTP servers and ports (the usual
  autoconfig lookups mail apps use) and says, with steps, when the provider needs an app password. The fields
  stay editable in Advanced. If Jarvis doesn't already know the settings, it sends only the part after the @ to
  Mozilla's public list (`autoconfig.thunderbird.net`) and the email provider, and the page says so.
- **N10, Child and Guest roles,** beside Admin, Power User and Member. A child can't buy things, change settings
  or reach adult content; a guest's access ends on a date and covers what the inviter picks (for example lights
  and music).
- **N11, each person signs in to their own Spotify.** Someone without one falls back to the home's account if one
  is set.
- **N12, finding devices on the Wi-Fi.** "Add to your home" lists what it finds (Home Assistant, Hue bridges,
  TVs, cameras) to tick; typing an address moves to "Add it by hand". Each kind needs an add-on that controls it.
- **N13, Outlook and Microsoft 365 calendars** in the calendar add-on, so the Microsoft card connects email and
  calendar.
- **N15, per-person house rules, enforced.** A rule may name a person ("Riley can't change the thermostat").
  Jarvis turns it into a limit checked before acting, not only an instruction to the model, and shows how it
  read the rule.

Not now: **N14**, getting a phone number from inside Jarvis. The phone line stays a by-hand SIP setup in
Advanced; its screen says so plainly.

Held for the user's review under AGENTS.md's merge holds, even with an independent approval: N1 (token storage
and client secrets), N2 (sign-in), N3 (who the desktop agent acts as), N10 and N15 (roles and permission
checks), and any PR that adds an `/api` route
(N4's start-a-recording route, N5's test sound, the key check of N6).

## Build order

Each step is one or more loop items; web and phone screens of a step ship together (mobile merges batch). No
step depends on a later one.

1. **The brain and first run.** N6, Jarvis's brain page, the four-step first run, the Get more out of Jarvis
   card, the silent checks, and N2 (the Say hi step's QR code needs it).
2. **Phone first launch and members.** The phone's open and join screens (using N2), the member home with its
   checklist. The voice item stays hidden until step 6.
3. **Accounts.** N1 in the SDK, jarvisd and the phone; Connect 1–4. The Google and Microsoft verification
   starts before this step.
4. **Settings.** The `Screen` field and its test, Settings home with search, People, Privacy, Your home (with
   Notifications), Updates and health, Use Jarvis in other apps, Accounts. The raw settings page stays,
   reachable from search, until step 7.
5. **Devices.** Add to your home, speaker, smart home, camera, Devices and rooms, a speaker's page, N5.
6. **The desktop agent and voices.** Its two pairing screens, its settings page, N3, N4, and the phone's voice
   screen.
7. **Everything else** restyled to the writing rules: routines, jobs, skills, errands, boards, cameras, phone
   line, alarms, check-in, inbox, recipes, phonebook, chat, add-ons; N7, N8, N11, N15, and N9, N10, N12, N13 if
   not done earlier (N9 and N13 fit step 3, N10 step 4's People, N12 step 5). Then, once every
   definition's screen is built, the raw settings page goes (done 2026-12-25: SettingsHomePage's test fails a server screen with no page).

## Open questions

None open. On 2026-12-24 the user sent the build to the loop; later tester notes go in as edits. Items marked
**(proposal)** are built as written unless the user changes them (my call when handing over, not the user's).

Answered: Q1, the non-technical testers. The first signed off on the overall effort. From the second's notes the
user asked for (2026-12-24): a How to get a key popup with each provider's key page and steps; a new name for
"Background work" (the user picked **Working on its own**); "Connect your email" becomes **Connect your inbox**;
and a breakdown of the server and the desktop agent on the download page, colour-coded. The details are as drawn
on the canvas, which the user approved ("that looks good to me"): the purple home server (start here, once per
home), the teal Jarvis for your computer (optional, each computer used) and the connection picture. N6's notes
on subscriptions and Gemini's free tier are additions, not the user's words. Q2 is the N list above. Q3–Q5
([decision](decisions/2026-12-24-simple-setup-q3-q5.md)): the download page stays on jarvisautomation.io with
one button for the visitor's computer; "Another computer" covers Ollama and OpenAI-compatible servers, with
another Jarvis server in Advanced; the cloud cards as in N6.
