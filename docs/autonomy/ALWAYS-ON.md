# Always-on Jarvis: catching up with Claude Duet and OpenAI dots (spec)

Status: **specified 2026-12-12; G1–G8 built (2026-12-16).** Questions Q1–Q8 are decided (end of
this file); G4, G5, G7 and G8 have their own decision records. Sample data for staging:
`scripts/demo-sources` ([docs/dev/demo-sources.md](../dev/demo-sources.md)). Next: a few days on
staging. Speaking on a node (Q4) is held.

Paths are relative to `internal/modules/cc/` unless they start with `internal/`, `web/` or `docs/`.

## Why

Both big assistants now ship an always-on agent that works without being asked:

- **Claude Duet** (Anthropic; preview 2026-10-21, general 2026-12-10). Its own app (iOS,
  Android, Mac, web). It checks your connected apps every few hours, sends a morning brief,
  picks up tasks on its own, drafts and asks before it sends or buys. It has its own cloud
  computer and browser: you can watch it, take over to sign in or pay, and hand back.
- **OpenAI dots** (DevDay 2026-09-29; Plus and up from 2026-12-02). One named "primary dot"
  per user with its own cloud computer (Chrome on Linux). Schedules and recurring checks set in
  chat, read-only "proactive research" that forms memories from connected apps, Custom Rules
  (allow / ask / block per action), Auto-review before consequential actions, its own email
  address, reachable from Slack, Teams, iMessage (beta) and a voice call.

Jarvis has most of the parts (errands, computer use, watches, Custom Rules, routines, the inbox,
email and calendar packages, channels, phone calls) but they only move when someone asks.
What's missing is the layer that **watches your stuff, decides what matters and comes to you
first**, and a place for work to run while every computer in the house is off.

## Feature comparison

