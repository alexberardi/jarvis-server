# Skills and Jarvis as an MCP server (spec, in progress)

Status: **specified 2026-12-22** (S1–S7, M1–M5 decided by the user). Slice 1 (skills core) built, in review ([decision](../decisions/2026-12-22-skills-core.md)); slice 4 (MCP server, tokens) built (#944); slices 2, 3 and 5 not built. Inspiration: Hermes Agent and OpenClaw (self-written skills), the MCP
connector work of G7 ([ALWAYS-ON.md](ALWAYS-ON.md)), and standing tasks (being built, 2026-12-22).

## Why

A first-time user (2026-12-22) expects an assistant that takes an automation ask in plain words
and keeps doing it, with no CLI. Standing tasks cover "do it every day". Skills cover "do it the
way we did last time", and they get better each time a task runs well. Jarvis as an MCP server
lets other assistants (Claude, ChatGPT, Cursor) use the house through Jarvis, which no other
assistant can offer.

## Part 1. Skills

### Decided

| # | Question | Decision (user, 2026-12-22) |
|---|---|---|
| S1 | What is a skill? | **Simple and advanced.** Simple (the default): plain-language instructions with a name and when to use it; each run hands them to the errand planner (household rules and auto-review apply). Advanced: one action, **Make it exact**, has the model translate the instructions into fixed tool steps with named blanks; the member sees the steps and a test run, approves, and it runs the same every time. Standing tasks and small models use the exact form. |
| S2 | Whose are skills? | **The member's own by default, with Share with the household** (as boards), and later Publish to Pantry. A shared skill runs as whoever triggers it, with their own connectors. |
| S3 | Does Jarvis propose skills itself? | **Yes, after a pattern.** After the same kind of ask has worked about 3 times, one card in the member's thread: "Make '…' a skill?" with Save, Not now and **Never suggest this**, reusing the proposals' central suppression (`proposals.go` "Never suggest this", undone from Blocked suggestions in the inbox), keyed (household, user, command, source) with source `skill_suggestion` and command = the suggested skill's fingerprint (its normalized ask). |
| S4 | How is a skill picked at run time? | **Named or matched, with nothing starved.** (1) A name or alias in the request is matched in code first and always runs that skill. (2) Otherwise the model is offered a per-turn shortlist: the skills whose "when to use it" is closest to this request (an embedding match; [VOICE-FLOWS.md](../agent/VOICE-FLOWS.md) Q28 decided stage-2 embeddings but they are **not built**, so slice 1 builds the skill embedding index), capped at **5 skills per turn** (connector tools have no cap today, only the >10-tool `model_warning`). (3) A `find_skill` tool is always offered, to search the whole list when nothing on the shortlist fits. (4) Misses are caught: each skill keeps example phrasings that the pipeline suite checks land on it; a member naming a skill right after Jarvis missed it counts as a miss; after a few, the skill's page says "Jarvis often misses this" with **Improve** (the generator rewrites "when to use it" from the misses; the member approves). Members can **pin** a few skills so they're always offered. **Testing is a requirement**: every part above has deterministic tests and pipeline cases (user: "needs solid testing around all of it"). |
| S5 | The generator | **Like the board builder.** Chat or voice ("make a skill for …") drafts a preview card: name, "when to use it" with 3 example phrasings, the instructions, and **Try it** (one run on a sample request) before **Save / Edit / Discard**; nothing is saved without Save. Web **Skills** page: the member's and the household's shared skills, each with Edit (plain text plus "describe the change"), Make it exact, Share, Pin, Improve; the phone's Skills screen is built at the same time (user: web and mobile are built together; mobile PRs still merge as a batch since every mobile merge ships). The generator only uses tools the member has (their MCP connectors included); a step needing a missing tool is named in the preview with a link to Connectors, never saved broken. |
| S6 | Skills, standing tasks and approval | **No skill approvals.** Writing a skill is describing a flow and signing off on it; choosing to use someone else's (shared) skill is the same sign-off. A standing task that runs a skill needs nothing more, and edits to a skill never re-ask. **This deliberately changes [A7](../decisions/2026-10-14-every-autonomous-action-asks-by-default.md) for skills:** a skill run carries an inline policy scope of a new kind `skill` (ID = the skill id, as goals and watches carry theirs) whose effect is allow for the tools the skill's run uses, so its errand steps don't ask. Still asking on every skill run (the kinds standing tasks ask for): steps marked risky, steps with a business counterparty, purchases and payments, phone calls, and sending to other people (email, text, posting) unless the member ticked "may send to others" on the skill. A household rule set to block a tool still blocks it. A standing task follows the skill's current version. |
| S7 | Testing | **Prove real flows work, not just that a skill was picked** (user: skeptical of free-form instructions). Required before each slice merges: (1) unit tests for every S3–S6 mechanism; (2) a **flows suite**: ~20 realistic skills written free-form in different styles (terse, rambling, misspelled, multi-step), each run end to end in the sandbox against real tools with loopback fakes for the outside world (fake MCP servers, mailbox, web pages, calendar), judged on **outcomes** (the right calls with the right arguments, the right result posted to the thread), each run 5 times to get a success rate, on the dev model and prod's model nightly, plain vs exact side by side; a drop fails the nightly; (3) the routing suite (right skill or none, `find_skill` rescues, suggestion card fires after 3 and not before); (4) UI proof per slice (recorded sandbox run); (5) staging check by the loop's QA agent with its video. **In the product:** each skill keeps its own success rate from real runs; one below 90% shows it on the Skills page and offers Make it exact. **Try it** at creation is a real run against the member's own tools. |

Skills: all questions decided (2026-12-22).

## Part 2. Jarvis as an MCP server

### Decided

| # | Question | Decision (user, 2026-12-22) |
|---|---|---|
| M1 | Build it, and in what order? | **Yes, in two slices.** (1) Personal access tokens: a member creates one in settings and pastes it into Claude Code, Cursor or Claude Desktop; the MCP endpoint offers that member's tools through the same path as chat, as a live chat turn (see M4). (2) OAuth 2.1 with dynamic client registration, so claude.ai and ChatGPT connectors can add Jarvis; reachable from outside through the household's existing public route. "Annoying but worthwhile." |
| M2 | Which tools are offered? | **Everything the member has in chat**, their MCP connectors included: the same toolset chat assembles (`syncConnectorTools`), so no second list to keep in step. It also makes Jarvis one connection to all of a member's connectors. One guard: a connector whose URL is Jarvis's own MCP endpoint is refused when added (no loop). |
| M3 | Tokens | **A token is one member in one household**: it acts as that member, so their own connectors (their email, their calendar, kept per member per household as today) and their role come with it; the household is fixed when the token is made, so a call never has to ask "which house?". A member of two households makes a token in each. Named tokens ("Claude Code on the MBP") with last used; no expiry by default, optional 30/90 days; instant revoke. Created and revoked on the web **and the phone, built together**. |
| M4 | Does an MCP call ask first? | **No. It just does it**, exactly like a live chat turn: the member said what they want and the client's model interpreted it. No confirm cards, risky tools included, and no policy check (live chat turns don't call `policy.Decide` today either; only errands, signal reactions and computer tasks do). Confirmations that belong to a tool itself still apply: a desktop agent's own confirm mode (G7 Q7, `submit`) for desktop tools called over MCP. |
| M5 | Images and files | **Images inline in tool results** (camera snapshots, chat photos), downscaled to ~1280 px; **documents and spreadsheets as a signed download link valid 15 minutes**, not the bytes; **no MCP resources in v1** (uneven client support; every client handles tool results). |

MCP server: all questions decided (2026-12-22).

## Tests (both parts)

Deterministic Go tests with the scripted model; the in-repo MCP client (`connectors`) drives the
server over loopback; `scripts/e2e` lanes for the web screens; a real check with Claude Code
against staging, recorded for the ticket.

## Build order

Each slice is its own PR off main, with its web **and** mobile screens built together (mobile PRs
merge as a batch), deterministic tests, and UI proof in the PR.

1. **Skills core:** storage (member-owned, share with household), plain-language skills run
   through the errand planner, name match, per-turn shortlist + `find_skill`, the chat/voice
   generator with Try it, the Skills screen (web + phone). Flows suite + routing suite.
2. **Make it exact, pinning, misses and Improve, per-skill success rate.**
3. **Skill suggestions** after a pattern, with Never suggest this.
4. **MCP server, tokens:** the streamable-HTTP endpoint, the member's chat toolset (M2), token
   screens (web + phone), images and download links (M5), the self-connector guard.
5. **MCP server, OAuth 2.1** with dynamic client registration, for claude.ai and ChatGPT.
