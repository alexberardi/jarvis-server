# Home screen and boards

Status: spec, decided 2026-12-13 (Q1–Q21). Q6's column count and Q8d were confirmed on the prototype the same day (build step 0 done). Steps 1 to 3 and 4a are merged (jarvis-server #830, #838, #840, #841; jarvis-node-mobile #200); step 4b is built.

## Summary

The mobile app's first tab becomes **Home**. Each device chooses whether Home opens to **Chat** (the default, as today) or to **Boards**. A board is a page of tiles for devices, routines, scenes, cameras, rooms and now playing:

- **Favorites** is a built-in board per user per household. Starring a device, routine or scene adds it.
- **Custom boards** are built by the user, saved on the server and either **Only me** or **Household**.
- On a phone, a dropdown at the top of Home switches boards. On the web, each board is a menu entry. Both apps can create and arrange boards.

## What exists today

- Mobile tabs: Chat · Devices · Pantry · Routines · Household (`jarvis-node-mobile/src/navigation/MainTabNavigator.tsx`). Chat is `src/screens/Home/HomeScreen.tsx`. Its header holds the node selector (`Jarvis / <node ▾>`) and the notification bell.
- Mobile device controls exist per kind in `src/components/device-controls/` (light, switch, climate, cover, lock, camera, alarm, kettle) behind `DeviceControlPanel`. Devices lists them as `DeviceRow`s by room.
- State is fetched per device (`GET …/households/{id}/devices/{device_id}/state`, `internal/modules/cc/smarthome.go`), cached in React Query under `['deviceState', household, device]` with a 30 s stale time. Nothing is pushed to the app.
- The room designer (`src/screens/Devices/RoomManagementScreen.tsx`) has an **Arrange** mode that turns the same view into an editor, using `src/components/Draggable.tsx` (press and hold, then drag; tap-then-tap as the non-drag path).
- Routines run through `runRoutineNow` (90 s timeout). HA scenes are `scene.*` entities among the controllable domains.
- There are no favorites anywhere. Mobile preferences (You → Preferences) live in AsyncStorage on the device.

## Decisions

### Home and chat

- **Q1: the first tab becomes Home** and shows the chosen view. Five tabs stay. The user may revisit this if something better comes up.
- **Q1b: on a non-chat Home, a robot icon in the header, next to the notification bell, opens chat.** It opens the existing conversation and does not start a new one. There is no pinned input bar.
- **Q9: the Chat/Boards preference is per device** (AsyncStorage, like the other Preferences). A wall tablet can open to Boards while a phone opens to Chat. The setting reads "Home opens to: Chat / Boards".

### Favorites

- **Q2: favorites are stored on the server, per user per household.** They follow the user across phones, reinstalls and the web. In the data model they are the user's Favorites board (see Data model).
- **Q3: devices, routines and scenes can be favorited.**
- **Q4: a tap does the obvious action; a long press opens the full control panel.**
  - A tap toggles a light, switch or fan, opens or closes a cover, runs a routine, activates a scene and opens a camera's live view.
  - Climate taps open the panel.
  - **Locks: a tap opens the panel and never unlocks.**
- **Q5: favorites are in the user's own order**, edited in **Arrange** mode as in the room designer. The view itself becomes the editor: drag a tile, or tap it and then its new place, and remove tiles in place. New favorites are added at the end.

### Boards

- **Q6: a board is one grid of 2 columns on a phone.** The prototype compared 2 and 3 columns; the user chose 2. Tiles are **small** (1 cell), **wide** (2 across) or **large** (2×2). A full-width **heading** tile makes sections. Favorites is a board of small tiles, so one renderer and one Arrange mode serve both.
- **Q6b: the v1 tiles are:**
  - device, routine and scene (small or wide)
  - heading (full width)
  - camera (wide or large)
  - now playing (wide)
  - room ("Kitchen: 3 on", tap for All off; small or wide)

  All of them use data the apps already load. Later versions add, in this order: HA sensor values; inbox, alerts and doorbell events; package tiles (weather, calendar) through a package-tile contract. Sensor values, package tiles, the inbox tile and the doorbell tile are built (alerts folded into the inbox tile, Q24).
