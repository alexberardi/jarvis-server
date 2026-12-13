# Home screen and boards

Status: spec, decided 2026-12-13 (Q1–Q15). Q6's column count and Q8d were confirmed on the prototype the same day (build step 0 done).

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

  All of them use data the apps already load. Later versions add, in this order: HA sensor values; inbox, alerts and doorbell events; package tiles (weather, calendar) through a package-tile contract.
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
- **Q13: the web gets full board editing in v1**: create, rename, delete and set visibility, add, remove, reorder and resize tiles, and ★ on Devices and Routines. Boards are a power-user feature, so the web gets editing now and never lags behind the phone.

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
| `tiles` | Ordered JSON list: `{type, size, ref}`, where `ref` is a device id, routine id, room id or heading text |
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

Steps 2 and 3 can run in parallel once step 1 is merged.
