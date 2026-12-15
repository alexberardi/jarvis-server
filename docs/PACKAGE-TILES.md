# Package tiles: board tiles from commands

Status: built (steps 1–7, 2026-12-14). Decided 2026-12-13 (P1–P8); P9 (a node says when tiles
changed) decided and built 2026-12-14.

## Summary

A command (`IJarvisCommand`, jarvis-command-sdk) can offer tiles for boards
([BOARDS.md](BOARDS.md)): a forecast from a weather package, today's events from a calendar,
the shopping list, "Dryer: 12 min left" from a laundry package. Today a board shows only devices,
scenes, cameras, routines, rooms, headings and now playing, so a household without devices has
almost nothing to put on one.

A package tile sends **data in a shape core owns**, never UI. The web and the phone render each
shape themselves, as they do for `RecordSummary` (the data browser's rows) and the now-playing
contract, and as BOARDS.md Q17 decided for charts. A tile can carry **buttons that work like
notification buttons**: a tap runs one of the command's `@callback`s on its node.

## What exists today

- **Notification buttons.** A command attaches `interactive_elements` to an inbox item:
  `{id, label, sublabel?, kind?, command, callback, data, navigation_type?}`
  (`jarvis_command_sdk/inbox.py`). A tap is `POST …/callbacks`; jarvisd queues a node-plane job,
  sends the node an MQTT `callback` command, and the node runs the command's
  `@callback(name)` method `(self, data, request_info) -> CommandResponse`, then posts the result
  (`internal/modules/cc/callbacks.go`). `navigation_type` `stack` polls for the result and shows
  it in place; `new_notification` reports it as a new inbox item.
- **Declared, client-rendered shapes.** `display_summary(record) -> RecordSummary` (icon, title,
  subtitle) for the data browser; `IJarvisButton` (`button_text`, `button_type`, `button_icon`).
- **Proposable actions and `is_risky`**, which decide when an action asks first.
- **Boards** store tiles as `{type, size, ref?, text?}`; the board builder resolves names to ids
  from a catalog of the household's devices, routines and rooms (BOARDS.md Q16–Q21).
- Commands run on nodes: the Go agent's Python sidecar (the Python node is deprecated for new
  features).

## Decisions