- **Q7: boards are edited in place** with the same Arrange mode. There is no separate editor screen.
- **Q8: a user can have several boards.** On a phone they are chosen from a dropdown at the top of Home, inside the view.
- **Q8b: the dropdown lists Favorites and boards only, never Chat.** The preference (Q9) picks Chat or Boards; the dropdown picks which board. The chat header keeps only the node selector.
- **Q8c: Boards opens to the last board picked**, stored on the server. There is no separate default, "for now". If wall tablets make a server-side last pick annoying, move it to the device.
- **Q8d (confirmed on the prototype): boards are managed on Home.**
  - Arrange has **Cancel** beside **Done**: it discards every change since Arrange opened. Cancel on a just-created board removes it.
  - Moving a tile: tap it, then tap a target; the moved tile takes the target's place (whichever direction it moves).
  - The dropdown ends with **+ New board**: enter a name, then an empty board opens in Arrange mode with **Add tile**.
  - The Arrange toolbar renames and deletes the current board and sets its visibility.
  - Favorites is built in: it cannot be renamed, deleted or shared, and removing one of its tiles un-stars that item.
  - Boards cannot be duplicated.
- **Q12: the name is "board".** It avoids Home Assistant's dashboard, view, panel, card and section, and Jarvis's own "Home" (a household).
- **Q22: a tile can be renamed on its board** (user, 2026-12-15), so two tiles of the same thing read apart (a forecast for Boston and one for Miami) or a device reads as the household calls it ("Kids' lamp").
  - Every tile but a heading (its text is its name) and now playing (it shows what's playing).
  - The name is optional, 1 to 60 characters; empty shows the tile's own name. It changes this board only: the device, routine or package keeps its name everywhere else.
  - It replaces the tile's own name on the tile, in Arrange and for screen readers. A tile whose item is gone still reads "Removed".
  - A package value tile has no name line of its own (only its value and label), so a renamed one draws the name above the value (2026-12-16).
  - Renamed in Arrange (a pencil on the tile) and in the board's JSON as `"title"`.
  - Chosen over a per-chart detail line from the package (CHART-TILES.md): it works for every tile, not only charts.
- **Q23: an inbox tile shows the viewer's own unread items** (user, 2026-12-16): the latest unread titles with their times and "and N more", newest first; tapping an item opens it. Wide or large. A Household board shows each member their own inbox, never someone else's (inbox items belong to one person).
- **Q24: there is no separate alerts tile** (user, 2026-12-16). The inbox tile takes an optional "high priority only" setting instead, with the same rules as Q23.

  Built: a core tile `{"type": "inbox", "size": "wide|large", "priority": "high"?}`, in JSON `{"inbox": true, "priority": "high"}`. Its data comes in the board's tile-data call, read per request for whoever asks (shape `inbox`: `items` with `id`, `title`, `created_at`, `category` (which screen opens it), `high`, and `total`; 3 items wide, 6 large). An item is high priority when a high-priority push carried its `inbox_item_id` (`notifications_inbox_items.priority`). Apps without the type show "Needs a newer app".
- **Q25: a doorbell tile shows one camera's last event** (user, 2026-12-16): the latest ring or visitor with its snapshot and time, and the person's name when a face is known ("Front door · 2:14 PM · Sam"); tapping it opens the event. One tile per camera, wide or large. Face matching keeps its strict threshold: no name rather than a wrong one.

  Built: a core tile `{"type": "doorbell", "ref": "<camera device id>", "size": "wide|large"}`, in JSON `{"doorbell": "<camera name>"}`. The event is the newest doorbell card (category `doorbell`, a ring's or a door visit's) the viewer's inbox has for that camera, read or not, from the tile-data call (shape `doorbell`: `event` with `id`, `title`, `summary`, `created_at`, `snapshot_id` (the card's first image, fetched as an inbox attachment) and `name`, or `event: null` before any). The name is the member or guest whose face was recognised at that camera within 5 minutes of the card's porch visit, and none when two different people were. Tapping opens the card.
- **Q15: a board is "Only me" or "Household"**, and that can be changed at any time.
  - Only its owner or a household admin can edit a board, change its visibility or delete it.
  - Other members see and use a Household board.
  - Confirmed by the user: a Household board remains when its owner leaves the household, and admins manage it. The Favorites board is always personal.

### Freshness

