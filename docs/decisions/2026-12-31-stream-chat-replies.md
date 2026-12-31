# Typed chat streams the model's reply

- **Date:** 2026-12-31 (user: "make the improvements necessary" to get turns well under 5 s on a
  cloud model, including changing how replies are produced)

On the native-tools path a typed chat turn (`POST /mobile/chat`, the web chat) now streams each
tool-loop model call. Whole sentences go out as `delta` events while the model writes them,
cleaned as a reply is; markup (a tool call written as text, a sentinel, JSON) is never sent.
`done.full_text` still replaces the bubble, so a reply a guard then rejects (a nudge, the
not-for-me double check) is corrected when the turn ends. A stream that fails is asked again
without streaming. Replies no model wrote this round (a fixed device confirmation, an accepted
ack, the tool-budget fallback) and the text path keep the word-by-word replay.

This supersedes D32 ([../cc/QUESTIONS.md](../cc/QUESTIONS.md)) for the native path: D32 kept the
fake replay because the text path needs the complete output to parse; the native path's calls
come as structured tool calls, so the text can be shown as it arrives. Measured on Claude
Sonnet 5.5, phone chat: overall median 3.56 s to 2.89 s, weather 4.31 s to 3.57 s, the replay
(20 ms a word) is gone. Voice turns are unchanged (the Go node's continue is blocking JSON).
Implementation: `internal/modules/cc/reply_stream.go`.