- **P1: a package tile can carry buttons, and they work like notification buttons** (user,
  2026-12-13). Each button is an `interactive_elements` entry naming one of the tile's command's
  `@callback`s; a tap goes through the existing `POST …/callbacks` path. On a tile:
  - the person who taps is the one acting: on a shared board the callback runs as the viewer,
    with the viewer's `request_info`, never the board owner's;
  - a callback runs without asking first, except on a risky command (`is_risky`): notification
    buttons on the web don't ask either (user, 2026-12-14, replacing "asks first"), and the
    confirm for risky commands followed the same day with no wire change to packages. jarvisd
    keeps `is_risky` with each reported tile and `tile-data` answers `risky: true`; the web and
    the phone then ask before any of the tile's buttons, a row's too, runs ("Bought: Oat milk?",
    "Shopping list asks before it acts.", Cancel or the button's label);
  - after a tap the tile shows its new data. A callback's result may carry the tile's updated
    data, which saves a second fetch.
- **P2: each tile declares whether its data is the household's or personal, and a personal tile
  always shows the viewer's own data** (user, 2026-12-13). Household tiles (weather, the shopping
  list, the dryer) are the same for everyone. A personal tile (a member's calendar or mail) may go
  on a shared board: each member sees their own, and a member who hasn't connected the account
  sees a short "Connect your calendar" note, never another member's data. Its buttons act on the
  viewer's account too. jarvisd asks for a personal tile's data with the viewer's identity and
  never serves one member's personal tile data to another (it caches per member).
- **P3: v1 has three shapes, `value`, `list` and `status`** (user, 2026-12-13). Each is rendered by
  the web and the phone; a package fills one in and never draws its own UI.

  | Shape | Shows | Examples | Sizes |
  | --- | --- | --- | --- |
  | `value` | icon, one large value, label, optional secondary text | "72° Sunny, H 78 L 61"; "3 packages arriving" | small, wide |
  | `list` | up to 5 rows (icon, title, subtitle, as `RecordSummary`) and "and N more" | today's events, the shopping list, deliveries | wide, large |
  | `status` | title, status line, optional progress (0–1) or countdown | "Dryer: 12 min left", "Printer: 40%" | small, wide |

  - Each tile carries at most 2 buttons (P1); longer actions belong in the chat.
  - Icons use the vocabulary `IJarvisButton` and `RecordSummary` already use.
  - A countdown is an end time, not minutes left, so the app counts down without refetching.
  - `chart` (SDK 0.30.0, [CHART-TILES.md](CHART-TILES.md)): `{kind: line|bar, unit, series: [{label, points: [[epoch ms, value|null], …]}]}`, wide or large; and later
    `image` (blob handling and a size budget).
- **P4: a command declares its tiles in a `board_tiles` property, and returns their data from
  `tile_data`** (user, 2026-12-13).
  - `board_tiles` lists `BoardTile` entries: `id` (unique within the command), `title`, a one-line
    `description` for the builder, `shape`, `sizes`, `scope` (`household` or `personal`, P2) and
    `params`, which reuse `IJarvisParameter` with its choices (a weather `location`, a `list_name`).
  - `tile_data(tile_id, params, request_info)` returns a `ValueTile`, `ListTile` or `StatusTile`,
    with up to 2 buttons in the `interactive_elements` shape.
  - The SDK checks the declaration when the package loads (a size the shape doesn't allow, a
    duplicate id, more than 2 buttons), so the author sees the error at once.
  - The node adds `board_tiles` to its `report_tools` answer; jarvisd keeps the last report per
    node and command, so the catalog, the check and the builder work while the node is offline.
    Only fetching data needs the node.
  - Older nodes report no tiles and older servers ignore the field; it is an SDK minor version.
- **P5: tiles declare how long their data stays fresh; jarvisd caches it and fetches only for
  boards someone is looking at** (user, 2026-12-13).
  - `refresh_seconds` per tile: default 15 minutes, at least 60 seconds.
  - jarvisd caches tile data in the database by command, tile and params, plus the member for a
    personal tile (P2), so a restart or upgrade never blanks a board.
  - Opening a board returns the cached data at once; data older than its refresh time is fetched
    again in the background, one fetch per cache entry at a time however many people look. The
    apps poll boards as they do today and pick up the new data.
  - Nothing is polled in the background: a tile nobody is looking at costs nothing.
  - A tile refreshes early after a tap on one of its buttons (the callback's result carries the
    new data, P1) and once when a countdown reaches zero ("Dryer done" without push).
  - An offline node: the last data, marked "as of 2:14 PM", with its buttons disabled; no data
    yet: "Not available: Kitchen Pi is offline".
  - A node says when a command's tiles changed (P9), so a board someone is looking at catches
    up in seconds.
- **P6: each fetch picks the node with jarvisd's existing rule** (user, 2026-12-13): online nodes
  that report the command, then the household's primary node among them, then the most recently
  seen (`pickNodeBy`, as smart-home protocols do). A stored tile names no node, so a board
  survives a node being replaced. A personal tile is fetched with the viewer's identity; a node
  without the viewer's account answers with the "Connect your …" note (P2). With no such node
  online, the tile shows P5's offline state, naming the node it last came from. Later, if a
  package needs one particular node (a printer's computer), a tile can take a `node` param.
- **P7: a package tile is stored as `{type: "package", size, ref: "<command>.<tile id>", params}`
  and written in board JSON as `{"tile": "weather.forecast", "params": {...}, "size": "wide"}`**
  (user, 2026-12-13).
  - `params` is the one new optional field on a stored tile; the tile list stays generic.
  - The JSON names the stable id, not the title (two packages can both have a "Forecast");
    completion and hover show the title and package ("Forecast, Weather").
  - Params sit inside `params`, so a package's param can never collide with `size` or `room`.
  - The check validates params against the declared `IJarvisParameter`s (required, type,
    choices, with "did you mean" for a misspelt choice) and the size against the shape.
  - **First, a mobile guard.** Today the phone renders a tile type it doesn't know as a device
    tile, "Removed", with a delete action. Before any package tile can exist, a mobile PR makes an
    unknown type render as "Needs a newer app" with no delete, so phones have it by the time
    package tiles ship.

- **P8: a package tile that stops working shows an error; nothing removes it** (user, 2026-12-13).
  - The package uninstalled from every node: "Weather isn't installed". A tile id that is gone
    after an update, a param that is no longer valid, or `tile_data` failing: "This tile isn't
    working (Weather 1.4)", with the reason when the package gave one. There is no special delete
    action: Arrange removes any tile, as always.
  - jarvisd tells "not installed" from "offline" by the last report it kept (P4): an offline
    node's tiles show P5's offline state.
  - A stored size the tile's new shape doesn't allow renders at the shape's default size; the
    stored board is not rewritten, so a downgrade puts it back.
  - Any change to a package's tiles bumps the package's version, as any user-facing change does.
  - Pantry: the listing shows a "Board tiles" section (title, shape, household or personal) from
    the same `board_tiles` declaration, and the SDK's load-time check (P4) runs in the store's
    review, so a broken declaration fails review rather than someone's board.
- **P9: a node says when a command's tiles may have changed** (user, 2026-12-14: "both"). A
  voice fast path ("add milk"), a package's background job or an alarm ringing runs on the node
  alone, so jarvisd never saw it and the board waited for the tile's refresh time.
  - **Automatically, after a command runs on the node**: a voice or chat turn's tool call, a
    fast path, a routine step (everything through the node's settings gate,
    `nodesettings.Gate.Changed`, and the built-ins' fast paths, `node.Changed`). Only a call that
    succeeded counts, and only commands that declare `board_tiles` are sent. Packages need no
    change.
  - **From the SDK**, for a change made outside a run: `self.tiles_changed()` (or
    `tiles_changed(command_name)`, SDK 0.28.0), a backend like the inbox's. A no-op without a
    node; never raises. The Go built-ins say it themselves when an alarm's ring is recorded (its
    next alarm moved) and when reminders come due (they leave the upcoming list). A timer needs
    nothing: its countdown already refreshes at zero (P5).
  - **Wire**: the node batches a turn's commands for half a second and sends
    `POST /api/v0/node/tiles-changed {"commands": [...]}` (node key; at most 50; 204), best
    effort: a lost one costs only the refresh time. The sidecar's request is `tiles.changed
    {command_name}`.
  - **jarvisd** makes the commands' tiles due in the node's own household (as a callback does,
    4c) and fetches at once the entries someone asked for in the last 2 minutes, a board on
    screen; a per-node tile (B2) only when the node that changed is its node. The apps' 15 s
    polling then shows the new data: about 15–20 s from "add milk" to the board, with no push to
    phones. Others are fetched on the next look.
  - Not done: pushing new data to the apps (they poll), and a package sending the new data
    itself (jarvisd still asks `tile_data`).

## Build order

1. **Mobile guard** (jarvis-node-mobile): a tile type the app doesn't know renders as "Needs a
   newer app" with no delete action (P7). Ships to testers on merge, ahead of everything else.
2. **SDK** (jarvis-command-sdk, minor version): `BoardTile`, `ValueTile`, `ListTile`,
   `StatusTile`, `IJarvisCommand.board_tiles` and `tile_data`, the load-time check (P4).
3. **Node** (Go agent and its Python sidecar): `board_tiles` in the `report_tools` answer, and a
   request that runs `tile_data` for a tile, its params and a member, like `callback`.
   Built: `board_tiles` rides in each command's schema, which `report_tools` already sends
   (`available_commands`); the request is MQTT request/response like a context query,
   `jarvis/nodes/{id}/tiles/data` with `{correlation_id, command_name, tile_id, params,
   user_id}`, answered on `…/response/{correlation_id}` with `{ok, data}` or `{ok: false, code,
   error}` (`not_installed`, `unsupported`, `failed`), by `nodesettings.Tiles` and the sidecar's
   `tile_data` (docs/cc/05-nodes.md row 24). jarvisd asks with `Bus.Request`.
4. **jarvisd**: keep each node's last report; package tiles in the board catalog, the check and
   the builder (P7); a tile-data route with the cache and its refresh rules (P5, P6); a callback's
   result refreshing its tile (P1). New routes, so this step gets review.
   - **4a (built):** `cc_node_board_tiles` keeps each node's last report, written by every
     `report_tools` answer (`reportTools`); loading a board's catalog asks a live node whose
     report is missing or over 10 minutes old again, in the background. Boards store
     `{type: "package", ref, params}`; the document check resolves `{"tile": …}` (params against
     the declared ones, size against the shape, "did you mean"), a tile no node offers reads
     `"removed": true` and is kept, and the builder lists the package tiles
     (`boards_package.go`). The web shows a package tile as "Not available yet" until step 5.
   - **4b (built):** `GET …/household/{id}/boards/{board_id}/tile-data` (any member who can see
     the board) answers `{tiles: [{index, ref, state, command, title?, shape?, sizes?, data?, as_of?,
     node_id?, node_name?, error?, per_node?, node?, nodes?, risky?}]}` for the board's package tiles, from
     `cc_tile_data` at once (`node_id`: the node the data came from, where its buttons run). A
     `per_node` tile (a built-in's, B2) reads only `node`: the stored tile's `node`, else the
     primary node when it offers the tile, else the oldest node that does; it is cached per node
     and is `offline` when that node is, never answered by another; `nodes` are the household's
     active nodes offering it (the apps' choices). A stored package tile's
     `node` must be an active node of the household (checked on save). `state` is
     `ready`, `loading` (no data yet), `offline` (no node with the tile online: the last data and
     the node it came from), `not_installed` or `error` (the tile is gone, its params no longer
     fit, or `tile_data` failed; the last data is kept). Params come from the stored board,
     never the caller. An entry older than `refresh_seconds`, or a countdown past zero, is fetched
     in the background from the node `pickOnline` chooses among those reporting the tile (P6),
     one fetch per entry; a fetch with no answer waits a minute. A personal tile is cached and
     asked for per viewer (P2). Entries not refreshed for 30 days are deleted
     (`boards_tiledata.go`). Not done: the package's version in the error (the report has none).
   - **4c (built):** a callback that a node finishes (`recordCallbackResult`), from a tile's
     button or a notification, makes every tile of that command in the household due, so the
     next tile-data request fetches them again (`callbackRan`). Kept in memory; after a restart
     the refresh time rules. Not done: a callback's result carrying the tile's new data (P1's
     "saves a second fetch"); the fetch it saves is one per tile.
5. **Web**: the three shapes, their buttons, the stale, offline and error states.
   Built: `PackageTile` (`web/admin/src/components/boards/`) draws value, list, status and a
   notice; buttons send the callback to the tile's `node_id` and ask for the board's tile data
   again; a countdown counts down in the browser and asks once at zero; offline shows the last data
   "as of" with its buttons off, or "Not available: <node> is offline"; not installed and "This
   tile isn't working" (with the package's reason) never offer to remove the tile. BoardPage asks
   `tile-data` once per board (every 15 s, every 2 s while a tile is loading), and a size the
   shape no longer allows renders at the shape's default. Package icons (MaterialCommunityIcons
   names) map to the nearest lucide icon (`lib/packageTiles.ts`). Not done: resizing a package
   tile in Arrange.
6. **Mobile**: the same.
   Built (jarvis-node-mobile#205): `PackageTile` (`src/components/boards/`) draws the shapes, the
   notice, the buttons and the states as the web does, with the packages' MaterialCommunityIcons
   names as they are. BoardsScreen asks `tile-data` once per board while Home shows (15 s, 2 s
   while a tile is loading, never in Arrange). Not done, as on the web: resizing a package tile in
   Arrange.
7. **A first package with tiles**, to prove it end to end (the shopping list or a weather package),
   and the Pantry listing section (P8).
   Built: jarvis-cmd-meteo-weather's "Weather" value tile (#5), checked end to end on a node-sim
   Pi in a sandbox. Pantry's review runs the SDK's check (`board_tiles` test) and keeps the tiles
   that passed on the version, never the author's own list (jarvis-pantry#45; the GitHub Actions
   runner's vendored harness, jarvis-pantry-runner#9); the listing shows a "Board tiles" section
   (jarvis-pantry-web#42).
   Previews (user, 2026-12-14): Pantry reviews offline, so it can't call `tile_data`. An author
   gives sample data instead, `BoardTile(preview=ValueTile(...))` (SDK 0.26.0, jarvis-command-sdk#32);
   the SDK checks it like `tile_data`'s result, Pantry rebuilds it from known fields
   (jarvis-pantry#46) and the listing draws it as a board would, buttons inactive
   (jarvis-pantry-web#43). It is never sent to nodes or jarvisd. The weather tile has one
   (jarvis-cmd-meteo-weather#6).

## Built-in commands' tiles

Status: built 2026-12-14 (B1–B4): steps 1–4 (#863, #864, #866; reminders #867); buttons, step 5
(#871, #872, jarvis-node-mobile#209, SDK 0.27.0).

The node's built-in commands (`internal/agent/builtins/`) offer tiles too, through the same
contract: each declares `board_tiles` in the schema `report_tools` already carries, and the
node's tile handler (`nodesettings.Tiles`) answers a built-in's tile in Go before it asks the
sidecar. jarvisd sees only `command.tile` refs, so boards, tile-data, the builder, the web and the
phone need nothing new for it.

- **B1: which built-ins** (user, 2026-12-14): every built-in a tile makes sense for. Of today's
  built-ins that is five; first the four below, then reminders.

  | Command | Tile | Shape |
  | --- | --- | --- |
  | `shopping_list` | the items, "and N more" | list |
  | `todo_list` | open tasks | list |
  | `set_timer` / `check_timers` | the running timers counting down; "No timers" when none | status |
  | `alarm` | the next alarm ("6:30", "Tomorrow") | value |
  | `reminder` | upcoming reminders, soonest first; personal (P2): the viewer's own and the unowned ones | list |

  Device control and routines already have core tiles. Calculate, convert, chat, send link, the
  exports and node have nothing to show.
- **B2: which node a tile reads** (user, 2026-12-14): the tile remembers its node. A built-in's
  data is in the node's own store (`nodesettings.Store`): two nodes keep two shopping lists, two
  sets of timers and alarms, so asking any node that reports the tile (P6) would show a different
  list on each refresh.
  - A tile declaration says its data is the node's own: `"per_node": true` in its `board_tiles`
    entry (the built-ins set it; packages don't, and keep P6).
  - A stored board tile may carry `node` (a node id in the household). A per-node tile asks only
    its `node`, or the household's primary node (`primary_node_id`, the one routines use) when it
    has none; that node offline is P5's offline state, never another node's data.
  - Web and phone pick the node in Arrange (default: the primary node). The builder may set it.
  - No buttons on built-in tiles at first; they follow once the tiles work (B3, B4).
- **B3: a list row can carry buttons** (user, 2026-12-14): up to 2 per row, in the tile button's
  shape (P1): `interactive_elements` entries naming one of the command's `@callback`s, run as the
  viewer through `POST …/callbacks`, without asking first. Made now, before Pantry packages use
  list tiles (user: "make the contract change now instead of down the line").
  - SDK: `TileRow(title, subtitle=None, icon=None, buttons=[])`, checked as the tile's buttons
    are (at most 2, unique ids within the row, each naming a `@callback`). Wire: the row's
    `buttons`, omitted when empty.
  - jarvisd passes tile data through unchanged; a callback already marks its command's tiles
    due (4c), so a row's tap refreshes the tile like a tile button's.
  - Web and phone show a row's buttons at its end, compact, with the label as the accessible
    name; the tile's own buttons (at most 2) stay below the rows.
- **B4: the built-ins' first buttons** (user, 2026-12-14):

  | Tile | Buttons |
  | --- | --- |
  | Shopping list | each row: **Bought** (checks the item off) |
  | To-do list | each row: **Done** (completes the task) |
  | Timers | **Cancel** (the timer shown, the one ending first) |
  | Next alarm | **Skip** (its next ring; a one-time alarm turns off) |
  | Reminders | none yet |

  A ticked row leaves the tile (checked items and completed tasks aren't shown).

### Build order (built-ins)

1. **Node**: `shopping_list`, `todo_list`, the timers and `alarm` declare `board_tiles` with
   `per_node` in `report_tools`, and `nodesettings.Tiles` answers them in Go (the same wire
   shapes and failures), falling back to the sidecar for every other command.
2. **jarvisd**: keep `per_node` from the report; a board tile's optional `node` (checked: a node
   of the household); tile-data asks a per-node tile's node (or the primary), and caches its data
   per node.
3. **Web and phone**: the node picker in Arrange, and the node's name on an offline tile.
4. **Reminders**, then any later built-in a tile makes sense for (B1).
5. **Buttons** (B3, B4): the SDK's `TileRow.buttons` (minor version); web and phone show row
   buttons; the node's built-ins answer them.