- **Q10: tiles poll every 15 s while Home is on screen and the app is in the foreground.** They use the existing per-device state call and its shared cache. A user's own taps update the tile at once, and pull to refresh forces an update.
  - **This feature adds no HA-specific code.** Any future push must go through a provider-agnostic device-state contract, not HA event plumbing.
  - If the number of requests becomes a problem, add a generic batch state endpoint.

### Web

- **Q11: the web gets boards, with its own navigation:** each board (and Favorites) is its own entry in the menu. They use the same server data.
- **The web has no long press and no device control panel.** A click does the tile's tap action (Q4). Where the phone opens the panel (locks, climate, devices with no on/off state), the web opens the device's dialog from Devices: status, name, room and pairing. A lock still never unlocks from a click.
- **Q13: the web gets full board editing in v1**: create, rename, delete and set visibility, add, remove, reorder and resize tiles, and ★ on Devices and Routines. Boards are a power-user feature, so the web gets editing now and never lags behind the phone.

### Board builder (Q16–Q21)

- **Q16: a board can be written as text, mainly so Jarvis can build boards**, the way the Pantry Forge builds packages. On the web, you describe a board in a chat panel, Jarvis drafts it, a live preview shows the result, and you revise it by chatting or by editing the text. Save creates or updates the board.
- **Q17: the text is JSON.** It nests, so later tiles such as charts fit as objects in the same list, and local engines can force valid JSON. A chart tile will describe *what* to chart, not a chart library's own config, so the web and the phone can each render it with their own library and a library swap never breaks a saved board:

  ```json
  {"chart": "line", "title": "Bedroom temperature", "range": "24h",
   "series": [{"sensor": "Bedroom temperature"}, {"sensor": "Outside temperature"}]}
  ```

- **Q18: the builder's model is a feature setting on the Models page**, "Board builder" (`boards.model`), with the same choices as the other features ([SPEC-feature-models.md](llm/SPEC-feature-models.md)): Auto, Live, Background or Cloud. Auto means Live, because you wait on the draft while you chat. On Cloud: "Your request and the names of your devices, rooms, scenes and routines are sent to {provider}."
- **Q19: the builder works on new boards and on any board you can edit**, starting from that board's current JSON. Nothing changes until Save; Cancel discards, as in Arrange. The JSON tab also works without the chat: edit the JSON directly, with checking and the live preview. Favorites stays out of the builder, because stars manage it.
- **Q20: the JSON names things; the server stores ids.**
  - A tile names its item (`{"device": "Lamp"}`) and adds `"room"` only when the name alone is ambiguous: "Lamp is in Bedroom and Office: add a room."
  - A raw id (`"device": "dev_8f3a…"`) is also accepted.
  - The server turns ids into today's names when a board is opened (a deleted item shows `"removed": true`) and resolves names back to ids on save, so a board survives a rename.
  - The editor is CodeMirror 6, which the web app already uses for the prompt editor. It has:
    - JSON highlighting.
    - Autocomplete for the tile keys, the sizes each type allows, and the household's device, routine, scene and room names, with the room shown beside each.
    - Errors from the server check, underlined in place ("no device called 'Ceiling fann' (did you mean Ceiling fan?)").
    - Hover that shows what a name resolves to.
  - The same check feeds Jarvis's fix loop.

  A board in the builder:

  ```json
  {"name": "Bedtime", "visibility": "household", "tiles": [
    {"heading": "Bedroom"},
    {"device": "Lamp", "room": "Bedroom"},
    {"device": "Ceiling fan"},
    {"routine": "Good night", "size": "wide"},
    {"camera": "Nursery", "size": "large"},
    {"room": "Bedroom"},
    {"now_playing": true}
  ]}
  ```

- **The check API (step 4a, server):** two read-only routes beside the boards API, for any member of the household. Neither saves anything; the editor saves the checked board with the existing `POST`/`PUT`.
  - `POST …/household/{id}/boards/check` takes a document and answers `{ok, board, errors, resolved}`:
    - `board` is the body to save (ids, sizes filled in), set only when `ok`.
    - `errors` are `{path, message}`, where the path is keys and indexes such as `["tiles", 3, "device"]`, so the editor can underline the spot.
    - `resolved` lists what each name points at (`{path, type, id, name, room}`) for hover.
  - `GET …/household/{id}/boards/{board_id}/document` is a board you can see, as a document with today's names. A name that its room doesn't settle either stays an id.
  - Names match without regard to case. A raw id is accepted. A misspelling suggests the nearest name within 3 letters.
  - A device tile takes any device; scene and camera tiles take only scenes and cameras.
  - Only the household's active devices, its routines and its rooms can be named.
  - `"removed": true` keeps a gone item's id as it is.
