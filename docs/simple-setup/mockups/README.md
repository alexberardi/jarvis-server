# Simple setup mockups

A copy of the design canvas at <https://claude.ai/artifact/TAaacPXn2Jxf79dWfAkz3S>, kept here
because build agents can't open claude.ai. Each `*.dc.html` file is one board; its `<title>` and
the board titles in `canvas.json` match the names in `docs/SIMPLE-SETUP.md`'s screen map. Some
boards are wrappers that `dc-import` another board with a different starting step
(`Step2-Claude`, `Step2-KeyHelp` open `Main`).

Read them as HTML: inline styles give the layout, colours and wording. `support.js` (the canvas
runtime) is not included, so the files don't render standalone. When a board and
`docs/SIMPLE-SETUP.md` disagree, the spec wins. Copied from the canvas on 2026-12-24.
