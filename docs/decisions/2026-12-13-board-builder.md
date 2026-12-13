# Board builder: boards as JSON, drafted by Jarvis

- **Date:** 2026-12-13 (user, Q16–Q21 of [BOARDS.md](../BOARDS.md))

Boards can also be written as text, mainly so Jarvis can build them on the web, the way the
Pantry Forge builds packages: describe a board in a chat panel, see a live preview, revise by
chatting or by editing the text, then save.

- The text is **JSON** (the user dislikes YAML; JSON nests, so later tiles such as charts fit,
  and local engines can force valid JSON). A chart tile will describe what to chart, never a
  chart library's own config, so the web and the phone can render it with different libraries.
- The JSON **names** devices, routines, scenes and rooms. A tile adds a `room` only when a name
  is ambiguous; raw ids are accepted. The server stores ids, so boards survive renames.
- The editor has syntax highlighting, autocomplete for the board format and the household's
  names, errors in place from a server check, and hover. It reuses the web app's CodeMirror 6.
- The builder edits new boards and any board you can edit. Its JSON tab works without the chat.
  Favorites stays managed by stars.
- Its model is a Models-page feature setting, "Board builder" (`boards.model`): Auto (Live),
  Live, Background or Cloud.
- It is build step 4, after the web basics: 4a the JSON tab (check endpoint, editor, preview),
  then 4b the Jarvis chat.