- **The builder's chat (step 4b):** `POST …/household/{id}/boards/draft` takes `{messages, document?}` (up to 20 user and assistant turns, ending with the user's, and the editor's board) and answers `{reply, document, check}`. It saves nothing.
  - It runs on `boards.model`. The prompt holds the document format, the household's active devices, scenes, cameras, routines and rooms (up to 400 of each), and the board as it is.
  - Local engines are held to a `{reply, board}` schema. When the check finds problems, their paths and messages go back to the model, for up to 2 more rounds. The last draft comes back even with problems, and the editor underlines them.
  - A draft that leaves out `name` or `visibility` keeps the board's, so a dropped key never unshares a board.
  - A draft that checks comes back in the JSON tab's own form (rooms only where a name needs one), whatever the model wrote.
  - The prompt tells the model to ask, not guess, when a name could be more than one item, and to add only what was asked.
  - On the web, **Build** (next to Arrange) opens the chat in a sidebar, with **Preview** and **JSON** tabs beside it (stacked on a phone; the editor stays mounted, so its undo history survives a flip). Each answer replaces the editor's text (Ctrl+Z brings the old text back), and the next message revises whatever the editor holds then, your own edits included.
  - Tried on prod's Gemma 4 26B-A4B (2026-12-13): 8 asks over 7 cases, all checked on the first round in 0.7–2.5 s. Not yet tried on a cloud model.
- **Q21: the builder is build step 4, after the web basics** (see Build order).

## Data model

A board is stored as an **ordered list of tiles, each with a size**, with no x/y positions. The phone flows it into 2 columns and the web into as many columns as fit, and either app can edit it without breaking the other.

`boards` (jarvisd):

| Column | Notes |
| --- | --- |
| `id` | |
| `household_id` | |
| `owner_user_id` | |
| `kind` | `favorites` (one per user per household, created on first star) or `custom` |
| `name` | Fixed for `favorites` |
| `visibility` | `private` or `household`; always `private` for `favorites` |
| `tiles` | Ordered JSON list: `{type, size, ref}`, where `ref` is a device id, routine id, room id or heading text; optional `title` (Q22) |
| `updated_at` | |

The last-picked board is one per-user-per-household field. Starring is "append a tile to my Favorites board"; un-starring removes it. Tiles whose device, routine or room no longer exists render as "Removed" with a delete action, and the server does not cascade. (Confirmed by the user.)

Access is enforced on the server: a user reads their own boards plus the household's `household` boards. Writes need the owner or a household admin. The API is generic and has no provider-specific fields.

## Build order (Q14)

0. **Clickable prototype** of Home with the board dropdown, Arrange mode, and 2 vs 3 columns. Done 2026-12-13: 2 columns, Q8d confirmed, Cancel added.
1. **Server:** the `boards` table and migration, the CRUD API with the owner/admin rules, star/un-star, and the last-picked field, all with tests.
2. **Mobile, built on one branch and merged once** (every mobile merge ships to testers):
   - the Home tab and robot icon, and the Preferences setting
   - stars on Devices and Routines, and the Favorites board
   - custom boards with the v1 tiles, Arrange mode and the dropdown
   - 15 s polling
   - the `e2e/coverage.json` entries in jarvis-server, which land together with the merge
3. **Web:** a menu entry per board, the renderer, Arrange with drag and drop, and ★ on Devices and Routines.
4. **Board builder (web), in two parts:**
   - **4a, the JSON tab:** a server endpoint that checks a board's JSON and resolves names to ids (a new route, so it gets review), and the editor with live preview.
   - **4b, Jarvis:** the `boards.model` setting, and the builder's chat, which drafts boards and fixes them using the same check.

Steps 2 and 3 can run in parallel once step 1 is merged. Step 2 is merged; step 4 builds on step 3's renderer.
