# Simple setup mockups

A copy of the design canvas at <https://claude.ai/artifact/TAaacPXn2Jxf79dWfAkz3S>, kept here
because build agents can't open claude.ai. Each `*.dc.html` file is one board. The file names
match the names in `docs/SIMPLE-SETUP.md`'s screen map, and `canvas.json` holds each board's
title and place on the canvas. The `Step*` files are small wrappers that `dc-import` `Main` (the
four-step first run) at a given step and choice.

Read them as HTML: inline styles give the layout, colours and wording. `support.js` (the canvas
runtime) is not included, so the files don't render standalone. When a board and
`docs/SIMPLE-SETUP.md` disagree, the spec wins. Copied from the canvas on 2026-12-24.