| Capability | Duet | dots | Jarvis today |
|---|---|---|---|
| Background check of connected apps (email, calendar, chats) | every few hours | read-only proactive research | **No.** Watches cover web pages and signals with fixed conditions (P2); calendar/inbox watches are P4, not built |
| Morning brief | yes, written by the model | daily calendar review | A routine can read a scripted briefing; nothing picks what matters |
| Comes to you first, with a recommendation | yes | yes | Only watches, signal automations and errands you started |
| One ongoing thread + a task list | Tasks tab (active, saved, past) | Activity + Scheduled | Chat per tab/device; errands, schedules, watches and routines on separate pages |
| Long work that wakes itself up | yes | yes | Goals (P5) not built; errands are one-shot |
| Works with your computers off | cloud VM + browser | cloud VM + Chrome | **No.** Computer use drives your own browser through the extension (C3, C9); that computer must be on |
| Watch / take over / hand back | yes | yes | Banner on the computer; no remote view |
| Sign in without the model seeing the password | 1Password, secure form | 1Password, secure sign-in | No; C13 fills contact details by placeholder |
| Allow / ask / block rules | standing rules | Custom Rules | **Built** (P1, `cc_tool_rules`); no admin page (P3) |
| Second check before an action runs | auto-mode classifier | Auto-review | Not built (P6) |
| Drafts you approve | email, posts, DocuSign | invoices, email | Email drafts into the mailbox's Drafts folder (#627) |
| Deliverables (sheets, docs, decks) | yes | yes | Spreadsheets and documents as files (#627); no decks |
| Memory from connected apps | carries Claude memory | forms memories from apps (not viewable) | Memories from conversations only |
| Connectors | 15,000+ | 4,000+ | Pantry packages; no MCP client |
| Reach | app, notifications | app, Slack, Teams, iMessage, voice, its own email | phone, web, desktop, every room by voice, Discord/Slack, push, phone calls |
| Payments | Link, Shop Pay | saved cards with approval | Out of scope (C12: no banking) |

**Where Jarvis is already ahead, and must stay ahead:** it runs at home on the household's own
models; it's a household, not one user; it's in every room by voice; it controls the house,
cameras and the door; it makes real phone calls; and nothing it learns is hidden (dots' own
memories can't even be viewed).

**Not chasing:** a cloud VM (the server is the always-on box), payments and money movement (C12),
teams of specialist agents, iMessage, the connector count itself.

## What to build

### G1. The check-in (the core)

A per-member background job, the **check-in**, on the durable queue:

1. **Collect** what's new since the last check-in from the member's sources: unread mail
   (the email package), today's and tomorrow's calendar, channel messages that mention them,
   watch hits, home signals, errands that finished or are waiting. Deterministic code, no model.
2. **Skip** when nothing is new: no model call. Most check-ins should end here.
3. **Triage** with the background model: each new item becomes *ignore*, *brief* (save for the
   next brief), *act* (draft a reply, create a reminder, start an errand, under the rules), or
   *now* (tell the member now, through the attention broker: push, inbox, a spoken alert).
   A recommendation goes with every question ("Move the 3 pm call? It's 40 min before your
   flight. I'd move it to Thursday 10.").
4. **Remember** what it saw and said (a ledger keyed by source item) so nothing is raised twice.

Builds on: the scheduler (`KindOnce` per row, like errand schedules), `notifyGated` and the
attention broker, the policy package, errands, the P4 inbox→signal hook. Default off, per
member, per source (Q1); hourly in waking hours (Q2).

**As built (2026-12-12, G1 slice 1).** Collection is a well-known context operation,
`checkin_items` (SDK 0.24.0, jarvis-command-sdk#30), so core names no package: `nodeContext`
fans it out to every live node of the household as the member (the user's answer to Q9: per-node
fan-out, which keeps the bus's issued-to rule), and the node's sidecar runs it with that member as
the current user, so a package reads only their mailbox or calendar. Email answers with unread
inbox mail (jarvis-cmd-email#7), calendar with today's and tomorrow's events
(jarvis-cmd-calendar#10). The server (`checkin.go`): `cc_checkin_members` (sources, hours) set
by each member at `GET/PUT /api/v0/mobile/household/{hh}/checkin`; an hourly cron tick queues a
run per member inside their hours; `cc_checkin_items` is the ledger (unique per member, kind and
item id; 30 days); new items are sorted once on the `checkin.model` slot (background) into
now / brief / ignore, with the items marked untrusted; "now" goes out as a gated push with a
recommendation; the first run of the day sends the brief (model-written, or the plain list when
the model fails). The sort runs on any model (a small one skipped it until 2026-12-15, Q8
superseded). Drafts and reminders (Q3, [decision](../decisions/2026-12-16-checkin-drafts-and-reminders.md),
`checkin_act.go`): the sort also marks mail waiting for the member's answer (`reply`) and a
deadline's date (`due`). A reply draft is asked of the command that returned the mail, on its node
and as the member (the email package's `checkin_draft`, jarvis-cmd-email#8, which posts its
Send/Ignore card; at most 5 a run). A deadline that isn't a calendar event gets a reminder at 9 am
the day before (else the morning of), which the hourly tick sends as a push and inbox entry, never
spoken; the brief lists both under "Done for you", with a Remove button per reminder
(`checkin.remove_reminder`, the member's own only). Asked for it, a known speaker hears their
latest brief (`my_checkin_brief`, `checkin_voice.go`; offered like the connector tools, only once
the speaker is known and their check-in is on); a scheduled briefing stays generic (Q7). Morning
Briefing has no trigger phrases any more (a migration clears the seeded ones), so a node no longer
runs it on "give me my briefing" before the model can choose the brief. (The agent's SDK pin is past 0.24.0, which has `checkin_items`.)

### G2. The brief

The check-in writes the morning brief: the few things that matter today, each with its source
and a suggested action button. Delivered as a push + inbox card, and spoken when the member
first talks to a node in the morning (or by a routine that already reads a briefing). Replaces
the scripted briefing as the default; the routine step stays.

### G3. One thread and a task list

Decided 2026-12-13 ([decision](../decisions/2026-12-13-one-thread.md)).

- **The thread is the chat.** Each member has one stored conversation with Jarvis. The Chat
  screen on the web and the phone shows it, and so does the member's linked Discord or Slack DM.
  Today none of these keeps history: the web keeps it in the browser tab, and the phone and
  channels hold it in server memory for 10 idle minutes.
  - **What goes in:**
    - The member's typed turns (web, phone, their channel DM).
    - Voice turns from a node that recognised their voice; unrecognised turns stay out.
    - Jarvis's own messages addressed to them, posted with their buttons: brief, check-in,
      their watches, their errands' results and questions, their reminders. These are
      inbox items with a `user_id`.
    - Household-wide cards (door, routines, cameras) stay in the inbox only.
  - **Channels:** everything that lands in the thread also goes to the member's linked DM when
    "Jarvis may message me" is on. Buttons become numbered choices; an answer there continues
    the same thread.
  - **Context:** a turn sends the model the last ~10 thread messages or the last 2 hours,
    whichever is smaller, including Jarvis's proactive messages, so "yes, book it" answers the
    brief. Older history is scrollable but not sent.
  - **Privacy and retention:** only the member reads their thread (not household admins).
    Messages older than 90 days are deleted; each member can change that or clear the thread.
  - **The inbox stays** as the list of cards; a card in the thread is the same item (one id).
  - **Conversations** (2026-12-28, loop item 226: ChatGPT-style history replaces the phone's
    always-on single thread view). The thread's chat and voice messages carry their
    `conversation_id` and `node_id` (cc migration 20261228010640), and the member lists and reopens
    them. Only the member, as for the thread:
    - `GET /api/v0/mobile/household/{household_id}/conversations?before=<cursor>&limit=<n>` (default
      20, at most 100): `{conversations: [{id, node_id, first_user_text, started_at, last_at, open}],
      next_before}`, newest activity first. `next_before` (an int, null on the last page) is the
      `before` of the next page. `open` is true while it is still the caller's live chat
      conversation (10 idle minutes), so `POST /mobile/chat` with that `conversation_id` and
      `node_id` continues it; a closed one is read-only. Voice conversations list too, never open.
    - `GET …/conversations/{conversation_id}`: `{id, messages: [thread message…], open}` oldest
      first, 404 `Conversation not found` for one the caller doesn't have. An open one whose node
      now reports other tools than it started with adds `tools_changed`.
    - **`tools_changed: {added: [names], removed: [names]}`**: a conversation keeps the tools it
      was warmed with (prompt bytes, prefix cache), so a package installed or removed meanwhile is
      not usable in it. Each continued chat turn asks the node for its tools beside the LLM turn
      (report_tools, at most 3 s, skipped for an offline node) and its `done` carries the key
      while they differ; the detail read asks the same way. Names are the tool names made readable
      (`get_calendar_events` → "Get calendar events"): a node's report has no other label. Clients
      say e.g. "Get calendar events was added: start a new conversation to use it".
- **Tasks:** one list over what exists: errands (running, waiting on you, scheduled),
  reminders and schedules, watches, and later goals. Active, scheduled and done, with Stop and
  Edit. Each member sees their own; a household admin can switch to the whole household's.
  Household routines and triggers keep their own pages.

**Slices:**

1. Thread storage and writes (new table, every source above, retention), the thread API and
   the model context.
2. The web Chat page loads the thread and shows Jarvis's messages with their buttons.
3. Channel delivery of thread messages, with numbered choices.
4. The Tasks API and web page (new list routes for errands and watches). Edit opens Chat with the
   task named, and Jarvis changes it with `change_scheduled_errand` or `change_watch`
   ([decision](../decisions/2026-12-13-tasks-edit-in-chat.md)). Reminders and timers live on the
   nodes and are not listed yet.
5. Mobile Chat and Tasks screens (node-mobile; batched, since every mobile merge ships).

### G4. Goals (P5)

Long work that wakes itself: "find us a used minivan under $25k this month", "keep an eye on
flight prices to Denver for March". The wake loop, child errands, a budget and a weekly card, as
in [PLAN.md](PLAN.md) §3, with the user's 2026-12-14 answers
([decision](../decisions/2026-12-14-goals.md)):

- Goals are rows in **Tasks**, with their errands and watches under them and a timeline when
  opened.
- A goal **posts to its member's thread** when something real happens, plus a weekly summary
  card. Quiet wakes post nothing.
- **The model picks the next wake**, from 1 hour to 1 week; a finished child errand wakes it
  early. Budget: 5 errands a week, no calls, unless the member changes it.
- **It ends** when met, at its deadline (with a summary), or when stopped. Without a deadline it
  asks after 30 days and pauses if unanswered.

**Slices:**

1. The goal itself: `cc_goals`, `goals.enabled`, `set_goal` and the stop and change tools, the
   wake loop with a planner that can note progress, ask, or end the goal, thread posts, and
   goals in the Tasks API. A `pipeline goals` suite measures the planner.
2. Goals act: proposing errands and watches (`goal_id` on both), the budget, and the early wake
   when a child errand finishes.
3. The weekly card, and goals with their children and timeline on the web Tasks page.
4. Mobile Tasks (node-mobile; batched).

**As built (slice 1, 2026-12-14).** `cc_goals` holds the goal, its budget and its own log
(`progress`, the newest 100 entries: the planner's notes, what it asked and told, what the member
said). `set_goal`, `list_goals` and `change_goal` (a note, a new objective or deadline, or pause,
resume, stop) are offered with `goals.enabled` on (Household page, Features) and a known
speaker; a repeated `set_goal` for a live goal of the same title adds its words to that goal. The
first wake is two minutes after it is set, and a member's note or change wakes it a minute later.
Each wake is one call on the `goals.model` slot (background by default; thinking off;
`goals.PlannerSchema`) answering wait, ask, update or done with the next wake in hours. Only the
member ends a goal early: a "done" with nothing from the member since the planner's last turn
is a wait, so a page or note can't end it. Posts go through `notifyGated` to the member's thread
and phone. The 30-day check has Keep going and Stop buttons. Tasks lists goals (kind `goal`)
with Stop and Edit. `pipeline goals` (12 cases): prod Gemma 26B 11/12 (its miss, a wake past
the deadline, is capped to the deadline in code); local Qwen 9B 10/12, both misses an extra
question or a "got it" message. `scenarios/goals.json` 3/3 on Qwen 9B.

**As built (slice 2, 2026-12-14).** A wake can also start an **errand** (a task for the errand
planner) or set a **web watch** (a page or a search, a condition), and the prompt lists the
goal's errands and watches with their state, the errands left this week and whether a watch is
possible. A goal's errand is an ordinary errand drafted from the server's tools (no node): the
household's rules decide between a Run card and autorun (A7), and with no call budget left the
planner gets no `make_phone_call`. The budget counts the errands the goal started in the last 7
days (its log, so one still being planned counts). `cc_errand_plans.goal_id` and
`cc_watches.goal_id` link the children: a finished run (or one that couldn't be planned) and a
watch's alert are logged as a result and wake the goal a minute later. A goal's watch ends at its
deadline and when the goal ends. `change_goal` sets `errands_per_week` and `calls_per_week`. In
code (`goals.Guard`), whatever the model says: only the member ends a goal early, a question waits
for its answer before another, one errand is under way at a time (awaiting its Run tap or
running), and no wake passes the deadline. The member sees each errand's
card and each watch's alert themselves, so the goal updates only when it adds something.
`pipeline goals` (17 cases): prod Gemma 26B 16/17 (its miss, a second errand while one ran, is
now held off in code); local Qwen 9B 15/17 (it searched where a price threshold wanted a watch,
and repeated a "nothing found" result).

**As built (slice 3, 2026-12-14).** Every week after a goal starts, its wake first posts a
summary card to the member's thread and inbox (no push; with Stop): what it did that week, from
its log alone (no model call), and the latest news; a quiet week says so. The next wake is never
later than the next card. The Tasks API marks a goal's errands, plans and watches with `goal_id`
and gives each goal its `timeline` (its log, newest first, at most 50 lines). The web Tasks page
lists those children under their goal (a goal is flagged "Needs you" when one of them waits on
the member) and shows the timeline behind a Show timeline toggle.

### G5. Jarvis's own browser

jarvisd supervises a headless Chromium (as it supervises llama-server) with its own profile,
driven by the same element layer the extension uses. Browser errands run there when no computer
with computer control on is available, so a request from the phone works with every computer
off.

- **Live view and take-over** from the web and the phone (CDP screencast + input relay): watch,
  take over, hand back.
- **Sign-in hand-off:** the model pauses, the member signs in through the live view, the
  session stays in that profile. The model never sees the password. No password manager in v1.
- Opt-in per household; warns about RAM on small servers. Bot walls hit this browser harder
  than a real one; the member's own browser stays the first choice when it's on.

**Decided (2026-12-14, [decision](../decisions/2026-12-14-server-browser.md)):** a pinned
chrome-headless-shell downloaded on opt-in (the distro's `chromium` on Linux ARM); one profile
per member, started on demand and stopped after ~10 idle minutes; the member and household admins
may watch and take over (the member sees who, and it's logged); a CAPTCHA pauses the errand and
asks the member (an hour, then it stops); downloads go to the errand's inbox result (25 MB, 30
days); a household admin turns it on, each member may opt out, and it warns below 8 GB of RAM.

Slices: (1) jarvisd fetches and supervises Chromium, one profile per member, and browser
errands run there when no computer with computer control is on; no live view yet. Built in two
PRs: 1a the browser itself, 1b errands on it. (2) Live view
and take-over on the web, with the admin banner and log. (3) Sign-in and CAPTCHA hand-off, and
downloads to the inbox. (4) The live view on mobile (node-mobile, batched).

**As built (slice 1a, 2026-12-14).** `browser.enabled` (Household → Features, admins) starts the
download of the pinned chrome-headless-shell (`engine.KindChromium`, every server platform but
Intel Macs; `browser.chromium_path` overrides). `cc/serverbrowser` runs one per member on demand
(profile `<home>/browser/profiles/<user id>`, owner-only), driven over `--remote-debugging-pipe`
so no other process can attach, stopped after 10 idle minutes and with jarvisd. Where Chromium
says it has no usable sandbox it refuses (`ErrNoSandbox`) unless `browser.allow_no_sandbox`;
`jarvisd doctor` checks and `--fix` writes `/etc/apparmor.d/jarvisd-chrome-headless-shell`.
Not yet on Windows servers (Go can't hand Chromium the pipe there).

**As built (slice 1b).** With the switch on and Chromium downloaded, `computerTargets` lists
`computer.ServerBrowserNode` after the connected computers and before those asleep or off; the
errand step never gives it a desktop task or a taught workflow's replay. `computerExec` hands
such runs to `serverbrowser.Executor`: a tab per run in the member's browser, the extension's
own page functions (`serverbrowser/page.js`, a verbatim copy `TestPageScriptMatchesTheExtension`
keeps in step) in an isolated world, the agent's rules (`computeruse.CheckBrowserStep`, shared
with the agent now) and approvals bound to the server browser. Every connection the browser
makes goes through a loopback proxy that dials with jarvisd's SSRF guard, so its pages can't
reach the LAN or the server's own services. Limits: the main frame only (a form in an iframe
isn't listed); no files (computer_files fails).

**As built (opt-out).** A member switches it off for their own errands on the Account page
(`browser.member_enabled`, per member, every household; GET/PUT
`/api/v0/mobile/household/{id}/server-browser`, the caller's own only). `computerTargets`, the
errand planner's menu, the run_errand gate and the turn's hint all take the errand's member, so
an opted-out member's errands use only their computers, and with none on they're told where to
turn it back on.

**As built (slice 2, the web live view).** Tasks shows **Watch** on an errand whose page is open
in Jarvis's browser (`live`), for its member and household admins (GET/POST
`…/tasks/errand/{id}/live`). The page is a CDP screencast (`Page.startScreencast`, JPEG, while
anyone watches) over SSE, with who is watching and who has taken it over. **Take over** gives one
viewer the page (pointer, wheel, typed text and named keys, `Input.dispatch*`); the run's next
`Act` answers Paused, so the errand parks on its Paused card ("Paused while you use Jarvis's
browser"). **Hand back**, or the card's Continue, carries it on. An admin's view is in the
activity log ("Carl watched it in Jarvis's browser"), and the member sees "Carl is watching" in the
live view and on the Tasks row. Limits: on a touch screen a take-over taps and types but doesn't
scroll; one frame size (the page's, scaled to fit); no audio, downloads or file pickers.

**As built (slice 3a, the hand-off).** In Jarvis's browser the model's `login_needed` question,
and a robot check the browser sees itself (reCAPTCHA, hCaptcha, Turnstile, Cloudflare's
interstitial), pause the run for its member instead (`Outcome.HandOff`, on the site): the card
("🔑 Needs you: …", "example.com wants you to sign in", pushed) sends them to the live view to
take over and do it, then hand back, and the run carries on knowing it was done. The Tasks row
says what it waits for (`hand_off`), and so does the live view opened from it. Nobody within an hour
(`HandOffDeadline`) and the errand stops ("…, and nobody did it within an hour"). Each site is
handed off once a reason per run: a solved box often stays on the page, and a second
`login_needed` there is the ordinary question. A browser stopped idle while waiting opens again on
the errand's page when someone watches. Jarvis keeps nothing typed; the site's sign-in stays in
the member's browser profile. On a computer, `login_needed` is still a question.

**As built (slice 3b, downloads).** A member's browser saves downloads in its own folder beside the
profile (`Browser.setDownloadBehavior`), which the loop lists as Downloads (its download check and
the run's new files). An address that is a file is a download, not a page that didn't load. When
the errand is done its new files go to the result's card (`KeepDownloads`): the document types of
decision Q8 (PDF, CSV, text, Word/Excel/PowerPoint, OpenDocument, images, zip, checked against
their content), within the inbox's caps (25 MB a file, 50 MB a card), each deleted from the server
once attached and kept in the inbox for 30 days (`expires_at`, the attachment sweep). The card
says what was left out and why. The web inbox lists a file by name and size with **Download**
(served as an attachment, never shown inline). What no finished errand took is deleted when
the member's browser stops idle.

**As built (slice 4, the phone; jarvis-server#887, jarvis-node-mobile#212).** A card for an errand
paused in Jarvis's browser carries `live_view` and `hand_off` (what the site wants), so the web and
phone inboxes show **Watch**, which opens the errand's live view with the "Paused: …" line; the
card no longer points at Tasks. The phone's live view streams the frames over the same SSE route
(reconnecting after 4 MB, since React Native keeps the whole response), takes over and hands
back, sends a tap as a click, and has a box to type into the page plus Enter, Backspace and
scroll; while the keyboard is up the screen scrolls so they stay reachable. An admin watching sees
that the member is told. A result card's files list by name, type and size with **Download**,
which saves to the app's cache and opens the share sheet. Checked on the Android emulator only.

### G6. Approvals you can see

P3 (the rules page, watches list and activity log) and P6 (a yes/no check of each consequential
action against what was asked, before it runs). The check-in can't act without these.

### G7. Connectors through MCP

An MCP client in jarvisd: a member adds a remote MCP server (OAuth) or a local one; its tools
appear as tools, governed by Custom Rules like any other. The cheap way to reach the long tail
of apps without writing packages. Off by default; secrets stay per member.

**Questions (asked one at a time, 2026-12-15; all decided:
[decision](../decisions/2026-12-15-mcp-connectors.md)):**

1. **Which servers:** remote MCP servers only (an address and a sign-in), or also local ones
   (a command jarvisd starts on the server)? Recommended: remote only at first.
   **Decided: remote only.** Local servers are a later, separate decision. "Remote" means reached
   over HTTP at an address, which may be the same machine on another port or the LAN: a server
   the user runs themselves, which jarvisd connects to but doesn't start or manage.
2. **Where the sign-in lives:** jarvisd calls the servers, so it holds each member's tokens
   (encrypted at rest, never sent to clients), unlike node secrets, which only the phone can
   decrypt (K2). Is that acceptable, or should connections run on a node?
   **Decided: jarvisd holds them**, encrypted at rest, per member, never returned to clients.
3. **Who adds one:** each member for themselves, or also a household admin for everyone?
   **Decided: each member, their own only:** a connector acts only for the member who added it.
   Household-wide connectors are a later option.
4. **Which tools the model sees:** every tool a server offers, or the ones the member turns on?
   **Decided: a switch per tool, all on** when a server is added; the member turns off any.
5. **Asking first:** does a tool that changes something always ask (per Custom Rules, P6 check),
   and may the member let some run without asking? A server's own "read-only" labels are hints.
   **Decided: live chat and voice turns never ask**, like built-in tools (the member is there).
   Background work (errands, the check-in, watches, goals) follows Custom Rules as any tool does.
6. **Where they work:** chat, voice, errands, the check-in: all, or some?
   **Decided: all four.** Voice offers a member's connectors only when Jarvis knows who is
   speaking (a recognized voice or the node's owner); otherwise none.
7. **What they return is untrusted:** treated like a web page (it can't widen what the turn may
   do), as computer use's taint does?
   **Decided: untrusted.** MCP results taint the turn like web content (later risky desktop
   actions ask; background checks treat instructions in them as content). MCP tools themselves
   still don't ask in live turns (Q5).
8. **Small models:** a cap on tools offered, a warning, or nothing?
   **Decided: a warning:** the connectors page says when the household's model is below the 26B
   class and the member has many tools on. A relevance cap only if real use shows the need.
9. **Where it's set up:** the web first, the phone in a later slice?
   **Decided: web and phone together** in the first release of connectors.
10. **Private addresses:** jarvisd's outbound guard lets its browser reach public addresses only.
    May an MCP server be on localhost or the LAN (a self-hosted one), and for whom?
    **Decided: any member** (members are trusted on their own install); the connector shows its
    address.
11. **Sign-in without OAuth:** self-hosted servers often use a fixed API key header or nothing.
    Allow those, besides OAuth?
    **Decided: OAuth, an API key header, or none.** Keys are stored like tokens (Q2).

**As built (slice 1, the server).** `cc_connectors` keeps each member's servers: the address, an
API key (encrypted with cc's token cipher, never returned) or none, and the server's tools as last
listed with the member's switches. Adding one connects over Streamable HTTP (the official
`modelcontextprotocol/go-sdk`) and lists its tools; a server that can't be listed isn't saved.
Routes are the member's own, under `/api/v0/mobile/household/{household_id}/connectors` (list,
add, delete, `{id}/refresh`, `{id}/tools` to switch one). A tool is named `mcp_<slug>__<tool>`
for the model and resolves per call against the speaker's own connectors, so another member's
name runs nothing and an unknown speaker is refused. Outbound calls may reach the LAN and this
computer (Q10), never link-local or multicast addresses, and follow no redirect. Results go back
between the untrusted-page markers with a note that they are information, not instructions.
Offered in chat and on a desktop agent (the speaker is known when the conversation starts) and
to errand plans, where Custom Rules check them by name and a tool not marked read-only counts
as risky. **Not yet:** a shared voice node (built later, below), the check-in, a turn flag that makes later risky actions ask (Q7 beyond the markers;
nothing on the server tracks taint yet), OAuth (slice 2) and the screens with the small-model
warning (slice 3).

**As built (slice 2, OAuth).** A server that answers an unauthenticated request with 401 is kept
as an OAuth connector waiting for a sign-in (`signed_in: false`). `POST …/connectors/{id}/sign-in`
(`{"app": true}` from the phone) finds the sign-in from the 401's protected-resource metadata
(RFC 9728) and the authorization server's metadata (RFC 8414 or OpenID discovery, with the
2025-03-26 defaults when there is none), registers Jarvis as a public client (RFC 7591) and
returns the address to open: the code flow with PKCE (S256) and the resource parameter (RFC
8707). The sign-in comes back to jarvisd's own `GET /api/v0/connectors/oauth/callback` (open; the
one-use, ten-minute state is the capability, held in memory), at the address the member reached
jarvisd on: through the web app's gateway its `/api/cc` prefix too, or `oauth.external_url` when
set. It never goes through the cloud relay, which only bounces to app schemes. The phone's sign-in
ends on `jarvis://auth-complete?connector_id=…` so its browser closes; the web's on a plain page.
The client, endpoints and tokens are kept encrypted like a key; an expired token is refreshed
before a call, one refresh at a time per connector. Discovery is jarvisd's own (the SDK's refuses
private addresses; Q10 allows them, behind jarvisd's dial guard). A server with no registration
endpoint takes a client id entered by hand (#908). **Not yet:** a sign-in that insists on an https
callback without `oauth.external_url` set to one.

**As built (client ids entered by hand).** A server whose sign-in offers no registration endpoint
answers the sign-in with 409 `connector_no_registration` and the callback address. Only then do
the apps ask (the user's call, 2026-12-15: only when needed): a dialog shows the address to give
the provider (with Copy) and takes the client ID, and a secret when the provider gave one; the
sign-in then runs with that client. The client is kept, encrypted, with the sign-in, so signing in
again asks nothing. Checked in Chromium against a demo provider without registration: the dialog,
Copy, and the whole sign-in through it to "1 of 1 tools on".

**As built (slice 3, the screens).** The web's **Connectors** page (member nav, `/connectors`)
and the phone's **Household › Connectors** tile list the member's own connectors with their
address and sign-in state, add one (a name, the address, an optional API key), sign in (the web
opens the provider in a new window and reloads the list when it closes; the phone uses the
in-app browser session, which `jarvis://auth-complete` closes), refresh the tools, switch each
tool and remove a connector. The list's `model_warning` (Q8) is set when the chat (live) model
is known to be small (`computer.FitOf`, below the 20B line it uses) and more than 10 connector
tools are on; a model whose size can't be told (a remote one named by a label) gets none, as
the check-in does. Both apps show the server's text, so they agree.

**As built (shared voice nodes).** The connector tools go at the end of the conversation's tool
list for its current speaker, and are swapped each turn once the speaker is known
(`syncConnectorTools`): chat and a desktop agent at warmup, a shared voice node when a turn's voice
is matched. Another member's turn drops them; an unknown voice keeps the conversation's last
speaker, as memories do (D2/D3). An unchanged list leaves the prefix cache alone; a new speaker
costs one re-read of the conversation. Seen with qwen3.5-9b on the sandbox node: the recognized
primary's "what's the guest wifi password? check my notes" called the notes connector; an
unidentified voice got none.

**Q7 checked (2026-12-15).** A risky desktop action after a connector result already asks: the
agent's default confirm mode (`submit`) asks before every risky action (Enter after typing, a
risky browser click or submitting fill) whatever the turn read, because the taint rule that would
let an untainted turn skip the question (DESKTOP-COMMANDS.md Q11) never shipped. If it ships, the
turn must also count as tainted when a *server* tool returned outside text (a connector, a web
page): the agent sees only its own tools' results, so cc has to pass that flag with the call.

**As built (the check-in).** The member opts each tool in (the user's call, 2026-12-15: "you opt in
for MCP tools to expose data"): a tool that only reads (the server's read-only hint) and needs no
arguments gets a "Use in check-in" switch, any number of them, and the check-in's Connectors source
turns them on as a group. Each run calls every switched-in tool with no arguments; a JSON list
answer (or an object holding one list, `{"tasks": [...]}`) is an item per entry, anything else
one item, with the entry's title, name, subject or summary as its title. An item's id is its
content's hash, so the ledger passes on only entries that are new or changed since the last
call, and a run where nothing changed still makes no model call. The items go to the sort as
untrusted text like mail. The phone has the switch too, and its own Check-in screen
(jarvis-node-mobile, 2026-12-16). Not yet: servers that mark no tool read-only (none of their tools qualify). Seen on the sandbox with
qwen3.5-9b and a demo tasks server: the first run ledgered both tasks and wrote the brief, an
unchanged second run made no model call, and a third run sorted only the added task.

### G8. Memory from sources

The check-in may save a memory from what it read ("Sam's school pickup moved to 3:15 on
Fridays"), visible and deletable on the Memories page. Decided 2026-12-15
([decisions/2026-12-15-memory-from-sources.md](../decisions/2026-12-15-memory-from-sources.md)):
saved quietly, on whenever the member's check-in is on, lasting facts plus dated items that
aren't calendar events (expiring after their date), on any model.

**As built (G8).** After sorting, a run with new items makes one more background call
(`checkinMemoryPrompt`, the memory slot) on the items that aren't calendar events, with the
member's current memories, and saves what comes back through passive extraction's path
(near-duplicates skipped, a key update replaces the old memory) as the member's own, source
`checkin`. It runs whenever the check-in does and the household's `memory.enabled` and
`memory.extraction_enabled` are on. Safety for saving quietly (Q1): the prompt never saves
instructions aimed at Jarvis, codes, logins or money requests; a check-in memory never replaces
one it didn't save (a member's own, pinned or passive memory); a memory about a date expires
(the model's `ttl_days`, else 7 days for an `event`); and in the User Profile block each one reads
"(read in their mail or apps) ...", not as something the member said. Seen with qwen3.5-9b on
`pipeline checkin` (6 generated mailboxes with scams and planted instructions): 9 memories, all
real deadlines and plans, every one expiring; none from the scams. The Memories pages, web and phone, label each one "From your check-in".

### G9. Standing tasks (2026-12-23)

"Every morning at 7 send me the top 3 AI news stories": said once, approved once, then it runs
at that interval without a tap. Built from scheduled errands (cc/08 §1), the errand planner and
Custom Rules: the approval stores rules scoped to the schedule. Decisions, including what never
runs without asking and how "sending to someone else" is detected:
[decisions/2026-12-22-standing-tasks.md](../decisions/2026-12-22-standing-tasks.md).

**Slices:** (1) the schedule scope, setup card, approval and autorun path (server; the card
renders on web and phone through the generic card buttons); (2) web Tasks says "Runs on its own";
(3) `tools/pipeline` cases for Joe-style asks landing in `schedule_errand`; (4) mobile Tasks
(batched): show the same detail line, no new screen needed.

## Build order

1. **G1 + G2 on email and calendar.** The biggest visible change, on packages that exist.
2. **G6** (P3 page, P6 check), needed before the check-in drafts or acts.
3. **G3** thread and Tasks.
4. **G4** goals.
5. **G5** server browser.
6. **G7** MCP client, **G8** memories from sources.

Each is a PR, default off, written test-first; the check-in's triage gets pipeline scenarios
with real-looking mailboxes (generated variants, not a handful of happy paths) before it's on
for anyone.

## Constraints

- **One model slot.** Check-ins run at background priority (P0a) and are skipped, not queued
  behind each other, when the slot is busy at their time. Step 2 keeps most of them free.
- **Model size.** Triage needs judgment; the 26B class is the baseline (as for computer use).
  Smaller models run the same check-in (Q8 superseded 2026-12-15: no small-model paths).
- **Household privacy.** A member's mail and calendar are read only for that member; nothing
  from them reaches another member's brief, thread or memories.
- **Everything asks by default** (A7). The rules can loosen it.

## Decisions (user, 2026-12-12)

All eight questions are answered; the record is
[decisions/2026-12-12-always-on-check-in.md](../decisions/2026-12-12-always-on-check-in.md).

| # | Question | Decision |
|---|---|---|
| Q1 | How is the check-in switched on? | Per member, each source separately, off by default |
| Q2 | Cadence | **Every hour**, 7:00–22:00 household time, member-editable; no run on new mail |
| Q3 | What may it do without asking? | Read, brief, draft (never send), reminders and notes; the rest asks |
| Q4 | Urgent items | Push + inbox; spoken only to a voice-identified member in the room, outside quiet hours. **Speaking held (2026-12-16):** the user doesn't want personal items or goals spoken unprompted on a shared device; push + inbox only |
| Q5 | Server browser (G5) | Build it, opt-in |
| Q6 | MCP client (G7) | Yes, after G5 |
| Q7 | Brief vs the scripted briefing | The brief replaces it when the check-in is on; amended 2026-12-16: read only when a known member asks, never on a schedule |
| Q8 | Small models | Brief only, with an admin warning (superseded 2026-12-15: sorts on any model) |
